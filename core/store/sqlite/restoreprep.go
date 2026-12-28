package sqlite

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// ErrNewerStore: the store was written by a newer Serendip than this one.
var ErrNewerStore = errors.New("the store is newer than this Serendip")

// ErrAlreadyResumed: the store was prepared for this backup, and a person
// has resumed it since, so it's an install of its own now.
var ErrAlreadyResumed = errors.New("the store was restored from this backup and has been resumed since")

// RestoredBackup is the platform backup a store came from, as its vault
// tells it (spec 038 plan decision 8, step 7).
type RestoredBackup struct {
	// Restore is the record to keep. RecoveryPoint, BackupAt and
	// FromInstall are the backup's; RestoredAt is now (zero: the clock).
	Restore resource.PlatformRestore
	// Parts and Versions are the backup's, for its own record: the store
	// was copied while that backup was still under way.
	Parts    []resource.PlatformPartResult
	Versions resource.PlatformVersions
	// Releases are the apps' releases the backup holds (spec 038 plan
	// decision 13): none in a backup of format 1.
	Releases []resource.SavedRelease
}

// RestorePrep is what preparing a store did.
type RestorePrep struct {
	// Install is the store's new install ID.
	Install string
	// AlreadyDone: a run before prepared it for this backup, so nothing
	// was changed.
	AlreadyDone bool
	// From and To are the store's schema before and after its migrations.
	From, To int
	// Changed counts what was changed, by what it is.
	Changed map[string]int
}

// LatestSchema is the newest store schema this build knows.
func LatestSchema() (int, error) {
	names, err := migrationFilenames()
	if err != nil {
		return 0, err
	}
	latest := 0
	for _, n := range names {
		v, err := migrationVersion(n)
		if err != nil {
			return 0, fmt.Errorf("sqlite: migration filename %q: %w", n, err)
		}
		latest = max(latest, v)
	}
	return latest, nil
}

// StoreSchemaAt reads the schema of the store file at path without
// changing it: no journal mode, no migration.
func StoreSchemaAt(ctx context.Context, path string) (int, error) {
	var schema int
	err := readOnly(ctx, path, func(db *sql.DB) (err error) {
		schema, err = storeSchema(ctx, db, path)
		return err
	})
	return schema, err
}

func storeSchema(ctx context.Context, db *sql.DB, path string) (int, error) {
	var schema sql.NullInt64
	if err := db.QueryRowContext(ctx, `SELECT max(version) FROM schema_migrations`).Scan(&schema); err != nil {
		return 0, fmt.Errorf("sqlite: %s isn't a Serendip store: %w", path, err)
	}
	if !schema.Valid {
		return 0, fmt.Errorf("sqlite: %s isn't a Serendip store: no migrations", path)
	}
	return int(schema.Int64), nil
}

// readOnly runs fn on a read-only connection to the store file at path,
// which must exist: opening it never makes one.
func readOnly(ctx context.Context, path string, fn func(*sql.DB) error) error {
	fi, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("sqlite: store %s: %w", path, err)
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("sqlite: store %s: not a file", path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("sqlite: store %s: %w", path, err)
	}
	// Without a write-ahead log holding data, the file is all there is,
	// and immutable keeps SQLite from making any file beside it. With one,
	// the log must be read too.
	query := "immutable=1"
	if wal, err := os.Stat(path + "-wal"); err == nil && wal.Size() > 0 {
		query = "mode=ro"
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(abs), RawQuery: query}
	if filepath.VolumeName(abs) != "" {
		u.Path = "/" + u.Path // file:///D:/...
	}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return fmt.Errorf("sqlite: open %s: %w", path, err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, "PRAGMA busy_timeout=5000"); err != nil {
		return fmt.Errorf("sqlite: open %s: %w", path, err)
	}
	return fn(db)
}

// readRestoreState is the store's install ID and the restore it came from.
// A store with no install ID never made a backup.
func readRestoreState(ctx context.Context, q rowQuerier) (string, *resource.PlatformRestore, error) {
	var install string
	if err := q.QueryRowContext(ctx, `SELECT instance_id FROM instance WHERE id = 1`).Scan(&install); err != nil {
		return "", nil, fmt.Errorf("sqlite: the store's install: %w", err)
	}
	r, err := readRestore(ctx, q)
	if err != nil {
		return "", nil, err
	}
	return install, r, nil
}

// readRestore is the restore the store came from, or nil.
func readRestore(ctx context.Context, q rowQuerier) (*resource.PlatformRestore, error) {
	// Before migration 0016 there was no restore to come from.
	var tables int
	if err := q.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'platform_restore'`).Scan(&tables); err != nil {
		return nil, fmt.Errorf("sqlite: platform restore: %w", err)
	}
	if tables == 0 {
		return nil, nil
	}
	var doc []byte
	var version int64
	err := q.QueryRowContext(ctx, `SELECT restore, version FROM platform_restore WHERE id = 1`).Scan(&doc, &version)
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

// checkRestoreState says whether the store is already prepared for b, or
// why it can't be.
func checkRestoreState(install string, was *resource.PlatformRestore, b RestoredBackup) (done bool, err error) {
	same := was != nil && was.RecoveryPoint == b.Restore.RecoveryPoint && was.FromInstall == b.Restore.FromInstall
	switch {
	case same && was.Paused():
		return true, nil
	case same:
		return false, fmt.Errorf("sqlite: %w (at %s)", ErrAlreadyResumed, was.ResumedAt.UTC().Format(time.RFC3339))
	case install != b.Restore.FromInstall:
		return false, fmt.Errorf("sqlite: the store is install %s's, not the backup's (%s)", install, b.Restore.FromInstall)
	}
	return false, nil
}

// PrepareRestoredStore makes the store file at path, restored from b, this
// install's (spec 038 plan decisions 8 and 10). It refuses a store newer
// than this build (ErrNewerStore) or not the backup's, before writing
// anything. Then it runs the migrations, and in one transaction gives the
// store a new install ID, marks it paused and drops what belonged to the
// old cluster, each change audited as ctx's actor. Running it again for the
// same backup changes nothing more.
func PrepareRestoredStore(ctx context.Context, path string, b RestoredBackup) (out RestorePrep, err error) {
	if b.Restore.RecoveryPoint == "" || b.Restore.FromInstall == "" {
		return RestorePrep{}, errors.New("sqlite: prepare a restored store: the backup and its install are needed")
	}
	latest, err := LatestSchema()
	if err != nil {
		return RestorePrep{}, err
	}
	// Every check reads only, so a store refused is left as it was.
	var (
		from    int
		install string
		was     *resource.PlatformRestore
	)
	if err := readOnly(ctx, path, func(db *sql.DB) (err error) {
		if from, err = storeSchema(ctx, db, path); err != nil {
			return err
		}
		if from > latest || b.Versions.StoreSchema > latest {
			return fmt.Errorf("sqlite: %w: its schema is %d, and this Serendip knows up to %d; restore with a newer Serendip",
				ErrNewerStore, max(from, b.Versions.StoreSchema), latest)
		}
		if b.Versions.StoreSchema != 0 && from < b.Versions.StoreSchema {
			return fmt.Errorf("sqlite: the store's schema is %d, older than the backup's %d: it isn't the backup's store", from, b.Versions.StoreSchema)
		}
		install, was, err = readRestoreState(ctx, db)
		return err
	}); err != nil {
		return RestorePrep{}, err
	}
	done, err := checkRestoreState(install, was, b)
	if err != nil {
		return RestorePrep{}, err
	}
	out = RestorePrep{From: from, To: latest, Install: install, AlreadyDone: done, Changed: map[string]int{}}
	if done {
		// The one transaction committed after the migrations: nothing is
		// left to do, so the file isn't even opened for writing.
		return out, nil
	}

	db, err := Open(ctx, path)
	if err != nil {
		return RestorePrep{}, err
	}
	// The restore moves the store file alone into place, so everything
	// must be in it, not in the write-ahead log beside it.
	defer func() {
		if err == nil {
			_, err = db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
		}
		if cerr := db.Close(); err == nil && cerr != nil {
			err = cerr
		}
		if err != nil {
			out, err = RestorePrep{}, fmt.Errorf("sqlite: prepare a restored store: %w", err)
		}
	}()
	if err = Migrate(ctx, db); err != nil {
		return out, err
	}

	now := b.Restore.RestoredAt.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	err = NewDB(db).Atomically(ctx, func(t store.Tx) error {
		tx, err := sqliteTx(t, db)
		if err != nil {
			return err
		}
		// Checked again inside the transaction: the restore command keeps
		// serendipd stopped, but nothing else should go unseen either.
		install2, was2, err := readRestoreState(ctx, tx.tx)
		if err != nil {
			return err
		}
		if install2 != install || restoreVersion(was2) != restoreVersion(was) {
			return fmt.Errorf("the store changed while it was being prepared: %w", store.ErrConflict)
		}
		p := restorePrep{ctx: ctx, t: t, tx: tx.tx, db: db, b: b, now: now, changed: out.Changed}
		if out.Install, err = p.newInstall(was); err != nil {
			return err
		}
		if err := p.keepReleases(); err != nil {
			return err
		}
		return p.dropOldCluster()
	})
	return out, err
}

// httpsNotApplied makes the HTTPS setting's conditions unknown: they said
// how the old cluster served it, and nothing of it is served here until
// its reconciler runs after the resume (spec 034 T017). The old machine's
// addresses the gateway took connections on go too: the reconciler would
// otherwise keep them through a failed first look (T022's review). The
// setting itself, and the issuer sign-in last moved to, stay: the
// reconciler reads them.
func (p restorePrep) httpsNotApplied() error {
	s, exists, err := readHTTPS(p.ctx, p.tx)
	if err != nil || !exists || (len(s.Status.Conditions) == 0 && len(s.Status.GatewayAddresses) == 0 && s.Status.GatewayDomain == "") {
		return err
	}
	before, err := json.Marshal(s.Status)
	if err != nil {
		return fmt.Errorf("https: %w", err)
	}
	s.Status.GatewayAddresses, s.Status.GatewayDomain = nil, ""
	for i := range s.Status.Conditions {
		c := &s.Status.Conditions[i]
		c.Status, c.Reason, c.LastTransitionTime = resource.ConditionUnknown, resource.ReasonRestoredFrom, p.now
		c.Message = "restored from a platform backup, and not applied on this cluster yet: it's applied after the resume"
	}
	after, err := json.Marshal(s.Status)
	if err != nil {
		return fmt.Errorf("https: %w", err)
	}
	if _, err := p.tx.ExecContext(p.ctx, `UPDATE platform_https SET status = ? WHERE id = 1`, string(after)); err != nil {
		return fmt.Errorf("https: %w", err)
	}
	beforeAudit, err := json.Marshal(map[string]any{"status": json.RawMessage(before)})
	if err != nil {
		return fmt.Errorf("https: %w", err)
	}
	afterAudit, err := json.Marshal(map[string]any{"status": json.RawMessage(after)})
	if err != nil {
		return fmt.Errorf("https: %w", err)
	}
	if err := writeAudit(p.ctx, p.tx, httpsAuditRecord(p.ctx, httpsAuditSetting, beforeAudit, afterAudit, p.now)); err != nil {
		return err
	}
	p.changed["https"]++
	return nil
}

// protectionNotApplied does the same for the protection setting (spec 035):
// the old cluster held it, and nobody has looked at this one.
func (p restorePrep) protectionNotApplied() error {
	s, err := readProtection(p.ctx, p.tx)
	if err != nil || (s.Status.InCluster == "" && len(s.Status.Conditions) == 0) {
		return err
	}
	s.Status.InCluster = ""
	for i := range s.Status.Conditions {
		c := &s.Status.Conditions[i]
		c.Status, c.Reason, c.LastTransitionTime = resource.ConditionUnknown, resource.ReasonRestoredFrom, p.now
		c.Message = "restored from a platform backup, and not applied on this cluster yet: it's applied after the resume"
	}
	if err := setProtectionStatusIn(p.ctx, p.tx, s.Status, p.now); err != nil {
		return fmt.Errorf("protection: %w", err)
	}
	p.changed["protection"]++
	return nil
}

type restorePrep struct {
	ctx     context.Context
	t       store.Tx
	tx      *sql.Tx
	db      *sql.DB
	b       RestoredBackup
	now     time.Time
	changed map[string]int
}

// newInstall gives the store a new install ID and records the restore,
// which pauses it.
func (p restorePrep) newInstall(was *resource.PlatformRestore) (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("install id: random: %w", err)
	}
	install := hex.EncodeToString(raw)
	if _, err := p.tx.ExecContext(p.ctx, `UPDATE instance SET instance_id = ? WHERE id = 1`, install); err != nil {
		return "", fmt.Errorf("install id: %w", err)
	}
	r := p.b.Restore
	r.RestoredAt, r.ResumedAt, r.ResumedBy = p.now, nil, ""
	r.Version = 1
	if was != nil {
		r.Version = was.Version + 1
	}
	doc, err := json.Marshal(r)
	if err != nil {
		return "", fmt.Errorf("platform restore: %w", err)
	}
	if _, err := p.tx.ExecContext(p.ctx, `INSERT INTO platform_restore (id, restore, version) VALUES (1, ?, ?)
		ON CONFLICT (id) DO UPDATE SET restore = excluded.restore, version = excluded.version`, doc, r.Version); err != nil {
		return "", fmt.Errorf("platform restore: %w", err)
	}
	after, err := json.Marshal(map[string]any{"platformRestore": r, "install": install})
	if err != nil {
		return "", fmt.Errorf("platform restore: %w", err)
	}
	before, err := json.Marshal(map[string]any{"platformRestore": was, "install": r.FromInstall})
	if err != nil {
		return "", fmt.Errorf("platform restore: %w", err)
	}
	return install, writeAudit(p.ctx, p.tx, audit.Record{
		ID: id.New(), Actor: audit.ActorFrom(p.ctx), Interface: audit.InterfaceFrom(p.ctx),
		Kind: string(resource.KindPlatformRecoveryPoint), ResourceID: r.RecoveryPoint,
		Before: before, After: after, At: p.now, Cause: audit.CauseFrom(p.ctx),
	})
}

// keepReleases replaces the releases an earlier restore of the source left
// with the backup's.
func (p restorePrep) keepReleases() error {
	if _, err := p.tx.ExecContext(p.ctx, `DELETE FROM restored_releases`); err != nil {
		return fmt.Errorf("clear restored releases: %w", err)
	}
	for _, r := range p.b.Releases {
		if r.Component == "" || r.Name == "" || len(r.Content) == 0 {
			return fmt.Errorf("the backup's release %q of component %q is incomplete", r.Name, r.Component)
		}
		if _, err := p.tx.ExecContext(p.ctx, `INSERT INTO restored_releases (component, name, created, image, content) VALUES (?, ?, ?, ?, ?)`,
			r.Component, r.Name, r.Created.UTC().Format(time.RFC3339Nano), r.Image, []byte(r.Content)); err != nil {
			return fmt.Errorf("keep release %s: %w", r.Name, err)
		}
	}
	if len(p.b.Releases) > 0 {
		p.changed["releases kept"] = len(p.b.Releases)
	}
	return nil
}

// dropOldCluster is plan decision 10's table.
func (p restorePrep) dropOldCluster() error {
	lost := func(what string) string {
		return what + ": it belonged to the cluster the platform backup was made on, which the restore left behind"
	}
	setLost := func(cs []resource.Condition, typ string, status resource.ConditionStatus, msg string) []resource.Condition {
		return setPrepCondition(cs, typ, status, resource.ReasonLostInRestore, msg, p.now)
	}

	nodes := NewNodeStores(p.db, nil)
	if err := prepEach(p, nodes.Nodes, "nodes", func(n *resource.Node) bool {
		if n.Status.Phase == resource.NodeRemoved || n.Status.Phase == resource.NodeRejected {
			return false
		}
		n.Status.Phase, n.Status.Primary = resource.NodeRemoved, false
		n.Status.Conditions = setLost(n.Status.Conditions, resource.NodeConditionRemoved, resource.ConditionTrue,
			lost("removed")+". If the machine is still wanted, invite it to join again")
		return true
	}); err != nil {
		return err
	}
	if err := p.revokeCredentials(); err != nil {
		return err
	}
	if err := prepEach(p, nodes.Invitations, "invitations", func(i *resource.JoinInvitation) bool {
		if i.Status.Phase != resource.InvitationActive {
			return false
		}
		i.Status.Phase = resource.InvitationRevoked
		i.Status.Conditions = setLost(i.Status.Conditions, string(resource.InvitationRevoked), resource.ConditionTrue, lost("revoked"))
		return true
	}); err != nil {
		return err
	}
	if err := prepEach(p, nodes.Operations, "nodeOperations", func(o *resource.NodeOperation) bool {
		if o.Status.Phase != resource.OpPending && o.Status.Phase != resource.OpClaimed {
			return false
		}
		o.Status.Phase, o.Status.FinishedAt, o.Status.Error = resource.OpFailed, p.now, resource.ReasonLostInRestore+": "+lost("never finished")
		return true
	}); err != nil {
		return err
	}
	if err := prepEach(p, nodes.Plans, "topologyPlans", func(pl *resource.TopologyPlan) bool {
		switch pl.Status.Phase {
		case resource.PlanProposed, resource.PlanApproved, resource.PlanRunning:
		default:
			return false
		}
		pl.Status.Phase = resource.PlanFailed
		for i := range pl.Status.Steps {
			if s := &pl.Status.Steps[i]; s.Phase == resource.StepRunning {
				s.Phase, s.FinishedAt, s.Message = resource.StepFailed, p.now, resource.ReasonLostInRestore
			}
		}
		pl.Status.ClusterState = resource.ReasonLostInRestore + ": " + lost("the plan never finished") + ". Plan again for the new cluster"
		return true
	}); err != nil {
		return err
	}

	points := NewStore[resource.RecoveryPointSpec, resource.RecoveryPointStatus](p.db, resource.KindRecoveryPoint)
	if err := prepEach(p, points, "backups", func(r *resource.RecoveryPoint) bool {
		if r.Status.Phase.Done() {
			return false
		}
		r.Status.Phase, r.Status.FinishedAt, r.Status.Settled = resource.RecoveryPointFailed, &p.now, true
		r.Status.Conditions = setLost(r.Status.Conditions, "Ready", resource.ConditionFalse, lost("the backup never finished"))
		return true
	}); err != nil {
		return err
	}
	platform := NewStore[resource.PlatformRecoveryPointSpec, resource.PlatformRecoveryPointStatus](p.db, resource.KindPlatformRecoveryPoint)
	if err := prepEach(p, platform, "platformBackups", func(r *resource.PlatformRecoveryPoint) bool {
		if r.Status.Phase.Done() {
			return false
		}
		r.Status.Settled = true
		if r.Metadata.ID == p.b.Restore.RecoveryPoint {
			// The store was copied while this backup was under way; the
			// vault says how it ended.
			at := p.b.Restore.BackupAt.UTC()
			versions := p.b.Versions
			r.Status.Phase, r.Status.FinishedAt, r.Status.Versions = resource.PlatformBackupSucceeded, &at, &versions
			r.Status.Parts = append([]resource.PlatformPartResult(nil), p.b.Parts...)
			r.Status.Conditions = setPrepCondition(r.Status.Conditions, "Ready", resource.ConditionTrue, resource.ReasonRestoredFrom,
				"this install was restored from this backup", p.now)
			return true
		}
		r.Status.Phase, r.Status.FinishedAt = resource.PlatformBackupFailed, &p.now
		r.Status.Conditions = setLost(r.Status.Conditions, "Ready", resource.ConditionFalse, lost("the backup never finished"))
		return true
	}); err != nil {
		return err
	}
	// A Deployment's Ready said how it ran on the old cluster. Until its
	// reconciler runs after the resume, nothing runs it here (T018).
	deployments := NewStore[resource.DeploymentSpec, resource.DeploymentStatus](p.db, resource.KindDeployment)
	// Nor was this cluster given the version the old one was moving to.
	if err := prepEach(p, deployments, "deployments", func(d *resource.Deployment) bool {
		moving := d.Status.RollingOut != ""
		d.Status.RollingOut = ""
		if !slices.ContainsFunc(d.Status.Conditions, func(c resource.Condition) bool { return c.Type == "Ready" }) {
			return moving
		}
		d.Status.Conditions = setPrepCondition(d.Status.Conditions, "Ready", resource.ConditionUnknown, resource.ReasonRestoredFrom,
			"restored from a platform backup, and not running on this cluster yet: it's deployed after the resume", p.now)
		return true
	}); err != nil {
		return err
	}
	// What a package's last full install applied went to the old cluster.
	// Kept, its installer would take this one's for installed and broken,
	// and repair it a piece at a time with growing waits (spec 035 T038).
	packages := NewStore[resource.ProviderInstanceSpec, resource.ProviderInstanceStatus](p.db, resource.KindProviderInstance)
	if err := prepEach(p, packages, "packages", func(i *resource.ProviderInstance) bool {
		if i.Status.Applied == "" && len(i.Status.Conditions) == 0 {
			return false
		}
		i.Status.Applied = ""
		i.Status.Conditions = setPrepCondition(i.Status.Conditions, "Ready", resource.ConditionUnknown, resource.ReasonRestoredFrom,
			"restored from a platform backup, and not installed on this cluster yet: it's installed after the resume", p.now)
		return true
	}); err != nil {
		return err
	}
	if err := p.protectionNotApplied(); err != nil {
		return err
	}
	if err := p.httpsNotApplied(); err != nil {
		return err
	}
	volumes := NewStore[resource.VolumeSpec, resource.VolumeStatus](p.db, resource.KindVolume)
	return prepEach(p, volumes, "volumeRestores", func(v *resource.Volume) bool {
		if !v.Status.Restore.Active() {
			return false
		}
		r := v.Status.Restore.Clone()
		r.Phase, r.FinishedAt, r.Settled = resource.RestoreFailed, &p.now, true
		v.Status.Restore = r
		v.Status.Conditions = setLost(v.Status.Conditions, "Restored", resource.ConditionFalse, lost("the restore never finished"))
		return true
	})
}

// revokeCredentials revokes every node credential still live.
func (p restorePrep) revokeCredentials() error {
	rows, err := p.tx.QueryContext(p.ctx, `SELECT node_id FROM node_credentials WHERE revoked_at IS NULL ORDER BY node_id`)
	if err != nil {
		return fmt.Errorf("node credentials: %w", err)
	}
	var ids []string
	for rows.Next() {
		var nodeID string
		if err := rows.Scan(&nodeID); err != nil {
			rows.Close()
			return fmt.Errorf("node credentials: %w", err)
		}
		ids = append(ids, nodeID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("node credentials: %w", err)
	}
	for _, nodeID := range ids {
		revoked, err := revokeNodeCredential(p.ctx, p.tx, nodeID, p.now)
		if err != nil {
			return err
		}
		if revoked {
			p.changed["nodeCredentials"]++
		}
	}
	return nil
}

// prepEach reads every resource of s's kind into memory first (a few
// hundred at most), since the one connection can't read and write at once.
// It changes, through s inside p's transaction, each resource of s's
// kind that change says it changed, and counts them under what.
func prepEach[S, St any](p restorePrep, s *Store[S, St], what string, change func(*resource.Resource[S, St]) bool) error {
	rows, err := p.tx.QueryContext(p.ctx, `SELECT id, name, labels, owner_refs, relationships, spec, status,
		resource_version, created_at, updated_at FROM resources WHERE kind = ? ORDER BY created_at, id`, string(s.kind))
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	var all []resource.Resource[S, St]
	for rows.Next() {
		r, err := scanResource[S, St](rows, s.kind)
		if err != nil {
			rows.Close()
			return err
		}
		all = append(all, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	for _, r := range all {
		if !change(&r) {
			continue
		}
		if _, err := s.UpdateIn(p.ctx, p.t, r); err != nil {
			return fmt.Errorf("%s: %s: %w", what, r.Metadata.ID, err)
		}
		p.changed[what]++
	}
	return nil
}

// setPrepCondition sets one condition, keeping the others.
func setPrepCondition(cs []resource.Condition, typ string, status resource.ConditionStatus, reason, msg string, now time.Time) []resource.Condition {
	c := resource.Condition{Type: typ, Status: status, Reason: reason, Message: msg, LastTransitionTime: now}
	out := make([]resource.Condition, 0, len(cs)+1)
	for _, o := range cs {
		if o.Type != typ {
			out = append(out, o)
		}
	}
	return append(out, c)
}

// restoreVersion is r's version, 0 when there's none.
func restoreVersion(r *resource.PlatformRestore) int64 {
	if r == nil {
		return 0
	}
	return r.Version
}

// CountKindsAt is CountKinds for the store file at path, read without
// changing it. An empty file, or one no serendipd got as far as migrating,
// holds nothing.
func CountKindsAt(ctx context.Context, path string) (map[string]int, error) {
	if fi, err := os.Stat(path); err == nil && fi.Size() == 0 {
		return map[string]int{}, nil
	}
	out := map[string]int{}
	err := readOnly(ctx, path, func(db *sql.DB) error {
		var tables int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'resources'`).Scan(&tables); err != nil {
			return fmt.Errorf("sqlite: %s isn't a Serendip store: %w", path, err)
		}
		if tables == 0 {
			return nil
		}
		var err error
		out, err = CountKinds(ctx, db)
		return err
	})
	return out, err
}

// StoreInstallAt is the install ID of the store file at path, read without
// changing it.
func StoreInstallAt(ctx context.Context, path string) (string, error) {
	var install string
	err := readOnly(ctx, path, func(db *sql.DB) (err error) {
		install, _, err = readRestoreState(ctx, db)
		return err
	})
	return install, err
}
