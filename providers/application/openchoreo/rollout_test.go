package openchoreo

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Spec 030 T014 (plan decision 14 as amended): only the pods of the
// workload's newest ReplicaSet say why a rollout fails.

func replicaSet(name, hash string, revision int, owner string) string {
	return fmt.Sprintf(`{"metadata":{"name":%q,"labels":{"pod-template-hash":%q},"annotations":{"deployment.kubernetes.io/revision":"%d"},
		"ownerReferences":[{"apiVersion":"apps/v1","kind":"Deployment","name":%q,"uid":"u"}]}}`, name, hash, revision, owner)
}

// caughtUpPlane is a data plane whose chain has caught up with
// syncedBinding: the rendered release applied, its workload observed.
const (
	appliedNow   = `{"type":"ResourcesApplied","status":"True","observedGeneration":4}`
	observedNow  = `{"metadata":{"name":"cmp-x-dep","namespace":"` + runtimeNS + `","generation":5},"status":{"observedGeneration":5,"replicas":1,"updatedReplicas":1}}`
	observedLate = `{"metadata":{"name":"cmp-x-dep","namespace":"` + runtimeNS + `","generation":6},"status":{"observedGeneration":5,"replicas":1,"updatedReplicas":1}}`
)

var syncedBinding = kubernetes.Object{Metadata: kubernetes.ObjectMeta{Generation: 7},
	Spec:   []byte(`{"environment":"env-x","owner":{"componentName":"cmp-x","projectName":"app-x"}}`),
	Status: []byte(`{"conditions":[{"type":"ReleaseSynced","status":"True","observedGeneration":7}]}`)}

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
			dp := &dataPlane{rendered: true, pods: tc.pods, replicaSets: tc.sets, applied: appliedNow, workload: observedNow}
			p, d, env := newRuntimeProvider(t, dp)
			if got, _ := p.rolloutFailure(context.Background(), d, env, syncedBinding, "r1", tc.reason); got != tc.want {
				t.Errorf("rolloutFailure = %q, want %q", got, tc.want)
			}
		})
	}
	// Nothing rendered yet: nothing to say.
	p, d, env := newRuntimeProvider(t, &dataPlane{pods: []string{"crash-1"}, replicaSets: sets})
	if got, _ := p.rolloutFailure(context.Background(), d, env, syncedBinding, "r1", reconcile.ReasonProgressing); got != "" {
		t.Errorf("before anything is rendered: %q", got)
	}
}

// Until the platform has caught up with the write, the newest ReplicaSet
// can be the previous rollout's: its pods say nothing (seen on kind: a
// pass 120 ms after a redeploy read the previous rollout's
// ImagePullBackOff and marked the replacing good image failed).
func TestRolloutFailure_WaitsForThePlatform(t *testing.T) {
	sets := replicaSet("rs-new", "abc", 2, "cmp-x-dep")
	notSynced := kubernetes.Object{Metadata: kubernetes.ObjectMeta{Generation: 8}, Spec: syncedBinding.Spec, Status: syncedBinding.Status}
	for _, tc := range []struct {
		name     string
		binding  kubernetes.Object
		applied  string
		workload string
		from     string
		want     string
	}{
		{"caught up", syncedBinding, appliedNow, observedNow, "", "CrashLoopBackOff"},
		{"the binding hasn't synced", notSynced, appliedNow, observedNow, "", ""},
		{"rendered from the previous release", syncedBinding, appliedNow, observedNow, "r0", ""},
		{"not applied yet", syncedBinding, `{"type":"ResourcesApplied","status":"True","observedGeneration":3}`, observedNow, "", ""},
		{"the workload hasn't seen its spec", syncedBinding, appliedNow, observedLate, "", ""},
		{"no workload", syncedBinding, appliedNow, "", "", ""},
		{"a workload with no status yet", syncedBinding, appliedNow, `{"metadata":{"name":"cmp-x-dep","namespace":"` + runtimeNS + `","generation":1}}`, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dp := &dataPlane{rendered: true, pods: []string{"crash-0"}, replicaSets: sets, applied: tc.applied, workload: tc.workload, renderedFrom: tc.from}
			p, d, env := newRuntimeProvider(t, dp)
			got, definitive := p.rolloutFailure(context.Background(), d, env, tc.binding, "r1", reconcile.ReasonProgressing)
			if got != tc.want {
				t.Errorf("rolloutFailure = %q, want %q", got, tc.want)
			}
			// The platform's DeployFailed is kept (definitive) only when
			// the pods could be read, so a stuck mount isn't hidden for a
			// cache's lifetime (spec 036 T009).
			if dfGot, dfDefinitive := p.rolloutFailure(context.Background(), d, env, tc.binding, "r1", reconcile.ReasonDeployFailed); dfGot != "DeployFailed" || dfDefinitive != definitive {
				t.Errorf("on DeployFailed = %q, %v; want DeployFailed, %v", dfGot, dfDefinitive, definitive)
			}
		})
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
	dp := &dataPlane{rendered: true, pods: []string{"crash-1"}, replicaSets: sets, applied: appliedNow, workload: observedNow}
	p, d, env := newRuntimeProvider(t, dp)
	clock := time.Date(2026, 12, 6, 1, 0, 0, 0, time.UTC)
	p.now = func() time.Time { return clock }
	ctx := context.Background()
	reads := func() int { dp.mu.Lock(); defer dp.mu.Unlock(); return len(dp.queries) }

	// A new binding's first resync: always read afresh, since the read
	// can still see the previous rollout's pods.
	p.cachedFailure(ctx, d, env, syncedBinding, "r1", reconcile.ReasonProgressing, "r1/1")
	n0 := reads()
	clock = clock.Add(10 * time.Second)
	p.cachedFailure(ctx, d, env, syncedBinding, "r1", reconcile.ReasonProgressing, "r1/1")
	if reads() == n0 {
		t.Error("a binding seen 10 s ago reused its first answer")
	}
	clock = clock.Add(25 * time.Second)

	got := p.cachedFailure(ctx, d, env, syncedBinding, "r1", reconcile.ReasonProgressing, "r1/1")
	if got != "CrashLoopBackOff" {
		t.Fatalf("first read: %q", got)
	}
	n := reads()
	if again := p.cachedFailure(ctx, d, env, syncedBinding, "r1", reconcile.ReasonProgressing, "r1/1"); again != got || reads() != n {
		t.Errorf("same binding: %q after %d more reads, want the cached answer", again, reads()-n)
	}
	if p.cachedFailure(ctx, d, env, syncedBinding, "r1", reconcile.ReasonProgressing, "r1/2"); reads() == n {
		t.Error("a new binding generation reused the old answer")
	}
	p.forgetFailure(d.Metadata.ID)
	if _, ok := p.failures[d.Metadata.ID]; ok {
		t.Error("forgotten answer still held")
	}
}

// A Ready counts for the delivery tracker once the platform's chain has
// caught up with the binding (seen on kind: Ready 0.3 s after a redeploy
// whose pod started 14 s later).
func TestRolloutPending(t *testing.T) {
	const (
		synced     = `{"type":"ReleaseSynced","status":"True","observedGeneration":7}`
		syncedOld  = `{"type":"ReleaseSynced","status":"True","observedGeneration":6}`
		applied    = `{"type":"ResourcesApplied","status":"True","observedGeneration":4}`
		appliedOld = `{"type":"ResourcesApplied","status":"True","observedGeneration":3}`
		done       = `{"metadata":{"name":"cmp-x-dep","generation":5},"spec":{"replicas":1},"status":{"observedGeneration":5,"replicas":1,"updatedReplicas":1,"availableReplicas":1}}`
		oldPodLeft = `{"metadata":{"name":"cmp-x-dep","generation":5},"spec":{"replicas":1},"status":{"observedGeneration":5,"replicas":2,"updatedReplicas":1,"availableReplicas":1}}`
		notSeen    = `{"metadata":{"name":"cmp-x-dep","generation":6},"spec":{"replicas":1},"status":{"observedGeneration":5,"replicas":1,"updatedReplicas":1,"availableReplicas":1}}`
	)
	for _, tc := range []struct {
		name     string
		binding  string // the binding's conditions
		applied  string
		workload string
		want     bool
	}{
		{"rolled out", synced, applied, done, false},
		{"the binding hasn't synced its release", syncedOld, applied, done, true},
		{"the rendered release isn't applied yet", synced, appliedOld, done, true},
		{"an older pod is still running", synced, applied, oldPodLeft, true},
		{"the workload hasn't seen its spec", synced, applied, notSeen, true},
		{"no sync condition: can't tell, Ready stands", "", applied, notSeen, false},
		{"no workload to read: Ready stands", synced, applied, "", false},
		{"not applied", synced, `{"type":"ResourcesApplied","status":"False","observedGeneration":4}`, done, true},
		{"3 replicas, 1 updated", synced, applied, `{"metadata":{"generation":1},"spec":{"replicas":3},"status":{"observedGeneration":1,"replicas":1,"updatedReplicas":1,"availableReplicas":1}}`, true},
		{"replicas left out means 1", synced, applied, `{"metadata":{"generation":1},"spec":{},"status":{"observedGeneration":1,"replicas":1,"updatedReplicas":1,"availableReplicas":1}}`, false},
		{"scaled to 0", synced, applied, `{"metadata":{"generation":1},"spec":{"replicas":0},"status":{"observedGeneration":1}}`, false},
		{"not yet available", synced, applied, `{"metadata":{"generation":1},"status":{"observedGeneration":1,"replicas":1,"updatedReplicas":1,"availableReplicas":0}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, d, env := newRuntimeProvider(t, &dataPlane{rendered: true, applied: tc.applied, workload: tc.workload})
			b := kubernetes.Object{Metadata: kubernetes.ObjectMeta{Generation: 7}, Status: []byte(`{"conditions":[` + tc.binding + `]}`)}
			if got := p.rolloutPending(context.Background(), d, env, b, "r1", "r1/7"); got != tc.want {
				t.Errorf("rolloutPending = %v, want %v", got, tc.want)
			}
		})
	}
}

// A confirmed rollout isn't read again for the same binding; a new one,
// or an undeploy, reads afresh.
func TestRolloutPending_ConfirmedOnce(t *testing.T) {
	dp := &dataPlane{rendered: true, applied: `{"type":"ResourcesApplied","status":"True","observedGeneration":4}`,
		workload: `{"metadata":{"generation":1},"status":{"observedGeneration":1,"replicas":1,"updatedReplicas":1,"availableReplicas":1}}`}
	p, d, env := newRuntimeProvider(t, dp)
	reads := func() int { dp.mu.Lock(); defer dp.mu.Unlock(); return len(dp.queries) }
	b := kubernetes.Object{Metadata: kubernetes.ObjectMeta{Generation: 2}, Status: []byte(`{"conditions":[{"type":"ReleaseSynced","status":"True","observedGeneration":2}]}`)}
	ctx := context.Background()
	if p.rolloutPending(ctx, d, env, b, "r1", "r1/2") {
		t.Fatal("rolled out, yet pending")
	}
	n := reads()
	p.rolloutPending(ctx, d, env, b, "r1", "r1/2")
	if reads() != n {
		t.Error("a confirmed rollout was read again")
	}
	p.rolloutPending(ctx, d, env, b, "r1", "r1/3")
	if reads() == n {
		t.Error("a new binding generation reused the confirmation")
	}
	p.forgetRollout(d.Metadata.ID)
	if _, ok := p.rolledOut[d.Metadata.ID]; ok {
		t.Error("forgotten confirmation still held")
	}
}

// The rendered release still names the previous release: not this
// binding's yet. Pending isn't remembered, a shape that can't be told is.
func TestRolloutPending_RenderedFromAnotherRelease(t *testing.T) {
	applied := `{"type":"ResourcesApplied","status":"True","observedGeneration":4}`
	done := `{"metadata":{"generation":1},"status":{"observedGeneration":1,"replicas":1,"updatedReplicas":1,"availableReplicas":1}}`
	dp := &dataPlane{rendered: true, applied: applied, workload: done, renderedFrom: "r0"}
	p, d, env := newRuntimeProvider(t, dp)
	reads := func() int { dp.mu.Lock(); defer dp.mu.Unlock(); return len(dp.queries) }
	b := kubernetes.Object{Metadata: kubernetes.ObjectMeta{Generation: 2}, Status: []byte(`{"conditions":[{"type":"ReleaseSynced","status":"True","observedGeneration":2}]}`)}
	ctx := context.Background()
	if !p.rolloutPending(ctx, d, env, b, "r1", "r1/2") {
		t.Fatal("rendered from r0, yet r1 counted as rolled out")
	}
	n := reads()
	p.rolloutPending(ctx, d, env, b, "r1", "r1/2")
	if reads() == n {
		t.Error("a pending answer was remembered")
	}
	dp.mu.Lock()
	dp.renderedFrom = "r1"
	dp.mu.Unlock()
	if p.rolloutPending(ctx, d, env, b, "r1", "r1/2") {
		t.Error("rendered from r1 and rolled out, yet pending")
	}

	// No sync condition (another platform version): Ready stands, and the
	// binding isn't read again.
	unknown := kubernetes.Object{Metadata: kubernetes.ObjectMeta{Generation: 3}, Status: []byte(`{"conditions":[]}`)}
	if p.rolloutPending(ctx, d, env, unknown, "r1", "r1/3") {
		t.Fatal("can't tell, yet pending")
	}
	n = reads()
	p.rolloutPending(ctx, d, env, unknown, "r1", "r1/3")
	if reads() != n {
		t.Error("a binding that can't be told was read again")
	}
}

// A "" read before the platform caught up isn't kept: the pass after it
// catches up sees the failure, even past the binding's first 30 s.
func TestCachedFailure_NotCaughtUpIsntKept(t *testing.T) {
	sets := replicaSet("rs-new", "abc", 2, "cmp-x-dep")
	dp := &dataPlane{rendered: true, pods: []string{"crash-1"}, replicaSets: sets, applied: appliedNow, workload: observedLate}
	p, d, env := newRuntimeProvider(t, dp)
	clock := time.Date(2026, 12, 6, 1, 0, 0, 0, time.UTC)
	p.now = func() time.Time { return clock }
	ctx := context.Background()
	p.cachedFailure(ctx, d, env, syncedBinding, "r1", reconcile.ReasonProgressing, "r1/7")
	clock = clock.Add(40 * time.Second)
	if got := p.cachedFailure(ctx, d, env, syncedBinding, "r1", reconcile.ReasonProgressing, "r1/7"); got != "" {
		t.Fatalf("not caught up, yet %q", got)
	}
	dp.mu.Lock()
	dp.workload = observedNow
	dp.mu.Unlock()
	clock = clock.Add(5 * time.Second)
	if got := p.cachedFailure(ctx, d, env, syncedBinding, "r1", reconcile.ReasonProgressing, "r1/7"); got != "CrashLoopBackOff" {
		t.Errorf("caught up 5 s later: %q, want the failure (the not-caught-up answer was kept)", got)
	}
}

// A pod stuck on its secret files (spec 036 plan decision 5): only a
// FailedMount event of a pod of the newest ReplicaSet that's still being
// created, and only for the secret-files volume, counts; its message is
// never kept.
func TestRolloutFailure_SecretFilesMount(t *testing.T) {
	sets := replicaSet("rs-new", "abc", 2, "cmp-x-dep")
	ev := func(pod, reason, msg string) string {
		return fmt.Sprintf(`{"type":"Warning","reason":%q,"message":%q,"involvedObject":{"kind":"Pod","name":%q},"lastTimestamp":"2026-12-13T10:00:00Z"}`, reason, msg, pod)
	}
	filesMsg := `MountVolume.SetUp failed for volume "serendip-secret-files" : rpc error: permission denied at secret/data/x/db`
	for _, tc := range []struct {
		name   string
		pods   []string
		events []string
		want   string
		reason string // the binding's; default Progressing
	}{
		{"a pod stuck on the secret-files volume", []string{"web-mounting-1"}, []string{ev("web-mounting-1", "FailedMount", filesMsg)}, failedMount, ""},
		// The platform calls such a workload degraded (T009, live): the
		// mount still says why.
		{"the platform's DeployFailed, with a pod stuck on its files", []string{"web-mounting-1"}, []string{ev("web-mounting-1", "FailedMount", filesMsg)}, failedMount, reconcile.ReasonDeployFailed},
		{"the platform's DeployFailed, with a crash loop", []string{"crash-2"}, nil, "DeployFailed", reconcile.ReasonDeployFailed},
		{"another volume's failure isn't the files'", []string{"web-mounting-1"},
			[]string{ev("web-mounting-1", "FailedMount", `MountVolume.SetUp failed for volume "data" : not found`)}, "", ""},
		{"another reason", []string{"web-mounting-1"}, []string{ev("web-mounting-1", "FailedScheduling", filesMsg)}, "", ""},
		{"a pod that has started since", []string{"web-1"}, []string{ev("web-1", "FailedMount", filesMsg)}, "", ""},
		{"another pod's event", []string{"web-mounting-1"}, []string{ev("web-mounting-2", "FailedMount", filesMsg)}, "", ""},
		{"a crash loop wins, with no events read", []string{"web-mounting-1", "crash-2"}, []string{ev("web-mounting-1", "FailedMount", filesMsg)}, "CrashLoopBackOff", ""},
		{"no event yet", []string{"web-mounting-1"}, nil, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dp := &dataPlane{rendered: true, pods: tc.pods, replicaSets: sets, applied: appliedNow, workload: observedNow,
				events: `{"items":[` + strings.Join(tc.events, ",") + `]}`}
			p, d, env := newRuntimeProvider(t, dp)
			reason := cmp.Or(tc.reason, reconcile.ReasonProgressing)
			got, definitive := p.rolloutFailure(context.Background(), d, env, syncedBinding, "r1", reason)
			if got != tc.want || !definitive {
				t.Errorf("rolloutFailure = %q, %v; want %q, true", got, definitive, tc.want)
			}
		})
	}
}
