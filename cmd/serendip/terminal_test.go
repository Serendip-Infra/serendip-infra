package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeScreen is a person's screen: keys come from a pipe.
type fakeScreen struct {
	keys io.Reader

	mu         sync.Mutex
	shown      bytes.Buffer
	cols, rows int
	isRaw      bool
}

func (s *fakeScreen) Read(p []byte) (int, error) { return s.keys.Read(p) }
func (s *fakeScreen) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.isRaw {
		return 0, fmt.Errorf("output on a screen that isn't ready")
	}
	return s.shown.Write(p)
}
func (s *fakeScreen) size() (int, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cols, s.rows, nil
}
func (s *fakeScreen) raw() (func(), error) {
	s.set(func() { s.isRaw = true })
	return func() { s.set(func() { s.isRaw = false }) }, nil
}
func (s *fakeScreen) set(f func()) { s.mu.Lock(); defer s.mu.Unlock(); f() }

// fakeTerminalServer echoes what's typed until "exit", and fails each piece
// once before taking it: the first says there's no answer, the others that the
// shell takes no input now.
type fakeTerminalServer struct {
	mu     sync.Mutex
	opened map[string]any
	failed map[int64]bool
	typed  string
	sizes  []string
	out    chan string
	// end is sent for "exit"; "" cuts the stream.
	end    string
	refuse int
}

func (f *fakeTerminalServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const base = "/v1/deployments/dep-1/terminals"
	var body struct {
		Seq        int64
		Data       []byte
		Cols, Rows int
	}
	raw, _ := io.ReadAll(r.Body)
	json.Unmarshal(raw, &body)
	switch strings.TrimPrefix(r.URL.Path, base) {
	case "":
		if f.refuse != 0 {
			w.WriteHeader(f.refuse)
			fmt.Fprint(w, `{"title":"forbidden","detail":"This environment doesn't allow terminals."}`)
			return
		}
		f.mu.Lock()
		json.Unmarshal(raw, &f.opened)
		f.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{"id":"s1","instance":"web-1","container":"main"}`)
	case "/s1/output":
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		for line := range f.out {
			io.WriteString(w, line+"\n")
			w.(http.Flusher).Flush()
		}
	case "/s1/input":
		f.mu.Lock()
		defer f.mu.Unlock()
		if !f.failed[body.Seq] {
			f.failed[body.Seq] = true
			w.WriteHeader(map[bool]int{true: http.StatusServiceUnavailable, false: http.StatusConflict}[body.Seq == 1])
			return
		}
		f.typed += string(body.Data)
		b, _ := json.Marshal(map[string][]byte{"output": body.Data})
		f.out <- string(b)
		if strings.HasSuffix(f.typed, "exit\r") {
			if f.end != "" {
				f.out <- f.end
			}
			close(f.out)
		}
		w.WriteHeader(http.StatusNoContent)
	case "/s1/size":
		f.mu.Lock()
		defer f.mu.Unlock()
		f.sizes = append(f.sizes, fmt.Sprintf("%d:%dx%d", body.Seq, body.Cols, body.Rows))
		w.WriteHeader(http.StatusNoContent)
	}
}

func runFakeTerminal(t *testing.T, f *fakeTerminalServer, sc screen, args ...string) (int, string, string) {
	t.Helper()
	f.failed, f.out = map[int64]bool{}, make(chan string, 16)
	srv := httptest.NewServer(f)
	defer srv.Close()
	var out, errOut bytes.Buffer
	dir := t.TempDir()
	code := runWith(t.Context(), append([]string{"deployments", "terminal", "dep-1", "--server", srv.URL}, args...), env{
		getenv: func(k string) string {
			return map[string]string{"SERENDIP_TOKEN": "tok", "SERENDIP_CONFIG_DIR": dir}[k]
		},
		stdin: strings.NewReader(""), stdout: &out, stderr: &errOut, screen: sc,
	})
	return code, out.String(), errOut.String()
}

func TestTerminal_JoinsTheScreen(t *testing.T) {
	keys, press := io.Pipe()
	sc := &fakeScreen{keys: keys, cols: 100, rows: 30}
	f := &fakeTerminalServer{end: `{"end":"exited","message":"The shell ended."}`}
	go func() {
		press.Write([]byte("l\x03s ")) // Ctrl+C goes to the shell
		sc.set(func() { sc.cols = 120 })
		time.Sleep(1200 * time.Millisecond)
		press.Write([]byte("exit\r"))
	}()
	code, _, said := runFakeTerminal(t, f, sc)
	if code != exitOK || !strings.Contains(said, "what you type and see isn't") || !strings.Contains(said, "The shell ended.") {
		t.Errorf("exit %d: %s", code, said)
	}
	if f.typed != "l\x03s exit\r" || sc.shown.String() != f.typed {
		t.Errorf("typed %q, shown %q", f.typed, sc.shown.String())
	}
	if f.opened["cols"] != 100.0 || f.opened["rows"] != 30.0 || len(f.sizes) != 1 || f.sizes[0] != "1:120x30" {
		t.Errorf("opened %v, sizes %v", f.opened, f.sizes)
	}
	if sc.isRaw {
		t.Error("the screen wasn't given back")
	}
}

func TestTerminal_Ends(t *testing.T) {
	for name, tt := range map[string]struct {
		f    *fakeTerminalServer
		code int
		said string
	}{
		"permission taken": {&fakeTerminalServer{end: `{"end":"notPermitted","message":"You need a role.\u001b[2J"}`}, exitDenied, `You need a role.\x1b[2J`},
		"cut off":          {&fakeTerminalServer{}, exitError, "connection to Serendip was lost"},
		"refused":          {&fakeTerminalServer{refuse: http.StatusForbidden}, exitDenied, "doesn't allow terminals"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			keys, press := io.Pipe()
			go press.Write([]byte("exit\r"))
			sc := &fakeScreen{keys: keys, cols: 80, rows: 24}
			if code, _, said := runFakeTerminal(t, tt.f, sc); code != tt.code || !strings.Contains(said, tt.said) {
				t.Errorf("exit %d: %s", code, said)
			}
			if sc.isRaw {
				t.Error("the screen wasn't given back")
			}
		})
	}
}

// One side chosen leaves the other the screen's, and a screen that doesn't
// know its size gets the usual one.
func TestTerminal_Size(t *testing.T) {
	for name, tt := range map[string]struct {
		cols, rows int
		args       []string
		opened     string
		sizes      []string
	}{
		"only the width chosen": {100, 30, []string{"--cols", "200"}, "200x30", []string{"1:200x40"}},
		"both chosen":           {100, 30, []string{"--cols", "200", "--rows", "50"}, "200x50", nil},
		"no size":               {0, 0, nil, "80x24", []string{"1:120x40"}},
	} {
		t.Run(name, func(t *testing.T) {
			keys, press := io.Pipe()
			sc := &fakeScreen{keys: keys, cols: tt.cols, rows: tt.rows}
			f := &fakeTerminalServer{end: `{"end":"exited","message":"The shell ended."}`}
			go func() {
				press.Write([]byte("ls "))
				sc.set(func() { sc.cols, sc.rows = 120, 40 })
				time.Sleep(1200 * time.Millisecond)
				press.Write([]byte("exit\r"))
			}()
			if code, _, said := runFakeTerminal(t, f, sc, tt.args...); code != exitOK {
				t.Fatalf("exit %d: %s", code, said)
			}
			if got := fmt.Sprintf("%vx%v", f.opened["cols"], f.opened["rows"]); got != tt.opened || !slices.Equal(f.sizes, tt.sizes) {
				t.Errorf("opened %s, sizes %v; want %s, %v", got, f.sizes, tt.opened, tt.sizes)
			}
		})
	}
}

func TestTerminal_NeedsAScreen(t *testing.T) {
	if code, _, said := runFakeTerminal(t, &fakeTerminalServer{}, nil); code != exitUsage || !strings.Contains(said, "without a pipe") {
		t.Errorf("exit %d: %s", code, said)
	}
	if code, out, _ := runFakeTerminal(t, &fakeTerminalServer{}, nil, "--dry-run"); code != exitOK || !strings.Contains(out, "POST ") {
		t.Errorf("dry run: %d %s", code, out)
	}
	if openScreen(strings.NewReader(""), io.Discard) != nil {
		t.Error("a reader is a screen")
	}
}

// A provider that doesn't answer isn't a sign-out; one that refuses is.
func TestFreshToken_NoAnswerIsNotSignedOut(t *testing.T) {
	for status, final := range map[int]bool{http.StatusBadRequest: true, http.StatusBadGateway: false} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			if final {
				fmt.Fprint(w, `{"error":"invalid_grant"}`)
			}
		}))
		dir := t.TempDir()
		if err := saveCredentials(dir, &credentials{Server: "http://localhost:1", TokenURL: srv.URL, RefreshToken: "r", Expiry: time.Now()}); err != nil {
			t.Fatal(err)
		}
		_, err := freshToken(t.Context(), srv.Client(), dir, "http://localhost:1")
		if !errors.Is(err, errSignedOut) || errors.Is(err, errNoAnswer) == final {
			t.Errorf("%d: %v", status, err)
		}
		srv.Close()
	}
}

// A character split over two pieces of output reaches the screen whole.
func TestWholeRunes(t *testing.T) {
	const text = "aé€😀b\xff\xf0"
	for size := 1; size <= len(text); size++ {
		var writes []string
		w := wholeRunes{w: writeFunc(func(p []byte) { writes = append(writes, string(p)) })}
		for rest := text; rest != ""; {
			n := min(size, len(rest))
			w.Write([]byte(rest[:n]))
			rest = rest[n:]
		}
		for _, part := range writes {
			if strings.ContainsRune(strings.ReplaceAll(part, "\xff", ""), '\uFFFD') {
				t.Errorf("by %d: split %q", size, writes)
			}
		}
		if got := strings.Join(writes, "") + string(w.rest); got != text {
			t.Errorf("by %d: %q", size, got)
		}
	}
}

type writeFunc func([]byte)

func (f writeFunc) Write(p []byte) (int, error) { f(p); return len(p), nil }
