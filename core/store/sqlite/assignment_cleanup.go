package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Role assignments that can no longer grant anything are removed with
// what made them so, as in Azure, where a role assignment is an extension
// resource of its scope and goes with it:
//   - the assignments to a principal that's gone (spec 036:
//     DeleteAssignmentsToPrincipal);
//   - the assignments at a scope a delete removes, cascades included
//     (bug #549: Store.Delete), and those whose scope was already gone
//     before that fix (SweepAssignmentsAtMissingScopes).
//
// Neither needs a permission of its own: the assignments go with their
// principal or scope.

// assignmentRow is a role assignment about to be removed.
type assignmentRow struct {
	meta resource.Metadata
	spec json.RawMessage
}

// selectAssignments reads the role assignments matching where (a
// condition on the resources row, with args), in id order.
func selectAssignments(ctx context.Context, q graph.Queryer, where string, args ...any) ([]assignmentRow, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, name, resource_version, spec FROM resources
		WHERE kind = ? AND (`+where+`) ORDER BY id`,
		append([]any{string(resource.KindRoleAssignment)}, args...)...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: select role assignments: %w", err)
	}
	defer rows.Close()
	var found []assignmentRow
	for rows.Next() {
		var r assignmentRow
		var spec string
		if err := rows.Scan(&r.meta.ID, &r.meta.Name, &r.meta.ResourceVersion, &spec); err != nil {
			return nil, fmt.Errorf("sqlite: select role assignments: %w", err)
		}
		r.meta.Kind, r.spec = resource.KindRoleAssignment, json.RawMessage(spec)
		found = append(found, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: select role assignments: %w", err)
	}
	return found, nil
}

// assignmentsAt reads the role assignments scoped to any of scopes, in
// one query: one pass over the assignments, whatever a cascade removed.
func assignmentsAt(ctx context.Context, tx *sql.Tx, scopes []graph.ResourceRef) ([]assignmentRow, error) {
	keys := make([]string, 0, len(scopes))
	for _, s := range scopes {
		if s.Kind == resource.KindRoleAssignment || s.ID == "" {
			continue // an assignment is no scope
		}
		keys = append(keys, string(s.Kind)+"/"+s.ID)
	}
	if len(keys) == 0 {
		return nil, nil
	}
	list, err := json.Marshal(keys)
	if err != nil {
		return nil, fmt.Errorf("sqlite: assignments at removed scopes: %w", err)
	}
	return selectAssignments(ctx, tx,
		`json_extract(spec, '$.scope.kind') || '/' || json_extract(spec, '$.scope.id') IN (SELECT value FROM json_each(?))`, string(list))
}

// removeAssignments deletes found inside tx: each row, its edges and an
// audit row as the context's actor, with decision as its policy decision
// (nil: the context's). It then redraws the "has-access-to" edges of each
// workload principal they named (spec 036 plan decision 9). It returns
// the rows for an Approval's blast radius and the events to publish after
// commit.
func removeAssignments(ctx context.Context, tx *sql.Tx, found []assignmentRow, decision *string, now time.Time) ([]removedRow, []event.Event, error) {
	if decision == nil {
		decision = audit.PolicyDecisionFrom(ctx)
	}
	actor := audit.ActorFrom(ctx)
	removed := make([]removedRow, 0, len(found))
	events := make([]event.Event, 0, len(found))
	var workloads []string
	for _, r := range found {
		ref := graph.ResourceRef{Kind: resource.KindRoleAssignment, ID: r.meta.ID}
		before, err := json.Marshal(map[string]any{"metadata": r.meta, "spec": r.spec})
		if err != nil {
			return nil, nil, fmt.Errorf("sqlite: marshal audit before: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM resources WHERE id = ? AND kind = ?`, r.meta.ID, string(resource.KindRoleAssignment)); err != nil {
			return nil, nil, fmt.Errorf("sqlite: delete assignment %s: %w", r.meta.ID, err)
		}
		if err := graph.DeleteEdgesFor(ctx, tx, ref); err != nil {
			return nil, nil, err
		}
		if err := writeAudit(ctx, tx, audit.Record{
			ID: id.New(), Actor: actor, Interface: audit.InterfaceFrom(ctx), Kind: string(resource.KindRoleAssignment),
			ResourceID: r.meta.ID, Before: before, At: now, PolicyDecision: decision, RequestID: audit.RequestIDFrom(ctx),
			ActorSubject: audit.SubjectFrom(ctx), ActorSponsor: audit.SponsorFrom(ctx), Cause: audit.CauseFrom(ctx),
		}); err != nil {
			return nil, nil, err
		}
		var spec resource.RoleAssignmentSpec
		if err := json.Unmarshal(r.spec, &spec); err != nil {
			return nil, nil, fmt.Errorf("sqlite: assignment %s: read spec: %w", r.meta.ID, err)
		}
		if spec.Principal.Type == resource.PrincipalWorkload && !slices.Contains(workloads, spec.Principal.ID) {
			workloads = append(workloads, spec.Principal.ID)
		}
		removed = append(removed, removedRow{ref: ref, name: r.meta.Name, spec: r.spec})
		events = append(events, event.Event{Type: event.EventDeleted, Kind: resource.KindRoleAssignment, ID: r.meta.ID, Actor: actor, At: now})
	}
	for _, p := range workloads {
		if err := syncWorkloadAccess(ctx, tx, p); err != nil {
			return nil, nil, err
		}
	}
	return removed, events, nil
}

// removeAssignmentsByPolicy removes found in its own transaction, tx,
// under one Approval decided by policy and Executed in tx (constitution
// 5), named name, with reason and evidence. It commits tx and publishes
// the events on bus (which may be nil).
func removeAssignmentsByPolicy(ctx context.Context, tx *sql.Tx, bus event.Bus, found []assignmentRow, name, reason, evidence string) error {
	now := time.Now().UTC()
	actor := audit.ActorFrom(ctx)
	approvalID := id.New()
	decision := fmt.Sprintf("approved: %s by policy (%s)", approvalID, evidence)
	removed, events, err := removeAssignments(ctx, tx, found, &decision, now)
	if err != nil {
		return err
	}
	target := found[0].meta
	intent := store.ApprovalIntent{Approval: resource.Approval{
		Metadata: resource.Metadata{ID: approvalID, Name: name},
		Spec: resource.ApprovalSpec{
			Action: resource.ApprovalAction{Verb: resource.ApprovalVerbDelete, Target: resource.Scope{Kind: resource.KindRoleAssignment, ID: target.ID}},
			Reason: reason,
		},
		Status: resource.ApprovalStatus{
			Phase:           resource.ApprovalApproved,
			RequestedBy:     resource.ApprovalActor{Actor: actor},
			RequestDecision: evidence,
			Decision:        &resource.ApprovalDecision{ByPolicy: true, Evidence: evidence},
		},
	}}
	ev, err := recordApproval(ctx, tx, intent, target, nil, removed, now)
	if err != nil {
		return err
	}
	events = append(events, ev)
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("sqlite: %s: commit: %w", name, err)
	}
	if bus != nil {
		for _, e := range events {
			bus.Publish(e)
		}
	}
	return nil
}

// SweepAssignmentsAtMissingScopes removes the role assignments whose
// scope no longer exists (bug #549): those a delete left behind before
// Store.Delete removed them itself. It runs at startup, before anything
// reads the assignments, and returns how many it removed; with none it
// records nothing, so after the first run it's a no-op. One Approval,
// decided by policy, lists them. bus may be nil.
func SweepAssignmentsAtMissingScopes(ctx context.Context, db *sql.DB, bus event.Bus) (int, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("sqlite: sweep assignments at missing scopes: begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful Commit

	found, err := selectAssignments(ctx, tx, `COALESCE(json_extract(spec, '$.scope.id'), '') != ''
		AND NOT EXISTS (SELECT 1 FROM resources s
			WHERE s.id = json_extract(resources.spec, '$.scope.id') AND s.kind = json_extract(resources.spec, '$.scope.kind'))`)
	if err != nil {
		return 0, err
	}
	if len(found) == 0 {
		return 0, nil
	}
	evidence := "their scope no longer exists: a delete before bug #549's fix left them behind"
	if err := removeAssignmentsByPolicy(ctx, tx, bus, found,
		fmt.Sprintf("remove %d role assignment(s) at deleted scopes", len(found)),
		"Clean-up: the scope the assignments name no longer exists", evidence); err != nil {
		return 0, err
	}
	return len(found), nil
}
