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

// Spec 036: a Deployment's workload identity is the principal ID in its
// status. These read it for the API (who the principal is, the
// principals directory), keep the graph's "has-access-to" edges in step
// with the principal's role assignments, and remove those assignments
// when the identity goes.

// WorkloadPrincipal is a Deployment that holds a workload principal ID,
// with the names a person picks it by.
type WorkloadPrincipal struct {
	PrincipalID     string
	DeploymentID    string
	DeploymentName  string
	ComponentID     string
	ComponentName   string
	EnvironmentID   string
	EnvironmentName string
	// ProjectID is the Environment's Project: the reach of the
	// principal's role assignments.
	ProjectID string
	// IdentityOn is whether the Deployment's spec still asks for the
	// identity. Off with a principal ID means its clean-up is pending.
	IdentityOn bool
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

const workloadSelect = `
	SELECT d.id, d.name, json_extract(d.status, '$.identity.principalId'),
	       COALESCE(json_extract(d.spec, '$.identity.type'), ''),
	       COALESCE(c.id, ''), COALESCE(c.name, ''), COALESCE(e.id, ''), COALESCE(e.name, ''),
	       COALESCE((SELECT p.from_id FROM edges p
	                 WHERE p.edge_type = 'owns' AND p.from_kind = 'Project' AND p.to_kind = 'Environment' AND p.to_id = e.id
	                 LIMIT 1), ''),
	       d.created_at, d.updated_at
	FROM resources d
	LEFT JOIN resources c ON c.kind = 'Component' AND c.id = json_extract(d.spec, '$.component')
	LEFT JOIN edges eo ON eo.edge_type = 'owns' AND eo.from_kind = 'Environment' AND eo.to_kind = 'Deployment' AND eo.to_id = d.id
	LEFT JOIN resources e ON e.kind = 'Environment' AND e.id = eo.from_id
	WHERE d.kind = 'Deployment' AND COALESCE(json_extract(d.status, '$.identity.principalId'), '') != ''`

func scanWorkloads(rows *sql.Rows) ([]WorkloadPrincipal, error) {
	defer rows.Close()
	var out []WorkloadPrincipal
	for rows.Next() {
		var w WorkloadPrincipal
		var typ, created, updated string
		if err := rows.Scan(&w.DeploymentID, &w.DeploymentName, &w.PrincipalID, &typ,
			&w.ComponentID, &w.ComponentName, &w.EnvironmentID, &w.EnvironmentName, &w.ProjectID,
			&created, &updated); err != nil {
			return nil, fmt.Errorf("sqlite: scan workload principal: %w", err)
		}
		w.IdentityOn = resource.IdentityType(typ) == resource.IdentitySystemAssigned
		var err error
		if w.CreatedAt, err = time.Parse(parseLayout, created); err != nil {
			return nil, err
		}
		if w.UpdatedAt, err = time.Parse(parseLayout, updated); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// LookupWorkload returns the Deployment holding principalID, or
// store.ErrNotFound.
func LookupWorkload(ctx context.Context, db *sql.DB, principalID string) (WorkloadPrincipal, error) {
	rows, err := db.QueryContext(ctx, workloadSelect+` AND json_extract(d.status, '$.identity.principalId') = ?`, principalID)
	if err != nil {
		return WorkloadPrincipal{}, fmt.Errorf("sqlite: look up workload principal: %w", err)
	}
	list, err := scanWorkloads(rows)
	if err != nil {
		return WorkloadPrincipal{}, err
	}
	if len(list) == 0 {
		return WorkloadPrincipal{}, store.ErrNotFound
	}
	return list[0], nil
}

// ListWorkloadPrincipals lists the Deployments whose identity is on, by
// Component and Environment name.
func ListWorkloadPrincipals(ctx context.Context, db *sql.DB) ([]WorkloadPrincipal, error) {
	rows, err := db.QueryContext(ctx, workloadSelect+` AND json_extract(d.spec, '$.identity.type') = ?
		ORDER BY c.name, e.name, d.id`, string(resource.IdentitySystemAssigned))
	if err != nil {
		return nil, fmt.Errorf("sqlite: list workload principals: %w", err)
	}
	return scanWorkloads(rows)
}

// syncWorkloadAccess makes the "has-access-to" edges of the Deployment
// holding principalID one to each scope its role assignments name (spec
// 036 plan decision 9), inside tx. "/" is no resource, so it has no edge.
// With no such Deployment there's nothing to draw from.
func syncWorkloadAccess(ctx context.Context, tx *sql.Tx, principalID string) error {
	deps, err := queryIDs(ctx, tx, `SELECT id FROM resources WHERE kind = ? AND json_extract(status, '$.identity.principalId') = ?`,
		string(resource.KindDeployment), principalID)
	if err != nil || len(deps) == 0 {
		return err
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT DISTINCT json_extract(spec, '$.scope.kind'), json_extract(spec, '$.scope.id') FROM resources
		WHERE kind = ? AND json_extract(spec, '$.principal.type') = ? AND json_extract(spec, '$.principal.id') = ?
		  AND COALESCE(json_extract(spec, '$.scope.id'), '') != ''
		ORDER BY 1, 2`,
		string(resource.KindRoleAssignment), string(resource.PrincipalWorkload), principalID)
	if err != nil {
		return fmt.Errorf("sqlite: workload access scopes: %w", err)
	}
	var scopes []graph.ResourceRef
	for rows.Next() {
		var kind, sid string
		if err := rows.Scan(&kind, &sid); err != nil {
			rows.Close()
			return fmt.Errorf("sqlite: workload access scopes: %w", err)
		}
		scopes = append(scopes, graph.ResourceRef{Kind: resource.Kind(kind), ID: sid})
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return fmt.Errorf("sqlite: workload access scopes: %w", err)
	}
	for _, d := range deps {
		if err := graph.SyncAccessEdges(ctx, tx, graph.ResourceRef{Kind: resource.KindDeployment, ID: d}, scopes); err != nil {
			return err
		}
	}
	return nil
}

func queryIDs(ctx context.Context, q graph.Queryer, query string, args ...any) ([]string, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: query ids: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, fmt.Errorf("sqlite: query ids: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// DeleteAssignmentsToPrincipal removes every role assignment made to the
// principal, in one transaction, and returns how many it removed (spec
// 036 plan decision 8): a workload identity that's turned off or deleted
// leaves no assignment behind ("Identity not found" in Azure, removed
// here). The principal no longer exists, so the assignments grant
// nothing; removing them is clean-up, not a person's delete.
//
// It's still a delete, so like alert retention it records one Approval
// decided by policy, Executed in the same transaction, naming the
// removed assignments (constitution 5). reason is its evidence, such as
// the Deployment whose identity went. Each assignment gets its audit row
// as the context's actor (the reconciler). bus may be nil.
func DeleteAssignmentsToPrincipal(ctx context.Context, db *sql.DB, bus event.Bus, t resource.PrincipalType, principalID, reason string) (int, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("sqlite: delete assignments to %s %s: begin: %w", t, principalID, err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful Commit

	rows, err := tx.QueryContext(ctx, `
		SELECT id, name, resource_version, spec FROM resources
		WHERE kind = ? AND json_extract(spec, '$.principal.type') = ? AND json_extract(spec, '$.principal.id') = ?
		ORDER BY id`,
		string(resource.KindRoleAssignment), string(t), principalID)
	if err != nil {
		return 0, fmt.Errorf("sqlite: delete assignments to %s %s: select: %w", t, principalID, err)
	}
	type row struct {
		meta resource.Metadata
		spec json.RawMessage
	}
	var found []row
	for rows.Next() {
		var r row
		var spec string
		if err := rows.Scan(&r.meta.ID, &r.meta.Name, &r.meta.ResourceVersion, &spec); err != nil {
			rows.Close()
			return 0, fmt.Errorf("sqlite: delete assignments to %s %s: %w", t, principalID, err)
		}
		r.meta.Kind, r.spec = resource.KindRoleAssignment, json.RawMessage(spec)
		found = append(found, r)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, fmt.Errorf("sqlite: delete assignments to %s %s: %w", t, principalID, err)
	}
	if len(found) == 0 {
		return 0, nil
	}

	now := time.Now().UTC()
	actor := audit.ActorFrom(ctx)
	approvalID := id.New()
	evidence := fmt.Sprintf("the %s principal %s no longer exists: %s", t, principalID, reason)
	decision := fmt.Sprintf("approved: %s by policy (%s)", approvalID, evidence)
	var events []event.Event
	removed := make([]removedRow, 0, len(found))
	for _, r := range found {
		ref := graph.ResourceRef{Kind: resource.KindRoleAssignment, ID: r.meta.ID}
		before, err := json.Marshal(map[string]any{"metadata": r.meta, "spec": r.spec})
		if err != nil {
			return 0, fmt.Errorf("sqlite: marshal audit before: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM resources WHERE id = ? AND kind = ?`, r.meta.ID, string(resource.KindRoleAssignment)); err != nil {
			return 0, fmt.Errorf("sqlite: delete assignment %s: %w", r.meta.ID, err)
		}
		if err := graph.DeleteEdgesFor(ctx, tx, ref); err != nil {
			return 0, err
		}
		if err := writeAudit(ctx, tx, audit.Record{
			ID: id.New(), Actor: actor, Interface: audit.InterfaceFrom(ctx), Kind: string(resource.KindRoleAssignment),
			ResourceID: r.meta.ID, Before: before, At: now, PolicyDecision: &decision, RequestID: audit.RequestIDFrom(ctx),
			Cause: audit.CauseFrom(ctx),
		}); err != nil {
			return 0, err
		}
		removed = append(removed, removedRow{ref: ref, name: r.meta.Name, spec: r.spec})
		events = append(events, event.Event{Type: event.EventDeleted, Kind: resource.KindRoleAssignment, ID: r.meta.ID, Actor: actor, At: now})
	}
	if t == resource.PrincipalWorkload {
		if err := syncWorkloadAccess(ctx, tx, principalID); err != nil {
			return 0, err
		}
	}
	target := found[0].meta
	intent := store.ApprovalIntent{Approval: resource.Approval{
		Metadata: resource.Metadata{ID: approvalID, Name: fmt.Sprintf("remove %d role assignment(s) of %s %s", len(found), t, principalID)},
		Spec: resource.ApprovalSpec{
			Action: resource.ApprovalAction{Verb: resource.ApprovalVerbDelete, Target: resource.Scope{Kind: resource.KindRoleAssignment, ID: target.ID}},
			Reason: "Clean-up: the principal the assignments name no longer exists",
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
		return 0, err
	}
	events = append(events, ev)
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("sqlite: delete assignments to %s %s: commit: %w", t, principalID, err)
	}
	if bus != nil {
		for _, e := range events {
			bus.Publish(e)
		}
	}
	return len(found), nil
}
