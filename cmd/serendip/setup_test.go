package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// setupServer records each request's method, path, Authorization and body,
// and answers with the status and body set for its path.
type setupServer struct {
	srv    *httptest.Server
	mu     sync.Mutex
	got    []setupRequest
	answer map[string]struct {
		status int
		body   string
	}
}

type setupRequest struct {
	method, path, auth string
	body               map[string]any
}

func newSetupServer(t *testing.T) *setupServer {
	s := &setupServer{answer: map[string]struct {
		status int
		body   string
	}{}}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		s.mu.Lock()
		s.got = append(s.got, setupRequest{r.Method, r.URL.RequestURI(), r.Header.Get("Authorization"), body})
		a, ok := s.answer[r.URL.Path]
		s.mu.Unlock()
		if !ok {
			a.status, a.body = 200, `{"state":"notSetUp"}`
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(a.status)
		io.WriteString(w, a.body)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *setupServer) requests() []setupRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]setupRequest(nil), s.got...)
}

// run runs the CLI against the server, with env and stdin.
func (s *setupServer) run(t *testing.T, vars map[string]string, stdin string, args ...string) result {
	t.Helper()
	dir := t.TempDir()
	getenv := func(k string) string {
		switch k {
		case "SERENDIP_CONFIG_DIR":
			return dir
		case "SERENDIP_SERVER":
			return s.srv.URL
		}
		return vars[k]
	}
	var out, errOut bytes.Buffer
	code := runWith(context.Background(), args, env2(getenv, strings.NewReader(stdin), &out, &errOut, loginOptions{}))
	return result{code, out.String(), errOut.String()}
}

func writeFile(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// The setup code goes as "Authorization: Setup <code>", from the
// environment or a file, in place of any token (spec 033 T013).
func TestSetupCodeAuthenticates(t *testing.T) {
	s := newSetupServer(t)
	code := "ABCD-EFGH-JKLM"
	r := s.run(t, map[string]string{"SERENDIP_SETUP_CODE": code, "SERENDIP_API_KEY": "key-ops"}, "", "setup", "options")
	if r.code != exitOK {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}
	file := writeFile(t, "setup-code", code+"\n")
	r = s.run(t, nil, "", "--code-file", file, "setup", "restore", "status")
	if r.code != exitOK {
		t.Fatalf("--code-file: exit %d: %s", r.code, r.stderr)
	}
	got := s.requests()
	if len(got) != 2 || got[0].path != "/v1/setup/options" || got[1].path != "/v1/setup/restore" {
		t.Fatalf("requests = %+v", got)
	}
	for _, g := range got {
		if g.auth != "Setup "+code {
			t.Errorf("%s: Authorization = %q, want the setup code", g.path, g.auth)
		}
	}

	// Refusals send nothing: no code, both ways, a file without one code,
	// and --code-file on a command that takes no code.
	for _, c := range []struct {
		name string
		vars map[string]string
		args []string
		want string
	}{
		{"no code", map[string]string{"SERENDIP_API_KEY": "key-ops"}, []string{"setup", "options"}, "SERENDIP_SETUP_CODE"},
		{"both", map[string]string{"SERENDIP_SETUP_CODE": code}, []string{"--code-file", file, "setup", "options"}, "not both"},
		{"two lines", nil, []string{"--code-file", writeFile(t, "c", "a\nb\n"), "setup", "options"}, "one setup code"},
		{"missing file", nil, []string{"--code-file", filepath.Join(t.TempDir(), "none"), "setup", "options"}, "--code-file"},
		{"not a setup command", map[string]string{"SERENDIP_API_KEY": "key-ops"}, []string{"--code-file", file, "projects", "list"}, "takes no setup code"},
		{"finish is signed in", map[string]string{"SERENDIP_API_KEY": "key-ops"}, []string{"--code-file", file, "setup", "finish"}, "takes no setup code"},
		{"login", nil, []string{"--code-file", file, "login"}, "takes no setup code"},
		{"incidents chat", nil, []string{"--code-file", file, "incidents", "chat", "INC-1"}, "takes no setup code"},
		{"two words in the variable", map[string]string{"SERENDIP_SETUP_CODE": "ab cd"}, []string{"setup", "options"}, "one setup code"},
		{"UTF-16 file", nil, []string{"--code-file", writeFile(t, "u", "\xff\xfeA\x00B\x00"), "setup", "options"}, "UTF-16"},
	} {
		r := s.run(t, c.vars, "", c.args...)
		if r.code != exitUsage || !strings.Contains(r.stderr, c.want) {
			t.Errorf("%s: exit %d, stderr %q; want 2 naming %q", c.name, r.code, r.stderr, c.want)
		}
	}
	if n := len(s.requests()); n != 2 {
		t.Errorf("a refusal sent a request: %d requests", n)
	}

	// A refused code says so, not "sign in".
	s.answer["/v1/setup/options"] = struct {
		status int
		body   string
	}{401, `{"title":"unauthorized","detail":"setup code refused"}`}
	r = s.run(t, map[string]string{"SERENDIP_SETUP_CODE": "wrong"}, "", "setup", "options")
	if r.code != exitUnauthorized || !strings.Contains(r.stderr, "Check the setup code") || strings.Contains(r.stderr, "serendip login") {
		t.Errorf("refused code: exit %d, stderr %q", r.code, r.stderr)
	}
}

// Status and finish: status answers signed out (no Authorization) and
// sends a token when there is one; finish always needs one.
func TestSetupStatusAndFinish(t *testing.T) {
	s := newSetupServer(t)
	if r := s.run(t, nil, "", "setup", "status"); r.code != exitOK {
		t.Fatalf("signed out: exit %d: %s", r.code, r.stderr)
	}
	if r := s.run(t, map[string]string{"SERENDIP_API_KEY": "key-ops"}, "", "setup", "status"); r.code != exitOK {
		t.Fatalf("with a key: exit %d: %s", r.code, r.stderr)
	}
	if r := s.run(t, nil, "", "setup", "finish"); r.code != exitUnauthorized {
		t.Errorf("finish signed out: exit %d, want 8", r.code)
	}
	if r := s.run(t, map[string]string{"SERENDIP_API_KEY": "key-ops", "SERENDIP_SETUP_CODE": "ABCD"}, "", "setup", "finish"); r.code != exitOK {
		t.Fatalf("finish: exit %d: %s", r.code, r.stderr)
	}
	got := s.requests()
	want := []setupRequest{
		{method: "GET", path: "/v1/setup", auth: ""},
		{method: "GET", path: "/v1/setup", auth: "Bearer key-ops"},
		{method: "POST", path: "/v1/setup/finish", auth: "Bearer key-ops"},
	}
	if len(got) != len(want) {
		t.Fatalf("requests = %+v", got)
	}
	for i := range want {
		if got[i].method != want[i].method || got[i].path != want[i].path || got[i].auth != want[i].auth {
			t.Errorf("request %d = %s %s %q, want %s %s %q", i, got[i].method, got[i].path, got[i].auth, want[i].method, want[i].path, want[i].auth)
		}
	}
}

// The password comes from standard input or is generated, never the
// command line or the draft file; --dry-run hides it.
func TestSetupConfirmPassword(t *testing.T) {
	s := newSetupServer(t)
	code := map[string]string{"SERENDIP_SETUP_CODE": "ABCD-EFGH"}
	draft := writeFile(t, "draft.json", `{"providers":{"identity":"thunderid"},"packages":["builds"],"admin":{"username":"ops"}}`)
	s.answer["/v1/setup/confirm"] = struct {
		status int
		body   string
	}{200, `{"state":"installing","choices":{"adminUsername":"ops"}}`}

	r := s.run(t, code, "correct horse battery\r\nignored\n", "setup", "confirm", "--file", draft, "--password-stdin")
	if r.code != exitOK || !strings.Contains(r.stdout, "installing") {
		t.Fatalf("confirm: exit %d, %q %q", r.code, r.stdout, r.stderr)
	}
	got := s.requests()
	admin, _ := got[len(got)-1].body["admin"].(map[string]any)
	if admin["password"] != "correct horse battery" || admin["username"] != "ops" || admin["generate"] != nil {
		t.Errorf("admin sent = %v", admin)
	}
	if p, _ := got[len(got)-1].body["providers"].(map[string]any); p["identity"] != "thunderid" {
		t.Errorf("the draft's providers weren't sent: %v", got[len(got)-1].body)
	}

	// Generated: sent as generate, and printed once.
	s.answer["/v1/setup/confirm"] = struct {
		status int
		body   string
	}{200, `{"state":"installing","choices":{"adminUsername":"ops"},"password":"Gen-Pass-1234"}`}
	r = s.run(t, code, "", "setup", "review", "--file", draft, "--generate")
	if r.code != exitOK {
		t.Fatalf("review: exit %d: %s", r.code, r.stderr)
	}
	got = s.requests()
	if a, _ := got[len(got)-1].body["admin"].(map[string]any); a["generate"] != true || a["password"] != nil || got[len(got)-1].path != "/v1/setup/review" {
		t.Errorf("review sent %+v", got[len(got)-1])
	}
	r = s.run(t, code, "", "setup", "confirm", "--file", draft, "--generate")
	if r.code != exitOK || !strings.Contains(r.stdout, "Gen-Pass-1234") || !strings.Contains(r.stdout, "shown only now") {
		t.Errorf("generated: exit %d, stdout %q", r.code, r.stdout)
	}

	// --generate false asks for nothing: the draft goes as it is.
	if r := s.run(t, code, "", "setup", "review", "--file", writeFile(t, "p.json", `{"admin":{"password":"from-the-file-123"}}`), "--generate", "false"); r.code != exitOK {
		t.Fatalf("--generate false: exit %d: %s", r.code, r.stderr)
	}
	got = s.requests()
	if a, _ := got[len(got)-1].body["admin"].(map[string]any); a["password"] != "from-the-file-123" || a["generate"] != nil {
		t.Errorf("--generate false sent %v", got[len(got)-1].body)
	}

	sent := len(s.requests())
	for _, c := range []struct {
		name  string
		stdin string
		args  []string
		want  string
	}{
		{"on the command line", "", []string{"--file", draft, "--password", "hunter2hunter2"}, "--password-stdin"},
		{"both ways", "pw-from-stdin-123\n", []string{"--file", draft, "--password-stdin", "--generate"}, "not both"},
		{"in the draft", "pw-from-stdin-123\n", []string{"--file", writeFile(t, "d.json", `{"admin":{"password":"x"}}`), "--password-stdin"}, "one way"},
		{"empty stdin", "\n", []string{"--file", draft, "--password-stdin"}, "empty"},
		{"stdin twice", `{"admin":{}}`, []string{"--file", "-", "--password-stdin"}, "both read standard input"},
		{"a value", "", []string{"--file", draft, "--password-stdin=x"}, "takes no value"},
		{"a line too long", strings.Repeat("x", maxSecretInput+1), []string{"--file", draft, "--password-stdin"}, "longer than"},
	} {
		r := s.run(t, code, c.stdin, append([]string{"setup", "confirm"}, c.args...)...)
		if r.code != exitUsage || !strings.Contains(r.stderr, c.want) {
			t.Errorf("%s: exit %d, stderr %q; want 2 naming %q", c.name, r.code, r.stderr, c.want)
		}
	}
	if n := len(s.requests()); n != sent {
		t.Errorf("a refused confirm sent %d requests", n-sent)
	}

	// --dry-run sends nothing, needs no code, and hides the body.
	r = s.run(t, nil, "secret-password-99\n", "--dry-run", "setup", "confirm", "--file", draft, "--password-stdin")
	if r.code != exitOK || strings.Contains(r.stdout, "secret-password-99") || !strings.Contains(r.stdout, "hidden") {
		t.Errorf("dry run: exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
	if n := len(s.requests()); n != sent {
		t.Error("--dry-run sent a request")
	}
}

// The kit is read from a file or standard input, whole, never the command
// line's word; --dry-run hides it.
func TestSetupRestoreKit(t *testing.T) {
	s := newSetupServer(t)
	code := map[string]string{"SERENDIP_SETUP_CODE": "ABCD-EFGH"}
	kit := "# Serendip recovery kit\nvault: nas\nsecret-key: abc\ncheck: WXYZ-1234\n"
	file := writeFile(t, "kit.txt", kit)

	if r := s.run(t, code, "", "setup", "restore", "look", "--kit", file); r.code != exitOK {
		t.Fatalf("look: exit %d: %s", r.code, r.stderr)
	}
	if r := s.run(t, code, kit, "setup", "restore", "run", "--kit", "-", "--backup", "b1", "--confirm", "restore"); r.code != exitOK {
		t.Fatalf("run: exit %d: %s", r.code, r.stderr)
	}
	got := s.requests()
	if len(got) != 2 || got[0].method != "POST" || got[0].path != "/v1/setup/restore/look" || got[1].path != "/v1/setup/restore" {
		t.Fatalf("requests = %+v", got)
	}
	for _, g := range got {
		if g.body["kit"] != kit {
			t.Errorf("%s: kit sent = %q", g.path, g.body["kit"])
		}
	}
	if got[1].body["backup"] != "b1" || got[1].body["confirm"] != "restore" {
		t.Errorf("run sent %v", got[1].body)
	}

	if r := s.run(t, code, "", "setup", "restore", "run", "--kit", file, "--confirm", "yes"); r.code != exitUsage {
		t.Errorf("--confirm yes: exit %d, want 2", r.code)
	}
	if r := s.run(t, code, "", "setup", "restore", "look", "--kit", filepath.Join(t.TempDir(), "none")); r.code != exitUsage {
		t.Errorf("a missing kit file: exit %d, want 2", r.code)
	}
	r := s.run(t, nil, "", "--dry-run", "setup", "restore", "look", "--kit", file)
	if r.code != exitOK || strings.Contains(r.stdout, "secret-key") || !strings.Contains(r.stdout, "hidden") {
		t.Errorf("dry run: exit %d, stdout %q", r.code, r.stdout)
	}
	if n := len(s.requests()); n != 2 {
		t.Errorf("refusals or the dry run sent %d requests", n-2)
	}
}
