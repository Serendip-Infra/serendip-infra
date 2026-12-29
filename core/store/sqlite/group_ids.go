package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// GroupFinder answers the ID and name of the group that an assignment's
// principal ID stands for, a name or already an ID; ok is false when no one
// group does.
type GroupFinder func(nameOrID string) (id, name string, ok bool)

// GroupMove is what MoveGroupAssignments did.
type GroupMove struct {
	Moved int
	// Missing are the assignments whose group wasn't found, as "ID (group)".
	Missing []string
}

// GroupIDsMoved reports whether MoveGroupAssignments has run on this store.
func GroupIDsMoved(ctx context.Context, db *sql.DB) (bool, error) {
	return groupIDsMoved(ctx, db)
}

func groupIDsMoved(ctx context.Context, q rowQuerier) (bool, error) {
	var n int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM group_ids`).Scan(&n); err != nil {
		return false, fmt.Errorf("sqlite: group IDs: read the mark: %w", err)
	}
	return n > 0, nil
}

// MoveGroupAssignments has every role assignment to a group name it by ID
// instead of by name, once per store (spec 040 plan decision 5): a later call
// changes nothing. Each one changed has its audit row, as the context's actor.
// One whose group find doesn't know keeps its name, which no longer matches
// anything, and says so in its status.
//
// The groups people were last seen with, the fallback while the directory
// can't be read, are turned into IDs too. All of it is one transaction. bus
// may be nil.
func MoveGroupAssignments(ctx context.Context, db *sql.DB, bus event.Bus, find GroupFinder) (GroupMove, error) {
	fail := func(err error) (GroupMove, error) {
		return GroupMove{}, fmt.Errorf("sqlite: group IDs: %w", err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fail(err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful Commit
	if done, err := groupIDsMoved(ctx, tx); err != nil || done {
		return GroupMove{}, err
	}

	rows, err := selectAssignments(ctx, tx, `json_extract(spec, '$.principal.type') = ?`, string(resource.PrincipalGroup))
	if err != nil {
		return fail(err)
	}
	s := NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](db, resource.KindRoleAssignment)
	now := time.Now().UTC()
	var res GroupMove
	var events []event.Event
	for _, row := range rows {
		a, err := scanResource[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](tx.QueryRowContext(ctx, `
			SELECT id, name, labels, owner_refs, relationships, spec, status,
			       resource_version, created_at, updated_at
			FROM resources WHERE id = ? AND kind = ?`, row.meta.ID, string(resource.KindRoleAssignment)), resource.KindRoleAssignment)
		if err != nil {
			return fail(err)
		}
		was := a.Spec.Principal.ID
		groupID, _, ok := find(was)
		switch {
		case ok && groupID == was:
			continue // made with the ID already
		case ok:
			a.Spec.Principal.ID = groupID
			res.Moved++
		default:
			a.Status.Conditions = append(slices.DeleteFunc(a.Status.Conditions, func(c resource.Condition) bool { return c.Type == resource.ConditionPrincipalFound }),
				resource.Condition{Type: resource.ConditionPrincipalFound, Status: resource.ConditionFalse, Reason: "GroupNotFound",
					Message: fmt.Sprintf("the identity provider has no one group named %q, so this grants nothing: remove it, or give the role to the right group", was), LastTransitionTime: now})
			res.Missing = append(res.Missing, fmt.Sprintf("%s (%s)", a.Metadata.ID, was))
		}
		_, e, err := s.updateTx(ctx, tx, a)
		if err != nil {
			return fail(err)
		}
		events = append(events, e)
	}
	if err := moveSeenGroups(ctx, tx, find); err != nil {
		return fail(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO group_ids (id, moved_at, moved, missing) VALUES (1, ?, ?, ?)`,
		now.Format(timeLayout), res.Moved, len(res.Missing)); err != nil {
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}
	if bus != nil {
		for _, e := range events {
			bus.Publish(e)
		}
	}
	return res, nil
}

// moveSeenGroups turns the group names in the principals table into IDs, and
// drops those that are no group now.
func moveSeenGroups(ctx context.Context, tx *sql.Tx, find GroupFinder) error {
	type seenRow struct{ typ, id, groups, first, last string }
	rows, err := tx.QueryContext(ctx, `SELECT type, id, groups, first_seen, last_seen FROM principals WHERE type IN (?, ?)`,
		string(resource.PrincipalGroup), string(resource.PrincipalPerson))
	if err != nil {
		return err
	}
	defer rows.Close()
	var all []seenRow
	for rows.Next() {
		var r seenRow
		if err := rows.Scan(&r.typ, &r.id, &r.groups, &r.first, &r.last); err != nil {
			return err
		}
		all = append(all, r)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, r := range all {
		if r.typ == string(resource.PrincipalPerson) {
			var names []string
			if err := json.Unmarshal([]byte(r.groups), &names); err != nil {
				return fmt.Errorf("the groups of person %s: %w", r.id, err)
			}
			ids := []string{}
			for _, n := range names {
				if id, _, ok := find(n); ok {
					ids = append(ids, id)
				}
			}
			slices.Sort(ids)
			g, err := json.Marshal(ids)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE principals SET groups = ? WHERE type = ? AND id = ?`, string(g), r.typ, r.id); err != nil {
				return err
			}
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM principals WHERE type = ? AND id = ?`, r.typ, r.id); err != nil {
			return err
		}
		id, name, ok := find(r.id)
		if !ok {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO principals (type, id, display_name, groups, first_seen, last_seen) VALUES (?, ?, ?, '[]', ?, ?)
			ON CONFLICT (type, id) DO UPDATE SET display_name = excluded.display_name`, r.typ, id, name, r.first, r.last); err != nil {
			return err
		}
	}
	// A group with a role whose members haven't signed in has a name too.
	assigned, err := selectAssignments(ctx, tx, `json_extract(spec, '$.principal.type') = ?`, string(resource.PrincipalGroup))
	if err != nil {
		return err
	}
	ts := time.Now().UTC().Format(timeLayout)
	for _, a := range assigned {
		var spec resource.RoleAssignmentSpec
		if err := json.Unmarshal(a.spec, &spec); err != nil {
			return err
		}
		if id, name, ok := find(spec.Principal.ID); ok && id == spec.Principal.ID {
			if err := upsertPrincipal(ctx, tx, resource.PrincipalGroup, id, name, "[]", ts); err != nil {
				return err
			}
		}
	}
	return nil
}
