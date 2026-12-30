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

// outsideID is the audit resource ID of what the platform has one of.
const outsideID = "platform"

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
	return recordOutside(ctx, db, audit.KindClusterCredential, clusterCredentialNote{Certificate: fingerprint,
		ValidFrom: from.UTC().Format(time.RFC3339), ValidUntil: until.UTC().Format(time.RFC3339)}, true)
}

// RecordSignInPage writes the audit row for the design Serendip gave the
// identity provider's sign-in page.
func RecordSignInPage(ctx context.Context, db *sql.DB, design string) error {
	return recordOutside(ctx, db, audit.KindSignInPage, map[string]string{"design": design}, false)
}

// RecordConfirmClient writes the audit row for the sign-in client people
// enter their password again through, now sending them back to callback.
func RecordConfirmClient(ctx context.Context, db *sql.DB, callback string) error {
	return recordOutside(ctx, db, audit.KindSignInPage, map[string]string{"passwordAgain": callback}, false)
}

// RecordIdentityCredential writes the audit row for the credential Serendip
// makes for itself in the identity provider, whose secret is in the cluster
// under name: one before it's made, however
// often that's tried in a row, and one with done each time it was.
func RecordIdentityCredential(ctx context.Context, db *sql.DB, name string, done bool) error {
	state := "being made"
	if done {
		state = "made"
	}
	return recordOutside(ctx, db, audit.KindIdentityCredential, map[string]string{"secret": name, "state": state}, !done)
}

// RecordIdentitySetup writes the audit row for what Serendip makes or puts
// back in the identity provider: one before it's done, however often that's
// tried in a row, and one with done each time it was. The row before it may
// be about something else, so it isn't what this one changed.
func RecordIdentitySetup(ctx context.Context, db *sql.DB, what string, done bool) error {
	state := "being changed"
	if done {
		state = "changed"
	}
	return recordOutsideRow(ctx, db, audit.KindIdentitySetup, map[string]string{"what": what, "state": state}, !done, false)
}

// RecordIdentityConsole writes the audit row for the identity provider's own
// console being opened on the server at url, or closed: what's done in there
// has no entry here.
func RecordIdentityConsole(ctx context.Context, db *sql.DB, url string, open bool) error {
	state := "closed"
	if open {
		state = "opened"
	}
	return recordOutsideRow(ctx, db, audit.KindIdentitySetup, map[string]string{"what": "the identity provider's own console at " + url, "state": state}, false, false)
}

// recordOutside writes the audit row of a change made outside the store to
// the platform's one thing of kind. once leaves out a row that says what the
// last one did.
func recordOutside(ctx context.Context, db *sql.DB, kind resource.Kind, note any, once bool) error {
	return recordOutsideRow(ctx, db, kind, note, once, true)
}

// recordOutsideRow is recordOutside; follows says that the last row is what
// this change replaced.
func recordOutsideRow(ctx context.Context, db *sql.DB, kind resource.Kind, note any, once, follows bool) error {
	fail := func(err error) error { return fmt.Errorf("sqlite: record a change of %s: %w", kind, err) }
	after, err := json.Marshal(note)
	if err != nil {
		return fail(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fail(err)
	}
	defer tx.Rollback()
	var last sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT after FROM audit_log WHERE kind = ? AND resource_id = ? ORDER BY at DESC, rowid DESC LIMIT 1`,
		string(kind), outsideID).Scan(&last)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fail(err)
	}
	if once && last.String == string(after) {
		return nil
	}
	var before json.RawMessage
	if last.Valid && follows {
		before = json.RawMessage(last.String)
	}
	if err := writeAudit(ctx, tx, audit.Record{
		ID: id.New(), Actor: audit.ActorFrom(ctx), Interface: audit.InterfaceFrom(ctx),
		Kind: string(kind), ResourceID: outsideID,
		Before: before, After: after, At: time.Now().UTC(),
	}); err != nil {
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}
	return nil
}
