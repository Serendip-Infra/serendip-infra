package openchoreo

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// After a restart, OpenChoreo's controller may run before the gateway and
// the agent it reaches the cluster through (bug #573, RP-269). Applying a
// release then fails many times in seconds, and each failure doubles the
// wait for the next try, up to about 17 minutes: until then an app that
// runs and serves reads as failed.

// annotationApplyAgain on a RenderedRelease makes OpenChoreo look at it
// now, whatever its wait. Its value is a time; OpenChoreo doesn't read it.
const annotationApplyAgain = "serendip.dev/apply-again"

// clusterUnreachable says whether a ResourceApplyFailed is only that the
// platform couldn't reach the cluster, which says nothing about the app:
// the cluster gateway or its name didn't answer, or it had no agent yet.
// A cluster that answered and refused is never this.
func clusterUnreachable(message string) bool {
	if !strings.HasPrefix(message, "ResourceApplyFailed") {
		return false
	}
	if strings.Contains(message, "proxy request failed with status 502: no agents found for plane") {
		return true
	}
	// "with status" is an answer, which may quote a network error of the
	// cluster's own (a webhook that's down); without it, the request never
	// got through.
	_, transport, ok := strings.Cut(message, "proxy request failed: ")
	if !ok || strings.Contains(message, "proxy request failed with status") {
		return false
	}
	for _, s := range []string{"connection refused", "connection reset by peer", "no route to host", "no such host", "i/o timeout"} {
		if strings.Contains(transport, s) {
			return true
		}
	}
	return false
}

// unreachableLimit is how long an unreachable cluster reads as on its way.
// Longer isn't a start: it's a fault, and reads as one.
const unreachableLimit = 20 * time.Minute

// settling says whether Deployment id's cluster hasn't been unreachable for
// longer than unreachableLimit, counted from the first pass that saw it.
func (p *Provider) settling(id string, unreachable bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !unreachable {
		delete(p.unreachable, id)
		return false
	}
	since, seen := p.unreachable[id]
	if !seen {
		if p.unreachable == nil {
			p.unreachable = map[string]time.Time{}
		}
		since = time.Now()
		p.unreachable[id] = since
	}
	return time.Since(since) < unreachableLimit
}

// applyAgain asks OpenChoreo to apply the rendered release name now, at
// most once a minute. One that's applied meanwhile, or gone, is left alone.
func (p *Provider) applyAgain(ctx context.Context, name string) error {
	path := namespacedPath("renderedreleases") + "/" + name
	rr, err := p.client.Get(ctx, path)
	if errors.Is(err, kubernetes.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	var st objectStatus
	if len(rr.Status) == 0 || json.Unmarshal(rr.Status, &st) != nil {
		return nil
	}
	failed := false
	for _, c := range st.Conditions {
		failed = failed || c.Type == "ResourcesApplied" && c.Status == "False"
	}
	now := time.Now().UTC().Format("2006-01-02T15:04Z")
	if !failed || rr.Metadata.Annotations[annotationApplyAgain] == now {
		return nil
	}
	_, err = p.client.Patch(ctx, path, map[string]any{"metadata": map[string]any{"annotations": map[string]string{annotationApplyAgain: now}}})
	if errors.Is(err, kubernetes.ErrNotFound) {
		return nil
	}
	return err
}
