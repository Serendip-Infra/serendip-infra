package sqlite

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// NodeTokenPrefix marks a node's agent credential (specs/031 plan
// decision 3): the prefix and 32 random bytes, base64url without padding.
const NodeTokenPrefix = "snode_"

// nodeCredentialKind is the audit kind of a credential's issue and
// revocation. A credential isn't a resource; its rows name the Node.
const nodeCredentialKind = string(audit.KindNodeCredential)

// ErrNoNodeCredential is returned by ResolveNodeCredential for a token
// that isn't a live credential: unknown, malformed, revoked, or its Node
// gone. Callers answer one generic 401 for all of them.
var ErrNoNodeCredential = errors.New("sqlite: no such node credential")

// ErrNodeNotFound is returned by IssueNodeCredential when nodeID names no
// Node: a credential is never issued for nothing.
var ErrNodeNotFound = errors.New("sqlite: no such node")

// NodeTokenHash is the hex SHA-256 of a token: the only form the store
// keeps.
func NodeTokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// IssueNodeCredential makes a new credential for the Node nodeID and
// returns its token, the only time the token exists outside the agent.
// It revokes any live credential the Node already has, so each Node has
// at most one. Audited under the Node's ID, without the token or its
// hash.
func IssueNodeCredential(ctx context.Context, db *sql.DB, nodeID string) (string, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("sqlite: issue node credential: begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful Commit
	token, err := issueNodeCredential(ctx, tx, nodeID)
	if err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("sqlite: issue node credential: commit: %w", err)
	}
	return token, nil
}

// IssueNodeCredentialIn is IssueNodeCredential inside t, so a redeemed
// invitation's Node, its role assignment and its credential are written
// all or nothing. t must be open on db.
func IssueNodeCredentialIn(ctx context.Context, t store.Tx, db *sql.DB, nodeID string) (string, error) {
	tx, err := sqliteTx(t, db)
	if err != nil {
		return "", err
	}
	return issueNodeCredential(ctx, tx.tx, nodeID)
}

func issueNodeCredential(ctx context.Context, tx *sql.Tx, nodeID string) (string, error) {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM resources WHERE id = ? AND kind = ?`,
		nodeID, string(resource.KindNode)).Scan(&n); err != nil {
		return "", fmt.Errorf("sqlite: issue node credential: look up node: %w", err)
	}
	if n == 0 {
		return "", ErrNodeNotFound
	}
	now := time.Now().UTC()
	if _, err := revokeNodeCredential(ctx, tx, nodeID, now); err != nil {
		return "", err
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("sqlite: issue node credential: random: %w", err)
	}
	token := NodeTokenPrefix + base64.RawURLEncoding.EncodeToString(b)
	if _, err := tx.ExecContext(ctx, `INSERT INTO node_credentials (token_hash, node_id, issued_at) VALUES (?, ?, ?)`,
		NodeTokenHash(token), nodeID, now.Format(timeLayout)); err != nil {
		return "", fmt.Errorf("sqlite: issue node credential: %w", err)
	}
	if err := auditNodeCredential(ctx, tx, nodeID, nil, map[string]any{"issuedAt": now}, now); err != nil {
		return "", err
	}
	return token, nil
}

// ResolveNodeCredential returns the Node a live token belongs to. It
// reads the table on every call (no cache), so a revoked token is refused
// on its next request. A credential whose Node is gone, Rejected or
// Removed resolves to nothing too, whether or not it was revoked:
// revocation isn't the only guard.
func ResolveNodeCredential(ctx context.Context, db *sql.DB, token string) (string, error) {
	if !strings.HasPrefix(token, NodeTokenPrefix) || len(token) == len(NodeTokenPrefix) {
		return "", ErrNoNodeCredential
	}
	var nodeID string
	err := db.QueryRowContext(ctx, `
		SELECT c.node_id FROM node_credentials c
		JOIN resources r ON r.id = c.node_id AND r.kind = ?
		WHERE c.token_hash = ? AND c.revoked_at IS NULL
		  AND COALESCE(json_extract(r.status, '$.phase'), '') NOT IN (?, ?)`,
		string(resource.KindNode), NodeTokenHash(token),
		string(resource.NodeRejected), string(resource.NodeRemoved)).Scan(&nodeID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNoNodeCredential
	}
	if err != nil {
		return "", fmt.Errorf("sqlite: resolve node credential: %w", err)
	}
	return nodeID, nil
}

// RevokeNodeCredential revokes the Node's live credential, if it has one,
// and reports whether it did. Revoking again is a no-op (false, nil).
// Used on a rejected join, on removal, and by an Owner.
func RevokeNodeCredential(ctx context.Context, db *sql.DB, nodeID string) (bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("sqlite: revoke node credential: begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful Commit
	revoked, err := revokeNodeCredential(ctx, tx, nodeID, time.Now().UTC())
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("sqlite: revoke node credential: commit: %w", err)
	}
	return revoked, nil
}

// RevokeNodeCredentialIn is RevokeNodeCredential inside t, so a Node's
// phase change and its revocation commit together. t must be open on db.
func RevokeNodeCredentialIn(ctx context.Context, t store.Tx, db *sql.DB, nodeID string) (bool, error) {
	tx, err := sqliteTx(t, db)
	if err != nil {
		return false, err
	}
	return revokeNodeCredential(ctx, tx.tx, nodeID, time.Now().UTC())
}

func revokeNodeCredential(ctx context.Context, tx *sql.Tx, nodeID string, now time.Time) (bool, error) {
	var issued string
	err := tx.QueryRowContext(ctx, `SELECT issued_at FROM node_credentials WHERE node_id = ? AND revoked_at IS NULL`, nodeID).Scan(&issued)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("sqlite: revoke node credential: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE node_credentials SET revoked_at = ? WHERE node_id = ? AND revoked_at IS NULL`,
		now.Format(timeLayout), nodeID); err != nil {
		return false, fmt.Errorf("sqlite: revoke node credential: %w", err)
	}
	if err := auditNodeCredential(ctx, tx, nodeID, map[string]any{"issuedAt": issued},
		map[string]any{"issuedAt": issued, "revokedAt": now}, now); err != nil {
		return false, err
	}
	return true, nil
}

// auditNodeCredential records an issue or a revocation. The record holds
// times only: never the token, never its hash (plan decision 7).
func auditNodeCredential(ctx context.Context, tx *sql.Tx, nodeID string, before, after map[string]any, now time.Time) error {
	enc := func(v map[string]any) (json.RawMessage, error) {
		if v == nil {
			return nil, nil
		}
		return json.Marshal(v)
	}
	b, err := enc(before)
	if err != nil {
		return fmt.Errorf("sqlite: marshal node credential audit: %w", err)
	}
	a, err := enc(after)
	if err != nil {
		return fmt.Errorf("sqlite: marshal node credential audit: %w", err)
	}
	return writeAudit(ctx, tx, audit.Record{
		ID:             id.New(),
		Actor:          audit.ActorFrom(ctx),
		Interface:      audit.InterfaceFrom(ctx),
		Kind:           nodeCredentialKind,
		ResourceID:     nodeID,
		Before:         b,
		After:          a,
		At:             now,
		RequestID:      audit.RequestIDFrom(ctx),
		ActorSubject:   audit.SubjectFrom(ctx),
		ActorSponsor:   audit.SponsorFrom(ctx),
		Cause:          audit.CauseFrom(ctx),
		PolicyDecision: audit.PolicyDecisionFrom(ctx),
	})
}
