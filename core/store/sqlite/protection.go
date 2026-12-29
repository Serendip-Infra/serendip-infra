package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Protection is store.ProtectionStore over platform_protection (migration
// 0025).
type Protection struct{ db *sql.DB }

// NewProtection returns the protection setting's store on db.
func NewProtection(db *sql.DB) *Protection { return &Protection{db: db} }

var _ store.ProtectionStore = (*Protection)(nil)

// protectionAuditID is the one setting's ID in the audit log.
const protectionAuditID = "platform"

// protectionNote is what an audit row holds of the setting. InCluster stands
// outside Status, so that the protection going missing or coming back is an
// entry of its own and not a status write, which activity shows less of.
type protectionNote struct {
	Mode      resource.ProtectionMode      `json:"mode,omitempty"`
	InCluster resource.ProtectionInCluster `json:"inCluster,omitempty"`
	Status    *resource.ProtectionStatus   `json:"status,omitempty"`
}

// GetProtection reads the setting.
func (p *Protection) GetProtection(ctx context.Context) (resource.ProtectionSetting, error) {
	return readProtection(ctx, p.db)
}

func readProtection(ctx context.Context, q queryRower) (resource.ProtectionSetting, error) {
	var s resource.ProtectionSetting
	var status, at string
	var observed int64
	if err := q.QueryRowContext(ctx, `SELECT mode, generation, observed_generation, status, updated_by, updated_at FROM platform_protection WHERE id = 1`).
		Scan(&s.Mode, &s.Generation, &observed, &status, &s.UpdatedBy, &at); err != nil {
		return s, fmt.Errorf("sqlite: protection: %w", err)
	}
	if err := json.Unmarshal([]byte(status), &s.Status); err != nil {
		return s, fmt.Errorf("sqlite: protection: status: %w", err)
	}
	s.Status.ObservedGeneration = observed
	if at != "" {
		var err error
		if s.UpdatedAt, err = time.Parse(parseLayout, at); err != nil {
			return s, fmt.Errorf("sqlite: protection: updated_at: %w", err)
		}
	}
	return s, nil
}

// PutProtection stores mode (store.ProtectionStore).
func (p *Protection) PutProtection(ctx context.Context, mode resource.ProtectionMode, generation *int64) (resource.ProtectionSetting, error) {
	fail := func(err error) (resource.ProtectionSetting, error) {
		return resource.ProtectionSetting{}, fmt.Errorf("sqlite: put protection: %w", err)
	}
	if err := mode.Validate(); err != nil {
		return fail(err)
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return fail(err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	s, err := readProtection(ctx, tx)
	if err != nil {
		return fail(err)
	}
	if generation != nil && *generation != s.Generation {
		return fail(fmt.Errorf("generation %d, stored %d: %w", *generation, s.Generation, store.ErrConflict))
	}
	if s.Mode == mode {
		return s, nil
	}
	before := protectionNote{Mode: s.Mode}
	s.Mode, s.UpdatedBy, s.UpdatedAt = mode, audit.ActorFrom(ctx), time.Now().UTC()
	s.Generation++
	if _, err := tx.ExecContext(ctx, `UPDATE platform_protection SET mode = ?, generation = ?, updated_by = ?, updated_at = ? WHERE id = 1`,
		string(s.Mode), s.Generation, s.UpdatedBy, s.UpdatedAt.Format(timeLayout)); err != nil {
		return fail(err)
	}
	if err := auditProtection(ctx, tx, before, protectionNote{Mode: mode}, s.UpdatedAt); err != nil {
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}
	return s, nil
}

// SetProtectionStatus writes the reconciler's status (store.ProtectionStore).
func (p *Protection) SetProtectionStatus(ctx context.Context, st resource.ProtectionStatus) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sqlite: set protection status: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	if err := setProtectionStatusIn(ctx, tx, st, time.Now().UTC()); err != nil {
		return fmt.Errorf("sqlite: set protection status: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("sqlite: set protection status: %w", err)
	}
	return nil
}

func setProtectionStatusIn(ctx context.Context, tx *sql.Tx, st resource.ProtectionStatus, at time.Time) error {
	was, err := readProtection(ctx, tx)
	if err != nil {
		return err
	}
	if st.ObservedGeneration > was.Generation {
		return fmt.Errorf("observed generation %d, stored generation %d: %w", st.ObservedGeneration, was.Generation, resource.ErrValidation)
	}
	if st.ObservedGeneration < was.Status.ObservedGeneration {
		return fmt.Errorf("observed generation %d is behind the stored status's %d: %w", st.ObservedGeneration, was.Status.ObservedGeneration, store.ErrConflict)
	}
	before, err := json.Marshal(was.Status)
	if err != nil {
		return err
	}
	after, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if bytes.Equal(before, after) {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE platform_protection SET status = ?, observed_generation = ? WHERE id = 1`,
		string(after), st.ObservedGeneration); err != nil {
		return err
	}
	return auditProtection(ctx, tx, protectionNote{InCluster: was.Status.InCluster, Status: &was.Status},
		protectionNote{InCluster: st.InCluster, Status: &st}, at)
}

func auditProtection(ctx context.Context, tx *sql.Tx, before, after protectionNote, at time.Time) error {
	b, err := json.Marshal(before)
	if err != nil {
		return err
	}
	a, err := json.Marshal(after)
	if err != nil {
		return err
	}
	return writeAudit(ctx, tx, audit.Record{
		ID: id.New(), Actor: audit.ActorFrom(ctx), Interface: audit.InterfaceFrom(ctx),
		Kind: string(resource.KindProtection), ResourceID: protectionAuditID,
		Before: b, After: a, At: at,
		PolicyDecision: audit.PolicyDecisionFrom(ctx), RequestID: audit.RequestIDFrom(ctx),
		ActorSubject: audit.SubjectFrom(ctx), ActorSponsor: audit.SponsorFrom(ctx), Cause: audit.CauseFrom(ctx),
	})
}
