package openchoreo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/terminal"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

var _ terminal.Opener = (*Provider)(nil)

// markedShell starts the shell with the session's mark in its environment
// ($1), without needing an "env" in the image. TERM is what the console and
// most people's own terminals understand.
const markedShell = `SERENDIP_TERMINAL=$1 TERM=xterm-256color exec sh -i`

// endMarked ends every process with the mark ($1) in its environment, asking
// first (HUP). Neither the closed connection nor the node does it (spec 035
// T030). The mark is this script's argument only, so it doesn't find itself.
// It fails when it can't look (3), and when something is left (4). It can't see
// a process of another user, whose environment even root may not read here, nor
// tell that there is one (seen on kind after "su", RP-358).
const endMarked = `command -v grep >/dev/null && command -v wc >/dev/null || exit 3
marked() { grep -ls "SERENDIP_TERMINAL=$1" /proc/[0-9]*/environ; }
for s in HUP KILL; do
[ "$(marked "$1" | wc -l)" -eq 0 ] && exit 0
for p in $(marked "$1"); do p=${p#/proc/}; kill -$s ${p%/environ} 2>/dev/null; done
sleep 1
done
[ "$(marked "$1" | wc -l)" -eq 0 ] || exit 4`

// runningContainers are the names of a pod's own containers that run now, the
// workload's ("main") first.
func runningContainers(pod kubernetes.Object) []string {
	var spec podSpec
	var st podStatus
	if json.Unmarshal(pod.Spec, &spec) != nil || json.Unmarshal(pod.Status, &st) != nil || st.Phase != "Running" {
		return nil
	}
	var out []string
	for _, c := range spec.Containers {
		for _, s := range st.ContainerStatuses {
			if s.Name == c.Name && s.State.Waiting == nil && s.State.Terminated == nil {
				out = append(out, c.Name)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b string) int {
		switch {
		case a == b:
			return 0
		case a == "main":
			return -1
		case b == "main":
			return 1
		}
		return 0
	})
	return out
}

// TerminalInstances are d's pods that run and aren't being deleted, newest
// first (terminal.Opener).
func (p *Provider) TerminalInstances(ctx context.Context, d resource.Deployment, env resource.Environment) ([]terminal.Instance, error) {
	at, err := p.locate(ctx, d, env)
	if err != nil {
		return nil, err
	}
	pods, err := p.pods(ctx, at)
	if err != nil {
		return nil, err
	}
	var out []terminal.Instance
	for _, pod := range slices.Backward(pods) {
		if containers := runningContainers(pod); len(containers) > 0 && pod.Metadata.DeletionTimestamp == "" {
			out = append(out, terminal.Instance{Name: pod.Metadata.Name, Containers: containers})
		}
	}
	return out, nil
}

// namespaceOf is the namespace of d's instance where at runs, "" when it
// doesn't. A pod being deleted counts: what runs in it still does. It's looked
// for among d's own pods, so no other pod can be named.
func (p *Provider) namespaceOf(ctx context.Context, d resource.Deployment, env resource.Environment, place terminal.Place) (string, error) {
	at, err := p.locate(ctx, d, env)
	if err != nil {
		return "", err
	}
	pods, err := p.pods(ctx, at)
	if err != nil {
		return "", err
	}
	for _, pod := range pods {
		var st podStatus
		if pod.Metadata.Name == place.Instance && json.Unmarshal(pod.Status, &st) == nil && st.Phase == "Unknown" {
			return "", fmt.Errorf("instance %s can't be reached: its node doesn't answer", place.Instance)
		}
		if pod.Metadata.Name == place.Instance && slices.Contains(runningContainers(pod), place.Container) {
			return at.namespace, nil
		}
	}
	return "", nil
}

// OpenTerminal starts a shell in one of d's pods (terminal.Opener).
func (p *Provider) OpenTerminal(ctx context.Context, d resource.Deployment, env resource.Environment, place terminal.Place, mark string, size terminal.Size) (terminal.Conn, error) {
	ns, err := p.namespaceOf(ctx, d, env, place)
	if err != nil {
		return nil, err
	}
	if ns == "" {
		return nil, terminal.ErrPlace
	}
	t, err := p.client.OpenTerminal(ctx, ns, place.Instance, place.Container, []string{"sh", "-c", markedShell, "sh", mark}, size.Cols, size.Rows)
	if err != nil {
		return nil, err
	}
	return shell{t}, nil
}

// EndMarked ends what a terminal started (terminal.Opener).
func (p *Provider) EndMarked(ctx context.Context, d resource.Deployment, env resource.Environment, place terminal.Place, mark string) error {
	ns, err := p.namespaceOf(ctx, d, env, place)
	if err != nil || ns == "" {
		return err
	}
	if _, err := p.client.Exec(ctx, ns, place.Instance, place.Container, []string{"sh", "-c", endMarked, "sh", mark}); err != nil {
		// An instance that stopped meanwhile took them along.
		if ns, gone := p.namespaceOf(ctx, d, env, place); gone == nil && ns == "" {
			return nil
		}
		return fmt.Errorf("end a terminal's processes: %w", err)
	}
	return nil
}

// shell is a terminal.Conn over the cluster's.
type shell struct{ *kubernetes.Terminal }

func (s shell) Resize(size terminal.Size) error { return s.Terminal.Resize(size.Cols, size.Rows) }

func (s shell) Read(b []byte) (int, error) {
	n, err := s.Terminal.Read(b)
	return n, shellEnd(err)
}

// shellEnd puts the cluster's end of a command in terminal's words.
func shellEnd(err error) error {
	if exit := (*kubernetes.ExitError)(nil); errors.As(err, &exit) {
		return io.EOF
	}
	// The runtime's words for a command that isn't in the image; there's no
	// code for it.
	if err != nil && (strings.Contains(err.Error(), "executable file not found") || strings.Contains(err.Error(), "no such file or directory")) {
		return terminal.ErrNoShell
	}
	return err
}
