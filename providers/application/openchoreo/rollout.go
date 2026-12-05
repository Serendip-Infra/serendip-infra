package openchoreo

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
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
// (release and generation), and when.
type failureSeen struct {
	stamp  string
	at     time.Time
	reason string
}

// cachedFailure is rolloutFailure, reused for failureFresh while the
// binding (stamp) is the same; a new write or release reads afresh.
func (p *Provider) cachedFailure(ctx context.Context, d resource.Deployment, env resource.Environment, reason, stamp string) string {
	now := time.Now()
	p.mu.Lock()
	seen, ok := p.failures[d.Metadata.ID]
	p.mu.Unlock()
	if ok && seen.stamp == stamp && now.Sub(seen.at) < failureFresh {
		return seen.reason
	}
	got := p.rolloutFailure(ctx, d, env, reason)
	p.mu.Lock()
	if p.failures == nil {
		p.failures = map[string]failureSeen{}
	}
	p.failures[d.Metadata.ID] = failureSeen{stamp: stamp, at: now, reason: got}
	p.mu.Unlock()
	return got
}

// forgetFailure drops a Deployment's cached answer (Ready, or undeployed).
func (p *Provider) forgetFailure(id string) {
	p.mu.Lock()
	delete(p.failures, id)
	p.mu.Unlock()
}

// rolloutFailure is why the current rollout of d is failing, or "": the
// platform's own DeployFailed, else the first reason in failureOrder that
// one of the newest ReplicaSet's pods shows. It only reads, and a read
// that fails leaves it "", never a guess: the deploy then runs to its
// deadline.
func (p *Provider) rolloutFailure(ctx context.Context, d resource.Deployment, env resource.Environment, reason string) string {
	if reason == reconcile.ReasonDeployFailed {
		return "DeployFailed"
	}
	at, err := p.locate(ctx, d, env)
	if err != nil || at.namespace == "" {
		return ""
	}
	var workload string
	for _, r := range at.resources {
		if r.Kind == "Deployment" {
			if workload != "" {
				return "" // two workloads: which rollout is ours can't be told
			}
			workload = r.Name
		}
	}
	if workload == "" {
		return ""
	}
	selector := labelPlatformComponent + "=" + at.binding.Owner.ComponentName + "," + labelPlatformEnvironment + "=" + at.binding.Environment
	sets, err := p.client.List(ctx, "/apis/apps/v1/namespaces/"+url.PathEscape(at.namespace)+"/replicasets?labelSelector="+url.QueryEscape(selector))
	if err != nil {
		return ""
	}
	hash := newestReplicaSetHash(sets, workload)
	if hash == "" {
		return ""
	}
	pods, err := p.pods(ctx, at)
	if err != nil {
		return ""
	}
	var seen []string
	for _, pod := range pods {
		if pod.Metadata.Labels["pod-template-hash"] == hash {
			seen = append(seen, podFailures(pod)...)
		}
	}
	return firstFailure(seen)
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
