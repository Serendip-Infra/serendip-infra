package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// NodeStores are the stores of spec 031's kinds, built the same way by
// every caller: the API, the reconcilers and the agent channel.
type NodeStores struct {
	Nodes       *Store[resource.NodeSpec, resource.NodeStatus]
	Invitations *Store[resource.JoinInvitationSpec, resource.JoinInvitationStatus]
	Operations  *Store[resource.NodeOperationSpec, resource.NodeOperationStatus]
	Plans       *Store[resource.TopologyPlanSpec, resource.TopologyPlanStatus]
}

// NewNodeStores builds the node kinds' stores on db, publishing to bus
// (nil publishes nothing). Invitations are keyed by their code's hash
// (resource.JoinInvitationKey), and one without a hash is never stored.
func NewNodeStores(db *sql.DB, bus event.Bus) NodeStores {
	return NodeStores{
		Nodes: NewStore[resource.NodeSpec, resource.NodeStatus](db, resource.KindNode).SetBus(bus),
		Invitations: NewStore[resource.JoinInvitationSpec, resource.JoinInvitationStatus](db, resource.KindJoinInvitation).
			SetBus(bus).SetResourceUniqueKey(resource.JoinInvitationKey).SetKeyRequired(),
		Operations: NewStore[resource.NodeOperationSpec, resource.NodeOperationStatus](db, resource.KindNodeOperation).SetBus(bus),
		Plans:      NewStore[resource.TopologyPlanSpec, resource.TopologyPlanStatus](db, resource.KindTopologyPlan).SetBus(bus),
	}
}

// NodeOperationsFor returns the Node's operations in the given phases
// (all phases when none), oldest first: the order the agent runs them.
// It's served from idx_node_operations_node_phase (migration 0014),
// named so an unusable index is an error, never a scan of every
// operation; the expressions are the index's own.
func NodeOperationsFor(ctx context.Context, db *sql.DB, nodeID string, phases ...resource.NodeOperationPhase) ([]resource.NodeOperation, error) {
	query, args := nodeOperationsSQL(nodeID, phases)
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list node operations: %w", err)
	}
	defer rows.Close()
	var out []resource.NodeOperation
	for rows.Next() {
		op, err := scanResource[resource.NodeOperationSpec, resource.NodeOperationStatus](rows, resource.KindNodeOperation)
		if err != nil {
			return nil, err
		}
		out = append(out, op)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: list node operations: %w", err)
	}
	return out, nil
}

func nodeOperationsSQL(nodeID string, phases []resource.NodeOperationPhase) (string, []any) {
	where := []string{`kind = 'NodeOperation'`, `json_extract(owner_refs, '$[0].id') = ?`}
	args := []any{nodeID}
	if len(phases) > 0 {
		where = append(where, `json_extract(status, '$.phase') IN (?`+strings.Repeat(`, ?`, len(phases)-1)+`)`)
		for _, p := range phases {
			args = append(args, string(p))
		}
	}
	return `SELECT id, name, labels, owner_refs, relationships, spec, status,
		resource_version, created_at, updated_at
		FROM resources INDEXED BY idx_node_operations_node_phase
		WHERE ` + strings.Join(where, ` AND `) + ` ORDER BY created_at, id`, args
}

// NodeNameTakenIn reports whether a Node other than a Rejected or Removed
// one already has name, inside t (open on db), so a redemption's check and
// its create commit together. A machine that left may come back under its
// old name. That's why there's no unique index on a Node's name: this
// check, inside the creating transaction (one writer at a time), is the
// rule.
func NodeNameTakenIn(ctx context.Context, t store.Tx, db *sql.DB, name string) (bool, error) {
	tx, err := sqliteTx(t, db)
	if err != nil {
		return false, err
	}
	var n int
	if err := tx.tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM resources
		WHERE kind = ? AND name = ? AND COALESCE(json_extract(status, '$.phase'), '') NOT IN (?, ?)`,
		string(resource.KindNode), name, string(resource.NodeRejected), string(resource.NodeRemoved)).Scan(&n); err != nil {
		return false, fmt.Errorf("sqlite: node name in use: %w", err)
	}
	return n > 0, nil
}
