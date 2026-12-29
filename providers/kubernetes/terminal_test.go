package kubernetes

import (
	"errors"
	"io"
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestTerminal(t *testing.T) {
	long := strings.Repeat("x", 3*maxWriteChunk+5)
	const failed = `{"status":"Failure","message":"command terminated with exit code 7","reason":"NonZeroExitCode"}`
	for name, tt := range map[string]struct {
		status string
		check  func(error) bool
	}{
		"ended well":        {execSuccess, func(err error) bool { return err == io.EOF }},
		"ended with a code": {failed, func(err error) bool { var e *ExitError; return errors.As(err, &e) }},
		"never started": {`{"status":"Failure","message":"exec: \"sh\": executable file not found in $PATH","reason":"InternalError"}`,
			func(err error) bool {
				return err != io.EOF && strings.Contains(err.Error(), "executable file not found")
			}},
		"cut": {"", func(err error) bool { return err != io.EOF && strings.Contains(err.Error(), "without an exit status") }},
	} {
		t.Run(name, func(t *testing.T) {
			var sizes, typed string
			f := &fakeAPI{session: func(p *wsPeer) {
				p.send(execStdout, nil)
				for len(typed) < len(long) || strings.Count(sizes, "}") < 2 {
					op, msg := p.read()
					if op != opBinary || len(msg) == 0 {
						t.Errorf("frame %d %q", op, msg)
						return
					}
					switch msg[0] {
					case execStdin:
						typed += string(msg[1:])
					case execResize:
						sizes += string(msg[1:])
					}
				}
				p.send(execStdout, []byte("hello "))
				p.send(execStdout, []byte("there"))
				if tt.status != "" {
					p.send(execStatus, []byte(tt.status))
				}
				p.write(opClose, true, nil)
			}}
			term, err := plainClient(t, newFakeAPI(f)).OpenTerminal(dialCtx(t), "ns", "p", "c", []string{"sh", "-i"}, 80, 24)
			if err != nil {
				t.Fatal(err)
			}
			defer term.Close()
			if err := term.Resize(100, 30); err != nil {
				t.Fatal(err)
			}
			if n, err := term.Write([]byte(long)); n != len(long) || err != nil {
				t.Fatalf("Write = %d, %v", n, err)
			}
			var got []byte
			small := make([]byte, 4)
			for err == nil {
				var n int
				n, err = term.Read(small)
				got = append(got, small[:n]...)
			}
			if string(got) != "hello there" || !tt.check(err) {
				t.Errorf("read %q, then %v", got, err)
			}
			if _, again := term.Read(small); again != err {
				t.Errorf("a later Read = %v, want the same end", again)
			}
			if typed != long || sizes != `{"Width":80,"Height":24}{"Width":100,"Height":30}` {
				t.Errorf("%d bytes arrived, sizes %s", len(typed), sizes)
			}
			u, err := url.Parse(<-f.gotPath)
			if err != nil {
				t.Fatal(err)
			}
			if q := u.Query(); q.Get("tty") != "true" || q.Get("stdin") != "true" || q.Has("stderr") || !slices.Equal(q["command"], []string{"sh", "-i"}) {
				t.Errorf("asked for %v", q)
			}
		})
	}
}

// Close ends a Read that waits.
func TestTerminal_Close(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	term, err := plainClient(t, newFakeAPI(&fakeAPI{session: func(*wsPeer) { <-release }})).OpenTerminal(dialCtx(t), "ns", "p", "c", []string{"sh"}, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	read := make(chan error, 1)
	go func() { _, err := term.Read(make([]byte, 1)); read <- err }()
	term.Close()
	if err := <-read; err == nil || err == io.EOF {
		t.Errorf("Read = %v, want an error", err)
	}
}
