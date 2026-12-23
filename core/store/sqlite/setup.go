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
	"github.com/serendip-infra/serendip-infra/core/store"
)

// ErrSetupMove is a setup change its current state doesn't allow, such as
// starting again after done.
var ErrSetupMove = errors.New("setup can't move to that state")

// Setup is this install's first setup, or nil when the store has none yet:
// a new store, or one from before spec 033 not yet recognised.
func Setup(ctx context.Context, db *sql.DB) (*resource.Setup, error) {
	return readSetup(ctx, db)
}

type queryRower interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func readSetup(ctx context.Context, q queryRower) (*resource.Setup, error) {
	var doc []byte
	var version int64
	err := q.QueryRowContext(ctx, `SELECT setup, version FROM setup WHERE id = 1`).Scan(&doc, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	var s resource.Setup
	if err == nil {
		err = json.Unmarshal(doc, &s)
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: setup: %w", err)
	}
	s.Version = version
	return &s, nil
}

// SaveSetup writes s if the stored one still has s.Version (0: there's none
// yet) and its state may move to s.State, and answers s with its new
// version. A stale version is store.ErrConflict; a move the state doesn't
// allow is ErrSetupMove. The change and its audit row, with the actor and
// interface from ctx, are one transaction.
func SaveSetup(ctx context.Context, db *sql.DB, s resource.Setup) (resource.Setup, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return s, fmt.Errorf("sqlite: save setup: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	if s, err = saveSetupIn(ctx, tx, s); err != nil {
		return s, err
	}
	if err := tx.Commit(); err != nil {
		return s, fmt.Errorf("sqlite: save setup: %w", err)
	}
	return s, nil
}

// ConfirmSetup records a confirmed setup (spec 033 plan decision 9): s, in
// state installing, then also's writes, in one transaction, so a confirm
// that fails part-way leaves nothing and can be repeated. It also audits
// the first administrator's password being set, as passwordSet ("chosen"
// or "generated"): never the password.
func ConfirmSetup(ctx context.Context, db *sql.DB, s resource.Setup, passwordSet string, also func(store.Tx) error) (resource.Setup, error) {
	if s.State != resource.SetupInstalling || s.Choices == nil {
		return s, fmt.Errorf("sqlite: confirm setup: a confirm moves to %s with the choices", resource.SetupInstalling)
	}
	err := NewDB(db).Atomically(ctx, func(t store.Tx) error {
		tx, err := sqliteTx(t, db)
		if err != nil {
			return err
		}
		if s, err = saveSetupIn(ctx, tx.tx, s); err != nil {
			return err
		}
		after, err := json.Marshal(map[string]any{"firstAdministrator": map[string]string{
			"username": s.Choices.AdminUsername, "passwordSource": passwordSet}})
		if err != nil {
			return fmt.Errorf("sqlite: confirm setup: %w", err)
		}
		if err := writeAudit(ctx, tx.tx, auditRecord(ctx, "first-administrator", nil, after)); err != nil {
			return err
		}
		if also != nil {
			return also(t)
		}
		return nil
	})
	return s, err
}

func auditRecord(ctx context.Context, resourceID string, before, after []byte) audit.Record {
	return audit.Record{
		ID: id.New(), Actor: audit.ActorFrom(ctx), Interface: audit.InterfaceFrom(ctx),
		Kind: string(resource.KindSetup), ResourceID: resourceID,
		Before: before, After: after, At: time.Now().UTC(),
		PolicyDecision: audit.PolicyDecisionFrom(ctx), RequestID: audit.RequestIDFrom(ctx),
		ActorSubject: audit.SubjectFrom(ctx), ActorSponsor: audit.SponsorFrom(ctx), Cause: audit.CauseFrom(ctx),
	}
}

// saveSetupIn is SaveSetup inside tx, which the caller commits.
func saveSetupIn(ctx context.Context, tx *sql.Tx, s resource.Setup) (resource.Setup, error) {
	if err := s.Validate(); err != nil {
		return s, fmt.Errorf("sqlite: save setup: %w", err)
	}
	was, err := readSetup(ctx, tx)
	if err != nil {
		return s, err
	}
	switch {
	case was == nil && s.Version != 0, was != nil && was.Version != s.Version:
		return s, fmt.Errorf("sqlite: save setup: %w", store.ErrConflict)
	// A first write is a new install (notSetUp, or restoring), or an install
	// from before spec 033 adopted as done. Validate keeps Adopted to done.
	case was == nil && s.State != resource.SetupNotSetUp && s.State != resource.SetupRestoring && s.Adopted == "":
		return s, fmt.Errorf("sqlite: save setup: a new setup starts as %s or %s, or is adopted as %s, not %s: %w",
			resource.SetupNotSetUp, resource.SetupRestoring, resource.SetupDone, s.State, ErrSetupMove)
	case was != nil && !was.State.CanMove(s.State):
		return s, fmt.Errorf("sqlite: save setup: from %s to %s: %w", was.State, s.State, ErrSetupMove)
	}
	prev := s.Version
	s.Version++
	doc, err := json.Marshal(s)
	if err != nil {
		return s, fmt.Errorf("sqlite: save setup: %w", err)
	}
	if prev == 0 {
		_, err = tx.ExecContext(ctx, `INSERT INTO setup (id, setup, version) VALUES (1, ?, ?)`, doc, s.Version)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE setup SET setup = ?, version = ? WHERE id = 1 AND version = ?`, doc, s.Version, prev)
	}
	if err != nil {
		return s, fmt.Errorf("sqlite: save setup: %w", err)
	}
	var before []byte
	if was != nil {
		if before, err = json.Marshal(map[string]any{"setup": was.ForAudit()}); err != nil {
			return s, fmt.Errorf("sqlite: save setup: %w", err)
		}
	}
	after, err := json.Marshal(map[string]any{"setup": s.ForAudit()})
	if err != nil {
		return s, fmt.Errorf("sqlite: save setup: %w", err)
	}
	if err := writeAudit(ctx, tx, auditRecord(ctx, "setup", before, after)); err != nil {
		return s, err
	}
	return s, nil
}
