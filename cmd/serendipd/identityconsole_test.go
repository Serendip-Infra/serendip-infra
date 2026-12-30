package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/providers/identity/thunderid"
)

type fakeConsole struct {
	setup     thunderid.SetupRecorder
	allowErr  error
	opened    chan struct{}
	closed    bool
	closeDead bool // Close was given a context that had ended
}

func (f *fakeConsole) ServeHTTP(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "console") }
func (f *fakeConsole) URL() string                                      { return "http://localhost:1/console" }
func (f *fakeConsole) Allow(ctx context.Context) error {
	defer close(f.opened)
	return errors.Join(f.setup(ctx, "address", false), f.allowErr)
}
func (f *fakeConsole) Close(ctx context.Context) error {
	f.closed, f.closeDead = true, ctx.Err() != nil
	return nil
}

func TestIdentityConsole(t *testing.T) {
	for name, allowErr := range map[string]error{"until it's stopped": nil, "refused": errors.New("no")} {
		t.Run(name, func(t *testing.T) {
			db, path := openStore(t)
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			f := &fakeConsole{allowErr: allowErr, opened: make(chan struct{})}
			port := 0
			ended := make(chan error, 1)
			go func() {
				ended <- runIdentity(ctx, []string{"console", "--port", "0", "--kubeconfig", "k", "--db", path}, io.Discard,
					func(_ context.Context, a identityAccess, p int, setup thunderid.SetupRecorder) (identityConsole, error) {
						f.setup, port = setup, p
						if a.kubeconfig != "k" || a.administrator != thunderid.AdminUsername || a.record == nil {
							t.Errorf("opened with %+v", a)
						}
						return f, nil
					})
			}()
			<-f.opened
			if port == 0 {
				t.Error("the console wasn't told its port")
			}
			if allowErr == nil {
				stop()
			}
			select {
			case err := <-ended:
				if !errors.Is(err, allowErr) {
					t.Errorf("ended with %v, want %v", err, allowErr)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("it didn't end")
			}
			if !f.closed || f.closeDead {
				t.Errorf("closed %v, too late %v", f.closed, f.closeDead)
			}
			rows, err := sqlite.AuditRowsFor(t.Context(), db, string(audit.KindIdentitySetup), "platform", time.Time{}, time.Time{}, 0)
			if err != nil || len(rows) != 3 {
				t.Fatalf("Activity has %+v, %v", rows, err)
			}
			said := ""
			for _, r := range rows {
				said += string(r.After)
				if r.Interface != breakGlassInterface || !strings.HasPrefix(r.Actor, "break-glass") {
					t.Errorf("Activity has %+v", r)
				}
			}
			if !strings.Contains(said, `"opened"`) || !strings.Contains(said, `"closed"`) || !strings.Contains(said, f.URL()) {
				t.Errorf("Activity says %s", said)
			}
		})
	}
}

func TestListenLocal_TakenOnIPv6(t *testing.T) {
	other, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skip("no IPv6")
	}
	defer other.Close()
	if lns, err := listenLocal(other.Addr().(*net.TCPAddr).Port); err == nil {
		for _, ln := range lns {
			ln.Close()
		}
		t.Error("another program has [::1], where a browser may look first")
	}
}

func TestIdentityConsole_RefusesBadInput(t *testing.T) {
	_, path := openStore(t)
	t.Setenv("SERENDIP_KUBECONFIG", "")
	for name, args := range map[string][]string{
		"no subcommand": {},
		"unknown":       {"shell"},
		"no kubeconfig": {"console", "--db", path},
		"no store":      {"console", "--kubeconfig", "k", "--db", filepath.Join(t.TempDir(), "typo.db")},
	} {
		if err := runIdentity(t.Context(), args, &bytes.Buffer{}, nil); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
