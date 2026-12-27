package openchoreo

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Whether anything listens on a running app's open ports (spec 035 T041).
// Kubernetes calls a container without a probe ready as soon as it starts,
// so an app on another port than the one it was given looks fine and
// answers nobody.
const (
	// answerGrace is how long nothing may listen before it's said: an app
	// can take a while to open its port.
	answerGrace = 30 * time.Second
	// answerTimeout is for all of an app's ports together, since the
	// reconciler waits.
	answerTimeout = 2 * time.Second
	// answerTries is how many looks in a row may end without a yes or no
	// before nothing is claimed.
	answerTries = 3
)

// answerSeen is what's known of one rollout (stamp) of a Deployment.
type answerSeen struct {
	stamp string
	// settled: every port answered, or it can't be told; not asked again.
	settled bool
	// doubted: a port has refused, or was said to; then "can't tell" never
	// settles it.
	doubted bool
	// unsure counts the looks in a row that couldn't tell.
	unsure int
	// refused is when nothing was first found listening.
	refused time.Time
}

// openPorts are the ports release opens to the outside, by name. The
// release's own, not the Component's: a pinned one may have others.
func openPorts(release kubernetes.Object) []int32 {
	var s releaseSpec
	if json.Unmarshal(release.Spec, &s) != nil {
		return nil
	}
	var out []int32
	for _, name := range slices.Sorted(maps.Keys(s.Workload.Endpoints)) {
		if e := s.Workload.Endpoints[name]; slices.Contains(e.Visibility, "external") {
			out = append(out, e.Port)
		}
	}
	return out
}

// silentPort is the first of ports where nothing listens on d's newest
// instance, or 0. Each is asked once, until all have answered: an app that
// works gets one request per rollout. known is false while what was said
// before should stand; again asks for another look soon.
func (p *Provider) silentPort(ctx context.Context, d resource.Deployment, project string, binding bindingSpec, ports []int32, stamp string) (silent int32, known, again bool) {
	if len(ports) == 0 {
		return 0, true, false
	}
	p.mu.Lock()
	seen, rolledOut := p.answers[d.Metadata.ID], p.rolledOut[d.Metadata.ID]
	p.mu.Unlock()
	if rolledOut != stamp {
		// What runs may still be the version before.
		return 0, false, rolledOut != stamp+cantTell
	}
	if seen.stamp != stamp {
		seen = answerSeen{stamp: stamp}
	}
	if seen.settled {
		return 0, true, false
	}
	seen.doubted = seen.doubted || slices.ContainsFunc(d.Status.Conditions, func(c resource.Condition) bool {
		return c.Type == "Answering" && c.Status == resource.ConditionFalse
	})
	defer func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.answers == nil {
			p.answers = map[string]answerSeen{}
		}
		p.answers[d.Metadata.ID] = seen
	}()
	refused, sure := p.askPorts(ctx, project, binding, ports)
	switch {
	case refused != 0:
		now := p.now()
		seen.doubted, seen.unsure = true, 0
		if seen.refused.IsZero() {
			seen.refused = now
		}
		if now.Sub(seen.refused) < answerGrace {
			return 0, false, true
		}
		return refused, true, false
	case sure:
		seen.settled = true
		return 0, true, false
	}
	if seen.unsure++; seen.unsure < answerTries {
		return 0, false, true
	}
	// It may be slow, or a stream that never ends: no longer refusing.
	seen.settled = !seen.doubted
	return 0, true, false
}

// askPorts asks ports of the newest instance in turn, up to the first that
// refuses. sure is false when one couldn't be asked, or didn't say.
func (p *Provider) askPorts(ctx context.Context, project string, binding bindingSpec, ports []int32) (refused int32, sure bool) {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	ns, err := p.dataPlaneNamespace(ctx, project, binding.Environment)
	if err != nil || ns == "" {
		return 0, false
	}
	pods, err := p.pods(ctx, running{binding: binding, namespace: ns})
	if err != nil {
		return 0, false
	}
	pod := ""
	for _, o := range pods { // oldest first
		var st podStatus
		if o.Metadata.DeletionTimestamp == "" && json.Unmarshal(o.Status, &st) == nil && st.Phase == "Running" {
			pod = o.Metadata.Name
		}
	}
	if pod == "" {
		return 0, false
	}
	sure = true
	for _, port := range ports {
		answers, err := p.client.PodAnswers(ctx, ns, pod, port)
		if err != nil {
			// A network that keeps the API server out, or an app slow to
			// answer: not a wrong port.
			sure = false
		} else if !answers {
			return port, true
		}
	}
	return 0, sure
}
