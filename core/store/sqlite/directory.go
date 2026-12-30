package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// DirectoryRecords keeps what Serendip records of the people and groups its
// identity provider holds (ADR 0037): each change before and after it's made,
// their removal, and who may still hold a password link.
type DirectoryRecords struct {
	db  *sql.DB
	bus event.Bus
}

// NewDirectoryRecords returns the records in db. bus may be nil.
func NewDirectoryRecords(db *sql.DB, bus event.Bus) *DirectoryRecords {
	return &DirectoryRecords{db: db, bus: bus}
}

// ChangeState is how far a change at the identity provider got.
type ChangeState string

const (
	ChangeStarted ChangeState = "started"
	ChangeDone    ChangeState = "done"
	// ChangeFailed also covers one that may have been made: the provider's
	// answer didn't come.
	ChangeFailed ChangeState = "failed"
)

// DirectoryChange is a change to a person, group or membership.
type DirectoryChange struct {
	Kind resource.Kind
	// ID is empty for one that's still to be made.
	ID, Name string
	// What is the change, in one word.
	What string
	// Verb is the entry's once it's done; an attempt's is always an action.
	Verb audit.Verb
	// Spec is a PersonEntry, GroupEntry or MembershipEntry. Before is what
	// it was, if the change replaces one.
	Spec, Before any
}

// directoryNote is an audit row's before or after. It never has room for a
// password, a link or a token.
type directoryNote struct {
	Metadata resource.Metadata `json:"metadata"`
	Spec     any               `json:"spec"`
	Change   *directoryStep    `json:"change,omitempty"`
}

type directoryStep struct {
	What  string      `json:"what"`
	State ChangeState `json:"state"`
}

// directoryMeta has a membership owned by its group and its person, so that
// its entries are in the activity of both.
func directoryMeta(kind resource.Kind, id, name string, spec any) resource.Metadata {
	m := resource.Metadata{Kind: kind, ID: id, Name: name}
	if s, ok := spec.(resource.MembershipEntry); ok {
		m.OwnerRefs = []resource.OwnerRef{{Kind: resource.KindGroup, ID: s.Group}, {Kind: resource.KindPerson, ID: s.Person}}
	}
	return m
}

// Record writes one entry about c. Whoever makes a change records that it
// started first, and doesn't make it when this fails.
func (d *DirectoryRecords) Record(ctx context.Context, c DirectoryChange, state ChangeState) error {
	fail := func(err error) error { return fmt.Errorf("sqlite: record a change to a %s: %w", c.Kind, err) }
	rec := auditOf(ctx, c.Kind, c.ID)
	rec.Verb = audit.VerbAction
	var err error
	if state == ChangeDone && c.Verb != "" {
		rec.Verb = c.Verb
	}
	if rec.After, err = json.Marshal(directoryNote{directoryMeta(c.Kind, c.ID, c.Name, c.Spec), c.Spec, &directoryStep{c.What, state}}); err != nil {
		return fail(err)
	}
	if c.Before != nil && state == ChangeDone {
		if rec.Before, err = json.Marshal(directoryNote{Metadata: directoryMeta(c.Kind, c.ID, c.Name, c.Before), Spec: c.Before}); err != nil {
			return fail(err)
		}
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fail(err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	if err := writeAudit(ctx, tx, rec); err != nil {
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}
	return nil
}

func auditOf(ctx context.Context, kind resource.Kind, resourceID string) audit.Record {
	return audit.Record{
		ID: id.New(), Actor: audit.ActorFrom(ctx), Interface: audit.InterfaceFrom(ctx), Kind: string(kind), ResourceID: resourceID, At: time.Now().UTC(),
		PolicyDecision: audit.PolicyDecisionFrom(ctx), RequestID: audit.RequestIDFrom(ctx),
		ActorSubject: audit.SubjectFrom(ctx), ActorSponsor: audit.SponsorFrom(ctx), Cause: audit.CauseFrom(ctx),
	}
}

// RemoveIn records, in t, that a person, group or membership is removed: its
// Approval (the context's, which must name exactly this), the end of the role
// assignments a person or group had, and an entry. The approval reconciler
// then removes it at the identity provider, as the Approval's clean-up.
func (d *DirectoryRecords) RemoveIn(ctx context.Context, t store.Tx, kind resource.Kind, entryID, name string, spec any) error {
	tx, err := sqliteTx(t, d.db)
	if err != nil {
		return err
	}
	in, ok := store.ApprovalFrom(ctx)
	if !ok {
		return store.ErrNoApproval
	}
	if err := checkIntent(in, kind, entryID, false); err != nil {
		return err
	}
	now := time.Now().UTC()
	meta := directoryMeta(kind, entryID, name, spec)
	removed := []removedRow{{ref: graph.ResourceRef{Kind: kind, ID: entryID}, name: name}}
	var events []event.Event
	principal := map[resource.Kind]resource.PrincipalType{resource.KindPerson: resource.PrincipalPerson, resource.KindGroup: resource.PrincipalGroup}
	switch pt, ok := principal[kind]; {
	case ok:
		found, err := selectAssignments(ctx, tx.tx, `json_extract(spec, '$.principal.type') = ? AND json_extract(spec, '$.principal.id') = ?`, string(pt), entryID)
		if err != nil {
			return err
		}
		rows, evs, err := removeAssignments(ctx, tx.tx, found, nil, now)
		if err != nil {
			return err
		}
		removed, events = append(removed, rows...), evs
	case kind != resource.KindGroupMembership:
		return fmt.Errorf("sqlite: a %s isn't in the identity provider", kind)
	}
	if kind == resource.KindPerson {
		if _, err := tx.tx.ExecContext(ctx, `DELETE FROM password_links WHERE person = ?`, entryID); err != nil {
			return fmt.Errorf("sqlite: forget a password link: %w", err)
		}
	}
	rec := auditOf(ctx, kind, entryID)
	rec.Verb, rec.At = audit.VerbDelete, now
	if rec.Before, err = json.Marshal(directoryNote{Metadata: meta, Spec: spec}); err != nil {
		return fmt.Errorf("sqlite: record a removal: %w", err)
	}
	if err := writeAudit(ctx, tx.tx, rec); err != nil {
		return err
	}
	ev, err := recordApproval(ctx, tx.tx, in, meta, nil, removed, now)
	if err != nil {
		return err
	}
	for _, e := range append(events, ev) {
		tx.pending = append(tx.pending, pendingEvent{bus: d.bus, e: e})
	}
	return nil
}

// Removing are the people, groups and memberships whose removal is recorded
// and not yet made at the identity provider.
func (d *DirectoryRecords) Removing(ctx context.Context) (map[resource.Scope]bool, error) {
	open, err := ListApprovals(ctx, d.db, ApprovalQuery{Unsettled: true, Phase: resource.ApprovalExecuted})
	if err != nil {
		return nil, err
	}
	out := map[resource.Scope]bool{}
	for _, a := range open {
		for _, ref := range a.Status.BlastRadius {
			switch ref.Kind {
			case resource.KindPerson, resource.KindGroup, resource.KindGroupMembership:
				if !ref.CleanedUp {
					out[ref.Scope()] = true
				}
			}
		}
	}
	return out, nil
}

// PasswordLinkMade notes that the person may hold a link until expires. It's
// written before the link is made.
func (d *DirectoryRecords) PasswordLinkMade(ctx context.Context, person string, expires time.Time) error {
	if _, err := d.db.ExecContext(ctx, `INSERT INTO password_links (person, expires_at) VALUES (?, ?)
		ON CONFLICT (person) DO UPDATE SET expires_at = excluded.expires_at`, person, expires.UTC().Format(timeLayout)); err != nil {
		return fmt.Errorf("sqlite: note a password link: %w", err)
	}
	return nil
}

// PasswordLinkGone notes that no link of the person's works any more.
func (d *DirectoryRecords) PasswordLinkGone(ctx context.Context, person string) error {
	if _, err := d.db.ExecContext(ctx, `DELETE FROM password_links WHERE person = ?`, person); err != nil {
		return fmt.Errorf("sqlite: forget a password link: %w", err)
	}
	return nil
}

// PasswordLinks are the people who may hold a link that works at now, and
// until when. Serendip isn't told when one is used, so theirs may have been.
func (d *DirectoryRecords) PasswordLinks(ctx context.Context, now time.Time) (map[string]time.Time, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT person, expires_at FROM password_links WHERE expires_at > ?`, now.UTC().Format(timeLayout))
	if err != nil {
		return nil, fmt.Errorf("sqlite: read password links: %w", err)
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var p, expires string
		if err := rows.Scan(&p, &expires); err != nil {
			return nil, fmt.Errorf("sqlite: read password links: %w", err)
		}
		if out[p], err = time.Parse(timeLayout, expires); err != nil {
			return nil, fmt.Errorf("sqlite: read password links: %w", err)
		}
	}
	return out, rows.Err()
}
