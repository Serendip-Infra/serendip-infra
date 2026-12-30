package openchoreo

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Seeing a failed rollout (specs/030 plan decision 14, as amended by
// T014's spike): the pods carry no release name, so the release being
// rolled out is the platform workload's newest ReplicaSet, and only its
// pods count. An older release's crash-looping pods belong to older
// ReplicaSets and never mark a new one failed.

// failureOrder is which reason wins when the pods show several: the
// cause most likely to explain the others first.
var failureOrder = []string{
	"ImagePullBackOff", "ErrImagePull", "CreateContainerConfigError",
	"Unschedulable", "CrashLoopBackOff", "OOMKilled",
}

// revisionAnnotation is the rollout revision Kubernetes keeps on each of
// a workload's ReplicaSets; the highest is the current template.
const revisionAnnotation = "deployment.kubernetes.io/revision"

// failureFresh is how long a rolloutFailure answer is reused: about one
// resync, well under any deploy deadline.
const failureFresh = 30 * time.Second

// failureSeen is one cached rolloutFailure answer: for which binding
// (release and generation), when that binding was first seen, and when
// the answer was read.
type failureSeen struct {
	stamp  string
	first  time.Time
	at     time.Time
	reason string
}

// cachedFailure is rolloutFailure, reused for failureFresh while the
// binding (stamp) is the same; a new write or release reads afresh. For
// the binding's first failureFresh nothing is reused, and only an answer
// read from a caught-up platform is kept: a "" that means "not caught up
// yet" or "a read failed" would hide the new rollout's failure for a
// whole resync.
func (p *Provider) cachedFailure(ctx context.Context, d resource.Deployment, env resource.Environment, binding kubernetes.Object, release, reason, stamp string) string {
	now := time.Now()
	if p.now != nil {
		now = p.now()
	}
	p.mu.Lock()
	seen, ok := p.failures[d.Metadata.ID]
	p.mu.Unlock()
	if !ok || seen.stamp != stamp {
		seen.first = now
	}
	if ok && seen.stamp == stamp && now.Sub(seen.at) < failureFresh && now.Sub(seen.first) >= failureFresh {
		return seen.reason
	}
	got, definitive := p.rolloutFailure(ctx, d, env, binding, release, reason)
	if !definitive {
		return got
	}
	p.mu.Lock()
	if p.failures == nil {
		p.failures = map[string]failureSeen{}
	}
	p.failures[d.Metadata.ID] = failureSeen{stamp: stamp, first: seen.first, at: now, reason: got}
	p.mu.Unlock()
	return got
}

// forgetFailure drops a Deployment's cached answer (Ready, or undeployed).
func (p *Provider) forgetFailure(id string) {
	p.mu.Lock()
	delete(p.failures, id)
	p.mu.Unlock()
}

// forgetRollout drops a Deployment's confirmed rollout (undeployed).
func (p *Provider) forgetRollout(id string) {
	p.mu.Lock()
	delete(p.answers, id)
	delete(p.rolledOut, id)
	delete(p.unreachable, id)
	p.mu.Unlock()
}

// rolloutFailure is why the current rollout of d is failing, or "": the
// platform's own DeployFailed, else the first reason in failureOrder that
// one of the newest ReplicaSet's pods shows. A pod stuck on its secret
// files (failedMount) says more than DeployFailed, so it's looked for
// then too: the platform calls a workload whose pod can't mount degraded
// (seen on kind, spec 036 T009), and the files' condition needs the cause.
// definitive is false when it couldn't read that far. It only reads, and
// never guesses: a deploy whose failure can't be read runs to its
// deadline.
func (p *Provider) rolloutFailure(ctx context.Context, d resource.Deployment, env resource.Environment, binding kubernetes.Object, release, reason string) (failure string, definitive bool) {
	failure, definitive = p.podsFailure(ctx, d, env, binding, release)
	if reason == reconcile.ReasonDeployFailed {
		if failure == failedMount {
			return failedMount, true
		}
		// Not kept while the pods couldn't be read: a stuck mount read on
		// the next pass mustn't wait out the cache.
		return "DeployFailed", definitive
	}
	return failure, definitive
}

// podsFailure is the first reason in failureOrder that one of the newest
// ReplicaSet's pods shows, else failedMount for a pod stuck on its secret
// files, else "". Pods are read only once the platform's chain has caught
// up with the binding and the workload has observed its current spec
// (readChain): before that, the newest ReplicaSet can still be the
// previous rollout's (seen on kind: a pass 120 ms after a redeploy read the
// previous rollout's ImagePullBackOff). definitive is false when it
// couldn't read that far: not caught up yet, or a read failed.
func (p *Provider) podsFailure(ctx context.Context, d resource.Deployment, env resource.Environment, binding kubernetes.Object, release string) (failure string, definitive bool) {
	state, w := p.readChain(ctx, d, env, binding, release)
	if state == rolloutUnknown {
		return "", true // its shape can't be told: it won't change by waiting
	}
	if state != rolloutDone || !observed(w) {
		return "", false
	}
	at := running{namespace: w.Metadata.Namespace}
	if len(binding.Spec) == 0 || json.Unmarshal(binding.Spec, &at.binding) != nil || at.namespace == "" {
		return "", true
	}
	selector := labelPlatformComponent + "=" + at.binding.Owner.ComponentName + "," + labelPlatformEnvironment + "=" + at.binding.Environment
	sets, err := p.client.List(ctx, "/apis/apps/v1/namespaces/"+url.PathEscape(at.namespace)+"/replicasets?labelSelector="+url.QueryEscape(selector))
	if err != nil {
		return "", false
	}
	hash := newestReplicaSetHash(sets, w.Metadata.Name)
	if hash == "" {
		return "", true
	}
	pods, err := p.pods(ctx, at)
	if err != nil {
		return "", false
	}
	var seen, creating []string
	for _, pod := range pods {
		if pod.Metadata.Labels["pod-template-hash"] == hash {
			fs := podFailures(pod)
			seen = append(seen, fs...)
			if slices.Contains(fs, containerCreating) {
				creating = append(creating, pod.Metadata.Name)
			}
		}
	}
	if f := firstFailure(seen); f != "" || len(creating) == 0 {
		return f, true
	}
	// A pod still being created may be stuck on its secret files.
	failed, err := p.mountFailure(ctx, at.namespace, creating)
	if err != nil {
		return "", false
	}
	return failed, true
}

// containerCreating is a container's waiting reason while its pod's
// volumes are set up.
const containerCreating = "ContainerCreating"

// failedMount is the kubelet's event reason for a volume it can't mount:
// the failure of a pod stuck on its secret files (spec 036 plan decision
// 5).
const failedMount = "FailedMount"

// mountFailure is failedMount when one of pods (still being created, in
// namespace) has a FailedMount event for its secret-files volume, else "".
// Only the event's reason is kept: its message can echo a Secret's path.
func (p *Provider) mountFailure(ctx context.Context, namespace string, pods []string) (string, error) {
	q := url.Values{"fieldSelector": {"involvedObject.kind=Pod,reason=" + failedMount}}
	raw, err := p.client.GetRaw(ctx, "/api/v1/namespaces/"+url.PathEscape(namespace)+"/events?"+q.Encode())
	if err != nil {
		return "", err
	}
	var list struct {
		Items []event `json:"items"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return "", err
	}
	volume := `volume "` + secretFilesVolume + `"`
	for _, e := range list.Items {
		if e.Reason == failedMount && slices.Contains(pods, e.InvolvedObject.Name) && strings.Contains(e.Message, volume) {
			return failedMount, nil
		}
	}
	return "", nil
}

// firstFailure is the reason among seen that failureOrder puts first, or
// "" (a waiting reason that isn't a failure, such as ContainerCreating,
// doesn't count).
func firstFailure(seen []string) string {
	for _, r := range failureOrder {
		if slices.Contains(seen, r) {
			return r
		}
	}
	return ""
}

// newestReplicaSetHash is the pod-template-hash of workload's ReplicaSet
// with the highest revision, or "" when none can be told (no ReplicaSet,
// or two at the highest revision).
func newestReplicaSetHash(sets []kubernetes.Object, workload string) string {
	best, hash, tie := -1, "", false
	for _, rs := range sets {
		owned := false
		for _, o := range rs.Metadata.OwnerReferences {
			owned = owned || (o.Kind == "Deployment" && o.Name == workload)
		}
		rev, err := strconv.Atoi(rs.Metadata.Annotations[revisionAnnotation])
		if !owned || err != nil {
			continue
		}
		switch {
		case rev > best:
			best, hash, tie = rev, rs.Metadata.Labels["pod-template-hash"], false
		case rev == best:
			tie = true
		}
	}
	if tie {
		return ""
	}
	return hash
}

// podFailures are the failure reasons one pod shows: a container waiting
// on a pull, its config or a crash loop, a last run killed for memory, or
// the pod not schedulable.
func podFailures(pod kubernetes.Object) []string {
	var st struct {
		podStatus
		Conditions []struct {
			Type   string `json:"type"`
			Status string `json:"status"`
			Reason string `json:"reason"`
		} `json:"conditions"`
	}
	if len(pod.Status) == 0 || json.Unmarshal(pod.Status, &st) != nil {
		return nil
	}
	var out []string
	for _, c := range st.ContainerStatuses {
		if w := c.State.Waiting; w != nil {
			out = append(out, w.Reason)
		}
		// A container that recovered after being killed for memory is
		// running again: only one still not Ready counts.
		if t := c.LastState.Terminated; t != nil && t.Reason == "OOMKilled" && !c.Ready {
			out = append(out, t.Reason)
		}
	}
	for _, c := range st.Conditions {
		if c.Type == "PodScheduled" && c.Status == "False" && c.Reason == "Unschedulable" {
			out = append(out, c.Reason)
		}
	}
	return out
}

// Confirming a Ready (spec 030 T014's kind check): right after a write the
// platform can report the binding Ready for its new generation from the
// workload's previous rollout, before the rendered release is re-applied
// and the workload rolls out (seen on kind: Ready 0.3 s after a redeploy
// whose pod started 14 s later). So, for the delivery tracker only, a
// Ready counts once the platform's chain has caught up with the binding:
// the rendered release synced for the binding's generation, applied at
// its own generation, and its workload rolled out as `kubectl rollout
// status` would say (observed, every replica updated and available, none
// of an older ReplicaSet left).

// rolloutPending reports whether binding's Ready isn't yet this rollout's.
// A binding settled once (stamp) isn't read again: confirmed rolled out,
// or one that can't be told by its shape (no condition, no workload or
// two, a workload that's gone). A read that fails is tried again next
// pass. Whatever can't be told leaves it false: the platform's Ready
// stands, as it did before this check.
func (p *Provider) rolloutPending(ctx context.Context, d resource.Deployment, env resource.Environment, binding kubernetes.Object, release, stamp string) bool {
	p.mu.Lock()
	was := p.rolledOut[d.Metadata.ID]
	settled := was == stamp || was == stamp+cantTell
	p.mu.Unlock()
	if settled {
		return false
	}
	r := p.readRollout(ctx, d, env, binding, release)
	if r != rolloutUnread && r != rolloutPending {
		p.mu.Lock()
		if p.rolledOut == nil {
			p.rolledOut = map[string]string{}
		}
		if r == rolloutUnknown {
			stamp += cantTell
		}
		p.rolledOut[d.Metadata.ID] = stamp
		p.mu.Unlock()
	}
	return r == rolloutPending
}

// cantTell follows the stamp of a rollout settled without being confirmed.
const cantTell = "?"

// rolloutRead is what readRollout could tell.
type rolloutRead int

const (
	rolloutDone    rolloutRead = iota // the chain caught up with the binding
	rolloutPending                    // not yet: read again next pass
	rolloutUnknown                    // can't be told by its shape: Ready stands
	rolloutUnread                     // a read failed: Ready stands, read again next pass
)

// generationCondition is a condition with the generation it was computed
// for.
type generationCondition struct {
	Type               string `json:"type"`
	Status             string `json:"status"`
	ObservedGeneration int64  `json:"observedGeneration"`
}

// caughtUp reports whether status has condition typ True for generation,
// and whether it has the condition at all (a platform version without it
// can't be told).
func caughtUp(status json.RawMessage, typ string, generation int64) (ok, found bool) {
	var st struct {
		Conditions []generationCondition `json:"conditions"`
	}
	if len(status) == 0 || json.Unmarshal(status, &st) != nil {
		return false, false
	}
	for _, c := range st.Conditions {
		if c.Type == typ {
			return c.Status == "True" && c.ObservedGeneration >= generation, true
		}
	}
	return false, false
}

// readChain reads the platform's chain behind binding, for release: the
// binding synced its rendered release, the rendered release names release
// and was applied at its generation, and its one workload. rolloutDone
// means the chain caught up, with the workload read.
func (p *Provider) readChain(ctx context.Context, d resource.Deployment, env resource.Environment, binding kubernetes.Object, release string) (rolloutRead, kubernetes.Object) {
	if ok, found := caughtUp(binding.Status, "ReleaseSynced", binding.Metadata.Generation); !found {
		return rolloutUnknown, kubernetes.Object{}
	} else if !ok {
		return rolloutPending, kubernetes.Object{}
	}
	name := p.deploymentBindingName(d.Spec.Component, env.Metadata.ID)
	rr, err := p.client.Get(ctx, namespacedPath("renderedreleases")+"/"+name)
	if errors.Is(err, kubernetes.ErrNotFound) {
		return rolloutUnknown, kubernetes.Object{}
	}
	if err != nil {
		return rolloutUnread, kubernetes.Object{}
	}
	// The rendered release names the release it was rendered from: one
	// still on the previous release isn't this binding's yet.
	if from := rr.Metadata.Labels[labelPlatformComponentRelease]; from != "" && from != release {
		return rolloutPending, kubernetes.Object{}
	}
	if ok, found := caughtUp(rr.Status, "ResourcesApplied", rr.Metadata.Generation); !found {
		return rolloutUnknown, kubernetes.Object{}
	} else if !ok {
		return rolloutPending, kubernetes.Object{}
	}
	var st struct {
		Resources []renderedResource `json:"resources"`
	}
	if len(rr.Status) == 0 || json.Unmarshal(rr.Status, &st) != nil {
		return rolloutUnknown, kubernetes.Object{}
	}
	var workload *renderedResource
	for i, r := range st.Resources {
		if r.Kind == "Deployment" {
			if workload != nil {
				return rolloutUnknown, kubernetes.Object{} // two workloads: which rollout is ours can't be told
			}
			workload = &st.Resources[i]
		}
	}
	if workload == nil || workload.Namespace == "" {
		return rolloutUnknown, kubernetes.Object{}
	}
	w, err := p.client.Get(ctx, "/apis/apps/v1/namespaces/"+url.PathEscape(workload.Namespace)+"/deployments/"+url.PathEscape(workload.Name))
	if errors.Is(err, kubernetes.ErrNotFound) {
		return rolloutUnknown, kubernetes.Object{}
	}
	if err != nil {
		return rolloutUnread, kubernetes.Object{}
	}
	return rolloutDone, w
}

// readRollout reads whether binding's Ready is this rollout's: the chain
// caught up and the workload rolled out.
func (p *Provider) readRollout(ctx context.Context, d resource.Deployment, env resource.Environment, binding kubernetes.Object, release string) rolloutRead {
	state, w := p.readChain(ctx, d, env, binding, release)
	if state != rolloutDone {
		return state
	}
	if rolledOut(w) {
		return rolloutDone
	}
	return rolloutPending
}

// observed reports whether workload's status has seen its current spec:
// its newest ReplicaSet is then the current template's.
func observed(w kubernetes.Object) bool {
	var st struct {
		ObservedGeneration int64 `json:"observedGeneration"`
	}
	return len(w.Status) > 0 && json.Unmarshal(w.Status, &st) == nil && st.ObservedGeneration >= w.Metadata.Generation
}

// rolledOut is `kubectl rollout status`'s test of a workload: its status
// observed the current spec, and every replica is updated and available,
// with none of an older ReplicaSet left.
func rolledOut(w kubernetes.Object) bool {
	var spec struct {
		Replicas *int32 `json:"replicas"`
	}
	var st struct {
		ObservedGeneration int64 `json:"observedGeneration"`
		Replicas           int32 `json:"replicas"`
		UpdatedReplicas    int32 `json:"updatedReplicas"`
		AvailableReplicas  int32 `json:"availableReplicas"`
	}
	if (len(w.Spec) > 0 && json.Unmarshal(w.Spec, &spec) != nil) || len(w.Status) == 0 || json.Unmarshal(w.Status, &st) != nil {
		return false
	}
	want := int32(1)
	if spec.Replicas != nil {
		want = *spec.Replicas
	}
	return st.ObservedGeneration >= w.Metadata.Generation &&
		st.UpdatedReplicas >= want && st.Replicas == st.UpdatedReplicas && st.AvailableReplicas >= st.UpdatedReplicas
}
