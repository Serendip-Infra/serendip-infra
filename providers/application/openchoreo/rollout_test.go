package openchoreo

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Spec 030 T014 (plan decision 14 as amended): only the pods of the
// workload's newest ReplicaSet say why a rollout fails.

func replicaSet(name, hash string, revision int, owner string) string {
	return fmt.Sprintf(`{"metadata":{"name":%q,"labels":{"pod-template-hash":%q},"annotations":{"deployment.kubernetes.io/revision":"%d"},
		"ownerReferences":[{"apiVersion":"apps/v1","kind":"Deployment","name":%q,"uid":"u"}]}}`, name, hash, revision, owner)
}

func TestRolloutFailure_OnlyTheNewestReplicaSet(t *testing.T) {
	sets := replicaSet("rs-old", "old", 1, "cmp-x-dep") + "," + replicaSet("rs-new", "abc", 2, "cmp-x-dep")
	for _, tc := range []struct {
		name   string
		pods   []string
		sets   string
		reason string
		want   string
	}{
		{"an old release's crash loop is ignored", []string{"old-crash", "web-1"}, sets, reconcile.ReasonProgressing, ""},
		{"the new release's crash loop counts", []string{"old-crash", "crash-2"}, sets, reconcile.ReasonProgressing, "CrashLoopBackOff"},
		{"the platform's failure, with no reads", nil, "", reconcile.ReasonDeployFailed, "DeployFailed"},
		{"two ReplicaSets at the newest revision: none", []string{"crash-2"},
			replicaSet("a", "abc", 2, "cmp-x-dep") + "," + replicaSet("b", "def", 2, "cmp-x-dep"), reconcile.ReasonProgressing, ""},
		{"another workload's ReplicaSet doesn't count", []string{"crash-2"},
			replicaSet("rs-new", "abc", 2, "someone-else"), reconcile.ReasonProgressing, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dp := &dataPlane{rendered: true, pods: tc.pods, replicaSets: tc.sets}
			p, d, env := newRuntimeProvider(t, dp)
			if got := p.rolloutFailure(context.Background(), d, env, tc.reason); got != tc.want {
				t.Errorf("rolloutFailure = %q, want %q", got, tc.want)
			}
		})
	}
	// Nothing rendered yet: nothing to say.
	p, d, env := newRuntimeProvider(t, &dataPlane{pods: []string{"crash-1"}, replicaSets: sets})
	if got := p.rolloutFailure(context.Background(), d, env, reconcile.ReasonProgressing); got != "" {
		t.Errorf("before anything is rendered: %q", got)
	}
}

func TestPodFailures(t *testing.T) {
	pod := func(status string) kubernetes.Object { return kubernetes.Object{Status: []byte(status)} }
	for _, tc := range []struct {
		name   string
		status string
		want   []string
	}{
		{"image pull", `{"containerStatuses":[{"state":{"waiting":{"reason":"ImagePullBackOff"}}}]}`, []string{"ImagePullBackOff"}},
		{"config", `{"containerStatuses":[{"state":{"waiting":{"reason":"CreateContainerConfigError"}}}]}`, []string{"CreateContainerConfigError"}},
		{"out of memory, restarted", `{"containerStatuses":[{"restartCount":1,"state":{"running":{}},"lastState":{"terminated":{"reason":"OOMKilled","exitCode":137}}}]}`, []string{"OOMKilled"}},
		{"out of memory, recovered", `{"containerStatuses":[{"ready":true,"restartCount":1,"lastState":{"terminated":{"reason":"OOMKilled"}}}]}`, nil},
		{"an ordinary exit isn't a failure", `{"containerStatuses":[{"lastState":{"terminated":{"reason":"Completed","exitCode":0}}}]}`, nil},
		{"unschedulable", `{"phase":"Pending","conditions":[{"type":"PodScheduled","status":"False","reason":"Unschedulable"}]}`, []string{"Unschedulable"}},
		{"no status", ``, nil},
	} {
		if got := podFailures(pod(tc.status)); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestFirstFailure_Order(t *testing.T) {
	for _, tc := range []struct {
		seen []string
		want string
	}{
		{[]string{"CrashLoopBackOff", "ImagePullBackOff"}, "ImagePullBackOff"},
		{[]string{"OOMKilled", "CrashLoopBackOff"}, "CrashLoopBackOff"},
		{[]string{"ContainerCreating"}, ""},
		{nil, ""},
	} {
		if got := firstFailure(tc.seen); got != tc.want {
			t.Errorf("firstFailure(%v) = %q, want %q", tc.seen, got, tc.want)
		}
	}
}

// The answer is reused while the binding is the same, read afresh for a
// new one, and dropped once Ready.
func TestCachedFailure(t *testing.T) {
	sets := replicaSet("rs-new", "abc", 2, "cmp-x-dep")
	dp := &dataPlane{rendered: true, pods: []string{"crash-1"}, replicaSets: sets}
	p, d, env := newRuntimeProvider(t, dp)
	ctx := context.Background()
	reads := func() int { dp.mu.Lock(); defer dp.mu.Unlock(); return len(dp.queries) }

	if got := p.cachedFailure(ctx, d, env, reconcile.ReasonProgressing, "r1/1"); got != "CrashLoopBackOff" {
		t.Fatalf("first read: %q", got)
	}
	n := reads()
	if got := p.cachedFailure(ctx, d, env, reconcile.ReasonProgressing, "r1/1"); got != "CrashLoopBackOff" || reads() != n {
		t.Errorf("same binding: %q after %d more reads, want the cached answer", got, reads()-n)
	}
	if p.cachedFailure(ctx, d, env, reconcile.ReasonProgressing, "r1/2"); reads() == n {
		t.Error("a new binding generation reused the old answer")
	}
	p.forgetFailure(d.Metadata.ID)
	if _, ok := p.failures[d.Metadata.ID]; ok {
		t.Error("forgotten answer still held")
	}
}
