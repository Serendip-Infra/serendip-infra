package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/providers/identity/thunderid"
)

// The host part's private files (spec 038 plan decision 1).
const (
	// secretsKeysFile is the Secrets service's unseal key and root token.
	secretsKeysFile = "secrets-keys.json"
	// identityCredentialFile is the secret serendipd signs in to the
	// identity provider with (spec 040 plan decision 13), from format 4 on.
	identityCredentialFile = "identity-credential"
	// adminPasswordFile is the first administrator's password. It's in
	// backups up to format 3, and in a later one only when serendipd had no
	// working credential of its own: a restore makes one with it, if it's still
	// right.
	adminPasswordFile = "admin-password"
	// settingsFile is every SERENDIP_ setting serendipd was started with.
	settingsFile = "settings.json"
	// httpsSecretsFile is the Secrets the certificates come from: the
	// internal CA's key pair, the ACME account's key, the DNS credentials
	// and an uploaded key pair (spec 034 plan decision 15). It's in every
	// backup of format 3 on.
	httpsSecretsFile = "https-secrets.json"
)

// platformHost is reconcile.PlatformHost for this machine.
type platformHost struct {
	db              *sql.DB
	dbPath          string
	credentialsPath string
	// identityCredential is identityCredentialFile's content, known to
	// work, or "" when serendipd has none that does.
	identityCredential func(ctx context.Context) (string, error)
	adminPassword      func(ctx context.Context) ([]byte, error)
	// httpsSecrets reads httpsSecretsFile's content.
	httpsSecrets func(ctx context.Context) ([]byte, error)
	environ      func() []string
}

var _ reconcile.PlatformHost = platformHost{}

func (h platformHost) PrivateFiles(ctx context.Context) (map[string][]byte, error) {
	keys, err := os.ReadFile(h.credentialsPath)
	if err != nil {
		return nil, fmt.Errorf("the Secrets service's keys: %w", err)
	}
	signInFile := identityCredentialFile
	credential, err := h.identityCredential(ctx)
	if err != nil {
		return nil, fmt.Errorf("Serendip's credential at the identity provider: %w", err)
	}
	signIn := []byte(credential)
	if credential == "" {
		signInFile = adminPasswordFile
		if signIn, err = h.adminPassword(ctx); err != nil {
			return nil, fmt.Errorf("Serendip has no working credential of its own at the identity provider, and the administrator's password can't be read instead: %w", err)
		}
	}
	settings := map[string]string{}
	for _, kv := range h.environ() {
		if name, value, ok := strings.Cut(kv, "="); ok && strings.HasPrefix(name, "SERENDIP_") {
			settings[name] = value
		}
	}
	b, err := json.Marshal(settings)
	if err != nil {
		return nil, fmt.Errorf("the settings: %w", err)
	}
	certs, err := h.httpsSecrets(ctx)
	if err != nil {
		return nil, fmt.Errorf("the certificates' Secrets: %w", err)
	}
	return map[string][]byte{secretsKeysFile: keys, signInFile: signIn, settingsFile: b, httpsSecretsFile: certs}, nil
}

// copyPath is beside the store, which has the space and the same
// protection.
func (h platformHost) copyPath(id string) string {
	return filepath.Join(filepath.Dir(h.dbPath), "platform-backup-"+id+".db")
}

func (h platformHost) CopyStore(ctx context.Context, id string) (reconcile.StoreCopy, error) {
	path := h.copyPath(id)
	info, err := sqlite.Snapshot(ctx, h.dbPath, path)
	if err != nil {
		return reconcile.StoreCopy{}, err
	}
	counts, err := sqlite.CountKinds(ctx, h.db)
	if err != nil {
		return reconcile.StoreCopy{}, err
	}
	return reconcile.StoreCopy{Schema: info.Schema, Counts: counts, File: reconcile.PlatformFile{
		SizeBytes: info.SizeBytes, SHA256: info.SHA256, Open: func() (io.ReadCloser, error) { return os.Open(path) }}}, nil
}

func (h platformHost) RemoveStoreCopy(id string) error {
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} { // a killed copy leaves them
		if err := os.Remove(h.copyPath(id) + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// stateKeepers are the services a platform backup copies, once they're set
// up. One whose provider can't hand over its state is left out.
func stateKeepers(kube *kubeWiring) func() (map[resource.PlatformPart]reconcile.StateKeeper, error) {
	return func() (map[resource.PlatformPart]reconcile.StateKeeper, error) {
		secrets, err := kube.secrets.get()
		if err != nil {
			return nil, err
		}
		if _, err := kube.authn.get(); err != nil {
			return nil, err
		}
		out := map[resource.PlatformPart]reconcile.StateKeeper{resource.PartIdentity: thunderid.NewState(kube.client)}
		if k, ok := secrets.(reconcile.StateKeeper); ok {
			out[resource.PartSecrets] = k
		}
		return out, nil
	}
}

// registerPlatformBackups wires the backups of Serendip itself (spec 038).
// The caller closes what it returns before the store.
func registerPlatformBackups(db *sql.DB, dbPath string, bus event.Bus, engine *reconcile.Engine, access reconcile.VaultAccess,
	provider reconcile.BackupProvider, kube *kubeWiring) (reconcile.CleanupFunc, *reconcile.PlatformRecoveryPointReconciler) {
	points := sqlite.NewStore[resource.PlatformRecoveryPointSpec, resource.PlatformRecoveryPointStatus](db, resource.KindPlatformRecoveryPoint).
		SetBus(bus).SetDeleteGuard(sqlite.PlatformRecoveryPointDeleteGuard)
	policies := sqlite.NewStore[resource.PlatformBackupPolicySpec, resource.PlatformBackupPolicyStatus](db, resource.KindPlatformBackupPolicy).SetBus(bus)
	engine.Register(resource.KindPlatformBackupPolicy, reconcile.NewPlatformBackupPolicyReconciler(reconcile.PlatformBackupPolicyDeps{
		Policies: policies, Points: points, NewPoints: points, Atomic: sqlite.NewDB(db),
		Vaults: access, Marks: sqlite.VaultMarks{DB: db}, Now: time.Now,
	}), lister(policies, resource.KindPlatformBackupPolicy))
	r := reconcile.NewPlatformRecoveryPointReconciler(reconcile.PlatformBackupDeps{
		Points:    points,
		Policies:  policies,
		Approvals: sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](db, resource.KindApproval).SetBus(bus),
		Atomic:    sqlite.NewDB(db),
		Vaults:    access,
		Marks:     sqlite.VaultMarks{DB: db},
		Provider:  provider,
		Keepers:   stateKeepers(kube),
		Host: platformHost{db: db, dbPath: dbPath, credentialsPath: envOr("SERENDIP_OPENBAO_CREDENTIALS_PATH", defaultOpenBaoCredentialsPath),
			identityCredential: kube.identityCredential,
			adminPassword:      func(ctx context.Context) ([]byte, error) { return thunderid.AdminPassword(ctx, kube.client) },
			httpsSecrets:       kube.certificates.SaveSecrets, environ: os.Environ},
		Unsettled: func(ctx context.Context) ([]resource.Approval, error) {
			return sqlite.ListApprovals(ctx, db, sqlite.ApprovalQuery{Unsettled: true})
		},
		Releases: savedReleases(db, kube),
		Enqueue:  engine.Enqueue,
		Now:      time.Now,
	})
	engine.Register(resource.KindPlatformRecoveryPoint, r, lister(points, resource.KindPlatformRecoveryPoint))
	return reconcile.PlatformBackupForget(access, points, provider), r
}

// savedReleases reads every Component's releases for a platform backup
// (spec 038 plan decision 13). With no Component there's nothing to read,
// even while the application platform isn't set up.
func savedReleases(db *sql.DB, kube *kubeWiring) func(context.Context) ([]resource.SavedRelease, error) {
	comps := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent)
	return func(ctx context.Context) ([]resource.SavedRelease, error) {
		all, err := comps.List(ctx, store.ListOptions{})
		if err != nil || len(all) == 0 {
			return nil, err
		}
		return kube.platform.SaveReleases(ctx, all)
	}
}

// platformBackupHealth answers how the platform's backups are doing, from
// the store alone, for the API and the alerts.
func platformBackupHealth(db *sql.DB) func(context.Context) (reconcile.PlatformBackupHealth, error) {
	r := reconcile.NewPlatformBackupPolicyReconciler(reconcile.PlatformBackupPolicyDeps{
		Policies: sqlite.NewStore[resource.PlatformBackupPolicySpec, resource.PlatformBackupPolicyStatus](db, resource.KindPlatformBackupPolicy),
		Points:   sqlite.NewStore[resource.PlatformRecoveryPointSpec, resource.PlatformRecoveryPointStatus](db, resource.KindPlatformRecoveryPoint),
		Vaults: reconcile.VaultAccess{
			Vaults:  sqlite.NewStore[resource.BackupVaultSpec, resource.BackupVaultStatus](db, resource.KindBackupVault),
			Secrets: sqlite.NewStore[resource.SecretSpec, resource.SecretStatus](db, resource.KindSecret).SetResourceUniqueKey(resource.SecretKey),
		},
		Marks: sqlite.VaultMarks{DB: db}, Now: time.Now,
	})
	return r.HealthNow
}
