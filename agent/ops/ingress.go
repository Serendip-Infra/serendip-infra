package ops

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/agent/bootstrap"
	"github.com/serendip-infra/serendip-infra/agent/client"
	"github.com/serendip-infra/serendip-infra/agent/run"
)

// bundledIngress is the name K3s's --disable knows its bundled Traefik by.
const bundledIngress = "traefik"

// disableBundledIngress turns K3s's bundled Traefik off on this server
// (spec 037): the drop-in, then a restart of K3s unless the running one
// already started with it, then the settings read afresh. --disable is a
// server flag: a worker refuses.
func (h Host) disableBundledIngress(ctx context.Context, _ client.Operation, s *run.Session) (run.Outcome, error) {
	if kind := h.installed(); kind != installServer {
		return run.Outcome{}, fmt.Errorf("this machine holds %s of K3s, not a server: only a server runs the bundled ingress controller", kind)
	}
	wrote, err := bootstrap.WriteBundledIngressDropIn(h.Root)
	if err != nil {
		return run.Outcome{}, err
	}
	if wrote || !h.startedAfter(ctx, serverService, bootstrap.BundledIngressDropIn) {
		s.Progress("restarting " + serverService + " with the bundled ingress controller disabled")
		if _, err := h.Run.Run(ctx, Command{Name: "systemctl", Args: []string{"restart", serverService}}); err != nil {
			return run.Outcome{}, fmt.Errorf("restart %s: %w", serverService, err)
		}
	} else {
		s.Progress(serverService + " already runs with the bundled ingress controller disabled")
	}
	var last error
	if !h.wait(ctx, func() bool { last = h.checkRunning(ctx, serverService); return last == nil }) {
		if ctx.Err() != nil {
			return run.Outcome{}, ctx.Err()
		}
		return run.Outcome{}, fmt.Errorf("K3s didn't come back within %s: %w", h.ReadyWait, last)
	}
	return h.ingressDisabled()
}

// verifyDisableBundledIngress: done when the drop-in is in place, K3s
// started after it, and runs with the Node Ready.
func (h Host) verifyDisableBundledIngress(ctx context.Context, _ client.Operation, _ *run.Session) (run.Outcome, error) {
	b, err := os.ReadFile(h.path(bootstrap.BundledIngressDropIn))
	if err != nil || string(b) != string(bootstrap.BundledIngressConfig) {
		return run.Outcome{}, notDone("the drop-in isn't in place")
	}
	if !h.startedAfter(ctx, serverService, bootstrap.BundledIngressDropIn) || h.checkRunning(ctx, serverService) != nil {
		return run.Outcome{}, notDone("K3s hasn't come back with the drop-in")
	}
	return h.ingressDisabled()
}

// ingressDisabled reads the server's settings and checks they disable
// the bundled ingress controller; the result carries them, as adopt's.
func (h Host) ingressDisabled() (run.Outcome, error) {
	set, err := h.clusterSettings()
	if err != nil {
		return run.Outcome{}, err
	}
	if !slices.Contains(strings.Split(set["disable"], ","), bundledIngress) {
		return run.Outcome{}, fmt.Errorf("the settings read after the change don't disable %s (%s): another config overrides it", bundledIngress, set)
	}
	return run.Outcome{Result: map[string]string{"settings": set.String()}}, nil
}

// startedAfter reports whether the unit's current run began after the
// file was last written. Unknown (a time that doesn't parse) is false,
// so the caller restarts: safe to repeat.
func (h Host) startedAfter(ctx context.Context, unit, file string) bool {
	fi, err := os.Stat(h.path(file))
	if err != nil {
		return false
	}
	// Unix seconds ("@1765500000"): a zone abbreviation such as "+0530"
	// wouldn't parse (systemd 248+; Ubuntu 22.04 has 249).
	out, err := h.Run.Run(ctx, Command{Name: "systemctl", Args: []string{"show", "-p", "ActiveEnterTimestamp", "--value", "--timestamp=unix", unit}})
	if err != nil {
		return false
	}
	secs, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(out), "@"), 10, 64)
	if err != nil || secs == 0 {
		return false
	}
	return time.Unix(secs, 0).After(fi.ModTime())
}
