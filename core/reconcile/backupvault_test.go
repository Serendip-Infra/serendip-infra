package reconcile_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

type fakeBackups struct {
	err   error
	asked []reconcile.BackupAccess
}

func (f *fakeBackups) CheckVault(_ context.Context, a reconcile.BackupAccess) error {
	f.asked = append(f.asked, a)
	return f.err
}

type vaultWorld struct {
	vaults   *sqlite.Store[resource.BackupVaultSpec, resource.BackupVaultStatus]
	secrets  *sqlite.Store[resource.SecretSpec, resource.SecretStatus]
	provider *fakeBackups
	values   map[string]string
	readErr  error
	now      time.Time
	r        *reconcile.BackupVaultReconciler
	id       string
	access   string
	key      string
}

func newVaultWorld(t *testing.T) *vaultWorld {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	w := &vaultWorld{
		vaults:   sqlite.NewStore[resource.BackupVaultSpec, resource.BackupVaultStatus](db, resource.KindBackupVault),
		secrets:  sqlite.NewStore[resource.SecretSpec, resource.SecretStatus](db, resource.KindSecret),
		provider: &fakeBackups{}, values: map[string]string{}, now: time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC),
	}
	secret := func(name, value string) string {
		s, err := w.secrets.Create(ctx, resource.Secret{Metadata: resource.Metadata{Name: name}, Spec: resource.SecretSpec{Path: name},
			Status: resource.SecretStatus{LastSyncedAt: &w.now}})
		if err != nil {
			t.Fatal(err)
		}
		w.values[s.Metadata.ID] = value
		return s.Metadata.ID
	}
	w.access = secret("access", "AK-value")
	w.key = secret("key", "the-encryption-key-value")
	spec := resource.BackupVaultSpec{Endpoint: "https://s3.example.com", Bucket: "backups", AccessKeySecretID: w.access,
		SecretKeySecretID: secret("secret", "SK-value"), EncryptionKeySecretID: w.key}
	v, err := w.vaults.Create(ctx, resource.BackupVault{Metadata: resource.Metadata{Name: "nas"}, Spec: spec,
		Status: resource.BackupVaultStatus{KeyConfirmed: true, KeyConfirmation: &resource.KeyConfirmation{By: "person:a", ValueWrittenAt: &w.now}}})
	if err != nil {
		t.Fatal(err)
	}
	w.id = v.Metadata.ID
	w.r = reconcile.NewBackupVaultReconciler(w.vaults, w.secrets, func(_ context.Context, id string) (string, error) {
		return w.values[id], w.readErr
	}, w.provider, func() time.Time { return w.now })
	return w
}

func (w *vaultWorld) pass(t *testing.T) (resource.BackupVault, error) {
	t.Helper()
	err := w.r.Reconcile(context.Background(), graph.ResourceRef{Kind: resource.KindBackupVault, ID: w.id})
	v, gerr := w.vaults.Get(context.Background(), w.id)
	if gerr != nil {
		t.Fatal(gerr)
	}
	return v, err
}

func (w *vaultWorld) rewrite(t *testing.T, id string) {
	t.Helper()
	s, err := w.secrets.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	at := s.Status.LastSyncedAt.Add(time.Millisecond)
	s.Status.LastSyncedAt = &at
	if _, err := w.secrets.Update(context.Background(), s); err != nil {
		t.Fatal(err)
	}
}

func wantReady(t *testing.T, v resource.BackupVault, status resource.ConditionStatus, reason string) {
	t.Helper()
	c := v.Status.Conditions
	if len(c) != 1 || c[0].Type != "Ready" || c[0].Status != status || c[0].Reason != reason {
		t.Fatalf("conditions = %+v, want Ready %s %s", c, status, reason)
	}
}

func TestBackupVault_ChecksOnceUntilSomethingChanges(t *testing.T) {
	w := newVaultWorld(t)
	v, err := w.pass(t)
	if err != nil {
		t.Fatal(err)
	}
	wantReady(t, v, resource.ConditionTrue, reconcile.ReasonVaultVerified)
	if v.Status.LastVerified == nil || !v.Status.KeyConfirmed {
		t.Errorf("status = %+v", v.Status)
	}
	if a := w.provider.asked[0]; a.AccessKey != "AK-value" || a.SecretKey != "SK-value" || a.Bucket != "backups" || a.VaultID != w.id {
		t.Errorf("asked with %+v", a)
	}
	// Nothing changed: no second check, and no write.
	again, err := w.pass(t)
	if err != nil || again.Metadata.ResourceVersion != v.Metadata.ResourceVersion || len(w.provider.asked) != 1 {
		t.Errorf("second pass: %v, version %v -> %v, %d checks", err, v.Metadata.ResourceVersion, again.Metadata.ResourceVersion, len(w.provider.asked))
	}
	// A new credential is checked at once.
	w.rewrite(t, w.access)
	if _, err := w.pass(t); err != nil || len(w.provider.asked) != 2 {
		t.Errorf("after a new credential: %v, %d checks", err, len(w.provider.asked))
	}
	// So is a changed setting.
	v, _ = w.vaults.Get(context.Background(), w.id)
	v.Spec.Bucket = "other"
	if _, err := w.vaults.Update(context.Background(), v); err != nil {
		t.Fatal(err)
	}
	if _, err := w.pass(t); err != nil || len(w.provider.asked) != 3 {
		t.Errorf("after a new bucket: %v, %d checks", err, len(w.provider.asked))
	}
	w.now = w.now.Add(24 * time.Hour)
	if v, _ := w.pass(t); len(w.provider.asked) != 4 || !v.Status.LastVerified.Equal(w.now) {
		t.Errorf("a day later: %d checks, last verified %v", len(w.provider.asked), v.Status.LastVerified)
	}
}

func TestBackupVault_Failures(t *testing.T) {
	w := newVaultWorld(t)
	w.provider.err = &reconcile.VaultError{Reason: reconcile.ReasonNoSuchBucket, Message: "no bucket"}
	v, err := w.pass(t)
	if err != nil {
		t.Fatal(err)
	}
	wantReady(t, v, resource.ConditionFalse, reconcile.ReasonNoSuchBucket)
	// The same failure, checked again after 5 minutes, writes nothing.
	w.now = w.now.Add(5 * time.Minute)
	again, _ := w.pass(t)
	if len(w.provider.asked) != 2 || again.Metadata.ResourceVersion != v.Metadata.ResourceVersion {
		t.Errorf("%d checks, version %v -> %v", len(w.provider.asked), v.Metadata.ResourceVersion, again.Metadata.ResourceVersion)
	}
	// It recovers, and a later failure replaces Ready.
	w.provider.err = nil
	w.now = w.now.Add(5 * time.Minute)
	v, _ = w.pass(t)
	wantReady(t, v, resource.ConditionTrue, reconcile.ReasonVaultVerified)
	w.provider.err = errors.New("internal detail")
	w.now = w.now.Add(24 * time.Hour)
	v, _ = w.pass(t)
	wantReady(t, v, resource.ConditionFalse, "CheckFailed")
	if strings.Contains(v.Status.Conditions[0].Message, "internal detail") {
		t.Errorf("message = %q", v.Status.Conditions[0].Message)
	}
}

func TestBackupVault_WaitsForSetup(t *testing.T) {
	for _, tt := range []struct {
		name         string
		read, check  error
		reason       string
		providerHits int
	}{
		{"secrets", reconcile.ErrProviderNotReady, nil, reconcile.ReasonProviderNotReady, 0},
		{"cluster addresses", nil, &reconcile.VaultError{Reason: reconcile.ReasonLocationUnknown}, reconcile.ReasonLocationUnknown, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newVaultWorld(t)
			w.readErr, w.provider.err = tt.read, tt.check
			v, err := w.pass(t)
			if _, ok := errors.AsType[reconcile.RequeueAfter](err); !ok {
				t.Errorf("error = %v, want a requeue", err)
			}
			wantReady(t, v, resource.ConditionUnknown, tt.reason)
			if len(w.provider.asked) != tt.providerHits {
				t.Errorf("%d checks", len(w.provider.asked))
			}
			w.readErr, w.provider.err = nil, nil
			v, err = w.pass(t)
			if err != nil {
				t.Fatal(err)
			}
			wantReady(t, v, resource.ConditionTrue, reconcile.ReasonVaultVerified)
		})
	}
	w := newVaultWorld(t)
	w.readErr = errors.New("http://secrets.internal: denied")
	v, _ := w.pass(t)
	wantReady(t, v, resource.ConditionFalse, reconcile.ReasonSecretUnreadable)
	if strings.Contains(v.Status.Conditions[0].Message, "secrets.internal") {
		t.Errorf("message = %q", v.Status.Conditions[0].Message)
	}
}

func TestBackupVault_ValueWithALineBreak(t *testing.T) {
	w := newVaultWorld(t)
	w.values[w.access] = "AK-value\n"
	v, err := w.pass(t)
	if err != nil || len(w.provider.asked) != 0 {
		t.Errorf("%v, %d checks", err, len(w.provider.asked))
	}
	wantReady(t, v, resource.ConditionFalse, reconcile.ReasonSecretUnreadable)
	if m := v.Status.Conditions[0].Message; !strings.Contains(m, "line break") || strings.Contains(m, "AK-value") {
		t.Errorf("message = %q", m)
	}
}

func TestBackupVault_ChangedKeyIsUnconfirmed(t *testing.T) {
	w := newVaultWorld(t)
	if v, _ := w.pass(t); !v.Status.KeyConfirmed {
		t.Fatal("the confirmation was dropped")
	}
	w.rewrite(t, w.key)
	v, err := w.pass(t)
	if err != nil || v.Status.KeyConfirmed || v.Status.KeyConfirmation != nil {
		t.Errorf("after a new value: %v, %+v", err, v.Status)
	}
	if len(w.provider.asked) != 1 {
		t.Errorf("%d checks: the key has no part in them", len(w.provider.asked))
	}
}
