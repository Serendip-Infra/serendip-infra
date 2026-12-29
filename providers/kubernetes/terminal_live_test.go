package kubernetes

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// What a real cluster does with a terminal. It types into one pod only:
//
//	SERENDIP_EXEC_LIVE=<namespace>/<pod>/<container> SERENDIP_KUBECONFIG=... \
//	  go test ./providers/kubernetes -run Terminal_Live -v
func TestTerminal_Live(t *testing.T) {
	target := strings.Split(os.Getenv("SERENDIP_EXEC_LIVE"), "/")
	if len(target) != 3 {
		t.Skip("SERENDIP_EXEC_LIVE isn't set")
	}
	cfg, err := LoadConfig(os.Getenv("SERENDIP_KUBECONFIG"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	open := func(command ...string) *Terminal {
		t.Helper()
		term, err := c.OpenTerminal(ctx, target[0], target[1], target[2], command, 90, 30)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { term.Close() })
		return term
	}
	until := func(term *Terminal, want string) string {
		t.Helper()
		var got strings.Builder
		p := make([]byte, 4096)
		for !strings.Contains(got.String(), want) {
			n, err := term.Read(p)
			got.Write(p[:n])
			if err != nil {
				t.Fatalf("waiting for %q: %v, after %q", want, err, got.String())
			}
		}
		return got.String()
	}
	typed := func(term *Terminal, s string) {
		t.Helper()
		if _, err := term.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	sh := open("sh", "-i")
	typed(sh, "stty size\n")
	until(sh, "30 90")
	if err := sh.Resize(120, 40); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	typed(sh, "stty size\n")
	until(sh, "40 120")
	typed(sh, "sleep 100; echo code=$?\n")
	time.Sleep(500 * time.Millisecond)
	typed(sh, "\x03")
	time.Sleep(500 * time.Millisecond)
	typed(sh, "echo after-$((40+2))\n")
	until(sh, "after-42")
	typed(sh, "exit 7\n")
	for {
		if _, err := sh.Read(make([]byte, 4096)); err != nil {
			t.Logf("exit 7: %T %v", err, err)
			if _, ok := err.(*ExitError); !ok {
				t.Error("want an *ExitError")
			}
			break
		}
	}
	none := open("/no/such/shell")
	_, err = none.Read(make([]byte, 100))
	t.Logf("no such command: %T %v", err, err)
	none = open("nosuchshell")
	_, err = none.Read(make([]byte, 100))
	t.Logf("not in the path: %T %v", err, err)
}
