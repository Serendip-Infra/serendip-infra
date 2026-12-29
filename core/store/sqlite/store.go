package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/delivery"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// timeLayout writes timestamps at a fixed width (always nine fractional
// digits), so their text order is their time order: lists sort, and
// approvals page, by created_at as text (spec 019 T007a). RFC 3339's
// trimmed fractions sorted "Z" after digits, misordering timestamps under a
// microsecond apart. parseLayout reads both forms, so rows written before
// the change still parse.
const (
	timeLayout  = "2006-01-02T15:04:05.000000000Z07:00"
	parseLayout = time.RFC3339Nano
)

// Store is the SQLite implementation of store.Store[S, St] for one
// resource kind, fixed at construction (kind is a struct field, not a
// per-call parameter, because Get/Update/Delete in the store.Store
// interface don't take a kind argument). Every mutation (Create/Update/
// Delete) writes its audit_log row AND syncs the edges table inside the
// same transaction as the data change -- neither is an optional wrapper a
// caller could forget (constitution rule 8, resource-model.md's graph,
// specs/001-resource-model/plan.md). Cascade-delete of "owns" children
// may span multiple resource kinds (e.g. deleting an Organization cascades
// into Projects, Applications, ...), so it operates on raw table rows via
// core/graph.ResourceRef rather than this type's own S, St -- see
// cascadeDeleteChild below. After a successful commit, one event.Event is
// published per mutation if a Bus was set via SetBus -- publishing is
// deliberately outside the transaction (an event about a mutation nobody
// can prove committed yet is worse than a slightly-delayed one).
type Store[S, St any] struct {
	db        *sql.DB
	kind      resource.Kind
	bus       event.Bus                             // nil is valid: Publish becomes a no-op
	uniqueKey func(resource.Resource[S, St]) string // nil is valid: rows have no key
	// keyRequired refuses a row whose unique key is empty (SetKeyRequired).
	keyRequired bool
	// deleteGuard, when set, can refuse a delete (SetDeleteGuard).
	deleteGuard DeleteGuard
}

// DeleteGuard can refuse deleting a resource that something still uses
// where no edge shows it (spec 036: a package's users). It's given the
// delete's own transaction, the resource's ID and its spec as stored; an
// error wrapping store.ErrInUse answers 409. SQLite has one connection, so
// it must read through q, never the *sql.DB.
type DeleteGuard func(ctx context.Context, q graph.Queryer, id string, spec json.RawMessage) error

// SetDeleteGuard makes Delete run g on its target, in its transaction,
// before removing anything. Only the target: a guarded kind isn't removed
// by a cascade from an owner (a ProviderInstance has none). Each store
// that deletes the kind needs it, the approval executor's too.
func (s *Store[S, St]) SetDeleteGuard(g DeleteGuard) *Store[S, St] {
	s.deleteGuard = g
	return s
}

// NewStore returns a Store scoped to one resource kind, e.g.
// NewStore[resource.OrganizationSpec, resource.OrganizationStatus](db, resource.KindOrganization).
// No event.Bus is attached; call SetBus if you want mutation events.
func NewStore[S, St any](db *sql.DB, kind resource.Kind) *Store[S, St] {
	return &Store[S, St]{db: db, kind: kind}
}

// SetBus attaches an event.Bus so subsequent mutations publish to it.
// Returns s for chaining, e.g. NewStore[...](db, kind).SetBus(bus).
func (s *Store[S, St]) SetBus(bus event.Bus) *Store[S, St] {
	s.bus = bus
	return s
}

// SetUniqueKey makes Create give each new row key(spec) as its unique
// key, so a second row of this kind with the same key fails with
// store.ErrDuplicate ("" means no key). Update keeps a keyed row's key
// in step with its spec, refusing a change onto a key that's taken; a
// store of the same kind without a key function leaves keys as they
// are, so every store of a keyed kind can write it safely. A row
// left unkeyed (a duplicate a migration couldn't key) stays unkeyed
// while its key is taken, so its own writes still work; the first
// update after its key is free (a rename, or the other row removed)
// keys it. Returns s for chaining.
func (s *Store[S, St]) SetUniqueKey(key func(S) string) *Store[S, St] {
	s.uniqueKey = func(r resource.Resource[S, St]) string { return key(r.Spec) }
	return s
}

// SetResourceUniqueKey is SetUniqueKey for a key that needs the
// resource's metadata too, such as its name within its owner (a
// Component's name in its Application, bug #399).
func (s *Store[S, St]) SetResourceUniqueKey(key func(resource.Resource[S, St]) string) *Store[S, St] {
	s.uniqueKey = key
	return s
}

// SetKeyRequired makes Create and Update refuse a row whose unique key is
// empty, with resource.ErrValidation: for a kind found by its key (an
// invitation by its code's hash), where a row without one could never be
// found and would escape the key's uniqueness. Returns s for chaining.
func (s *Store[S, St]) SetKeyRequired() *Store[S, St] {
	s.keyRequired = true
	return s
}

// checkKey refuses r when its key is required and empty.
func (s *Store[S, St]) checkKey(r resource.Resource[S, St]) error {
	if s.keyRequired && !s.keyOf(r).Valid {
		return fmt.Errorf("%w: a %s needs its unique key", resource.ErrValidation, s.kind)
	}
	return nil
}

// keyOf is r's unique key, NULL without one.
func (s *Store[S, St]) keyOf(r resource.Resource[S, St]) sql.NullString {
	if s.uniqueKey == nil {
		return sql.NullString{}
	}
	k := s.uniqueKey(r)
	return sql.NullString{String: k, Valid: k != ""}
}

var _ store.Store[resource.OrganizationSpec, resource.OrganizationStatus] = (*Store[resource.OrganizationSpec, resource.OrganizationStatus])(nil)

func (s *Store[S, St]) Get(ctx context.Context, resourceID string) (resource.Resource[S, St], error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, labels, owner_refs, relationships, spec, status,
		       resource_version, created_at, updated_at
		FROM resources WHERE id = ? AND kind = ?`, resourceID, string(s.kind))
	return scanResource[S, St](row, s.kind)
}

// GetByKey finds the resource whose unique key (SetUniqueKey,
// SetResourceUniqueKey) is key, through the key's index; ErrNotFound when
// none has it.
func (s *Store[S, St]) GetByKey(ctx context.Context, key string) (resource.Resource[S, St], error) {
	return s.getByKey(ctx, s.db, key)
}

// GetByKeyIn is GetByKey inside a transaction DB.Atomically opened on
// this Store's database, so a read and the writes it decides commit
// together.
func (s *Store[S, St]) GetByKeyIn(ctx context.Context, t store.Tx, key string) (resource.Resource[S, St], error) {
	tx, err := sqliteTx(t, s.db)
	if err != nil {
		return resource.Resource[S, St]{}, err
	}
	return s.getByKey(ctx, tx.tx, key)
}

// rowQuerier is a *sql.DB or *sql.Tx, for a read that runs in either.
type rowQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (s *Store[S, St]) getByKey(ctx context.Context, q rowQuerier, key string) (resource.Resource[S, St], error) {
	if s.uniqueKey == nil || key == "" {
		return resource.Resource[S, St]{}, store.ErrNotFound
	}
	return scanResource[S, St](q.QueryRowContext(ctx, `
		SELECT id, name, labels, owner_refs, relationships, spec, status,
		       resource_version, created_at, updated_at
		FROM resources WHERE kind = ? AND unique_key = ?`, string(s.kind), key), s.kind)
}

// List always scopes to this Store's own constructor-bound kind;
// opts.Kind is part of the store.Store interface but unused here since a
// Store[S, St] is single-kind by construction (see the Store doc comment)
// -- it exists for a hypothetical cross-kind implementation, not this one.
func (s *Store[S, St]) List(ctx context.Context, opts store.ListOptions) ([]resource.Resource[S, St], error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, labels, owner_refs, relationships, spec, status,
		       resource_version, created_at, updated_at
		FROM resources WHERE kind = ? ORDER BY created_at`, string(s.kind))
	if err != nil {
		return nil, fmt.Errorf("sqlite: list %s: %w", s.kind, err)
	}
	defer rows.Close()

	var out []resource.Resource[S, St]
	for rows.Next() {
		r, err := scanResource[S, St](rows, s.kind)
		if err != nil {
			return nil, err
		}
		if !matchesListOptions(r.Metadata, opts) {
			continue
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: list %s: %w", s.kind, err)
	}
	return out, nil
}

// matchesListOptions applies OwnerID/Labels filtering in Go rather than
// SQL: the resources table stores these as JSON blobs
// (specs/001-resource-model/plan.md Risks: "SQL-level querying on spec/
// status fields is limited"), and at spec 001's target scale (10k
// resources, T016) in-process filtering after an indexed kind lookup is
// simpler and safer than depending on SQLite JSON1 function support.
func matchesListOptions(m resource.Metadata, opts store.ListOptions) bool {
	if opts.OwnerID != "" {
		found := false
		for _, ref := range m.OwnerRefs {
			if ref.ID == opts.OwnerID {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	for k, v := range opts.Labels {
		if m.Labels[k] != v {
			return false
		}
	}
	return true
}

func (s *Store[S, St]) Create(ctx context.Context, r resource.Resource[S, St]) (resource.Resource[S, St], error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return resource.Resource[S, St]{}, fmt.Errorf("sqlite: create %s: begin: %w", s.kind, err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful Commit

	r, e, err := s.createTx(ctx, tx, r)
	if err != nil {
		return resource.Resource[S, St]{}, err
	}
	if err := tx.Commit(); err != nil {
		return resource.Resource[S, St]{}, fmt.Errorf("sqlite: create %s %s: commit: %w", s.kind, r.Metadata.ID, err)
	}
	if s.bus != nil {
		s.bus.Publish(e)
	}
	return r, nil
}

// CreateIn is Create inside a transaction DB.Atomically opened on this
// Store's database (specs/027 plan decision 8). Its event is published
// when that transaction commits, not before.
func (s *Store[S, St]) CreateIn(ctx context.Context, t store.Tx, r resource.Resource[S, St]) (resource.Resource[S, St], error) {
	tx, err := sqliteTx(t, s.db)
	if err != nil {
		return resource.Resource[S, St]{}, err
	}
	r, e, err := s.createTx(ctx, tx.tx, r)
	if err != nil {
		return resource.Resource[S, St]{}, err
	}
	tx.pending = append(tx.pending, pendingEvent{bus: s.bus, e: e})
	return r, nil
}

var _ store.TxCreator[resource.OrganizationSpec, resource.OrganizationStatus] = (*Store[resource.OrganizationSpec, resource.OrganizationStatus])(nil)

// createTx is Create's body inside tx: the insert, the edges and the
// audit row. It returns the event to publish once tx commits.
func (s *Store[S, St]) createTx(ctx context.Context, tx *sql.Tx, r resource.Resource[S, St]) (resource.Resource[S, St], event.Event, error) {
	fail := func(err error) (resource.Resource[S, St], event.Event, error) {
		return resource.Resource[S, St]{}, event.Event{}, err
	}
	if r.Metadata.ID == "" {
		r.Metadata.ID = id.New()
	}
	r.Metadata.Kind = s.kind

	if err := resource.Validate(r.Metadata); err != nil {
		return fail(err)
	}
	if err := s.checkKey(r); err != nil {
		return fail(err)
	}

	now := time.Now().UTC()
	r.Metadata.CreatedAt = now
	r.Metadata.UpdatedAt = now
	r.Metadata.ResourceVersion = 1

	cols, err := marshalColumns(r)
	if err != nil {
		return fail(err)
	}

	key := s.keyOf(r)
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO resources
			(id, kind, name, labels, owner_refs, relationships, spec, status,
			 resource_version, created_at, updated_at, unique_key)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.Metadata.ID, string(s.kind), r.Metadata.Name,
		cols.labels, cols.ownerRefs, cols.relationships, cols.spec, cols.status,
		r.Metadata.ResourceVersion,
		now.Format(timeLayout), now.Format(timeLayout), key); err != nil {
		if duplicateKey(err) {
			return fail(store.ErrDuplicate)
		}
		return fail(fmt.Errorf("sqlite: create %s %s: %w", s.kind, r.Metadata.ID, err))
	}

	ref := graph.ResourceRef{Kind: s.kind, ID: r.Metadata.ID}
	if err := graph.SyncEdges(ctx, tx, ref, r.Metadata.OwnerRefs, r.Metadata.Relationships); err != nil {
		return fail(err)
	}
	if err := s.syncAccess(ctx, tx, r.Spec); err != nil {
		return fail(err)
	}

	afterJSON, err := json.Marshal(r)
	if err != nil {
		return fail(fmt.Errorf("sqlite: marshal audit after: %w", err))
	}
	actor := audit.ActorFrom(ctx)
	if err := writeAudit(ctx, tx, audit.Record{
		ID:             id.New(),
		Actor:          actor,
		Interface:      audit.InterfaceFrom(ctx),
		Kind:           string(s.kind),
		ResourceID:     r.Metadata.ID,
		Before:         nil, // nothing existed before a Create
		After:          afterJSON,
		At:             now,
		RequestID:      audit.RequestIDFrom(ctx),
		ActorSubject:   audit.SubjectFrom(ctx),
		ActorSponsor:   audit.SponsorFrom(ctx),
		Cause:          audit.CauseFrom(ctx),
		PolicyDecision: audit.PolicyDecisionFrom(ctx),
	}); err != nil {
		return fail(err)
	}
	return r, event.Event{Type: event.EventCreated, Kind: s.kind, ID: r.Metadata.ID, Actor: actor, At: now}, nil
}

func (s *Store[S, St]) Update(ctx context.Context, r resource.Resource[S, St]) (resource.Resource[S, St], error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return resource.Resource[S, St]{}, fmt.Errorf("sqlite: update %s %s: begin: %w", s.kind, r.Metadata.ID, err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful Commit

	after, e, err := s.updateTx(ctx, tx, r)
	if err != nil {
		return resource.Resource[S, St]{}, err
	}
	if err := tx.Commit(); err != nil {
		return resource.Resource[S, St]{}, fmt.Errorf("sqlite: update %s %s: commit: %w", s.kind, r.Metadata.ID, err)
	}
	if s.bus != nil {
		s.bus.Publish(e)
	}
	// Return the authoritative post-commit row (CreatedAt preserved,
	// incremented ResourceVersion, new UpdatedAt) rather than
	// reconstructing it from what the caller passed in.
	return after, nil
}

// UpdateIn is Update inside a transaction DB.Atomically opened on this
// Store's database (specs/030 plan decision 13). Its event is published
// when that transaction commits, not before.
func (s *Store[S, St]) UpdateIn(ctx context.Context, t store.Tx, r resource.Resource[S, St]) (resource.Resource[S, St], error) {
	tx, err := sqliteTx(t, s.db)
	if err != nil {
		return resource.Resource[S, St]{}, err
	}
	after, e, err := s.updateTx(ctx, tx.tx, r)
	if err != nil {
		return resource.Resource[S, St]{}, err
	}
	tx.pending = append(tx.pending, pendingEvent{bus: s.bus, e: e})
	return after, nil
}

var _ store.TxUpdater[resource.OrganizationSpec, resource.OrganizationStatus] = (*Store[resource.OrganizationSpec, resource.OrganizationStatus])(nil)

// updateTx is Update's body inside tx: the conditional write, the edges
// and the audit row. It returns the row as stored and the event to
// publish once tx commits.
func (s *Store[S, St]) updateTx(ctx context.Context, tx *sql.Tx, r resource.Resource[S, St]) (resource.Resource[S, St], event.Event, error) {
	fail := func(err error) (resource.Resource[S, St], event.Event, error) {
		return resource.Resource[S, St]{}, event.Event{}, err
	}
	if r.Metadata.ID == "" {
		return fail(fmt.Errorf("sqlite: update %s: Metadata.ID is required", s.kind))
	}
	r.Metadata.Kind = s.kind
	if err := resource.Validate(r.Metadata); err != nil {
		return fail(err)
	}
	if err := s.checkKey(r); err != nil {
		return fail(err)
	}

	cols, err := marshalColumns(r)
	if err != nil {
		return fail(err)
	}
	// Read the pre-update row inside the same transaction: it's both the
	// audit "before" snapshot and the existence check. SetMaxOpenConns(1)
	// (conn.go) means no other transaction can interleave between this
	// read and the write below, so this is race-safe despite being a
	// read-then-write rather than a single atomic statement.
	before, err := scanResource[S, St](tx.QueryRowContext(ctx, `
		SELECT id, name, labels, owner_refs, relationships, spec, status,
		       resource_version, created_at, updated_at
		FROM resources WHERE id = ? AND kind = ?`, r.Metadata.ID, string(s.kind)), s.kind)
	if err != nil {
		return fail(err) // ErrNotFound already wrapped by scanResource
	}
	beforeJSON, err := json.Marshal(before)
	if err != nil {
		return fail(fmt.Errorf("sqlite: marshal audit before: %w", err))
	}

	now := time.Now().UTC()
	key := s.keyOf(r)
	result, err := tx.ExecContext(ctx, `
		UPDATE resources
		SET name = ?, labels = ?, owner_refs = ?, relationships = ?,
		    spec = ?, status = ?, resource_version = resource_version + 1,
		    updated_at = ?,
		    unique_key = CASE
		        WHEN NOT ? THEN unique_key
		        WHEN unique_key IS NOT NULL THEN ?
		        WHEN ? IS NOT NULL AND NOT EXISTS (
		            SELECT 1 FROM resources o WHERE o.kind = ? AND o.unique_key = ?) THEN ?
		        ELSE NULL END
		WHERE id = ? AND kind = ? AND resource_version = ?`,
		r.Metadata.Name, cols.labels, cols.ownerRefs, cols.relationships, cols.spec, cols.status,
		now.Format(timeLayout), s.uniqueKey != nil, key, key, string(s.kind), key, key,
		r.Metadata.ID, string(s.kind), r.Metadata.ResourceVersion)
	if err != nil {
		if duplicateKey(err) {
			return fail(store.ErrDuplicate)
		}
		return fail(fmt.Errorf("sqlite: update %s %s: %w", s.kind, r.Metadata.ID, err))
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fail(fmt.Errorf("sqlite: update %s %s: %w", s.kind, r.Metadata.ID, err))
	}
	if affected == 0 {
		// The before-select above already proved the row exists, so zero
		// rows affected here specifically means a stale ResourceVersion.
		return fail(store.ErrConflict)
	}

	ref := graph.ResourceRef{Kind: s.kind, ID: r.Metadata.ID}
	if err := graph.SyncEdges(ctx, tx, ref, r.Metadata.OwnerRefs, r.Metadata.Relationships); err != nil {
		return fail(err)
	}
	if err := s.syncAccess(ctx, tx, before.Spec, r.Spec); err != nil {
		return fail(err)
	}

	after, err := scanResource[S, St](tx.QueryRowContext(ctx, `
		SELECT id, name, labels, owner_refs, relationships, spec, status,
		       resource_version, created_at, updated_at
		FROM resources WHERE id = ? AND kind = ?`, r.Metadata.ID, string(s.kind)), s.kind)
	if err != nil {
		return fail(err)
	}
	afterJSON, err := json.Marshal(after)
	if err != nil {
		return fail(fmt.Errorf("sqlite: marshal audit after: %w", err))
	}

	actor := audit.ActorFrom(ctx)
	if err := writeAudit(ctx, tx, audit.Record{
		ID:             id.New(),
		Actor:          actor,
		Interface:      audit.InterfaceFrom(ctx),
		Kind:           string(s.kind),
		ResourceID:     r.Metadata.ID,
		Before:         beforeJSON,
		After:          afterJSON,
		At:             now,
		RequestID:      audit.RequestIDFrom(ctx),
		ActorSubject:   audit.SubjectFrom(ctx),
		ActorSponsor:   audit.SponsorFrom(ctx),
		Cause:          audit.CauseFrom(ctx),
		PolicyDecision: audit.PolicyDecisionFrom(ctx),
	}); err != nil {
		return fail(err)
	}
	return after, event.Event{Type: event.EventUpdated, Kind: s.kind, ID: r.Metadata.ID, Actor: actor, At: now}, nil
}

// Delete removes a resource by id+kind. If it has "owns" children
// (docs/architecture/resource-model.md "Relationships"), cascade=false
// rejects with store.ErrHasChildren; cascade=true deletes every child
// first (post-order, deepest first), each with its own audit record,
// entirely within this one transaction. The role assignments scoped to
// anything it removes go too, each audited (bug #549).
//
// The context must carry an approval for exactly this delete
// (store.WithApproval); without one Delete returns store.ErrNoApproval.
// Before removing anything it checks the target, and what a cascade would
// remove, against what the approval reviewed (store.ErrStale). The
// Approval is then recorded as Executed, listing every removed row, in
// this same transaction (approval.go).
func (s *Store[S, St]) Delete(ctx context.Context, resourceID string, cascade bool) error {
	intent, ok := store.ApprovalFrom(ctx)
	if !ok {
		return store.ErrNoApproval
	}
	if err := checkIntent(intent, s.kind, resourceID, cascade); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sqlite: delete %s %s: begin: %w", s.kind, resourceID, err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful Commit

	before, err := scanResource[S, St](tx.QueryRowContext(ctx, `
		SELECT id, name, labels, owner_refs, relationships, spec, status,
		       resource_version, created_at, updated_at
		FROM resources WHERE id = ? AND kind = ?`, resourceID, string(s.kind)), s.kind)
	if err != nil {
		return err // ErrNotFound already wrapped by scanResource
	}
	beforeJSON, err := json.Marshal(before)
	if err != nil {
		return fmt.Errorf("sqlite: marshal audit before: %w", err)
	}

	ref := graph.ResourceRef{Kind: s.kind, ID: resourceID}
	// Only the target: a cascade from its owner removes it.
	if k, ok := any(before.Spec).(resource.OwnerKept); ok {
		if why := k.KeptByOwner(); why != "" {
			return fmt.Errorf("%w: %s %s: %s", store.ErrInUse, s.kind, before.Metadata.Name, why)
		}
	}
	if s.deleteGuard != nil {
		spec, err := json.Marshal(before.Spec)
		if err != nil {
			return fmt.Errorf("sqlite: delete %s %s: marshal spec: %w", s.kind, resourceID, err)
		}
		if err := s.deleteGuard(ctx, tx, resourceID, spec); err != nil {
			return err
		}
	}
	if err := checkReviewed(ctx, tx, intent, ref, before.Metadata.ResourceVersion); err != nil {
		return err
	}
	// The owners, read before the edges go: reading the Approval later is
	// decided at the nearest one that still exists.
	owners, err := graph.Ancestors(ctx, tx, ref)
	if err != nil {
		return err
	}
	children, err := graph.CascadeChildren(ctx, tx, ref)
	if err != nil {
		return err
	}
	if len(children) > 0 && !cascade {
		return store.ErrHasChildren
	}
	if err := checkNotInUse(ctx, tx, ref, len(children) > 0); err != nil {
		return err
	}
	actor := audit.ActorFrom(ctx)
	var cascaded []removedRow
	if len(children) > 0 {
		visited := map[graph.ResourceRef]bool{ref: false} // the target: on the way down
		for _, child := range children {
			if err := cascadeDeleteChild(ctx, tx, child, actor, visited, &cascaded); err != nil {
				return err
			}
		}
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM resources WHERE id = ? AND kind = ?`, resourceID, string(s.kind)); err != nil {
		return fmt.Errorf("sqlite: delete %s %s: %w", s.kind, resourceID, err)
	}
	if err := graph.DeleteEdgesFor(ctx, tx, ref); err != nil {
		return err
	}
	if err := s.syncAccess(ctx, tx, before.Spec); err != nil {
		return err
	}

	now := time.Now().UTC()
	if err := writeAudit(ctx, tx, audit.Record{
		ID:             id.New(),
		Actor:          actor,
		Interface:      audit.InterfaceFrom(ctx),
		Kind:           string(s.kind),
		ResourceID:     resourceID,
		Before:         beforeJSON,
		After:          nil, // nothing exists after a Delete
		At:             now,
		RequestID:      audit.RequestIDFrom(ctx),
		ActorSubject:   audit.SubjectFrom(ctx),
		ActorSponsor:   audit.SponsorFrom(ctx),
		Cause:          audit.CauseFrom(ctx),
		PolicyDecision: audit.PolicyDecisionFrom(ctx),
	}); err != nil {
		return err
	}

	targetSpec, err := json.Marshal(before.Spec)
	if err != nil {
		return fmt.Errorf("sqlite: marshal deleted spec: %w", err)
	}
	removed := append([]removedRow{{ref: ref, name: before.Metadata.Name, spec: targetSpec, principal: heldPrincipal(beforeJSON)}}, cascaded...)
	if err := supersedeUndeployed(ctx, tx, removed, now); err != nil {
		return err
	}
	// The role assignments at anything removed go with it (bug #549), as
	// in Azure: no permission of their own, and not in the reviewed blast
	// radius (checkReviewed), so a new one can't make the delete stale.
	// The Approval lists them after the resources.
	scopes := make([]graph.ResourceRef, 0, len(removed))
	for _, r := range removed {
		scopes = append(scopes, r.ref)
	}
	atScope, err := assignmentsAt(ctx, tx, scopes)
	if err != nil {
		return err
	}
	unassigned, assignmentEvents, err := removeAssignments(ctx, tx, atScope, nil, now)
	if err != nil {
		return err
	}
	removed = append(removed, unassigned...)
	approvalEvent, err := recordApproval(ctx, tx, intent, before.Metadata, owners, removed, now)
	if err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("sqlite: delete %s %s: commit: %w", s.kind, resourceID, err)
	}
	for _, child := range cascaded {
		s.publishKind(event.EventDeleted, child.ref.Kind, child.ref.ID, actor, now)
	}
	s.publish(event.EventDeleted, resourceID, actor, now)
	for _, e := range assignmentEvents {
		s.publishKind(e.Type, e.Kind, e.ID, e.Actor, now)
	}
	s.publishKind(approvalEvent.Type, approvalEvent.Kind, approvalEvent.ID, approvalEvent.Actor, now)
	return nil
}

// syncAccess keeps the "has-access-to" edges of each workload principal a
// role assignment write names (spec 036 plan decision 9), in the write's
// transaction: specs are the assignment before and after. Other kinds
// have none.
func (s *Store[S, St]) syncAccess(ctx context.Context, tx *sql.Tx, specs ...S) error {
	if s.kind != resource.KindRoleAssignment {
		return nil
	}
	var done []string
	for _, sp := range specs {
		a, ok := any(sp).(resource.RoleAssignmentSpec)
		if !ok || a.Principal.Type != resource.PrincipalWorkload || slices.Contains(done, a.Principal.ID) {
			continue
		}
		done = append(done, a.Principal.ID)
		if err := syncWorkloadAccess(ctx, tx, a.Principal.ID); err != nil {
			return err
		}
	}
	return nil
}

// supersedeUndeployed marks the open delivery records of every Deployment
// a delete removed, the target or cascaded, superseded by an undeploy
// (specs/030 plan decision 13), in the delete's transaction: an undeploy
// through any owner's cascade is still one.
func supersedeUndeployed(ctx context.Context, tx *sql.Tx, removed []removedRow, at time.Time) error {
	for _, r := range removed {
		if r.ref.Kind != resource.KindDeployment {
			continue
		}
		if _, err := supersede(ctx, tx, r.ref.ID, at, delivery.CauseUndeploy); err != nil {
			return err
		}
	}
	return nil
}

// checkNotInUse refuses a delete that would remove a resource of a kind
// that refuses deletion while used (resource.RefusesDeleteWhileUsed)
// while something the delete doesn't also remove depends on it. With
// cascade, everything ref owns is checked too.
func checkNotInUse(ctx context.Context, tx *sql.Tx, ref graph.ResourceRef, cascade bool) error {
	removed := []graph.ResourceRef{ref}
	if cascade {
		desc, err := graph.Descendants(ctx, tx, ref)
		if err != nil {
			return err
		}
		removed = append(removed, desc...)
	}
	gone := make(map[graph.ResourceRef]bool, len(removed))
	for _, r := range removed {
		gone[r] = true
	}
	for _, r := range removed {
		if !resource.RefusesDeleteWhileUsed(r.Kind) {
			continue
		}
		users, err := graph.Dependents(ctx, tx, r)
		if err != nil {
			return err
		}
		for _, u := range users {
			if gone[u] {
				continue
			}
			var name string
			if err := tx.QueryRowContext(ctx, `SELECT name FROM resources WHERE id = ? AND kind = ?`, u.ID, string(u.Kind)).Scan(&name); err != nil {
				name = u.ID
			}
			return fmt.Errorf("%w: %s %s is used by %s %s; remove that use first", store.ErrInUse, r.Kind, r.ID, u.Kind, name)
		}
	}
	return nil
}

// cascadeDeleteChild recursively deletes ref and everything it
// transitively owns, post-order (grandchildren before children before
// ref), each deletion writing its own audit record and appending to
// *deleted (with its name and spec, for the Approval's blast radius) so
// the caller can publish an event per cascaded resource after
// the whole transaction commits (events are never published mid-
// transaction -- see the Store doc comment). Kind-agnostic because a
// cascade can span multiple resource kinds (an Organization's children
// are Projects, whose children are Applications, ...) that this Store's
// own S, St type parameters can't represent.
//
// visited guards against a cyclic owns-graph (nothing in resource.Validate
// currently rejects one) causing unbounded recursion -- a malformed
// OwnerRefs cycle is rejected with an error instead of a stack overflow.
func cascadeDeleteChild(ctx context.Context, tx *sql.Tx, ref graph.ResourceRef, actor string, visited map[graph.ResourceRef]bool, deleted *[]removedRow) error {
	// visited[ref] is false while ref is on the way down and true once
	// it's deleted.
	if done, seen := visited[ref]; seen {
		// Reached a second way and already gone (a Deployment is under its
		// Environment and goes with its Component, so a Project's cascade
		// meets it twice): nothing to do. Still on the way down: a cycle.
		if done {
			return nil
		}
		return fmt.Errorf("sqlite: cascade delete: cycle detected in owns-graph at %s %s", ref.Kind, ref.ID)
	}
	visited[ref] = false

	children, err := graph.CascadeChildren(ctx, tx, ref)
	if err != nil {
		return err
	}
	for _, child := range children {
		if err := cascadeDeleteChild(ctx, tx, child, actor, visited, deleted); err != nil {
			return err
		}
	}

	beforeJSON, name, spec, err := rawSnapshot(ctx, tx, ref)
	if err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM resources WHERE id = ? AND kind = ?`, ref.ID, string(ref.Kind)); err != nil {
		return fmt.Errorf("sqlite: cascade delete %s %s: %w", ref.Kind, ref.ID, err)
	}
	if err := graph.DeleteEdgesFor(ctx, tx, ref); err != nil {
		return err
	}
	*deleted = append(*deleted, removedRow{ref: ref, name: name, spec: spec, principal: heldPrincipal(beforeJSON)})
	visited[ref] = true

	return writeAudit(ctx, tx, audit.Record{
		ID:             id.New(),
		Actor:          actor,
		Interface:      audit.InterfaceFrom(ctx),
		Kind:           string(ref.Kind),
		ResourceID:     ref.ID,
		Before:         beforeJSON,
		After:          nil,
		At:             time.Now().UTC(),
		RequestID:      audit.RequestIDFrom(ctx),
		ActorSubject:   audit.SubjectFrom(ctx),
		ActorSponsor:   audit.SponsorFrom(ctx),
		Cause:          audit.CauseFrom(ctx),
		PolicyDecision: audit.PolicyDecisionFrom(ctx),
	})
}

// rawSnapshot marshals a resources row into an audit "before"
// snapshot without needing the row's Spec/Status Go types -- Spec/Status
// are re-wrapped verbatim via json.RawMessage (their shape is unknown
// here, that's the whole point), but Labels/OwnerRefs/Relationships are
// unmarshaled into their real typed values (map/slice), not RawMessage --
// wrapping raw DB column text (which is the literal 4-byte string "null"
// for an empty map/slice) defeats omitempty, since RawMessage("null") has
// len()==4 and never counts as empty. Matches what scanResource already
// does for exactly this reason (needed by cascadeDeleteChild, which
// encounters kinds this Store[S, St] instance was never constructed for).
//
// Shape and key casing deliberately mirror resource.Resource[S, St]'s own
// marshaled form ({"metadata": {...}, "spec": ..., "status": ...},
// lowerCamelCase per core/resource's json tags, T005-T010) -- a cascaded
// child's audit snapshot must look like any other resource's, not a
// different ad hoc shape, or the audit trail would be inconsistent
// depending on whether a deletion happened to cascade (constitution
// rule 8: audit records' "what" should be uniform).
//
// It also returns the row's name and spec, which an Approval's blast
// radius records.
func rawSnapshot(ctx context.Context, tx *sql.Tx, ref graph.ResourceRef) (json.RawMessage, string, json.RawMessage, error) {
	var snap struct {
		Metadata struct {
			ID              string                  `json:"id"`
			Name            string                  `json:"name"`
			Kind            string                  `json:"kind"`
			Labels          map[string]string       `json:"labels,omitempty"`
			OwnerRefs       []resource.OwnerRef     `json:"ownerRefs,omitempty"`
			Relationships   []resource.Relationship `json:"relationships,omitempty"`
			CreatedAt       string                  `json:"createdAt"`
			UpdatedAt       string                  `json:"updatedAt"`
			ResourceVersion int64                   `json:"resourceVersion"`
		} `json:"metadata"`
		Spec   json.RawMessage `json:"spec"`
		Status json.RawMessage `json:"status"`
	}
	snap.Metadata.Kind = string(ref.Kind)

	var labelsJSON, ownerRefsJSON, relationshipsJSON, spec, status string
	err := tx.QueryRowContext(ctx, `
		SELECT id, name, labels, owner_refs, relationships, spec, status,
		       resource_version, created_at, updated_at
		FROM resources WHERE id = ? AND kind = ?`, ref.ID, string(ref.Kind),
	).Scan(&snap.Metadata.ID, &snap.Metadata.Name, &labelsJSON, &ownerRefsJSON, &relationshipsJSON, &spec, &status,
		&snap.Metadata.ResourceVersion, &snap.Metadata.CreatedAt, &snap.Metadata.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", nil, store.ErrNotFound
	}
	if err != nil {
		return nil, "", nil, fmt.Errorf("sqlite: raw snapshot %s %s: %w", ref.Kind, ref.ID, err)
	}
	if err := json.Unmarshal([]byte(labelsJSON), &snap.Metadata.Labels); err != nil {
		return nil, "", nil, fmt.Errorf("sqlite: unmarshal raw snapshot labels: %w", err)
	}
	if err := json.Unmarshal([]byte(ownerRefsJSON), &snap.Metadata.OwnerRefs); err != nil {
		return nil, "", nil, fmt.Errorf("sqlite: unmarshal raw snapshot owner_refs: %w", err)
	}
	if err := json.Unmarshal([]byte(relationshipsJSON), &snap.Metadata.Relationships); err != nil {
		return nil, "", nil, fmt.Errorf("sqlite: unmarshal raw snapshot relationships: %w", err)
	}
	snap.Spec = json.RawMessage(spec)
	snap.Status = json.RawMessage(status)

	out, err := json.Marshal(snap)
	if err != nil {
		return nil, "", nil, fmt.Errorf("sqlite: marshal raw snapshot %s %s: %w", ref.Kind, ref.ID, err)
	}
	return out, snap.Metadata.Name, snap.Spec, nil
}

// publish sends an event.Event for this Store's own kind to s.bus, if one
// is set (SetBus) -- a no-op otherwise. Always called after tx.Commit()
// has already succeeded, never before (see the Store doc comment).
func (s *Store[S, St]) publish(eventType event.EventType, resourceID, actor string, at time.Time) {
	s.publishKind(eventType, s.kind, resourceID, actor, at)
}

// publishKind is like publish but for an arbitrary kind -- used for
// cascade-deleted children, which may be a different kind than this
// Store was constructed for.
func (s *Store[S, St]) publishKind(eventType event.EventType, kind resource.Kind, resourceID, actor string, at time.Time) {
	if s.bus == nil {
		return
	}
	s.bus.Publish(event.Event{Type: eventType, Kind: kind, ID: resourceID, Actor: actor, At: at})
}

// RecordDenied writes the audit row for a refused mutation (spec 017 plan.md
// decision 8): who tried to change what, through which interface and
// request, and the decision that refused it. There is no before or after,
// since nothing changed.
func RecordDenied(ctx context.Context, db *sql.DB, kind resource.Kind, resourceID, decision string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sqlite: record denied mutation: %w", err)
	}
	defer tx.Rollback()
	rec := audit.Record{
		ID:             id.New(),
		Actor:          audit.ActorFrom(ctx),
		Interface:      audit.InterfaceFrom(ctx),
		Kind:           string(kind),
		ResourceID:     resourceID,
		At:             time.Now().UTC(),
		PolicyDecision: &decision,
		RequestID:      audit.RequestIDFrom(ctx),
		ActorSubject:   audit.SubjectFrom(ctx),
		ActorSponsor:   audit.SponsorFrom(ctx),
		Cause:          audit.CauseFrom(ctx),
	}
	// The decision may name no action ("paused"): the request then says it.
	if rec.Classify(); rec.Verb == audit.VerbAction {
		if v := audit.RequestVerbFrom(ctx); v != "" {
			rec.Verb = v
		}
	}
	if err := writeAudit(ctx, tx, rec); err != nil {
		return err
	}
	return tx.Commit()
}

// RecordRead writes the audit row for a read that leaves one: a Secret's
// value (spec 035). It says who read what, never what the answer held, and
// changes nothing else, so the resource's version stays as it is.
func RecordRead(ctx context.Context, db *sql.DB, kind resource.Kind, resourceID string) error {
	if kind == "" || resourceID == "" {
		return errors.New("sqlite: a read's audit row needs a kind and a resource ID")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sqlite: record a read: %w", err)
	}
	defer tx.Rollback()
	if err := writeAudit(ctx, tx, audit.Record{
		ID: id.New(), Actor: audit.ActorFrom(ctx), Interface: audit.InterfaceFrom(ctx),
		Kind: string(kind), ResourceID: resourceID, At: time.Now().UTC(),
		Verb: audit.VerbRead, Result: audit.ResultDone,
		PolicyDecision: audit.PolicyDecisionFrom(ctx), RequestID: audit.RequestIDFrom(ctx),
		ActorSubject: audit.SubjectFrom(ctx), ActorSponsor: audit.SponsorFrom(ctx), Cause: audit.CauseFrom(ctx),
	}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("sqlite: record a read: %w", err)
	}
	return nil
}

// writeAudit inserts one audit_log row as part of tx -- always called
// inside the same transaction as the data mutation it records, never
// after a separate Commit (constitution rule 8).
func writeAudit(ctx context.Context, tx *sql.Tx, rec audit.Record) error {
	var policyDecision any
	if rec.PolicyDecision != nil {
		policyDecision = *rec.PolicyDecision
	}
	rec.Classify()
	places, err := newScopeResolver(tx).placesOf(ctx, rec)
	if err != nil {
		return fmt.Errorf("sqlite: write audit record: %w", err)
	}
	path, err := places.pathJSON()
	if err != nil {
		return fmt.Errorf("sqlite: write audit record: %w", err)
	}
	at := rec.At.Format(timeLayout)
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO audit_log (id, actor, interface, kind, resource_id, before, after, at, policy_decision, request_id, actor_subject, actor_sponsor, cause,
			verb, result, actor_type, status_only, owner_path)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.ID, rec.Actor, rec.Interface, rec.Kind, rec.ResourceID,
		nullableJSON(rec.Before), nullableJSON(rec.After), at, policyDecision,
		nullableString(rec.RequestID), nullableString(rec.ActorSubject), nullableString(rec.ActorSponsor), nullableString(rec.Cause),
		string(rec.Verb), string(rec.Result), string(rec.ActorType), rec.StatusOnly, path); err != nil {
		return fmt.Errorf("sqlite: write audit record: %w", err)
	}
	return linkScopes(ctx, tx, rec, at, places.scopes)
}

func nullableJSON(b json.RawMessage) any {
	if b == nil {
		return nil
	}
	return string(b)
}

// nullableString maps an empty string to SQL NULL -- used for RequestID,
// which is empty for any mutation not made through an HTTP request
// (audit.RequestIDFrom's documented zero value).
func nullableString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

type marshaledColumns struct {
	labels, ownerRefs, relationships, spec, status string
}

func marshalColumns[S, St any](r resource.Resource[S, St]) (marshaledColumns, error) {
	labels, err := json.Marshal(r.Metadata.Labels)
	if err != nil {
		return marshaledColumns{}, fmt.Errorf("sqlite: marshal labels: %w", err)
	}
	ownerRefs, err := json.Marshal(r.Metadata.OwnerRefs)
	if err != nil {
		return marshaledColumns{}, fmt.Errorf("sqlite: marshal owner_refs: %w", err)
	}
	relationships, err := json.Marshal(r.Metadata.Relationships)
	if err != nil {
		return marshaledColumns{}, fmt.Errorf("sqlite: marshal relationships: %w", err)
	}
	spec, err := json.Marshal(r.Spec)
	if err != nil {
		return marshaledColumns{}, fmt.Errorf("sqlite: marshal spec: %w", err)
	}
	status, err := json.Marshal(r.Status)
	if err != nil {
		return marshaledColumns{}, fmt.Errorf("sqlite: marshal status: %w", err)
	}
	return marshaledColumns{
		labels:        string(labels),
		ownerRefs:     string(ownerRefs),
		relationships: string(relationships),
		spec:          string(spec),
		status:        string(status),
	}, nil
}

// rowScanner is satisfied by both *sql.Row (Get) and *sql.Rows (List).
type rowScanner interface {
	Scan(dest ...any) error
}

func scanResource[S, St any](row rowScanner, kind resource.Kind) (resource.Resource[S, St], error) {
	var (
		out                                          resource.Resource[S, St]
		labelsJSON, ownerRefsJSON, relationshipsJSON string
		specJSON, statusJSON                         string
		createdAtStr, updatedAtStr                   string
	)
	err := row.Scan(&out.Metadata.ID, &out.Metadata.Name,
		&labelsJSON, &ownerRefsJSON, &relationshipsJSON, &specJSON, &statusJSON,
		&out.Metadata.ResourceVersion, &createdAtStr, &updatedAtStr)
	if errors.Is(err, sql.ErrNoRows) {
		return resource.Resource[S, St]{}, store.ErrNotFound
	}
	if err != nil {
		return resource.Resource[S, St]{}, fmt.Errorf("sqlite: scan %s: %w", kind, err)
	}

	out.Metadata.Kind = kind
	if err := json.Unmarshal([]byte(labelsJSON), &out.Metadata.Labels); err != nil {
		return resource.Resource[S, St]{}, fmt.Errorf("sqlite: unmarshal labels: %w", err)
	}
	if err := json.Unmarshal([]byte(ownerRefsJSON), &out.Metadata.OwnerRefs); err != nil {
		return resource.Resource[S, St]{}, fmt.Errorf("sqlite: unmarshal owner_refs: %w", err)
	}
	if err := json.Unmarshal([]byte(relationshipsJSON), &out.Metadata.Relationships); err != nil {
		return resource.Resource[S, St]{}, fmt.Errorf("sqlite: unmarshal relationships: %w", err)
	}
	if err := json.Unmarshal([]byte(specJSON), &out.Spec); err != nil {
		return resource.Resource[S, St]{}, fmt.Errorf("sqlite: unmarshal spec: %w", err)
	}
	if err := json.Unmarshal([]byte(statusJSON), &out.Status); err != nil {
		return resource.Resource[S, St]{}, fmt.Errorf("sqlite: unmarshal status: %w", err)
	}

	out.Metadata.CreatedAt, err = time.Parse(parseLayout, createdAtStr)
	if err != nil {
		return resource.Resource[S, St]{}, fmt.Errorf("sqlite: parse created_at: %w", err)
	}
	out.Metadata.UpdatedAt, err = time.Parse(parseLayout, updatedAtStr)
	if err != nil {
		return resource.Resource[S, St]{}, fmt.Errorf("sqlite: parse updated_at: %w", err)
	}
	return out, nil
}

// duplicateKey reports whether err is the unique-key index refusing a row
// (not some other constraint, such as a reused ID).
func duplicateKey(err error) bool {
	var e *sqlite.Error
	return errors.As(err, &e) && e.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE &&
		strings.Contains(e.Error(), "unique_key")
}
