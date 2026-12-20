package helm

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

// TestRun_PropagatesExitError exercises Run's own error-wrapping format.
// Needs a real `helm` binary on PATH; skips cleanly if it's absent rather
// than silently passing on a different code path.
func TestRun_PropagatesExitError(t *testing.T) {
	if err := CheckAvailable(); err != nil {
		t.Skip("helm not available in this environment to exercise a real failure against")
	}

	_, err := Run(context.Background(), "--this-flag-does-not-exist-anywhere")
	if err == nil {
		t.Fatal("Run() = nil error, want helm's own unknown-flag failure to propagate")
	}
	if !strings.Contains(err.Error(), "helm") {
		t.Errorf("error = %q, want it to name the command", err.Error())
	}
	if !strings.Contains(err.Error(), "--this-flag-does-not-exist-anywhere") {
		t.Errorf("error = %q, want it to include the args that were passed", err.Error())
	}
}

func TestWithKubeconfig_PrependsFlag(t *testing.T) {
	var got []string
	base := func(ctx context.Context, args ...string) ([]byte, error) {
		got = args
		return nil, nil
	}
	if _, err := WithKubeconfig(base, "/etc/serendip/kubeconfig")(context.Background(), "upgrade", "--install", "x"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, " ") != "--kubeconfig /etc/serendip/kubeconfig upgrade --install x" {
		t.Errorf("args = %v", got)
	}

	got = nil
	if _, err := WithKubeconfig(base, "")(context.Background(), "version"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, " ") != "version" {
		t.Errorf("empty path args = %v, want unchanged", got)
	}
}

func TestCheckAvailable_MissingBinary(t *testing.T) {
	t.Setenv("PATH", "")
	if err := CheckAvailable(); err == nil {
		t.Fatal("CheckAvailable() = nil, want an error when PATH is empty")
	} else if !strings.Contains(err.Error(), "helm not found on PATH") {
		t.Errorf("CheckAvailable() error = %q, want it to name the missing binary clearly", err.Error())
	}
}

func TestTruncateOutput_ShortPassesThrough(t *testing.T) {
	if got := truncateOutput([]byte("short output")); got != "short output" {
		t.Errorf("truncateOutput(short) = %q, want unchanged", got)
	}
}

func TestTruncateOutput_LongIsTruncated(t *testing.T) {
	long := strings.Repeat("x", maxOutputInError+100)
	got := truncateOutput([]byte(long))
	if len(got) >= len(long) {
		t.Errorf("truncateOutput(long) length = %d, want shorter than input %d", len(got), len(long))
	}
	if !strings.HasSuffix(got, "... (truncated)") {
		t.Errorf("truncateOutput(long) = %q, want it to end with a truncation marker", got)
	}
}

// A --repo chart reads no repository the host's user added: their list
// would make Helm load every one's cached index (spec 036 T008).
func TestRepoChart_IgnoresTheHostsRepositories(t *testing.T) {
	a := RepoChart("https://charts.example/x")
	if len(a) != 4 || a[0] != "--repo" || a[1] != "https://charts.example/x" || a[2] != "--repository-config" {
		t.Fatalf("RepoChart = %v", a)
	}
	if _, err := os.Stat(a[3]); !os.IsNotExist(err) {
		t.Errorf("the repository list %s exists (%v): Helm would read it", a[3], err)
	}
}

func TestIsBusy(t *testing.T) {
	busy := []byte("Error: UPGRADE FAILED: another operation (install/upgrade/rollback) is in progress")
	if !IsBusy(busy, errors.New("exit status 1")) {
		t.Error("a locked release isn't busy")
	}
	if !IsBusy([]byte(`Error: UPGRADE FAILED: "rel" has no deployed releases`), errors.New("exit status 1")) {
		t.Error("a release whose uninstall was cut short isn't busy")
	}
	if IsBusy(busy, nil) || IsBusy([]byte("Error: timed out"), errors.New("exit status 1")) {
		t.Error("busy without a lock")
	}
}

// A release a stopped install left pending is cleared the way its state
// needs: a first install that never finished is uninstalled, an upgrade or
// a rollback is rolled back. One that isn't pending is an error: Helm said
// it was busy, so something else holds it.
func TestRecoverPending(t *testing.T) {
	for _, tc := range []struct {
		status, want, cmd string
	}{
		{"pending-install", "uninstalled the unfinished install", "uninstall"},
		{"uninstalling", Uninstalled, "uninstall"},
		{"pending-upgrade", "rolled the unfinished upgrade back", "rollback"},
		{"pending-rollback", "rolled the unfinished rollback back", "rollback"},
		{"deployed", "", ""},
	} {
		t.Run(tc.status, func(t *testing.T) {
			var ran []string
			run := func(_ context.Context, args ...string) ([]byte, error) {
				ran = append(ran, args[0])
				if args[0] == "status" {
					return []byte(`{"info":{"status":"` + tc.status + `"}}`), nil
				}
				return nil, nil
			}
			did, err := RecoverPending(context.Background(), run, "rel", "ns", "5m")
			if tc.want == "" {
				if err == nil || !strings.Contains(err.Error(), "not pending") || len(ran) != 1 {
					t.Fatalf("a deployed release: %q, %v, ran %v", did, err, ran)
				}
				return
			}
			if err != nil || did != tc.want {
				t.Fatalf("RecoverPending = %q, %v; want %q", did, err, tc.want)
			}
			if tc.cmd != "" && (len(ran) != 2 || ran[1] != tc.cmd) {
				t.Errorf("ran %v, want status then %s", ran, tc.cmd)
			}
		})
	}
	failing := func(context.Context, ...string) ([]byte, error) { return nil, errors.New("exit status 1") }
	if _, err := RecoverPending(context.Background(), failing, "rel", "ns", "5m"); err == nil {
		t.Error("an unreadable status is no error")
	}
}

// Install recovers a locked release once and installs it again; any other
// failure is returned as it is.
func TestInstall(t *testing.T) {
	busy := errors.New("exit status 1: " + Busy)
	other := errors.New("exit status 1: timed out")
	for _, tc := range []struct {
		name     string
		installs []error // each install's answer, in order
		status   string
		recover  error // the uninstall's or rollback's answer
		ran      string
		err      string
	}{
		{"installs", []error{nil}, "", nil, "upgrade", ""},
		{"another failure", []error{other}, "", nil, "upgrade", "timed out"},
		{"a locked first install", []error{busy, nil}, "pending-install", nil, "upgrade status uninstall upgrade", ""},
		{"a locked upgrade", []error{busy, nil}, "pending-upgrade", nil, "upgrade status rollback upgrade", ""},
		{"the recovery fails", []error{busy}, "pending-install", errors.New("uninstall broke"), "upgrade status uninstall", "uninstall broke"},
		{"locked again", []error{busy, busy}, "pending-install", nil, "upgrade status uninstall upgrade", Busy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ran []string
			installs := tc.installs
			run := func(_ context.Context, args ...string) ([]byte, error) {
				ran = append(ran, args[0])
				switch args[0] {
				case "upgrade":
					err := installs[0]
					installs = installs[1:]
					return nil, err
				case "status":
					return []byte(`{"info":{"status":"` + tc.status + `"}}`), nil
				}
				return nil, tc.recover
			}
			err := Install(context.Background(), run, "rel", "ns", "5m", "upgrade", "--install", "rel")
			if got := strings.Join(ran, " "); got != tc.ran {
				t.Errorf("ran %q, want %q", got, tc.ran)
			}
			if tc.err == "" && err != nil || tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)) {
				t.Errorf("Install = %v, want %q", err, tc.err)
			}
		})
	}
}
