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
)

// clusterCredentialID is the audit resource ID of the one credential.
const clusterCredentialID = "platform"

// clusterCredentialNote is what an audit row says of a certificate. Never
// the certificate or its key.
type clusterCredentialNote struct {
	Certificate string `json:"certificate"`
	ValidFrom   string `json:"validFrom"`
	ValidUntil  string `json:"validUntil"`
}

// RecordClusterCredential writes the audit row for Serendip's own
// certificate in the cluster, unless the last row is about the same one
// (fingerprint). It's made outside the store, before a start or by a
// renewal, so the row follows it.
func RecordClusterCredential(ctx context.Context, db *sql.DB, fingerprint string, from, until time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sqlite: record the cluster credential: %w", err)
	}
	defer tx.Rollback()
	var last sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT after FROM audit_log WHERE kind = ? AND resource_id = ? ORDER BY at DESC, rowid DESC LIMIT 1`,
		string(audit.KindClusterCredential), clusterCredentialID).Scan(&last)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("sqlite: record the cluster credential: %w", err)
	}
	var before json.RawMessage
	if last.Valid {
		var was clusterCredentialNote
		if json.Unmarshal([]byte(last.String), &was) == nil && was.Certificate == fingerprint {
			return nil
		}
		before = json.RawMessage(last.String)
	}
	after, err := json.Marshal(clusterCredentialNote{Certificate: fingerprint,
		ValidFrom: from.UTC().Format(time.RFC3339), ValidUntil: until.UTC().Format(time.RFC3339)})
	if err != nil {
		return err
	}
	if err := writeAudit(ctx, tx, audit.Record{
		ID: id.New(), Actor: audit.ActorFrom(ctx), Interface: audit.InterfaceFrom(ctx),
		Kind: string(audit.KindClusterCredential), ResourceID: clusterCredentialID,
		Before: before, After: after, At: time.Now().UTC(),
	}); err != nil {
		return err
	}
	return tx.Commit()
}
