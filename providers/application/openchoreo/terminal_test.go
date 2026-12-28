package openchoreo

import (
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/terminal"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

func TestTerminalInstances(t *testing.T) {
	dp := &dataPlane{rendered: true, pods: []string{"cmp-x-1", "crash-2", "mounting-3", "cmp-x-4"}}
	p, d, env := newRuntimeProvider(t, dp)
	got, err := p.TerminalInstances(t.Context(), d, env)
	if err != nil || len(got) != 2 || got[0].Name != "cmp-x-4" || got[1].Name != "cmp-x-1" || !slices.Equal(got[0].Containers, []string{"main"}) {
		t.Errorf("instances = %+v, %v; want the two that run, newest first", got, err)
	}
	// Only the Deployment's own pods can be named, and nothing is asked of
	// the cluster for another.
	at := terminal.Place{Instance: "openbao-0", Container: "main"}
	if _, err := p.OpenTerminal(t.Context(), d, env, at, "m", terminal.Size{Cols: 80, Rows: 24}); !errors.Is(err, terminal.ErrPlace) {
		t.Errorf("another pod: %v, want ErrPlace", err)
	}
	if err := p.EndMarked(t.Context(), d, env, at, "m"); err != nil {
		t.Errorf("ending in an instance that's gone: %v", err)
	}
	dp.rendered = false
	if got, err := p.TerminalInstances(t.Context(), d, env); err != nil || len(got) != 0 {
		t.Errorf("nothing deployed: %+v, %v", got, err)
	}
}

func TestRunningContainers(t *testing.T) {
	pod := func(phase string) kubernetes.Object {
		return kubernetes.Object{Spec: []byte(`{"containers":[{"name":"proxy"},{"name":"main"},{"name":"waits"},{"name":"done"}]}`),
			Status: []byte(`{"phase":"` + phase + `","containerStatuses":[{"name":"proxy","state":{"running":{}}},{"name":"main","state":{"running":{}}},
				{"name":"waits","state":{"waiting":{"reason":"X"}}},{"name":"done","state":{"terminated":{"reason":"X"}}}]}`)}
	}
	if got := runningContainers(pod("Running")); !slices.Equal(got, []string{"main", "proxy"}) {
		t.Errorf("containers = %v, want the workload's first", got)
	}
	if got := runningContainers(pod("Succeeded")); got != nil {
		t.Errorf("a finished pod's = %v", got)
	}
}

func TestShellEnd(t *testing.T) {
	cut := errors.New("reset by peer")
	for _, tt := range []struct{ in, want error }{
		{nil, nil}, {io.EOF, io.EOF}, {cut, cut}, {&kubernetes.ExitError{Message: "exit code 7"}, io.EOF},
		// As kind's node answers (containerd, spec 035 T031).
		{errors.New(`OCI runtime exec failed: exec failed: unable to start container process: exec: "sh": executable file not found in $PATH`), terminal.ErrNoShell},
		{errors.New(`unable to start container process: exec: "/bin/sh": stat /bin/sh: no such file or directory`), terminal.ErrNoShell},
	} {
		if got := shellEnd(tt.in); got != tt.want {
			t.Errorf("shellEnd(%v) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

// The shell and the sweep in real containers: nothing the session started is
// left, and another session's stays (spec 035 T031). It types into the pods
// given, whose container has the pod's name; one named "none" has no shell:
//
//	SERENDIP_TERMINAL_LIVE=<namespace>/<pod>,<pod> SERENDIP_KUBECONFIG=... \
//	  go test ./providers/application/openchoreo -run Terminal_Live -v
func TestTerminal_Live(t *testing.T) {
	ns, pods, ok := strings.Cut(os.Getenv("SERENDIP_TERMINAL_LIVE"), "/")
	if !ok {
		t.Skip("SERENDIP_TERMINAL_LIVE isn't set")
	}
	cfg, err := kubernetes.LoadConfig(os.Getenv("SERENDIP_KUBECONFIG"))
	if err != nil {
		t.Fatal(err)
	}
	client, err := kubernetes.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for pod := range strings.SplitSeq(pods, ",") {
		t.Run(pod, func(t *testing.T) {
			t.Parallel()
			open := func(mark string) shell {
				t.Helper()
				term, err := client.OpenTerminal(t.Context(), ns, pod, pod, []string{"sh", "-c", markedShell, "sh", mark}, 80, 24)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { term.Close() })
				return shell{term}
			}
			if pod == "none" {
				if _, err := open("x").Read(make([]byte, 100)); err != terminal.ErrNoShell {
					t.Errorf("err = %v, want ErrNoShell", err)
				}
				return
			}
			count := func() string {
				t.Helper()
				out, err := client.Exec(t.Context(), ns, pod, pod, []string{"sh", "-c", `for m in t031-a t031-b; do echo $m $(grep -ls "SERENDIP_TERMINAL=$m" /proc/[0-9]*/environ | wc -l); done`})
				if err != nil {
					t.Fatal(err)
				}
				return strings.Join(strings.Fields(string(out)), " ")
			}
			a, b := open("t031-a"), open("t031-b")
			// By its path: busybox runs a bare "sleep" in the shell itself.
			for _, s := range []shell{a, b} {
				if _, err := io.WriteString(s, "(/bin/sleep 600 &); nohup /bin/sleep 601 >/dev/null 2>&1 &\ntrap '' HUP; /bin/sleep 602\n"); err != nil {
					t.Fatal(err)
				}
			}
			time.Sleep(2 * time.Second)
			a.Close()
			time.Sleep(time.Second)
			before := count()
			start := time.Now()
			if _, err := client.Exec(t.Context(), ns, pod, pod, []string{"sh", "-c", endMarked, "sh", "t031-a"}); err != nil {
				t.Errorf("the sweep: %v", err)
			}
			t.Logf("before %s; after %s, in %s", before, count(), time.Since(start).Round(time.Millisecond))
			if before != "t031-a 4 t031-b 4" || count() != "t031-a 0 t031-b 4" {
				t.Errorf("before %q, after %q; want one session's processes ended and the other's left", before, count())
			}
			if _, err := client.Exec(t.Context(), ns, pod, pod, []string{"sh", "-c", endMarked, "sh", "t031-b"}); err != nil {
				t.Errorf("the other's sweep: %v", err)
			}
		})
	}
}
