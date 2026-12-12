package ops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/agent/bootstrap"
	"github.com/serendip-infra/serendip-infra/agent/run"
)

const testServerUnit = "[Service]\nExecStart=/usr/local/bin/k3s \\\n    server \\\n    --secrets-encryption \\\n    --flannel-backend=none\n"

// ingressAnswers is k3sAnswers plus the unit's start time.
func ingressAnswers(started string) func(c Command) (string, error) {
	base := k3sAnswers("True")
	return func(c Command) (string, error) {
		if strings.HasPrefix(line(c), "systemctl show -p ActiveEnterTimestamp") {
			return started + "\n", nil
		}
		return base(c)
	}
}

// Spec 037 decision 5: the drop-in, a restart, and the settings read
// afresh, disabling the bundled ingress controller.
func TestDisableBundledIngress(t *testing.T) {
	r := &fakeRunner{answer: ingressAnswers("")}
	h := host(t, r)
	touch(t, h.Root, k3sBin)
	write(t, h.Root, serverUnit, testServerUnit)
	s, _ := session("")
	out, err := h.disableBundledIngress(context.Background(), operation("disableBundledIngress", nil), s)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(h.Root, filepath.FromSlash(bootstrap.BundledIngressDropIn)))
	if err != nil || string(b) != string(bootstrap.BundledIngressConfig) {
		t.Fatalf("drop-in %q, %v", b, err)
	}
	if !slices.Contains(r.lines(), "systemctl restart k3s") {
		t.Errorf("no restart: %q", r.lines())
	}
	if got := out.Result["settings"]; got != "disable=traefik flannel-backend=none secrets-encryption=true" {
		t.Errorf("settings %q", got)
	}

	// With Cilium, the network plugin is reported too, as adopt reports
	// it: the Node's settings follow this result, and joins read the
	// plugin from them (T028: vm1 joined without its kernel setting).
	touch(t, h.Root, bootstrap.CiliumManifestPath)
	out, err = h.disableBundledIngress(context.Background(), operation("disableBundledIngress", nil), s)
	if err != nil {
		t.Fatal(err)
	}
	if got := out.Result["settings"]; got != "cni=cilium disable=traefik flannel-backend=none secrets-encryption=true" {
		t.Errorf("settings with Cilium %q", got)
	}
}

// Already in effect (the drop-in older than K3s's current run): no
// restart, the settings reported again.
func TestDisableBundledIngress_AlreadyInEffect(t *testing.T) {
	r := &fakeRunner{answer: ingressAnswers("@" + strconv.FormatInt(time.Now().Unix(), 10))}
	h := host(t, r)
	touch(t, h.Root, k3sBin)
	write(t, h.Root, serverUnit, testServerUnit)
	if _, err := bootstrap.WriteBundledIngressDropIn(h.Root); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	_ = os.Chtimes(filepath.Join(h.Root, filepath.FromSlash(bootstrap.BundledIngressDropIn)), old, old)
	s, _ := session("")
	out, err := h.disableBundledIngress(context.Background(), operation("disableBundledIngress", nil), s)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(r.lines(), "systemctl restart k3s") || !strings.Contains(out.Result["settings"], "disable=traefik") {
		t.Errorf("restarted again, or settings %q: %q", out.Result["settings"], r.lines())
	}
	// After a crash of the agent, the same facts verify it done.
	if out, err := h.verifyDisableBundledIngress(context.Background(), operation("disableBundledIngress", nil), s); err != nil ||
		!strings.Contains(out.Result["settings"], "disable=traefik") {
		t.Errorf("verify: %+v, %v", out, err)
	}
}

func TestDisableBundledIngress_Refusals(t *testing.T) {
	s, _ := session("")
	// A worker: --disable is a server flag.
	r := &fakeRunner{answer: ingressAnswers("")}
	h := host(t, r)
	touch(t, h.Root, k3sBin, agentUnit)
	if _, err := h.disableBundledIngress(context.Background(), operation("disableBundledIngress", nil), s); err == nil ||
		!strings.Contains(err.Error(), "not a server") {
		t.Errorf("worker: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h.Root, filepath.FromSlash(bootstrap.BundledIngressDropIn))); !errors.Is(err, os.ErrNotExist) {
		t.Error("a worker got the drop-in")
	}
	// A later drop-in that replaces the list: reported, not passed.
	h = host(t, &fakeRunner{answer: ingressAnswers("")})
	touch(t, h.Root, k3sBin)
	write(t, h.Root, serverUnit, testServerUnit)
	write(t, h.Root, configDir+"/90-other.yaml", "disable: [servicelb]\n")
	if _, err := h.disableBundledIngress(context.Background(), operation("disableBundledIngress", nil), s); err == nil ||
		!strings.Contains(err.Error(), "overrides it") {
		t.Errorf("override: %v", err)
	}
	// Nothing in place: not done.
	h = host(t, &fakeRunner{answer: ingressAnswers("")})
	if _, err := h.verifyDisableBundledIngress(context.Background(), operation("disableBundledIngress", nil), s); !errors.Is(err, run.ErrNotDone) {
		t.Errorf("verify without the drop-in: %v", err)
	}
}
