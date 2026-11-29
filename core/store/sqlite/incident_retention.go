package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// PurgeClosedIncidents removes up to limit Incidents closed before cutoff,
// oldest first, each with its comments (spec 028 plan decision 11). Like
// PurgeResolvedAlerts, it's a delete, so it records an Approval decided by
// policy and Executed in the same transaction: one per Incident, a
// cascade naming the Incident and its comments, readable by whoever can
// read the Incident. Each removed row gets its audit row naming the
// Approval. bus may be nil.
func PurgeClosedIncidents(ctx context.Context, db *sql.DB, bus event.Bus, cutoff time.Time, limit int) (int, error) {
	if limit <= 0 {
		return 0, nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("sqlite: purge closed incidents: begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful Commit

	rows, err := tx.QueryContext(ctx, `
		SELECT id, name, resource_version FROM resources
		WHERE kind = ?
		  AND json_extract(spec, '$.status') = ?
		  AND julianday(json_extract(status, '$.closedAt')) < julianday(?)
		ORDER BY julianday(json_extract(status, '$.closedAt')), id
		LIMIT ?`,
		string(resource.KindIncident), string(resource.IncidentClosed), cutoff.UTC().Format(time.RFC3339Nano), limit)
	if err != nil {
		return 0, fmt.Errorf("sqlite: purge closed incidents: select: %w", err)
	}
	var old []resource.Metadata
	for rows.Next() {
		var m resource.Metadata
		if err := rows.Scan(&m.ID, &m.Name, &m.ResourceVersion); err != nil {
			rows.Close()
			return 0, err
		}
		m.Kind = resource.KindIncident
		old = append(old, m)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	if len(old) == 0 {
		return 0, nil
	}

	now := time.Now().UTC()
	actor := audit.ActorFrom(ctx)
	evidence := fmt.Sprintf("retention: closed before %s", cutoff.UTC().Format(time.RFC3339))
	var events []event.Event
	for _, inc := range old {
		ref := graph.ResourceRef{Kind: resource.KindIncident, ID: inc.ID}
		// Read before the edges go: the Approval is read at the nearest
		// owner that still exists (the Project, or "/").
		owners, err := graph.Ancestors(ctx, tx, ref)
		if err != nil {
			return 0, err
		}
		children, err := graph.Children(ctx, tx, ref)
		if err != nil {
			return 0, err
		}
		approvalID := id.New()
		decision := fmt.Sprintf("approved: %s by policy (%s)", approvalID, evidence)
		removed := []removedRow{{ref: ref, name: inc.Name}}
		del := func(r graph.ResourceRef, name string) error {
			if _, err := tx.ExecContext(ctx, `DELETE FROM resources WHERE id = ? AND kind = ?`, r.ID, string(r.Kind)); err != nil {
				return fmt.Errorf("sqlite: purge %s %s: %w", r.Kind, r.ID, err)
			}
			if err := graph.DeleteEdgesFor(ctx, tx, r); err != nil {
				return err
			}
			if err := writeAudit(ctx, tx, audit.Record{
				ID: id.New(), Actor: actor, Interface: audit.InterfaceFrom(ctx), Kind: string(r.Kind),
				ResourceID: r.ID, At: now, PolicyDecision: &decision, RequestID: audit.RequestIDFrom(ctx),
			}); err != nil {
				return err
			}
			events = append(events, event.Event{Type: event.EventDeleted, Kind: r.Kind, ID: r.ID, Actor: actor, At: now})
			return nil
		}
		for _, c := range children {
			var name string
			_ = tx.QueryRowContext(ctx, `SELECT name FROM resources WHERE id = ? AND kind = ?`, c.ID, string(c.Kind)).Scan(&name)
			if err := del(c, name); err != nil {
				return 0, err
			}
			removed = append(removed, removedRow{ref: c, name: name})
		}
		if err := del(ref, inc.Name); err != nil {
			return 0, err
		}
		intent := store.ApprovalIntent{Approval: resource.Approval{
			Metadata: resource.Metadata{ID: approvalID, Name: "retention of " + inc.Name},
			Spec: resource.ApprovalSpec{
				Action: resource.ApprovalAction{Verb: resource.ApprovalVerbDelete, Target: resource.Scope{Kind: resource.KindIncident, ID: inc.ID}, Cascade: len(children) > 0},
				Reason: "Incident retention: closed Incidents are kept 365 days",
			},
			Status: resource.ApprovalStatus{
				Phase:           resource.ApprovalApproved,
				RequestedBy:     resource.ApprovalActor{Actor: actor},
				RequestDecision: evidence,
				Decision:        &resource.ApprovalDecision{ByPolicy: true, Evidence: evidence},
			},
		}}
		ev, err := recordApproval(ctx, tx, intent, inc, owners, removed, now)
		if err != nil {
			return 0, err
		}
		events = append(events, ev)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("sqlite: purge closed incidents: commit: %w", err)
	}
	if bus != nil {
		for _, ev := range events {
			bus.Publish(ev)
		}
	}
	return len(old), nil
}
