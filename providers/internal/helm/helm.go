// Package helm shells out to the real `helm` CLI for providers whose
// upstream's first-party distribution mechanism is a Helm chart (ADR 0010
// for OpenChoreo, ADR 0011 for kgateway). It lives under internal/ so only
// providers can import it, and deleting any one provider leaves it intact.
package helm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// RepoChart is the flags that fetch a chart from a chart repository by its
// URL (--repo), kept apart from the Helm set-up of the host serendipd runs
// on. Otherwise Helm loads the cached index of every repository the host's
// user has added, and fails when any of those caches is gone ("no cached
// repo found"), as a cleaned temp folder leaves them (spec 036 T008). A
// repository list that doesn't exist reads as an empty one; Helm never
// writes it for --repo.
func RepoChart(url string) []string {
	return []string{"--repo", url, "--repository-config", noRepositories()}
}

// noRepositories is a repository list that doesn't exist, in a directory
// only this process may write (MkdirTemp makes it 0700), so no other user
// of the host can put one there for Helm to read.
var noRepositories = sync.OnceValue(func() string {
	dir, err := os.MkdirTemp("", "serendip-helm-")
	if err != nil {
		dir = filepath.Join(os.TempDir(), "serendip-helm-"+strconv.Itoa(os.Getpid()))
	}
	return filepath.Join(dir, "repositories.yaml")
})

// Runner abstracts one `helm` invocation -- a function value, not an
// interface, since there is exactly one real implementation and tests
// substitute a fake on the consuming provider's Deployer. Returns the
// command's combined stdout+stderr regardless of success, so a failure's
// error can embed real diagnostic output.
type Runner func(ctx context.Context, args ...string) (output []byte, err error)

// Run shells out to the real `helm` binary on $PATH.
func Run(ctx context.Context, args ...string) ([]byte, error) {
	out, err := exec.CommandContext(ctx, "helm", args...).CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("helm %v: %w: %s", args, err, truncateOutput(out))
	}
	return out, nil
}

// WithKubeconfig returns a Runner that targets the cluster in the given
// kubeconfig file. Without it helm uses $KUBECONFIG or ~/.kube/config,
// which can be a different cluster from the one serendipd itself talks to.
// An empty path returns run unchanged.
func WithKubeconfig(run Runner, kubeconfigPath string) Runner {
	if kubeconfigPath == "" {
		return run
	}
	return func(ctx context.Context, args ...string) ([]byte, error) {
		return run(ctx, append([]string{"--kubeconfig", kubeconfigPath}, args...)...)
	}
}

// CheckAvailable confirms `helm` resolves on $PATH -- checked once at
// Deployer construction so a missing binary is reported clearly as a host
// prerequisite, not discovered deep inside the first real install call.
func CheckAvailable() error {
	if _, err := exec.LookPath("helm"); err != nil {
		return fmt.Errorf("helm not found on PATH -- it is a required host prerequisite (shelled out to directly, not a Go dependency): %w", err)
	}
	return nil
}

// maxOutputInError bounds how much of a failed helm command's combined
// output gets embedded in the returned error -- mirrors
// providers/kubernetes.Client's body-truncation convention, since helm's
// own error output can be long (a full chart validation failure dump).
const maxOutputInError = 4096

func truncateOutput(out []byte) string {
	if len(out) > maxOutputInError {
		return string(out[:maxOutputInError]) + "... (truncated)"
	}
	return string(out)
}

// Busy is Helm's answer while a release is locked by an operation that
// hasn't finished, such as one a restarted process left half-way.
const Busy = "another operation (install/upgrade/rollback) is in progress"

// noDeployed is Helm's answer to an upgrade of a release whose uninstall was
// cut short. (It installs over a first install that failed.)
const noDeployed = "has no deployed releases"

// IsBusy reports whether a run failed because an operation on the release
// hasn't finished: an install, upgrade or rollback (Busy), or an uninstall.
func IsBusy(out []byte, err error) bool {
	if err == nil {
		return false
	}
	s := string(out) + err.Error()
	return strings.Contains(s, Busy) || strings.Contains(s, noDeployed)
}

// Uninstalled is what RecoverPending says it did to a first install or an
// uninstall that never finished.
const Uninstalled = "uninstalled the unfinished install"

// Install runs args, an `upgrade --install` of release name in namespace.
// A release that a stopped process left mid-operation is recovered once
// (RecoverPending, with timeout), then installed again. The lock is taken
// to be a dead one, so a release must have one installer at a time.
func Install(ctx context.Context, run Runner, name, namespace, timeout string, args ...string) error {
	out, err := run(ctx, args...)
	if !IsBusy(out, err) {
		return err
	}
	did, rerr := RecoverPending(ctx, run, name, namespace, timeout)
	if rerr != nil {
		return fmt.Errorf("%w; recovering the release left mid-operation: %v", err, rerr)
	}
	log.Printf("helm: release %s was left mid-operation: %s", name, did)
	_, err = run(ctx, args...)
	return err
}

// RecoverPending unlocks release name in namespace that an unfinished
// operation left pending: a first install that never finished is
// uninstalled, and an upgrade or rollback is rolled back to the last
// release. An uninstall that never finished is run again. timeout bounds each, as Helm's --timeout. It reports which it
// did, for the caller's log.
func RecoverPending(ctx context.Context, run Runner, name, namespace, timeout string) (string, error) {
	out, err := run(ctx, "status", name, "--namespace", namespace, "-o", "json")
	if err != nil {
		return "", err
	}
	var st struct {
		Info struct {
			Status string `json:"status"`
		} `json:"info"`
	}
	if start := bytes.IndexByte(out, '{'); start < 0 || json.Unmarshal(out[start:], &st) != nil {
		return "", fmt.Errorf("read release %s's status: %.200s", name, out)
	}
	switch st.Info.Status {
	case "pending-install", "uninstalling":
		_, err = run(ctx, "uninstall", name, "--namespace", namespace, "--wait", "--timeout", timeout)
		return Uninstalled, err
	case "pending-upgrade", "pending-rollback":
		_, err = run(ctx, "rollback", name, "--namespace", namespace, "--wait", "--timeout", timeout)
		return "rolled the unfinished " + strings.TrimPrefix(st.Info.Status, "pending-") + " back", err
	default:
		return "", fmt.Errorf("release %s is %q, not pending", name, st.Info.Status)
	}
}

// Missing reports whether the cluster has no release name in namespace.
func Missing(ctx context.Context, run Runner, name, namespace string) (bool, error) {
	out, err := run(ctx, "status", name, "--namespace", namespace, "-o", "json")
	if err != nil && strings.Contains(string(out)+err.Error(), "release: not found") {
		return true, nil
	}
	return false, err
}
