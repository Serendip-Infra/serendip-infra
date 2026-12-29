package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// The agent channel's plain HTTP (spec 034 plan decision 9, T014): agents
// that joined before spec 034 speak it until they move to TLS, and it's
// refused for good once every Node with a live credential has used TLS.
// The agent_channel table (migration 0020) keeps when that happened.

// agentChannelKind and agentChannelPlain name the closing in the audit
// log. The channel isn't a resource.
const (
	agentChannelKind  = string(audit.KindAgentChannel)
	agentChannelPlain = "plainHTTP"
)

// PlainAgentChannelClosed answers when the agent channel stopped serving
// plain HTTP; zero while it still serves it.
func PlainAgentChannelClosed(ctx context.Context, db *sql.DB) (time.Time, error) {
	return plainClosedAt(ctx, db)
}

// ClosePlainAgentChannel refuses plain HTTP on the agent channel for good
// once no Node needs it: when every Node with a live credential (not
// revoked, its Node neither Rejected nor Removed, as
// ResolveNodeCredential holds them) has status.agentTlsSince. It answers
// when plain HTTP closed (now, or earlier), or the names of the Nodes that
// still keep it open, sorted, and writes nothing. The check and the write
// are one transaction, with the closing's audit row: ctx names who made
// the call that closed it.
func ClosePlainAgentChannel(ctx context.Context, db *sql.DB, now time.Time) (time.Time, []string, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return time.Time{}, nil, fmt.Errorf("sqlite: close plain agent channel: begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful Commit
	if at, err := plainClosedAt(ctx, tx); err != nil || !at.IsZero() {
		return at, nil, err
	}
	plain, err := nodesOnPlainHTTP(ctx, tx)
	if err != nil || len(plain) > 0 {
		return time.Time{}, plain, err
	}
	now = now.UTC()
	if _, err := tx.ExecContext(ctx, `INSERT INTO agent_channel (id, plain_closed_at) VALUES (1, ?)`, now.Format(timeLayout)); err != nil {
		return time.Time{}, nil, fmt.Errorf("sqlite: close plain agent channel: %w", err)
	}
	after, err := json.Marshal(map[string]any{"plainHTTP": "closed", "plainClosedAt": now})
	if err != nil {
		return time.Time{}, nil, fmt.Errorf("sqlite: close plain agent channel: %w", err)
	}
	decision := "allow: every Node with a live credential has used the agent channel over TLS"
	if d := audit.PolicyDecisionFrom(ctx); d != nil {
		decision = *d
	}
	if err := writeAudit(ctx, tx, audit.Record{
		ID: id.New(), Actor: audit.ActorFrom(ctx), Interface: audit.InterfaceFrom(ctx),
		Kind: agentChannelKind, ResourceID: agentChannelPlain, After: after, At: now,
		PolicyDecision: &decision, RequestID: audit.RequestIDFrom(ctx),
		ActorSubject: audit.SubjectFrom(ctx), ActorSponsor: audit.SponsorFrom(ctx), Cause: audit.CauseFrom(ctx),
	}); err != nil {
		return time.Time{}, nil, err
	}
	if err := tx.Commit(); err != nil {
		return time.Time{}, nil, fmt.Errorf("sqlite: close plain agent channel: commit: %w", err)
	}
	return now, nil, nil
}

func plainClosedAt(ctx context.Context, q queryRower) (time.Time, error) {
	var raw string
	err := q.QueryRowContext(ctx, `SELECT plain_closed_at FROM agent_channel WHERE id = 1`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("sqlite: read the agent channel's plain HTTP: %w", err)
	}
	at, err := time.Parse(timeLayout, raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("sqlite: the agent channel's plain_closed_at %q: %w", raw, err)
	}
	return at, nil
}

// nodesOnPlainHTTP names the Nodes whose live credential hasn't been used
// over TLS: the agents plain HTTP is still served for.
func nodesOnPlainHTTP(ctx context.Context, tx *sql.Tx) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT r.name FROM node_credentials c
		JOIN resources r ON r.id = c.node_id AND r.kind = ?
		WHERE c.revoked_at IS NULL
		  AND COALESCE(json_extract(r.status, '$.phase'), '') NOT IN (?, ?)
		  AND COALESCE(json_extract(r.status, '$.agentTlsSince'), '') = ''
		ORDER BY r.name`,
		string(resource.KindNode), string(resource.NodeRejected), string(resource.NodeRemoved))
	if err != nil {
		return nil, fmt.Errorf("sqlite: list nodes on plain HTTP: %w", err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, fmt.Errorf("sqlite: list nodes on plain HTTP: %w", err)
		}
		names = append(names, n)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: list nodes on plain HTTP: %w", err)
	}
	return names, nil
}
