package reconcile

import (
	"cmp"
	"context"
	"log"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/delivery"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// DeliveryTracker advances delivery records on the Deployment reconciler's
// passes (specs/030 plan decision 13): the API opens a record with each
// person's deploy, and every pass after the write records what it saw,
// each time set once. No goroutine of its own: the reconciler already
// passes by (30 s resync, faster while converging).
type DeliveryTracker struct {
	records store.DeliveryStore
	// builds, when set, finds the build that made a record's image, for
	// its commit time (WithBuilds).
	builds store.Store[resource.BuildSpec, resource.BuildStatus]
	// deadline is the deploy readiness deadline in effect (the insights
	// settings').
	deadline func(ctx context.Context) time.Duration
	now      func() time.Time
}

// NewDeliveryTracker builds a tracker. now is the wall clock (time.Now
// outside tests).
func NewDeliveryTracker(records store.DeliveryStore, deadline func(ctx context.Context) time.Duration, now func() time.Time) *DeliveryTracker {
	if now == nil {
		now = time.Now
	}
	return &DeliveryTracker{records: records, deadline: deadline, now: now}
}

// WithBuilds lets the tracker fill a record's build and commit time from
// the Component's builds.
func (t *DeliveryTracker) WithBuilds(builds store.Store[resource.BuildSpec, resource.BuildStatus]) *DeliveryTracker {
	t.builds = builds
	return t
}

// TrackDeliveries has the reconciler advance delivery records after each
// pass.
func (r *DeploymentReconciler) TrackDeliveries(t *DeliveryTracker) *DeploymentReconciler {
	r.deliveries = t
	return r
}

// Track advances d's current record with what this pass observed. d is
// the Deployment as the pass read it, so its status is what ran before
// the pass. Only the newest record moves: opening one supersedes the
// earlier unsettled ones.
//
//   - **Release and kind**, at the first pass that sees the write (the
//     Deployment's version has reached the record's): the release asked
//     for, or for "the latest" the one this pass resolved and bound;
//     classified against what ran before (ranBefore).
//   - **Ready, failed, past the deadline:** delivery.Observe, Ready only
//     on the record's own release.
//   - **Rolled back:** a rollback that runs Ready marks the deploy it
//     replaced, retried on later passes until it's written.
//
// A settled Deployment costs one read of its own records a pass.
func (t *DeliveryTracker) Track(ctx context.Context, d resource.Deployment, obs DeploymentObservation) error {
	envID := ownerOf(d.Metadata, resource.KindEnvironment)
	if envID == "" {
		return nil
	}
	mine, err := t.records.Of(ctx, d.Metadata.ID)
	if err != nil {
		return err
	}
	// The current record is the newest one not superseded: two writes in
	// the same millisecond sort by ID, and the later one superseded the
	// earlier either way.
	i := len(mine) - 1
	for i >= 0 && !mine[i].SupersededAt.IsZero() {
		i--
	}
	if i < 0 || mine[i].Source != delivery.SourceLive {
		return nil
	}
	cur, earlier := mine[i], mine[:i]
	if cur.Ready() {
		return t.markRolledBack(ctx, cur.Record, earlier)
	}
	if !cur.Open() || d.Metadata.ResourceVersion < cur.DeploymentVersion {
		return nil
	}
	rec, changed, resolved := cur.Record, false, false
	if rec.Release == "" {
		if release := cmp.Or(cur.RequestedRelease, obs.Release); release != "" {
			running, history, envRanBefore, err := t.ranBefore(ctx, d, envID, earlier)
			if err != nil {
				return err
			}
			rec.Release = release
			rec.Kind = delivery.Classify(cur.Via, release, running, history, envRanBefore)
			changed, resolved = true, true
		}
	}
	pass := delivery.Pass{At: t.now().UTC(), Ready: obs.Ready && !obs.RolloutPending && rec.Release != "" && obs.Release == rec.Release}
	if !obs.Ready && failureIsFor(obs, rec) {
		pass.Failure = obs.Failure
	}
	rec, moved := delivery.Observe(rec, pass, t.deadline(ctx))
	// The build that made the release's image, for its commit time: looked
	// up at most twice a record, on the pass that resolves the release and
	// on the one that sees it Ready (a build that finished in between), so
	// an image Component doesn't list builds every pass.
	if rec.Build == "" && (resolved || rec.Ready()) && obs.Release == rec.Release && obs.Image != "" {
		b, err := t.builtBy(ctx, d.Spec.Component, obs.Image)
		if err != nil {
			return err
		}
		if b != nil {
			rec.Build, rec.CommittedAt, changed = b.Metadata.ID, b.Status.CommittedAt, true
		}
	}
	if changed || moved {
		if err := t.records.Advance(ctx, rec); err != nil {
			return err
		}
	}
	if rec.Ready() {
		return t.markRolledBack(ctx, rec, earlier)
	}
	return nil
}

// failureIsFor reports whether obs's failure belongs to rec's deploy: a
// platform failure (no pod time) always does; a pod's only when the pod
// was created at or after the deploy's write. Pod times are whole
// seconds, so the write's time is cut to its second: a pod of the
// previous rollout created in that same second still counts, a window of
// under a second right after a pod restart.
func failureIsFor(obs DeploymentObservation, rec delivery.Record) bool {
	return obs.FailureSince.IsZero() || !obs.FailureSince.Before(rec.RequestedAt.Truncate(time.Second))
}

// builtBy is the Component's build that made image: among its successful
// builds with that image (two builds of one commit push the same image,
// and share its commit time), one that knows its commit time first, then
// the newest, then the highest ID. Nil for an image Component, an image
// no build made, or no builds store.
func (t *DeliveryTracker) builtBy(ctx context.Context, componentID, image string) (*resource.Build, error) {
	if t.builds == nil {
		return nil, nil
	}
	all, err := t.builds.List(ctx, store.ListOptions{OwnerID: componentID})
	if err != nil {
		return nil, err
	}
	var best *resource.Build
	for i := range all {
		b := &all[i]
		if b.Status.Phase == resource.BuildSucceeded && b.Status.Image == image && (best == nil || builtLater(*b, *best)) {
			best = b
		}
	}
	return best, nil
}

// builtLater orders builtBy's candidates: a known commit time, then the
// later finish, then the higher ID.
func builtLater(a, b resource.Build) bool {
	if ka, kb := !a.Status.CommittedAt.IsZero(), !b.Status.CommittedAt.IsZero(); ka != kb {
		return ka
	}
	if !a.Status.FinishedAt.Equal(b.Status.FinishedAt) {
		return a.Status.FinishedAt.After(b.Status.FinishedAt)
	}
	return a.Metadata.ID > b.Metadata.ID
}

// ranBefore is what ran before a record, for Classify: the release
// running (the newest earlier record that ran Ready), every release that
// ran (earlier Ready records, and status.history from before records were
// kept), and whether the Component ran in the Environment at all. Only a
// deploy that ran Ready counts: a failed one never ran. With no earlier
// Ready record, the Deployment's status stands for what ran (deploys from
// before spec 030); the List of other Deployments' records runs only when
// nothing here says the Component ran.
func (t *DeliveryTracker) ranBefore(ctx context.Context, d resource.Deployment, envID string, earlier []store.DeliveryRecord) (string, []string, bool, error) {
	running := ""
	history := slices.Clone(d.Status.History)
	for _, e := range earlier {
		if e.Ready() && e.Release != "" {
			running = e.Release
			if !slices.Contains(history, e.Release) {
				history = append(history, e.Release)
			}
		}
	}
	if running == "" {
		running = d.Status.Release
	}
	if running != "" || len(history) > 0 {
		return running, history, true, nil
	}
	others, err := t.records.List(ctx, store.DeliveryQuery{ComponentID: d.Spec.Component, EnvironmentID: envID})
	if err != nil {
		return "", nil, false, err
	}
	for _, r := range others {
		if r.Deployment != d.Metadata.ID && r.Ready() {
			return "", history, true, nil
		}
	}
	return "", history, false, nil
}

// markRolledBack marks, for a rollback that ran Ready, the deploy it
// replaced: the newest earlier record that ran Ready on another release.
// It's set once, so a pass that finds it marked does nothing.
func (t *DeliveryTracker) markRolledBack(ctx context.Context, rec delivery.Record, earlier []store.DeliveryRecord) error {
	if rec.Kind != delivery.KindRollback {
		return nil
	}
	for i := len(earlier) - 1; i >= 0; i-- {
		e := earlier[i]
		if !e.Ready() || e.Release == rec.Release {
			continue
		}
		if prev, ok := delivery.RolledBack(e.Record, rec.ID); ok {
			return t.records.Advance(ctx, prev)
		}
		return nil
	}
	return nil
}

// trackDelivery runs the tracker after a pass, best effort: a record that
// can't be advanced now is advanced by a later pass (every field is set
// once), and never fails the Deployment's reconcile.
func (r *DeploymentReconciler) trackDelivery(ctx context.Context, d resource.Deployment, obs DeploymentObservation) {
	if r.deliveries == nil {
		return
	}
	if err := r.deliveries.Track(ctx, d, obs); err != nil && ctx.Err() == nil {
		log.Printf("reconcile: deliveries of Deployment %s: %v", d.Metadata.ID, err)
	}
}

// InsightsDeadline is the deploy readiness deadline from the insights
// settings, or the default when there are none or they can't be read.
func InsightsDeadline(settings store.Store[resource.InsightsSettingsSpec, resource.InsightsSettingsStatus]) func(ctx context.Context) time.Duration {
	return func(ctx context.Context) time.Duration {
		list, err := settings.List(ctx, store.ListOptions{})
		if err != nil || len(list) == 0 {
			return resource.DefaultInsightsSettingsSpec().DeployReadyDeadline()
		}
		return list[0].Spec.DeployReadyDeadline()
	}
}
