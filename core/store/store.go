package store

import (
	"context"
	"errors"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/cost"
	"github.com/serendip-infra/serendip-infra/core/delivery"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// ErrNotFound is returned by Get/Update/Delete when no resource matches
// the given id.
var ErrNotFound = errors.New("store: resource not found")

// ErrConflict is returned by Update when the caller's ResourceVersion
// doesn't match the currently stored one (optimistic concurrency).
var ErrConflict = errors.New("store: resource version conflict")

// ErrHasChildren is returned by Delete(cascade=false) when the resource
// has "owns" children (docs/architecture/resource-model.md
// "Relationships"). Retry with cascade=true to delete them too.
var ErrHasChildren = errors.New("store: resource has children; delete rejected without cascade")

// ErrInUse is returned by Delete when the resource, or one a cascade
// would remove, is of a kind that refuses deletion while used
// (resource.RefusesDeleteWhileUsed) and something outside the delete
// still depends on it: a Secret or SMTP server a channel names, or a
// channel a rule names (specs/024-alerts plan decision 1).
var ErrInUse = errors.New("store: resource is in use")

// ErrDuplicate is returned by Create when a resource of the same kind
// already holds the new one's unique key (specs/022-builds plan decision
// 9): the store's guarantee, behind any check a caller made first.
var ErrDuplicate = errors.New("store: a resource with the same unique key already exists")

// ListOptions filters Store.List. Label matching is exact-match only in
// spec 001 -- full Kubernetes-style set-based selectors (in/notin/exists)
// are deferred until a real consumer needs them
// (specs/001-resource-model/plan.md open-question resolution).
type ListOptions struct {
	Kind    resource.Kind
	OwnerID string
	Labels  map[string]string
}

// Store is the generic persistence interface every resource kind uses,
// instantiated per kind (e.g. Store[resource.OrganizationSpec,
// resource.OrganizationStatus]). See core/store/sqlite for the default
// implementation (ADR 0003) and specs/001-resource-model/plan.md for why
// audit and graph-edge sync happen inside the same transaction as every
// mutation here, rather than as an optional wrapper.
type Store[S, St any] interface {
	Get(ctx context.Context, id string) (resource.Resource[S, St], error)
	List(ctx context.Context, opts ListOptions) ([]resource.Resource[S, St], error)
	Create(ctx context.Context, r resource.Resource[S, St]) (resource.Resource[S, St], error)
	// Update requires r.Metadata.ResourceVersion to match the currently
	// stored value; mismatch returns ErrConflict.
	Update(ctx context.Context, r resource.Resource[S, St]) (resource.Resource[S, St], error)
	// Delete rejects removing a resource that has "owns" children unless
	// cascade is true (docs/architecture/resource-model.md "Relationships").
	// The context must carry an approval (WithApproval) naming this delete;
	// without one Delete returns ErrNoApproval and changes nothing.
	Delete(ctx context.Context, id string, cascade bool) error
}

// ErrNoApproval is returned by Delete when the context carries no
// approval (spec 019, constitution rule 5): no delete happens without one
// on the record. It fails closed, so a delete path that forgets to attach
// one is refused rather than deleting unrecorded.
var ErrNoApproval = errors.New("store: delete refused: no approval")

// ErrStale is returned by Delete when the target, or what a cascade would
// remove, has changed since the approval was requested. Nothing is
// deleted: nobody deletes what nobody reviewed.
var ErrStale = errors.New("store: target changed since the approval was requested")

// ApprovalIntent is the approval a Delete records, carried on the context
// the way audit.WithPolicyDecision carries the decision: every delete path
// already passes its request context down. Delete writes or completes the
// Approval in the same transaction as the delete.
type ApprovalIntent struct {
	// Approval is the record. Its phase is Approved, and its action names
	// exactly the delete being made (kind, ID, cascade). Delete moves it
	// to Executed and fills in the blast radius it actually removed.
	Approval resource.Approval
	// Existing is true when Approval is already stored (the approval
	// reconciler executing an approved request); Delete then updates it,
	// and its ResourceVersion must still match. Otherwise Delete inserts
	// it (a DELETE approved by policy).
	Existing bool
	// ExpectedVersion is the target's resourceVersion as reviewed. Zero
	// skips the check, which only a new (policy-approved) Approval may do.
	ExpectedVersion int64
	// ExpectedRadius is what the delete was reviewed to remove, the
	// target included. Nil skips the check, which only a new
	// (policy-approved) Approval may do; with Existing, both are required.
	ExpectedRadius []resource.Scope
}

type approvalKey struct{}

// WithApproval returns a context carrying the approval the next Delete
// records.
func WithApproval(ctx context.Context, in ApprovalIntent) context.Context {
	return context.WithValue(ctx, approvalKey{}, in)
}

// ApprovalFrom returns the approval set by WithApproval.
func ApprovalFrom(ctx context.Context) (ApprovalIntent, bool) {
	in, ok := ctx.Value(approvalKey{}).(ApprovalIntent)
	return in, ok
}

// Tx is an open transaction that spans resource kinds (specs/027 plan
// decision 8). It is opaque: only the implementation that opened it can
// write through it, and a TxCreator handed another implementation's Tx
// refuses it.
type Tx interface {
	// StoreTx marks the type; it does nothing.
	StoreTx()
}

// Atomic opens multi-kind transactions. Atomically runs fn inside one
// transaction and commits if fn returns nil; any error from fn, or a
// panic, rolls back every row, edge and audit record fn wrote, and no
// event is published. Events for what fn created are published only
// after commit, in creation order.
//
// Inside fn, write only through tx: a read or write that opens its own
// transaction on the same database waits for this one to finish, and
// the default implementation has one connection, so it would wait until
// ctx ends. tx is not safe for concurrent use, and is refused once fn
// has returned.
type Atomic interface {
	Atomically(ctx context.Context, fn func(tx Tx) error) error
}

// TxCreator creates a resource inside a transaction Atomic opened, with
// Create's checks, edges and audit record. A unique-key clash returns
// ErrDuplicate; the caller returns it from fn so the whole batch rolls
// back.
type TxCreator[S, St any] interface {
	CreateIn(ctx context.Context, tx Tx, r resource.Resource[S, St]) (resource.Resource[S, St], error)
}

// TxUpdater updates a resource inside a transaction Atomic opened, with
// Update's checks, edges and audit record (specs/030 plan decision 13: a
// Deployment write and its delivery record commit together). A stale
// ResourceVersion returns ErrConflict; the caller returns it from fn so
// the whole batch rolls back.
type TxUpdater[S, St any] interface {
	UpdateIn(ctx context.Context, tx Tx, r resource.Resource[S, St]) (resource.Resource[S, St], error)
}

// CostStore keeps what the cost collector measures (specs/030 plan
// decisions 1-8): integrated hourly rows per holder and per node, their
// daily rollups, each node's progress, the last sample and the holders'
// attribution snapshots. Hours are Unix seconds / 3600 and days Unix
// seconds / 86400, UTC.
type CostStore interface {
	// ApplySample applies one sample in one transaction: for each node,
	// only the part of [From, At) past its applied_to, split at hour
	// edges; then it advances the progress, closes the hours that are
	// over, writes the last sample and the changed snapshots. All or
	// nothing: a replay after a commit finds nothing left to apply.
	ApplySample(ctx context.Context, s CostSample) (CostApplied, error)
	// LastSample returns the stored last sample; ok is false when there's
	// none.
	LastSample(ctx context.Context) (s CostLastSample, ok bool, err error)
	// Rows reads holder rows in [q.From, q.To), each with the snapshot
	// valid in its hour (or day), filtered in SQL before anything leaves
	// the store.
	Rows(ctx context.Context, q CostQuery) ([]CostRow, error)
	// NodeRows reads node checkpoints in [q.From, q.To). Node rows are
	// the platform's, never a scope's: a q.Filter with any field set is
	// refused with an error.
	NodeRows(ctx context.Context, q CostQuery) ([]CostNodeRow, error)
	// Nodes reads every node's progress and sighting window (never
	// CostNoNode's).
	Nodes(ctx context.Context) ([]CostNodeProgress, error)
	// SetUsed writes hour's measured use per holder, integrated
	// (millicore-seconds and byte-seconds), in one transaction. A holder's
	// use is split over its node rows in the hour in proportion to its
	// requests there (evenly when it requested nothing): exact per holder,
	// an estimate per node (RP-154). Holders not in used, and holders in
	// used with no row in the hour, are left alone.
	SetUsed(ctx context.Context, hour int64, used map[string]cost.Quantities) error
	// Rollup sums every hour before the UTC day of before into daily
	// rows and deletes those hours, in one transaction. It returns the
	// number of days rolled up; re-running it changes nothing.
	Rollup(ctx context.Context, before time.Time) (int, error)
	// Purge deletes up to limit daily rows from days before the UTC day
	// of before, oldest first, then the holder snapshots and node
	// progress no remaining row needs.
	Purge(ctx context.Context, before time.Time, limit int) (int, error)
}

// CostSample is one sample, ready to apply.
type CostSample struct {
	// At is this sample's time: the interval's end.
	At time.Time
	// From is the previous sample's time: the interval's start. Zero
	// means there's no interval (the first sample, or one after a gap):
	// nothing is applied, but the sightings, the last sample and the
	// snapshots are written.
	From time.Time
	// Nodes are the interval's amounts per node, as instantaneous values
	// (millicores, bytes) from the previous sample, reconciled.
	Nodes []CostNodeInterval
	// Seen are the nodes this sample saw.
	Seen []CostNodeRef
	// Last is this sample, as the collector stores it.
	Last []byte
	// Holders are this sample's attribution snapshots.
	Holders []CostHolder
}

// CostNodeRef names a node.
type CostNodeRef struct {
	UID, Name string
}

// CostNoNode is the node UID that holds claims bound to no one node (spec
// criterion 13: a claim is counted whatever its node). Its interval has
// storage lines only: it gets no cost_hour_node checkpoint, so no hour to
// close. It does get a progress row (its applied_to keeps a replay from
// counting twice), which Nodes leaves out. Readers of holder rows must
// not require a node checkpoint beside them. Node UIDs are
// provider-assigned and never "-" (reconcile.ResourceSampler's
// contract), so it can't clash.
const CostNoNode = "-"

// CostNodeInterval is one node's amounts over an interval.
type CostNodeInterval struct {
	CostNodeRef
	Capacity, Allocatable, Overcommitment cost.Quantities
	// Lines are the holders and the idle and non-allocatable lines.
	Lines []CostLine
}

// CostLine is one holder's amounts on a node: its requests, its
// reconciled shares (CPU and memory; storage isn't reconciled) and, in
// Requests.StorageBytes, its claimed storage.
type CostLine struct {
	Holder           string
	Requests, Shares cost.Quantities
}

// CostApplied reports what ApplySample did.
type CostApplied struct {
	// Seconds is how many seconds were applied per node UID; a node whose
	// interval was already applied (or whose clock went back) has 0.
	Seconds map[string]int64
	// Closed are the node hours this sample closed.
	Closed []CostHourKey
}

// CostHourKey names one node's hour.
type CostHourKey struct {
	Hour    int64
	NodeUID string
}

// CostLastSample is the stored last sample.
type CostLastSample struct {
	At     time.Time
	Sample []byte
}

// CostHolder is a Deployment's attribution: what it belonged to.
type CostHolder struct {
	DeploymentID                   string
	ComponentID, ComponentName     string
	ApplicationID, ApplicationName string
	EnvironmentID, EnvironmentName string
	ProjectID, ProjectName         string
	// ValidFrom is the hour from which this snapshot holds; set by the
	// store.
	ValidFrom int64
}

// CostFilter narrows rows to a scope. Every set field must match the
// snapshot valid at the row's hour; a filter with any field set leaves out
// the reserved lines (platform, unattributed, idle, non-allocatable).
type CostFilter struct {
	ProjectID, ApplicationID, ComponentID, EnvironmentID string
}

// Empty reports whether the filter matches every row.
func (f CostFilter) Empty() bool { return f == CostFilter{} }

// CostQuery reads hourly rows (Daily false, From and To in hours) or
// daily rows (Daily true, in days), From inclusive, To exclusive.
type CostQuery struct {
	From, To int64
	Daily    bool
	Filter   CostFilter
}

// CostRow is one holder's row in one hour or day. Amounts are integrated:
// millicore-seconds and byte-seconds.
type CostRow struct {
	Period           int64
	NodeUID, Holder  string
	Requests, Shares cost.Quantities
	// Used is the measured use, nil when not measured; UsedHours counts
	// the measured hours (0 or 1 for an hour).
	Used      *cost.Quantities
	UsedHours int
	// Snapshot is the attribution valid then; nil for a reserved line, or
	// a Deployment with no snapshot.
	Snapshot *CostHolder
}

// CostNodeRow is one node's checkpoint in one hour or day.
type CostNodeRow struct {
	Period                                int64
	NodeUID, NodeName                     string
	Capacity, Allocatable, Overcommitment cost.Quantities
	CoveredSeconds                        int64
	// Closed is true for a closed hour, and always for a day.
	Closed bool
}

// CostNodeProgress is one node's progress and sighting window.
type CostNodeProgress struct {
	UID, Name                      string
	AppliedTo, FirstSeen, LastSeen time.Time
}

// DeliveryStore keeps delivery records (specs/030 plan decision 13):
// opened by the API in the transaction of a person's Deployment write,
// advanced by the reconciler.
type DeliveryStore interface {
	// OpenIn writes a new record inside tx, and marks the Deployment's
	// earlier unsettled live records (not Ready, not superseded)
	// superseded at its requestedAt. The ID is set when empty.
	OpenIn(ctx context.Context, tx Tx, r DeliveryRecord) (DeliveryRecord, error)
	// SupersedeIn marks the Deployment's unsettled live records
	// superseded at at, with cause (delivery.CauseUndeploy for an
	// undeploy), inside tx. It returns how many it marked.
	SupersedeIn(ctx context.Context, tx Tx, deploymentID string, at time.Time, cause string) (int, error)
	// Advance writes what a reconciler pass learned. Every time and
	// rolledBackBy is set once: a value already stored stays; kind,
	// release, build and committedAt are filled only while empty. It
	// never touches supersededAt, so it can't undo a racing supersede.
	// On a superseded record it writes readyAt, deadlineAt or failedAt
	// only when it's no later than supersededAt: an outcome reached
	// before the newer write is the old deploy's, one after it isn't
	// (T017). rolledBackBy may still land on a superseded record.
	Advance(ctx context.Context, r delivery.Record) error
	// Of reads one Deployment's records, oldest first.
	Of(ctx context.Context, deploymentID string) ([]DeliveryRecord, error)
	// List reads records requested in [q.From, q.To), filtered in SQL,
	// oldest first.
	List(ctx context.Context, q DeliveryQuery) ([]DeliveryRecord, error)
	// Purge deletes up to limit records requested before before, oldest
	// first.
	Purge(ctx context.Context, before time.Time, limit int) (int, error)
}

// ActivityReader reads the activity log (spec 035).
type ActivityReader interface {
	// Page is one page of entries, newest first.
	Page(ctx context.Context, q audit.ActivityQuery) (audit.ActivityPage, error)
	// Entry is one entry, or ErrNotFound.
	Entry(ctx context.Context, id string) (audit.Entry, error)
	// PlaceOf is where a scope is decided: itself, or once it's deleted the
	// nearest of its recorded owners that still exists, or "/".
	PlaceOf(ctx context.Context, at resource.Scope) (resource.Scope, error)
	// Pending says whether entries from before an upgrade are still being
	// prepared.
	Pending(ctx context.Context) (bool, error)
}

// DeliveryRecord is a stored record: the measured record plus how it was
// opened.
type DeliveryRecord struct {
	delivery.Record
	Via delivery.Via
	// RequestedRelease is the release asked for; empty means "the
	// latest", resolved by the reconciler into Release.
	RequestedRelease string
	// DeploymentVersion is the Deployment's resourceVersion the write
	// produced.
	DeploymentVersion int64
	ApplicationID     string
	ProjectID         string
}

// DeliveryQuery reads records requested in [From, To) (zero To: no end).
// Set filter fields must match.
type DeliveryQuery struct {
	From, To                                             time.Time
	ProjectID, ApplicationID, ComponentID, EnvironmentID string
	// Limit bounds how many records are read, the earliest first; 0 is
	// no bound.
	Limit int
}
