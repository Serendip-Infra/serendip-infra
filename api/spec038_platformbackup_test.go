package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

const (
	pbPolicy  = "/v1/platformbackup/policy"
	pbKit     = "/v1/platformbackup/policy/kit"
	pbConfirm = "/v1/platformbackup/policy/confirmkit"
	pbBackups = "/v1/platformbackup/backups"
)

// platformWorld has a vault that's ready, with a confirmed key, and the
// people of vaultWorld: an Owner at "/" (owner), the same Owner through an
// AI assistant (owner-ai), and a Contributor and Secrets Officer at "/"
// (rootcontrib).
type platformWorld struct {
	*vaultWorld
	vaults  *sqlite.Store[resource.BackupVaultSpec, resource.BackupVaultStatus]
	points  *sqlite.Store[resource.PlatformRecoveryPointSpec, resource.PlatformRecoveryPointStatus]
	vaultID string
	key     string
}

func newPlatformWorld(t *testing.T) *platformWorld {
	t.Helper()
	w := &platformWorld{vaultWorld: newVaultWorld(t)}
	w.vaults = sqlite.NewStore[resource.BackupVaultSpec, resource.BackupVaultStatus](w.db, resource.KindBackupVault)
	w.points = sqlite.NewStore[resource.PlatformRecoveryPointSpec, resource.PlatformRecoveryPointStatus](w.db, resource.KindPlatformRecoveryPoint)
	w.vaultID = w.newVault("nas")
	return w
}

// newVault is a ready vault with a confirmed key.
func (w *platformWorld) newVault(name string) string {
	w.t.Helper()
	b := w.body(nil)
	b["metadata"] = map[string]any{"name": name}
	id := w.mkAs("tok-owner", vaultsPath, b)
	w.key = w.makeKey(id, nil)
	w.confirm(id, w.key[len(w.key)-9:], http.StatusOK)
	v, err := w.vaults.Get(context.Background(), id)
	if err == nil {
		v.Status.Conditions = []resource.Condition{{Type: "Ready", Status: resource.ConditionTrue, Reason: "Verified"}}
		_, err = w.vaults.Update(context.Background(), v)
	}
	if err != nil {
		w.t.Fatal(err)
	}
	return id
}

func (w *platformWorld) policyBody(vault string, keep int) map[string]any {
	return map[string]any{"spec": map[string]any{"vault": vault, "schedule": map[string]any{"frequency": "daily", "at": "03:00", "timeZone": "UTC"}, "keep": keep}}
}

func (w *platformWorld) policy() resource.PlatformBackupPolicy {
	w.t.Helper()
	var p resource.PlatformBackupPolicy
	got := w.do("tok-owner", http.MethodGet, pbPolicy, nil)
	if got.Code != http.StatusOK || json.Unmarshal(got.Body.Bytes(), &p) != nil {
		w.t.Fatalf("get the policy: %d %s", got.Code, got.Body)
	}
	return p
}

// makeKit asks for the kit and reads it back.
func (w *platformWorld) makeKit() (string, resource.RecoveryKitText) {
	w.t.Helper()
	got := w.do("tok-owner", http.MethodPost, pbKit, nil)
	var a struct {
		Kit    string                        `json:"kit"`
		Policy resource.PlatformBackupPolicy `json:"policy"`
	}
	if got.Code != http.StatusCreated || json.Unmarshal(got.Body.Bytes(), &a) != nil {
		w.t.Fatalf("create the kit: %d %s", got.Code, got.Body)
	}
	if a.Policy.Status.KitShownAt == nil || a.Policy.Status.KitShownTo != "person:owner" {
		w.t.Errorf("the kit's showing isn't recorded: %+v", a.Policy.Status)
	}
	k, err := resource.ParseRecoveryKit(a.Kit)
	if err != nil {
		w.t.Fatalf("read the kit back: %v", err)
	}
	return a.Kit, k
}

func tail(s string, n int) string { s = strings.TrimSpace(s); return s[len(s)-n:] }

// The kit's two steps, and a backup asked for: each refusal on the way.
func TestSpec038_KitAndBackUp(t *testing.T) {
	w := newPlatformWorld(t)
	w.expect("tok-owner", http.MethodGet, pbPolicy, nil, http.StatusNotFound)
	w.expect("tok-owner", http.MethodPost, pbKit, nil, http.StatusNotFound)
	w.expect("tok-owner", http.MethodPost, pbBackups, nil, http.StatusConflict) // no policy
	w.expect("tok-owner", http.MethodPut, pbPolicy, w.policyBody("not-an-id!", 3), http.StatusBadRequest)
	w.expect("tok-owner", http.MethodPut, pbPolicy, w.policyBody(w.vaultID, -1), http.StatusBadRequest)
	w.expect("tok-owner", http.MethodPut, pbPolicy, w.policyBody("01aaaaaaaaaaaaaaaaaaaaaaaa", 3), http.StatusBadRequest) // no such vault
	w.expect("tok-owner", http.MethodPut, pbPolicy, w.policyBody(w.vaultID, 3), http.StatusCreated)
	p := w.policy()
	if p.Status.SavedBy == nil || p.Status.SavedBy.Actor != "person:owner" || !strings.HasPrefix(p.Status.StopDecision, "allow: Owner") || p.Status.Since.IsZero() {
		t.Errorf("the policy's status: %+v", p.Status)
	}
	// A client can't confirm a kit by writing status.
	b := w.policyBody(w.vaultID, 3)
	b["status"] = map[string]any{"kit": map[string]any{"confirmedBy": "person:owner"}}
	w.expect("tok-owner", http.MethodPut, pbPolicy, b, http.StatusOK)
	if w.policy().Status.Kit != nil {
		t.Fatal("a client confirmed the kit through status")
	}
	// A policy that changed since it was read.
	stale := w.policyBody(w.vaultID, 3)
	stale["metadata"] = map[string]any{"resourceVersion": 1}
	w.expect("tok-owner", http.MethodPut, pbPolicy, stale, http.StatusConflict)

	w.expect("tok-owner", http.MethodPost, pbConfirm, map[string]any{"lastCharacters": "ABCD-EFGH"}, http.StatusConflict) // no kit made
	w.expect("tok-owner", http.MethodPost, pbBackups, nil, http.StatusConflict)                                           // no kit confirmed

	text, k := w.makeKit()
	install, err := sqlite.InstanceID(context.Background(), w.db)
	if err != nil {
		t.Fatal(err)
	}
	if k.Install != install || k.Endpoint != "https://s3.example.com" || k.Bucket != "backups" ||
		k.AccessKey != accessValue32 || k.SecretKey != secretValue32 || k.EncryptionKey != w.key {
		t.Fatal("the kit doesn't hold the vault's settings and keys")
	}
	w.expect("tok-owner", http.MethodPost, pbConfirm, map[string]any{"lastCharacters": tail(text, 7)}, http.StatusBadRequest)
	w.expect("tok-owner", http.MethodPost, pbConfirm, map[string]any{"lastCharacters": "AAAA-AAAA"}, http.StatusUnprocessableEntity)
	w.expect("tok-owner", http.MethodPost, pbConfirm, map[string]any{"lastCharacters": "x" + strings.TrimSpace(text)}, http.StatusUnprocessableEntity)
	w.expect("tok-owner", http.MethodPost, pbConfirm, map[string]any{"lastCharacters": " " + k.CheckCode() + "\n"}, http.StatusOK)
	p = w.policy()
	if p.Status.Kit == nil || p.Status.Kit.ConfirmedBy != "person:owner" || p.Status.Kit.From.Install != install || p.Status.Kit.From.Vault != w.vaultID {
		t.Fatalf("the confirmed kit: %+v", p.Status.Kit)
	}

	got := w.do("tok-owner", http.MethodPost, pbBackups, nil)
	var point resource.PlatformRecoveryPoint
	if got.Code != http.StatusCreated || json.Unmarshal(got.Body.Bytes(), &point) != nil {
		t.Fatalf("back up: %d %s", got.Code, got.Body)
	}
	if point.Spec.Vault != w.vaultID || point.Spec.Install != install || point.Spec.Scheduled || point.Status.Phase != resource.PlatformBackupQueued ||
		point.Status.RequestedBy == nil || point.Status.RequestedBy.Actor != "person:owner" || !strings.HasPrefix(point.Status.StopDecision, "allow: Owner") {
		t.Errorf("the backup asked for: %+v", point)
	}
	w.expect("tok-owner", http.MethodPost, pbBackups, nil, http.StatusConflict)                         // one is under way
	w.expect("tok-owner", http.MethodDelete, pbBackups+"/"+point.Metadata.ID, nil, http.StatusConflict) // not ended

	// Ended and settled, it's deleted under an Approval.
	point, _ = w.points.Get(context.Background(), point.Metadata.ID)
	point.Status.Phase, point.Status.Settled = resource.PlatformBackupFailed, true
	if _, err := w.points.Update(context.Background(), point); err != nil {
		t.Fatal(err)
	}
	var list []resource.PlatformRecoveryPoint
	if got := w.do("tok-reader", http.MethodGet, pbBackups, nil); got.Code != http.StatusOK || json.Unmarshal(got.Body.Bytes(), &list) != nil || len(list) != 1 {
		t.Fatalf("list: %d %s", got.Code, got.Body)
	}
	got = w.do("tok-owner", http.MethodDelete, pbBackups+"/"+point.Metadata.ID, nil)
	if got.Code != http.StatusNoContent || got.Header().Get("Serendip-Approval-Id") == "" {
		t.Fatalf("delete: %d %s", got.Code, got.Body)
	}

	// Another vault: the kit saved names the old one, so it's dropped.
	other := w.newVault("other")
	w.expect("tok-owner", http.MethodPut, pbPolicy, w.policyBody(other, 3), http.StatusOK)
	if p := w.policy(); p.Status.Kit != nil || p.Status.KitShownAt != nil {
		t.Errorf("a kit for the old vault stayed: %+v", p.Status)
	}
	w.expect("tok-owner", http.MethodPost, pbBackups, nil, http.StatusConflict)

	// The policy goes under an Approval; the backups stay.
	got = w.do("tok-owner", http.MethodDelete, pbPolicy, nil)
	if got.Code != http.StatusNoContent || got.Header().Get("Serendip-Approval-Id") == "" {
		t.Fatalf("delete the policy: %d %s", got.Code, got.Body)
	}
	w.expect("tok-owner", http.MethodDelete, pbPolicy, nil, http.StatusNotFound)
}

// A changed key makes the saved kit out of date, and the kit made before
// the change no longer confirms.
func TestSpec038_KitOutOfDate(t *testing.T) {
	w := newPlatformWorld(t)
	w.expect("tok-owner", http.MethodPut, pbPolicy, w.policyBody(w.vaultID, 3), http.StatusCreated)
	_, k := w.makeKit()
	w.expect("tok-owner", http.MethodPost, pbConfirm, map[string]any{"lastCharacters": k.CheckCode()}, http.StatusOK)
	secrets := sqlite.NewStore[resource.SecretSpec, resource.SecretStatus](w.db, resource.KindSecret)
	install, _ := sqlite.InstanceID(context.Background(), w.db)
	sources := func() resource.KitSources {
		v, err := w.vaults.Get(context.Background(), w.vaultID)
		if err != nil {
			t.Fatal(err)
		}
		s, err := reconcile.KitSourcesNow(context.Background(), secrets, install, v)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if !sources().Same(w.policy().Status.Kit.From) {
		t.Fatal("a kit just confirmed is out of date")
	}
	w.expect("tok-owner", http.MethodPost, "/v1/secrets/"+w.secret+"/value", map[string]any{"data": map[string]any{"value": "SK-rotated"}}, http.StatusOK)
	if sources().Same(w.policy().Status.Kit.From) {
		t.Fatal("the store's key changed, and the kit isn't out of date")
	}
	// The old kit's code doesn't confirm the new one.
	w.expect("tok-owner", http.MethodPost, pbConfirm, map[string]any{"lastCharacters": k.CheckCode()}, http.StatusUnprocessableEntity)
	_, k2 := w.makeKit()
	if k2.SecretKey != "SK-rotated" || k2.CheckCode() == k.CheckCode() {
		t.Fatal("the new kit doesn't hold the new key")
	}
	w.expect("tok-owner", http.MethodPost, pbConfirm, map[string]any{"lastCharacters": k2.CheckCode()}, http.StatusOK)
	if !sources().Same(w.policy().Status.Kit.From) {
		t.Fatal("the new kit is out of date")
	}
}

// Criterion 14: a Contributor at "/" and an AI assistant are refused each
// action, and it's audited. Both may read the status; nobody unknown may.
func TestSpec038_OnlyAnOwnerAtRoot(t *testing.T) {
	w := newPlatformWorld(t)
	w.expect("tok-owner", http.MethodPut, pbPolicy, w.policyBody(w.vaultID, 3), http.StatusCreated)
	_, k := w.makeKit()
	w.expect("tok-owner", http.MethodPost, pbConfirm, map[string]any{"lastCharacters": k.CheckCode()}, http.StatusOK)
	point := resource.NewPlatformRecoveryPoint(w.vaultID, "", false, w.policy().Metadata.CreatedAt)
	point.Status.Phase, point.Status.Settled = resource.PlatformBackupSucceeded, true
	point, err := w.points.Create(context.Background(), point)
	if err != nil {
		t.Fatal(err)
	}
	writes := []struct {
		method, path string
		body         any
	}{
		{http.MethodPut, pbPolicy, w.policyBody(w.vaultID, 3)},
		{http.MethodDelete, pbPolicy, nil},
		{http.MethodPost, pbKit, nil},
		{http.MethodPost, pbConfirm, map[string]any{"lastCharacters": k.CheckCode()}},
		{http.MethodPost, pbBackups, nil},
		{http.MethodDelete, pbBackups + "/" + point.Metadata.ID, nil},
	}
	for _, token := range []string{"tok-rootcontrib", "tok-owner-ai", "tok-reader"} {
		for _, c := range writes {
			got := w.do(token, c.method, c.path, c.body)
			if got.Code != http.StatusForbidden || strings.Contains(got.Body.String(), accessValue32) {
				t.Errorf("%s %s %s: %d %s, want 403", token, c.method, c.path, got.Code, got.Body)
			}
		}
		for _, path := range []string{pbPolicy, pbBackups, pbBackups + "/" + point.Metadata.ID, "/v1/availability"} {
			w.expect(token, http.MethodGet, path, nil, http.StatusOK)
		}
	}
	for _, c := range writes {
		w.expect("tok-nobody", c.method, c.path, c.body, http.StatusForbidden)
		w.expect("tok-unknown", c.method, c.path, c.body, http.StatusUnauthorized)
	}
	// An Owner at "/" who can't read the vault's Secrets can't see them in a
	// kit either.
	w.expect("tok-admin", http.MethodPost, pbKit, nil, http.StatusForbidden)
	w.expect("tok-nobody", http.MethodGet, pbPolicy, nil, http.StatusForbidden)
	w.expect("tok-unknown", http.MethodGet, pbBackups, nil, http.StatusUnauthorized)

	for _, actor := range []string{"person:rootcontrib", "agent:%"} {
		var n int
		if err := w.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE actor LIKE ? AND policy_decision LIKE 'deny:%' AND kind IN ('PlatformBackupPolicy', 'PlatformRecoveryPoint')`, actor).Scan(&n); err != nil || n != len(writes) {
			t.Errorf("%s's refusals audited: %d (%v), want %d", actor, n, err, len(writes))
		}
	}
}

// Criterion 13: no key is in an answer but the kit's, nor in the audit log.
func TestSpec038_NoLeaks(t *testing.T) {
	w := newPlatformWorld(t)
	w.expect("tok-owner", http.MethodPut, pbPolicy, w.policyBody(w.vaultID, 3), http.StatusCreated)
	_, k := w.makeKit()
	w.expect("tok-owner", http.MethodPost, pbConfirm, map[string]any{"lastCharacters": k.CheckCode()}, http.StatusOK)
	w.expect("tok-owner", http.MethodPost, pbBackups, nil, http.StatusCreated)
	secrets := []string{accessValue32, secretValue32, w.key, k.CheckCode()}
	for _, path := range []string{pbPolicy, pbBackups, "/v1/availability"} {
		body := w.do("tok-owner", http.MethodGet, path, nil).Body.String()
		for _, s := range secrets {
			if strings.Contains(body, s) {
				t.Errorf("GET %s shows a secret", path)
			}
		}
	}
	rows, err := w.db.Query(`SELECT COALESCE(before, ''), COALESCE(after, ''), COALESCE(policy_decision, '') FROM audit_log`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var before, after, decision string
		if err := rows.Scan(&before, &after, &decision); err != nil {
			t.Fatal(err)
		}
		for _, s := range secrets[:3] {
			if strings.Contains(before+after+decision, s) {
				t.Fatal("the audit log holds a secret")
			}
		}
	}
}
