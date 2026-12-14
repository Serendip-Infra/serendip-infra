package graph

import (
	"context"
	"fmt"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

const timeLayout = time.RFC3339Nano

// SyncEdges replaces the edges table's record of ref's relationships with
// exactly what ownerRefs/relationships now declare: an "owns" edge from
// each owner to ref, and one edge per relationship from ref to its
// target. Called by core/store/sqlite inside the same transaction as a
// Create/Update (specs/001-resource-model/plan.md), so q is typically a
// *sql.Tx.
//
// This clears and reinserts rather than computing a delta -- simpler,
// same end state, and cheap at spec 001's scale. If edge-table writes
// become a hot path at larger scale, a real diff would reduce write
// volume, but that's not this spec's problem.
//
// "has-access-to" edges aren't declared by the resource: they follow its
// role assignments (spec 036), kept by SyncAccessEdges, so they're left as
// they are here.
func SyncEdges(ctx context.Context, q Queryer, ref ResourceRef, ownerRefs []resource.OwnerRef, relationships []resource.Relationship) error {
	if _, err := q.ExecContext(ctx,
		`DELETE FROM edges WHERE edge_type = ? AND to_kind = ? AND to_id = ?`,
		string(resource.EdgeOwns), string(ref.Kind), ref.ID,
	); err != nil {
		return fmt.Errorf("graph: clear owns edges for %s %s: %w", ref.Kind, ref.ID, err)
	}
	if _, err := q.ExecContext(ctx,
		`DELETE FROM edges WHERE edge_type NOT IN (?, ?) AND from_kind = ? AND from_id = ?`,
		string(resource.EdgeOwns), string(resource.EdgeHasAccessTo), string(ref.Kind), ref.ID,
	); err != nil {
		return fmt.Errorf("graph: clear relationship edges for %s %s: %w", ref.Kind, ref.ID, err)
	}

	now := time.Now().UTC().Format(timeLayout)
	for _, owner := range ownerRefs {
		if err := insertEdge(ctx, q, ResourceRef{Kind: owner.Kind, ID: owner.ID}, ref, resource.EdgeOwns, now); err != nil {
			return err
		}
	}
	for _, rel := range relationships {
		if rel.Type == resource.EdgeHasAccessTo {
			continue // kept by SyncAccessEdges only
		}
		target := ResourceRef{Kind: rel.TargetKind, ID: rel.TargetID}
		if err := insertEdge(ctx, q, ref, target, rel.Type, now); err != nil {
			return err
		}
	}
	return nil
}

// SyncAccessEdges makes from's "has-access-to" edges exactly one to each
// of to (spec 036 plan decision 9): the scopes the role assignments of
// from's workload identity cover. Called by core/store/sqlite in the
// transaction that writes such an assignment.
func SyncAccessEdges(ctx context.Context, q Queryer, from ResourceRef, to []ResourceRef) error {
	if _, err := q.ExecContext(ctx,
		`DELETE FROM edges WHERE edge_type = ? AND from_kind = ? AND from_id = ?`,
		string(resource.EdgeHasAccessTo), string(from.Kind), from.ID,
	); err != nil {
		return fmt.Errorf("graph: clear access edges for %s %s: %w", from.Kind, from.ID, err)
	}
	now := time.Now().UTC().Format(timeLayout)
	for _, t := range to {
		if err := insertEdge(ctx, q, from, t, resource.EdgeHasAccessTo, now); err != nil {
			return err
		}
	}
	return nil
}

func insertEdge(ctx context.Context, q Queryer, from, to ResourceRef, edgeType resource.EdgeType, createdAt string) error {
	_, err := q.ExecContext(ctx, `
		INSERT OR IGNORE INTO edges (from_kind, from_id, to_kind, to_id, edge_type, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`,
		string(from.Kind), from.ID, string(to.Kind), to.ID, string(edgeType), createdAt)
	if err != nil {
		return fmt.Errorf("graph: insert edge %s:%s -%s-> %s:%s: %w", from.Kind, from.ID, edgeType, to.Kind, to.ID, err)
	}
	return nil
}

// DeleteEdgesFor removes every edge touching ref, in either direction --
// called when ref itself is deleted, so nothing dangling is left behind.
func DeleteEdgesFor(ctx context.Context, q Queryer, ref ResourceRef) error {
	_, err := q.ExecContext(ctx,
		`DELETE FROM edges WHERE (from_kind = ? AND from_id = ?) OR (to_kind = ? AND to_id = ?)`,
		string(ref.Kind), ref.ID, string(ref.Kind), ref.ID)
	if err != nil {
		return fmt.Errorf("graph: delete edges for %s %s: %w", ref.Kind, ref.ID, err)
	}
	return nil
}

// Children returns resources ref owns (an "owns" edge from ref to them).
func Children(ctx context.Context, q Queryer, ref ResourceRef) ([]ResourceRef, error) {
	return queryEdgeTargets(ctx, q, `
		SELECT to_kind, to_id FROM edges WHERE edge_type = ? AND from_kind = ? AND from_id = ?`,
		string(resource.EdgeOwns), string(ref.Kind), ref.ID)
}

// CascadeChildren is what a delete of ref takes with it, one level down:
// the resources ref owns, and those that depend on it and go with it
// (resource.GoesWithDependency: a Component's Deployments).
func CascadeChildren(ctx context.Context, q Queryer, ref ResourceRef) ([]ResourceRef, error) {
	out, err := Children(ctx, q, ref)
	if err != nil {
		return nil, err
	}
	for _, kind := range resource.GoesWithDependency(ref.Kind) {
		deps, err := queryEdgeTargets(ctx, q, `
			SELECT from_kind, from_id FROM edges WHERE edge_type = ? AND from_kind = ? AND to_kind = ? AND to_id = ?`,
			string(resource.EdgeDependsOn), string(kind), string(ref.Kind), ref.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, deps...)
	}
	return out, nil
}

// Owners returns ref's direct owners (an "owns" edge from them to ref).
func Owners(ctx context.Context, q Queryer, ref ResourceRef) ([]ResourceRef, error) {
	return queryEdgeTargets(ctx, q, `
		SELECT from_kind, from_id FROM edges WHERE edge_type = ? AND to_kind = ? AND to_id = ?`,
		string(resource.EdgeOwns), string(ref.Kind), ref.ID)
}

// Descendants returns everything ref owns, at any depth, with what goes
// with each (CascadeChildren): what a cascading delete of ref removes. A
// cycle ends the walk rather than looping.
func Descendants(ctx context.Context, q Queryer, ref ResourceRef) ([]ResourceRef, error) {
	visited := map[ResourceRef]bool{ref: true}
	frontier := []ResourceRef{ref}
	var result []ResourceRef
	for len(frontier) > 0 {
		var next []ResourceRef
		for _, node := range frontier {
			children, err := CascadeChildren(ctx, q, node)
			if err != nil {
				return nil, err
			}
			for _, c := range children {
				if !visited[c] {
					visited[c] = true
					result = append(result, c)
					next = append(next, c)
				}
			}
		}
		frontier = next
	}
	return result, nil
}

// Ancestors returns ref's owners, their owners and so on up to the roots,
// nearest first (breadth-first, so a resource with several owners lists
// all of them before any grandparent). It is what makes authorization
// scopes inherit: an assignment on a Project applies to everything the
// Project owns, at any depth (specs/017-authorization plan.md decision 1).
// A cycle in owns edges, which validation should never allow, ends the
// walk rather than looping.
func Ancestors(ctx context.Context, q Queryer, ref ResourceRef) ([]ResourceRef, error) {
	visited := map[ResourceRef]bool{ref: true}
	frontier := []ResourceRef{ref}
	var result []ResourceRef
	for len(frontier) > 0 {
		var next []ResourceRef
		for _, node := range frontier {
			owners, err := queryEdgeTargets(ctx, q, `
				SELECT from_kind, from_id FROM edges WHERE edge_type = ? AND to_kind = ? AND to_id = ?`,
				string(resource.EdgeOwns), string(node.Kind), node.ID)
			if err != nil {
				return nil, err
			}
			for _, o := range owners {
				if visited[o] {
					continue
				}
				visited[o] = true
				result = append(result, o)
				next = append(next, o)
			}
		}
		frontier = next
	}
	return result, nil
}

// Dependents returns resources that declare a "depends-on" relationship
// targeting ref -- what would need to know if ref changed or went away.
func Dependents(ctx context.Context, q Queryer, ref ResourceRef) ([]ResourceRef, error) {
	return queryEdgeTargets(ctx, q, `
		SELECT from_kind, from_id FROM edges WHERE edge_type = ? AND to_kind = ? AND to_id = ?`,
		string(resource.EdgeDependsOn), string(ref.Kind), ref.ID)
}

// Dependencies returns what ref declares a "depends-on" relationship to:
// the other side of Dependents.
func Dependencies(ctx context.Context, q Queryer, ref ResourceRef) ([]ResourceRef, error) {
	return queryEdgeTargets(ctx, q, `
		SELECT to_kind, to_id FROM edges WHERE edge_type = ? AND from_kind = ? AND from_id = ?`,
		string(resource.EdgeDependsOn), string(ref.Kind), ref.ID)
}

// BlastRadius does a reverse-edge breadth-first traversal from ref across
// every edge type: at each step, find everything pointing at the current
// frontier (any edge where to = frontier node) and add its "from" side,
// until no new nodes are found. This is what makes "what breaks if this
// resource dies" queries possible (docs/architecture/operations.md,
// ai-operations.md) -- nothing calls it yet in spec 001.
func BlastRadius(ctx context.Context, q Queryer, ref ResourceRef) ([]ResourceRef, error) {
	visited := map[ResourceRef]bool{ref: true}
	frontier := []ResourceRef{ref}
	var result []ResourceRef

	for len(frontier) > 0 {
		var next []ResourceRef
		for _, node := range frontier {
			reachedBy, err := queryEdgeTargets(ctx, q, `
				SELECT from_kind, from_id FROM edges WHERE to_kind = ? AND to_id = ?`,
				string(node.Kind), node.ID)
			if err != nil {
				return nil, err
			}
			for _, r := range reachedBy {
				if visited[r] {
					continue
				}
				visited[r] = true
				result = append(result, r)
				next = append(next, r)
			}
		}
		frontier = next
	}
	return result, nil
}

func queryEdgeTargets(ctx context.Context, q Queryer, query string, args ...any) ([]ResourceRef, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("graph: query edges: %w", err)
	}
	defer rows.Close()

	var out []ResourceRef
	for rows.Next() {
		var kind, id string
		if err := rows.Scan(&kind, &id); err != nil {
			return nil, fmt.Errorf("graph: scan edge: %w", err)
		}
		out = append(out, ResourceRef{Kind: resource.Kind(kind), ID: id})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("graph: query edges: %w", err)
	}
	return out, nil
}
