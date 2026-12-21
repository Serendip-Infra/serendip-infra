package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// PlatformRecoveryPointDeleteGuard refuses deleting a platform backup
// that's being made (spec 038): the services may be stopped for it, and
// its record is what starts them again. It's a DeleteGuard.
func PlatformRecoveryPointDeleteGuard(ctx context.Context, q graph.Queryer, id string, _ json.RawMessage) error {
	var settled bool
	if err := q.QueryRowContext(ctx, `SELECT coalesce(json_extract(status, '$.settled'), 0) FROM resources WHERE kind = 'PlatformRecoveryPoint' AND id = ?`, id).Scan(&settled); err != nil {
		return fmt.Errorf("sqlite: read PlatformRecoveryPoint %s before its delete: %w", id, err)
	}
	if !settled {
		return fmt.Errorf("%w: the platform backup hasn't ended; delete it once it has", store.ErrInUse)
	}
	return nil
}

// VaultMark is what this install knows of a vault's owner mark at
// location. Nil means it never held the mark there.
func VaultMark(ctx context.Context, db *sql.DB, vaultID, location string) (*resource.VaultMark, error) {
	var doc []byte
	err := db.QueryRowContext(ctx, `SELECT mark FROM vault_marks WHERE vault_id = ?`, vaultID).Scan(&doc)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	var m resource.VaultMark
	if err == nil {
		err = json.Unmarshal(doc, &m)
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: owner mark of BackupVault %s: %w", vaultID, err)
	}
	if m.Location != location {
		return nil, nil
	}
	return &m, nil
}

// SaveVaultMark records m for a vault, in place of what was known. It
// isn't a resource, so the caller records a change in the audit log.
func SaveVaultMark(ctx context.Context, db *sql.DB, vaultID string, m resource.VaultMark) error {
	doc, err := json.Marshal(m)
	if err == nil {
		_, err = db.ExecContext(ctx, `INSERT INTO vault_marks (vault_id, mark) VALUES (?, ?) ON CONFLICT (vault_id) DO UPDATE SET mark = excluded.mark`, vaultID, doc)
	}
	if err != nil {
		return fmt.Errorf("sqlite: save owner mark of BackupVault %s: %w", vaultID, err)
	}
	return nil
}

// PlatformRestore is the restore this store came from, or nil when it never
// was restored. An error must be taken as paused: the store can't say it
// isn't.
func PlatformRestore(ctx context.Context, db *sql.DB) (*resource.PlatformRestore, error) {
	var doc []byte
	var version int64
	err := db.QueryRowContext(ctx, `SELECT restore, version FROM platform_restore WHERE id = 1`).Scan(&doc, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	var r resource.PlatformRestore
	if err == nil {
		err = json.Unmarshal(doc, &r)
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: platform restore: %w", err)
	}
	r.Version = version
	return &r, nil
}

// SavePlatformRestore writes r if the stored one still has r.Version (0:
// there's none yet), and answers it with its new version. Otherwise it's
// store.ErrConflict. It isn't a resource, so the caller records the change
// in the audit log.
func SavePlatformRestore(ctx context.Context, db *sql.DB, r resource.PlatformRestore) (resource.PlatformRestore, error) {
	was := r.Version
	r.Version++
	doc, err := json.Marshal(r)
	if err != nil {
		return r, fmt.Errorf("sqlite: save platform restore: %w", err)
	}
	query, args := `UPDATE platform_restore SET restore = ?, version = ? WHERE id = 1 AND version = ?`, []any{doc, r.Version, was}
	if was == 0 {
		query, args = `INSERT INTO platform_restore (id, restore, version) VALUES (1, ?, ?) ON CONFLICT DO NOTHING`, args[:2]
	}
	res, err := db.ExecContext(ctx, query, args...)
	if err != nil {
		return r, fmt.Errorf("sqlite: save platform restore: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return r, fmt.Errorf("sqlite: save platform restore: %w", err)
	} else if n == 0 {
		return r, fmt.Errorf("sqlite: save platform restore: %w", store.ErrConflict)
	}
	return r, nil
}

// ResumePlatformRestore records a person's resume, r being the restore as
// reviewed with ResumedAt, ResumedBy and Volumes set: it's written only if
// the stored one is still paused at r.Version, otherwise it's
// store.ErrConflict. The resume and its audit row are one transaction, so
// none goes unrecorded (spec 038 plan decision 11). also, when not nil,
// writes in the same transaction what the resume decided (the Volumes'
// choices), through stores on db: its error undoes the resume.
func ResumePlatformRestore(ctx context.Context, db *sql.DB, r resource.PlatformRestore, also func(store.Tx) error) (resource.PlatformRestore, error) {
	if r.ResumedAt == nil || r.ResumedBy == "" || r.Version < 1 {
		return r, errors.New("sqlite: resume platform restore: needs the reviewed version, when and who")
	}
	err := NewDB(db).Atomically(ctx, func(t store.Tx) error {
		tx, err := sqliteTx(t, db)
		if err != nil {
			return err
		}
		r, err = resumeIn(ctx, tx.tx, r)
		if err == nil && also != nil {
			err = also(t)
		}
		return err
	})
	return r, err
}

func resumeIn(ctx context.Context, tx *sql.Tx, r resource.PlatformRestore) (resource.PlatformRestore, error) {
	was, err := readRestore(ctx, tx)
	if err != nil {
		return r, err
	}
	if was == nil || !was.Paused() || was.Version != r.Version {
		return r, fmt.Errorf("sqlite: resume platform restore: %w", store.ErrConflict)
	}
	r.Version++
	doc, err := json.Marshal(r)
	if err != nil {
		return r, fmt.Errorf("sqlite: resume platform restore: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE platform_restore SET restore = ?, version = ? WHERE id = 1 AND version = ?`, doc, r.Version, was.Version); err != nil {
		return r, fmt.Errorf("sqlite: resume platform restore: %w", err)
	}
	before, err := json.Marshal(map[string]any{"platformRestore": was})
	if err != nil {
		return r, fmt.Errorf("sqlite: resume platform restore: %w", err)
	}
	after, err := json.Marshal(map[string]any{"platformRestore": r})
	if err != nil {
		return r, fmt.Errorf("sqlite: resume platform restore: %w", err)
	}
	if err := writeAudit(ctx, tx, audit.Record{
		ID: id.New(), Actor: audit.ActorFrom(ctx), Interface: audit.InterfaceFrom(ctx),
		Kind: string(resource.KindPlatformRecoveryPoint), ResourceID: r.RecoveryPoint,
		Before: before, After: after, At: r.ResumedAt.UTC(),
		PolicyDecision: audit.PolicyDecisionFrom(ctx), RequestID: audit.RequestIDFrom(ctx),
		ActorSubject: audit.SubjectFrom(ctx), ActorSponsor: audit.SponsorFrom(ctx), Cause: audit.CauseFrom(ctx),
	}); err != nil {
		return r, err
	}
	return r, nil
}

// TouchPlatformRestore moves a paused restore's version on, so a resume
// made on a review read before a change the review shows (an Approval
// cancelled) is refused. It answers the new version; a restore no longer
// paused, or none, is store.ErrConflict.
func TouchPlatformRestore(ctx context.Context, db *sql.DB) (int64, error) {
	var v int64
	err := db.QueryRowContext(ctx, `UPDATE platform_restore SET version = version + 1
		WHERE id = 1 AND json_extract(restore, '$.resumedAt') IS NULL RETURNING version`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		err = store.ErrConflict
	}
	if err != nil {
		return 0, fmt.Errorf("sqlite: touch platform restore: %w", err)
	}
	return v, nil
}

// RestoredImages is reconcile.RestoredImageStore over the store: the
// Images of the restore this install came from, once it's resumed.
type RestoredImages struct{ DB *sql.DB }

// RestoredImages answers the resumed restore's Images; none before the
// resume, or for an install never restored.
func (s RestoredImages) RestoredImages(ctx context.Context) ([]resource.RestoreImage, error) {
	r, err := readRestore(ctx, s.DB)
	if err != nil || r == nil || r.Paused() {
		return nil, err
	}
	return r.Images, nil
}

// SaveRestoredImage replaces the Image of img's Component. It's how far
// the image is, as a status is: not audited, while the Build it starts
// is. The review's version doesn't move: it's resumed already.
func (s RestoredImages) SaveRestoredImage(ctx context.Context, img resource.RestoreImage) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sqlite: save restored image: begin: %w", err)
	}
	defer tx.Rollback()
	r, err := readRestore(ctx, tx)
	if err != nil {
		return err
	}
	i := -1
	if r != nil && !r.Paused() {
		i = slices.IndexFunc(r.Images, func(o resource.RestoreImage) bool { return o.Component == img.Component && o.Image == img.Image })
	}
	if i < 0 {
		return fmt.Errorf("sqlite: save restored image: component %s: %w", img.Component, store.ErrNotFound)
	}
	r.Images[i] = img
	doc, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("sqlite: save restored image: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE platform_restore SET restore = ? WHERE id = 1`, doc); err != nil {
		return fmt.Errorf("sqlite: save restored image: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("sqlite: save restored image: commit: %w", err)
	}
	return nil
}

// RestoredReleases is reconcile.RestoredReleaseStore over the store: the
// apps' releases the restore brought back (spec 038 plan decision 13).
type RestoredReleases struct{ DB *sql.DB }

// RestoredReleases answers every release the restore brought, without
// its content, by Component then name, and when the backup was made: zero
// and none for an install never restored.
func (s RestoredReleases) RestoredReleases(ctx context.Context) (time.Time, []resource.SavedRelease, error) {
	r, err := readRestore(ctx, s.DB)
	if err != nil || r == nil {
		return time.Time{}, nil, err
	}
	rs, err := s.query(ctx, `SELECT component, name, created, image, NULL, put_at IS NOT NULL FROM restored_releases ORDER BY component, name`)
	return r.BackupAt, rs, err
}

// ReleasesToPut answers comp's releases with their content.
func (s RestoredReleases) ReleasesToPut(ctx context.Context, comp string) ([]resource.SavedRelease, error) {
	return s.query(ctx, `SELECT component, name, created, image, content, put_at IS NOT NULL FROM restored_releases WHERE component = ? ORDER BY name`, comp)
}

func (s RestoredReleases) query(ctx context.Context, q string, args ...any) ([]resource.SavedRelease, error) {
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: restored releases: %w", err)
	}
	defer rows.Close()
	var out []resource.SavedRelease
	for rows.Next() {
		var r resource.SavedRelease
		var created string
		var content []byte
		if err := rows.Scan(&r.Component, &r.Name, &created, &r.Image, &content, &r.Put); err != nil {
			return nil, fmt.Errorf("sqlite: restored releases: %w", err)
		}
		if r.Created, err = time.Parse(time.RFC3339Nano, created); err != nil {
			return nil, fmt.Errorf("sqlite: restored release %s: created: %w", r.Name, err)
		}
		if content != nil {
			r.Content = content
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: restored releases: %w", err)
	}
	return out, nil
}

// MarkReleasesPut records that comp's releases are back on the platform,
// and lets their content go: the platform holds it again. Like an image's
// state it's how far the restore is, not audited (RP-277).
func (s RestoredReleases) MarkReleasesPut(ctx context.Context, comp string, at time.Time) error {
	if _, err := s.DB.ExecContext(ctx, `UPDATE restored_releases SET put_at = ?, content = X'' WHERE component = ? AND put_at IS NULL`,
		at.UTC().Format(time.RFC3339Nano), comp); err != nil {
		return fmt.Errorf("sqlite: mark component %s's releases put back: %w", comp, err)
	}
	return nil
}

// VaultMarks is reconcile.VaultMarks over the store.
type VaultMarks struct{ DB *sql.DB }

func (v VaultMarks) Install(ctx context.Context) (string, error) { return InstanceID(ctx, v.DB) }

func (v VaultMarks) Mark(ctx context.Context, vaultID, location string) (*resource.VaultMark, error) {
	return VaultMark(ctx, v.DB, vaultID, location)
}

// SaveMark records the change in the audit log first, so none goes
// unrecorded.
func (v VaultMarks) SaveMark(ctx context.Context, vaultID string, m resource.VaultMark) error {
	after, err := json.Marshal(map[string]any{"platformBackupMark": m})
	if err != nil {
		return fmt.Errorf("sqlite: save owner mark of BackupVault %s: %w", vaultID, err)
	}
	if err := RecordExternalChange(ctx, v.DB, string(resource.KindBackupVault), vaultID, after); err != nil {
		return err
	}
	return SaveVaultMark(ctx, v.DB, vaultID, m)
}

// CountKinds is how many resources of each kind the store holds.
func CountKinds(ctx context.Context, db *sql.DB) (map[string]int, error) {
	rows, err := db.QueryContext(ctx, `SELECT kind, count(*) FROM resources GROUP BY kind`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: count resources: %w", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var kind string
		var n int
		if err := rows.Scan(&kind, &n); err != nil {
			return nil, fmt.Errorf("sqlite: count resources: %w", err)
		}
		out[kind] = n
	}
	return out, rows.Err()
}
