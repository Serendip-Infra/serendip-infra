package delivery

import (
	"slices"
	"time"
)

// Via is how a person's write reached the Deployment (plan decision 13).
type Via string

const (
	ViaWrite    Via = "write"
	ViaPromote  Via = "promote"
	ViaTemplate Via = "template"
)

// Kind is a deploy's kind (spec item 8).
type Kind string

const (
	// KindInitial is the first release in that Environment for that
	// Component.
	KindInitial Kind = "initial"
	// KindNewRelease is a release new to the Environment.
	KindNewRelease Kind = "newRelease"
	// KindPromotion is a release new to the Environment, through promote.
	KindPromotion Kind = "promotion"
	// KindRollback is a release that ran there before.
	KindRollback Kind = "rollback"
	// KindRedeploy is the same release again, such as an override-only
	// edit.
	KindRedeploy Kind = "redeploy"
)

// Counted reports whether deploys of this kind count toward the metrics.
// Rollbacks and redeploys are shown beside them, not counted.
func (k Kind) Counted() bool {
	return k == KindInitial || k == KindNewRelease || k == KindPromotion
}

// Classify gives a deploy's kind at the first reconciler pass that sees
// its release, when "the latest" has been resolved:
//
//   - release is the release this deploy runs;
//   - running is the release the Deployment ran before it ("" for none);
//   - history is every release that ran there before (status.history and
//     the Deployment's earlier records);
//   - envRanBefore reports whether the Component had any release in the
//     Environment before.
func Classify(via Via, release, running string, history []string, envRanBefore bool) Kind {
	switch {
	case running != "" && release == running:
		return KindRedeploy
	case slices.Contains(history, release):
		return KindRollback
	case !envRanBefore && running == "" && len(history) == 0:
		return KindInitial
	case via == ViaPromote:
		return KindPromotion
	default:
		return KindNewRelease
	}
}

// Source says where a record came from.
type Source string

const (
	// SourceLive records are opened by the API and advanced by the
	// reconciler.
	SourceLive Source = "live"
	// SourceAudit records are rebuilt from the audit log: requestedAt and
	// kind only. Without a ready time they never count (spec item 8).
	SourceAudit Source = "audit"
)

// CauseUndeploy marks a record superseded because its Deployment was
// undeployed. It's intentional, and left out of the rates.
const CauseUndeploy = "undeploy"

// Record is one deploy of one Component's Deployment in one Environment
// (spec item 8). A zero time means "not yet" or "none".
type Record struct {
	ID          string
	Deployment  string
	Component   string
	Environment string
	Release     string
	Build       string
	Kind        Kind
	Source      Source
	RequestedAt time.Time
	// CommittedAt is the built commit's committer date, UTC; zero for an
	// image Component or a build made before this spec.
	CommittedAt time.Time

	ReadyAt      time.Time
	DeadlineAt   time.Time
	FailedAt     time.Time
	SupersededAt time.Time
	// SupersedeCause is CauseUndeploy for an undeploy, else empty.
	SupersedeCause string
	// RolledBackBy is the ID of the rollback record that replaced this one
	// and ran Ready.
	RolledBackBy string
}

// Outcome is a record's outcome as of now.
type Outcome string

const (
	OutcomeProgressing Outcome = "progressing"
	OutcomeReady       Outcome = "ready"
	OutcomeLateReady   Outcome = "lateReady"
	OutcomeTimedOut    Outcome = "timedOut"
	OutcomeFailed      Outcome = "failed"
	OutcomeSuperseded  Outcome = "superseded"
)

// Ready reports whether the record's release became Ready.
func (r Record) Ready() bool { return !r.ReadyAt.IsZero() }

// HasFailed reports whether the record reached failed or timedOut at any
// point, even if it became Ready afterwards.
func (r Record) HasFailed() bool { return !r.FailedAt.IsZero() || !r.DeadlineAt.IsZero() }

// Outcome reads the record's outcome. A failed deploy that recovers by
// itself reads ready (or lateReady past the deadline) and stays marked by
// HasFailed; one that's replaced keeps failed or timedOut, with
// SupersededAt recorded.
func (r Record) Outcome() Outcome {
	switch {
	case r.Ready() && !r.DeadlineAt.IsZero():
		return OutcomeLateReady
	case r.Ready():
		return OutcomeReady
	case !r.FailedAt.IsZero():
		return OutcomeFailed
	case !r.DeadlineAt.IsZero():
		return OutcomeTimedOut
	case !r.SupersededAt.IsZero():
		return OutcomeSuperseded
	default:
		return OutcomeProgressing
	}
}

// Open reports whether the record is neither superseded nor rolled back.
// It isn't "the Deployment's latest deploy": a Ready record replaced by a
// newer deploy stays open, because Supersede leaves Ready records alone.
// The latest record is the store's to find, by requestedAt.
func (r Record) Open() bool { return r.SupersededAt.IsZero() && r.RolledBackBy == "" }

// Pass is what one reconciler pass saw of the record's release.
type Pass struct {
	At    time.Time
	Ready bool
	// Failure is the platform's failure reason, read only when not Ready
	// (plan decision 14); empty for none.
	Failure string
}

// Observe advances a current record by one reconciler pass and reports
// whether it changed, so the caller writes only on a change:
//
//   - deadlineAt is set to requestedAt + deadline exactly, on the first
//     pass at or after it that hasn't seen Ready before;
//   - readyAt is the first pass that sees Ready;
//   - failedAt is the first pass that sees a failure before Ready.
//
// A record that's Ready, superseded or rolled back doesn't move, nor does
// one passed a zero time.
func Observe(r Record, p Pass, deadline time.Duration) (Record, bool) {
	if r.Ready() || !r.Open() || r.Source == SourceAudit || p.At.IsZero() {
		return r, false
	}
	changed := false
	if due := r.RequestedAt.Add(deadline); r.DeadlineAt.IsZero() && !p.At.Before(due) {
		r.DeadlineAt, changed = due, true
	}
	switch {
	case p.Ready:
		r.ReadyAt, changed = p.At, true
	case p.Failure != "" && r.FailedAt.IsZero():
		r.FailedAt, changed = p.At, true
	}
	return r, changed
}

// Supersede marks a record replaced by a newer deploy (cause "") or an
// undeploy (CauseUndeploy) at at. A Ready record isn't superseded: it
// already has its outcome. It reports whether the record changed.
func Supersede(r Record, at time.Time, cause string) (Record, bool) {
	if r.Ready() || !r.SupersededAt.IsZero() {
		return r, false
	}
	r.SupersededAt, r.SupersedeCause = at, cause
	return r, true
}

// RolledBack records on the earlier record that a rollback (by) replaced
// it and ran Ready. It reports whether the record changed.
func RolledBack(r Record, by string) (Record, bool) {
	if r.RolledBackBy != "" || by == "" {
		return r, false
	}
	r.RolledBackBy = by
	return r, true
}
