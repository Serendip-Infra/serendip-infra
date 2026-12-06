package reconcile_test

import (
	"context"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/delivery"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 030 T014: the Deployment reconciler advances the record the API
// opened (plan decisions 13 and 14).

// A pass that sees a rollout failing writes the same Deployment status as
// one that doesn't: Failure is the tracker's alone.
func TestDeploymentReconciler_FailureLeavesStatusAlone(t *testing.T) {
	s := newDeployStores(t)
	ctx := context.Background()
	fake := &fakeDeployments{obs: reconcile.DeploymentObservation{Release: "r1", Reason: reconcile.ReasonProgressing, Message: "rolling out"}}
	r := reconcile.NewDeploymentReconciler(s.deployments, s.envs, s.components, s.apps, fake)
	d := s.deployment(t, s.env)
	ref := graph.ResourceRef{Kind: resource.KindDeployment, ID: d.Metadata.ID}
	checkRequeue(t, r.Reconcile(ctx, ref), true)
	before, _ := s.deployments.Get(ctx, d.Metadata.ID)

	fake.obs.Failure = "CrashLoopBackOff"
	checkRequeue(t, r.Reconcile(ctx, ref), true)
	after, _ := s.deployments.Get(ctx, d.Metadata.ID)
	if after.Metadata.ResourceVersion != before.Metadata.ResourceVersion {
		t.Errorf("a pass with a Failure wrote the Deployment: %+v", after.Status)
	}
}

// trackRun is a reconciler with the tracker on a clock the test moves.
type trackRun struct {
	s     *deployStores
	fake  *fakeDeployments
	r     *reconcile.DeploymentReconciler
	db    *sqlite.DB
	recs  *sqlite.Deliveries
	clock time.Time
	d     resource.Deployment
}

const trackDeadline = 10 * time.Minute

func newTrackRun(t *testing.T) *trackRun {
	t.Helper()
	s := newDeployStores(t)
	run := &trackRun{s: s, fake: &fakeDeployments{}, db: sqlite.NewDB(s.db), recs: sqlite.NewDeliveries(s.db),
		clock: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}
	tracker := reconcile.NewDeliveryTracker(run.recs, func(context.Context) time.Duration { return trackDeadline }, func() time.Time { return run.clock })
	run.r = reconcile.NewDeploymentReconciler(s.deployments, s.envs, s.components, s.apps, run.fake).TrackDeliveries(tracker)
	run.d = s.deployment(t, s.env)
	return run
}

// open opens a record for the Deployment as it is now, as the API would.
func (run *trackRun) open(t *testing.T, via delivery.Via, release string) string {
	t.Helper()
	d, err := run.s.deployments.Get(context.Background(), run.d.Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	var out store.DeliveryRecord
	if err := run.db.Atomically(context.Background(), func(tx store.Tx) error {
		out, err = run.recs.OpenIn(context.Background(), tx, store.DeliveryRecord{
			Record: delivery.Record{Deployment: d.Metadata.ID, Component: d.Spec.Component, Environment: run.s.env, RequestedAt: run.clock},
			Via:    via, RequestedRelease: release, DeploymentVersion: d.Metadata.ResourceVersion,
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out.ID
}

// pass reconciles once, at after past the clock, seeing obs.
func (run *trackRun) pass(t *testing.T, after time.Duration, obs reconcile.DeploymentObservation) {
	t.Helper()
	run.clock = run.clock.Add(after)
	run.fake.obs = obs
	_ = run.r.Reconcile(context.Background(), graph.ResourceRef{Kind: resource.KindDeployment, ID: run.d.Metadata.ID})
}

func (run *trackRun) record(t *testing.T, id string) store.DeliveryRecord {
	t.Helper()
	rs, err := run.recs.Of(context.Background(), run.d.Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rs {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("no record %s", id)
	return store.DeliveryRecord{}
}

var (
	progressing = func(release, failure string) reconcile.DeploymentObservation {
		return reconcile.DeploymentObservation{Release: release, Reason: reconcile.ReasonProgressing, Failure: failure}
	}
	readyOn = func(release string) reconcile.DeploymentObservation {
		return reconcile.DeploymentObservation{Release: release, Ready: true, Reason: reconcile.ReasonDeployed}
	}
)

func TestDeliveryTracker_Outcomes(t *testing.T) {
	run := newTrackRun(t)

	// The first deploy, "the latest": the release this pass resolved,
	// initial, Ready at the pass that sees it.
	first := run.open(t, delivery.ViaWrite, "")
	run.pass(t, time.Minute, progressing("r1", ""))
	r := run.record(t, first)
	if r.Release != "r1" || r.Kind != delivery.KindInitial || r.Ready() || r.HasFailed() {
		t.Fatalf("after a progressing pass: %+v", r.Record)
	}
	run.pass(t, time.Minute, readyOn("r1"))
	if r = run.record(t, first); r.Outcome() != delivery.OutcomeReady || !r.ReadyAt.Equal(run.clock) {
		t.Errorf("after Ready: %+v (outcome %s)", r.Record, r.Outcome())
	}

	// A new release that crash-loops: failed at the first pass that sees
	// it, before the deadline. The old release still Ready isn't its Ready.
	second := run.open(t, delivery.ViaWrite, "r2")
	run.pass(t, time.Minute, readyOn("r1"))
	if r = run.record(t, second); r.Ready() || r.Kind != delivery.KindNewRelease {
		t.Fatalf("Ready on the old release counted for the new: %+v", r.Record)
	}
	run.pass(t, time.Minute, progressing("r2", "CrashLoopBackOff"))
	if r = run.record(t, second); r.Outcome() != delivery.OutcomeFailed || !r.FailedAt.Equal(run.clock) || !r.DeadlineAt.IsZero() {
		t.Errorf("after a crash loop: %+v (outcome %s)", r.Record, r.Outcome())
	}

	// A slow start: past the deadline (set exactly), then Ready late.
	third := run.open(t, delivery.ViaWrite, "r3")
	requested := run.clock
	run.pass(t, trackDeadline+time.Minute, progressing("r3", ""))
	if r = run.record(t, third); !r.DeadlineAt.Equal(requested.Add(trackDeadline)) || r.Ready() {
		t.Fatalf("past the deadline: %+v", r.Record)
	}
	run.pass(t, time.Minute, readyOn("r3"))
	if r = run.record(t, third); !r.Ready() || r.DeadlineAt.IsZero() {
		t.Errorf("late Ready: %+v", r.Record)
	}
	if second := run.record(t, second); second.SupersededAt.IsZero() || second.Outcome() != delivery.OutcomeFailed {
		t.Errorf("the failed record, replaced: %+v (outcome %s), want superseded and still failed", second.Record, second.Outcome())
	}

	// Back to r1, which ran before: a rollback, and once it's Ready the
	// record before it is marked rolled back by it.
	fourth := run.open(t, delivery.ViaWrite, "r1")
	run.pass(t, time.Minute, readyOn("r1"))
	if r = run.record(t, fourth); r.Kind != delivery.KindRollback || !r.Ready() {
		t.Errorf("the rollback: %+v", r.Record)
	}
	if prev := run.record(t, third); prev.RolledBackBy != fourth {
		t.Errorf("the record rolled back: %+v, want rolledBackBy %s", prev.Record, fourth)
	}
}

// A pod's failure counts only from a pod created at or after the write
// (seen on kind: a pass a moment after a redeploy still read the previous
// rollout's ImagePullBackOff and marked the good image failed). Pod times
// are whole seconds, so the write's second counts; a platform failure,
// with no pod time, always counts.
func TestDeliveryTracker_StaleFailureIsIgnored(t *testing.T) {
	run := newTrackRun(t)
	run.clock = run.clock.Add(700 * time.Millisecond)
	requested := run.clock
	id := run.open(t, delivery.ViaWrite, "r2")
	failing := func(since time.Time) reconcile.DeploymentObservation {
		obs := progressing("r2", "ImagePullBackOff")
		obs.FailureSince = since
		return obs
	}
	run.pass(t, 100*time.Millisecond, failing(requested.Truncate(time.Second).Add(-time.Second)))
	if r := run.record(t, id); r.HasFailed() {
		t.Fatalf("the previous rollout's pod marked the deploy: %+v", r.Record)
	}
	run.pass(t, time.Second, failing(requested.Truncate(time.Second)))
	if r := run.record(t, id); r.Outcome() != delivery.OutcomeFailed || !r.FailedAt.Equal(run.clock) {
		t.Errorf("a pod created in the write's second: %+v (outcome %s)", r.Record, r.Outcome())
	}

	platform := run.open(t, delivery.ViaWrite, "r3")
	run.pass(t, time.Second, progressing("r3", "DeployFailed"))
	if r := run.record(t, platform); r.Outcome() != delivery.OutcomeFailed {
		t.Errorf("the platform's failure: %+v (outcome %s)", r.Record, r.Outcome())
	}
}

// A Ready whose rollout the platform hasn't finished isn't this deploy's
// (seen on kind: Ready 0.3 s after a redeploy whose pod started 14 s
// later); the pass that sees it finished is.
func TestDeliveryTracker_PendingRolloutIsNotReady(t *testing.T) {
	run := newTrackRun(t)
	id := run.open(t, delivery.ViaWrite, "r1")
	stale := readyOn("r1")
	stale.RolloutPending = true
	run.pass(t, 300*time.Millisecond, stale)
	if r := run.record(t, id); r.Ready() {
		t.Fatalf("a pending rollout counted as Ready: %+v", r.Record)
	}
	run.pass(t, 14*time.Second, readyOn("r1"))
	if r := run.record(t, id); !r.ReadyAt.Equal(run.clock) {
		t.Errorf("after the rollout: %+v, want ready at %v", r.Record, run.clock)
	}
}

// A pass that predates the write doesn't touch its record; a record for
// a Component that ran here under an earlier Deployment isn't initial.
func TestDeliveryTracker_VersionAndEarlierDeployments(t *testing.T) {
	run := newTrackRun(t)
	id := run.open(t, delivery.ViaPromote, "r5")
	// Pretend the write is newer than what the reconciler reads.
	if _, err := run.s.db.Exec(`UPDATE delivery SET deployment_version = deployment_version + 5 WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	run.pass(t, time.Minute, progressing("r5", "CrashLoopBackOff"))
	if r := run.record(t, id); r.Release != "" || r.HasFailed() {
		t.Fatalf("a pass before the write moved the record: %+v", r.Record)
	}
	if _, err := run.s.db.Exec(`UPDATE delivery SET deployment_version = 1 WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	// An earlier Deployment of the Component in this Environment ran r4.
	if _, err := run.s.db.Exec(`INSERT INTO delivery (id, deployment_id, component_id, environment_id, application_id, project_id,
		via, source, kind, requested_release, deployment_version, release, build, requested_at, committed_at, ready_at,
		deadline_at, failed_at, superseded_at, supersede_cause, rolled_back_by)
		VALUES ('old', 'gone', ?, ?, '', '', 'write', 'live', 'initial', 'r4', 1, 'r4', '', 1, 0, 2, 0, 0, 3, 'undeploy', '')`,
		run.d.Spec.Component, run.s.env); err != nil {
		t.Fatal(err)
	}
	run.pass(t, time.Minute, readyOn("r5"))
	if r := run.record(t, id); r.Kind != delivery.KindPromotion || !r.Ready() {
		t.Errorf("after the write, with an earlier Deployment: %+v, want a promotion, Ready", r.Record)
	}
}

// countingDeliveries counts Advance calls and fails the next failMarks
// that mark a record rolled back.
type countingDeliveries struct {
	store.DeliveryStore
	advances, failMarks int
}

func (c *countingDeliveries) Advance(ctx context.Context, r delivery.Record) error {
	c.advances++
	if r.RolledBackBy != "" && c.failMarks > 0 {
		c.failMarks--
		return context.DeadlineExceeded
	}
	return c.DeliveryStore.Advance(ctx, r)
}

// withCounting swaps the run's tracker for one over a counting store.
func (run *trackRun) withCounting() *countingDeliveries {
	c := &countingDeliveries{DeliveryStore: run.recs}
	tracker := reconcile.NewDeliveryTracker(c, func(context.Context) time.Duration { return trackDeadline }, func() time.Time { return run.clock })
	run.r.TrackDeliveries(tracker)
	return c
}

// A release that failed never ran: deploying it again isn't a rollback,
// and nothing is marked rolled back by it.
func TestDeliveryTracker_AFailedReleaseNeverRan(t *testing.T) {
	run := newTrackRun(t)
	first := run.open(t, delivery.ViaWrite, "r1")
	run.pass(t, time.Minute, readyOn("r1"))
	failed := run.open(t, delivery.ViaWrite, "r2")
	run.pass(t, time.Minute, progressing("r2", "ImagePullBackOff"))
	again := run.open(t, delivery.ViaWrite, "r2")
	run.pass(t, time.Minute, readyOn("r2"))
	if r := run.record(t, again); r.Kind != delivery.KindNewRelease || !r.Ready() {
		t.Errorf("r2 again after it failed: %+v, want a new release, Ready", r.Record)
	}
	for _, id := range []string{first, failed} {
		if r := run.record(t, id); r.RolledBackBy != "" {
			t.Errorf("record %s marked rolled back: %+v", id, r.Record)
		}
	}
	// A first deploy that failed, retried: still initial.
	run2 := newTrackRun(t)
	run2.open(t, delivery.ViaWrite, "r1")
	run2.pass(t, time.Minute, progressing("r1", "CrashLoopBackOff"))
	retry := run2.open(t, delivery.ViaWrite, "r1")
	run2.pass(t, time.Minute, readyOn("r1"))
	if r := run2.record(t, retry); r.Kind != delivery.KindInitial {
		t.Errorf("a retried first deploy: %+v, want initial", r.Record)
	}
}

// The rollback mark is retried until it's written, and a pass that has
// nothing new writes nothing.
func TestDeliveryTracker_RetriesAndIdlePasses(t *testing.T) {
	run := newTrackRun(t)
	run.open(t, delivery.ViaWrite, "r1")
	run.pass(t, time.Minute, readyOn("r1"))
	second := run.open(t, delivery.ViaWrite, "r2")
	run.pass(t, time.Minute, readyOn("r2"))

	c := run.withCounting()
	run.pass(t, time.Minute, readyOn("r2"))
	if c.advances != 0 {
		t.Errorf("an idle pass advanced %d times", c.advances)
	}
	back := run.open(t, delivery.ViaWrite, "r1")
	c.failMarks = 2 // the rollback's Ready lands; the mark fails twice
	run.pass(t, time.Minute, readyOn("r1"))
	if r := run.record(t, back); !r.Ready() {
		t.Fatalf("the rollback: %+v", r.Record)
	}
	run.pass(t, time.Minute, readyOn("r1"))
	if r := run.record(t, second); r.RolledBackBy != "" {
		t.Fatalf("marked while every write failed: %+v", r.Record)
	}
	run.pass(t, time.Minute, readyOn("r1"))
	if r := run.record(t, second); r.RolledBackBy != back {
		t.Errorf("the replaced record after a retry: %+v, want rolledBackBy %s", r.Record, back)
	}
}

func TestDeliveryTracker_NoEnvironmentIsSkipped(t *testing.T) {
	run := newTrackRun(t)
	c := run.withCounting()
	tracker := reconcile.NewDeliveryTracker(c, func(context.Context) time.Duration { return trackDeadline }, nil)
	if err := tracker.Track(context.Background(), resource.Deployment{Metadata: resource.Metadata{ID: run.d.Metadata.ID}}, readyOn("r1")); err != nil || c.advances != 0 {
		t.Errorf("no Environment: err %v, %d advances", err, c.advances)
	}
}

// Spec 030 T015: a record finds the build that made its release's image,
// and takes that build's commit time.
func TestDeliveryTracker_BuildAndCommitTime(t *testing.T) {
	run := newTrackRun(t)
	ctx := context.Background()
	builds := sqlite.NewStore[resource.BuildSpec, resource.BuildStatus](run.s.db, resource.KindBuild)
	committed := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
	mk := func(image string, phase resource.BuildPhase, finished time.Time, at time.Time) string {
		b, err := builds.Create(ctx, resource.Build{Metadata: resource.Metadata{Name: "b",
			OwnerRefs: []resource.OwnerRef{{Kind: resource.KindComponent, ID: run.d.Spec.Component}}}})
		if err != nil {
			t.Fatal(err)
		}
		b.Status = resource.BuildStatus{Phase: phase, Image: image, FinishedAt: finished, CommittedAt: at}
		if b, err = builds.Update(ctx, b); err != nil {
			t.Fatal(err)
		}
		return b.Metadata.ID
	}
	mk("reg/web:aaa", resource.BuildSucceeded, committed.Add(time.Hour), committed)
	newest := mk("reg/web:aaa", resource.BuildSucceeded, committed.Add(2*time.Hour), committed)
	mk("reg/web:aaa", resource.BuildFailed, committed.Add(3*time.Hour), committed)
	mk("reg/web:bbb", resource.BuildSucceeded, committed.Add(4*time.Hour), committed.Add(time.Hour))
	tracker := reconcile.NewDeliveryTracker(run.recs, func(context.Context) time.Duration { return trackDeadline }, func() time.Time { return run.clock }).WithBuilds(builds)
	run.r.TrackDeliveries(tracker)

	id := run.open(t, delivery.ViaWrite, "")
	obs := readyOn("r1")
	obs.Image = "reg/web:aaa"
	run.pass(t, time.Minute, obs)
	if r := run.record(t, id); r.Build != newest || !r.CommittedAt.Equal(committed) {
		t.Errorf("record build %q committed %v; want %q at %v", r.Build, r.CommittedAt, newest, committed)
	}
	// An image no build made (an image Component): no build, no time.
	other := run.open(t, delivery.ViaWrite, "r2")
	obs = readyOn("r2")
	obs.Image = "nginx:1.27"
	run.pass(t, time.Minute, obs)
	if r := run.record(t, other); r.Build != "" || !r.CommittedAt.IsZero() {
		t.Errorf("an image no build made: %+v", r.Record)
	}
}

// The build fill: only for the record's own release, a build that knows
// its commit time before one that doesn't, set once, and nothing without
// a builds store.
func TestDeliveryTracker_BuildFillRules(t *testing.T) {
	run := newTrackRun(t)
	ctx := context.Background()
	builds := sqlite.NewStore[resource.BuildSpec, resource.BuildStatus](run.s.db, resource.KindBuild)
	committed := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
	mk := func(image string, finished, at time.Time) string {
		b, err := builds.Create(ctx, resource.Build{Metadata: resource.Metadata{Name: "b",
			OwnerRefs: []resource.OwnerRef{{Kind: resource.KindComponent, ID: run.d.Spec.Component}}}})
		if err != nil {
			t.Fatal(err)
		}
		b.Status = resource.BuildStatus{Phase: resource.BuildSucceeded, Image: image, FinishedAt: finished, CommittedAt: at}
		if b, err = builds.Update(ctx, b); err != nil {
			t.Fatal(err)
		}
		return b.Metadata.ID
	}
	dated := mk("reg/web:aaa", committed.Add(time.Hour), committed)
	mk("reg/web:aaa", committed.Add(2*time.Hour), time.Time{}) // newer, from before commit times
	newTracker := func(withBuilds bool) {
		tr := reconcile.NewDeliveryTracker(run.recs, func(context.Context) time.Duration { return trackDeadline }, func() time.Time { return run.clock })
		if withBuilds {
			tr.WithBuilds(builds)
		}
		run.r.TrackDeliveries(tr)
	}
	image := func(o reconcile.DeploymentObservation, img string) reconcile.DeploymentObservation {
		o.Image = img
		return o
	}

	// No builds store: nothing filled.
	newTracker(false)
	none := run.open(t, delivery.ViaWrite, "r1")
	run.pass(t, time.Minute, image(readyOn("r1"), "reg/web:aaa"))
	if r := run.record(t, none); r.Build != "" {
		t.Errorf("without builds: %+v", r.Record)
	}

	newTracker(true)
	// Another release's image doesn't fill this record.
	id := run.open(t, delivery.ViaWrite, "r2")
	run.pass(t, time.Minute, image(progressing("r1", ""), "reg/web:aaa"))
	if r := run.record(t, id); r.Build != "" {
		t.Fatalf("filled from another release: %+v", r.Record)
	}
	// Its own, at Ready: the build with a commit time wins.
	run.pass(t, time.Minute, image(readyOn("r2"), "reg/web:aaa"))
	r := run.record(t, id)
	if r.Build != dated || !r.CommittedAt.Equal(committed) {
		t.Fatalf("build %q committed %v; want %q at %v", r.Build, r.CommittedAt, dated, committed)
	}
	// Set once: a newer build later doesn't move it.
	mk("reg/web:aaa", committed.Add(5*time.Hour), committed.Add(time.Minute))
	run.pass(t, time.Minute, image(readyOn("r2"), "reg/web:aaa"))
	if again := run.record(t, id); again.Build != dated {
		t.Errorf("refilled: %+v", again.Record)
	}
}
