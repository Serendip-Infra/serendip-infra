package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

const (
	vaultsPath    = "/v1/backupvaults"
	accessValue32 = "AK-do-not-show"
	secretValue32 = "SK-do-not-show"
)

// vaultWorld has an Owner at "/" who may read Secret values, one who may
// not, and a Contributor at "/".
type vaultWorld struct {
	*authzWorld
	access, secret string
}

func newVaultWorld(t *testing.T) *vaultWorld {
	t.Helper()
	people["tok-rootcontrib"] = identity.Principal{Subject: "sub-rootcontrib", Name: "rootcontrib"}
	people["tok-owner-ai"] = identity.Principal{Subject: "sub-owner", Name: "owner", Via: "serendip-mcp"}
	t.Cleanup(func() { delete(people, "tok-rootcontrib"); delete(people, "tok-owner-ai") })
	w := &vaultWorld{authzWorld: newAuthzWorld(t, func(w *authzWorld) {
		w.grant("tok-owner", policy.OwnerRoleID, "/")
		w.grant("tok-owner", policy.SecretsOfficerRoleID, "/")
		w.grant("tok-admin", policy.OwnerRoleID, "/")
		w.grant("tok-rootcontrib", policy.ContributorRoleID, "/")
		w.grant("tok-rootcontrib", policy.SecretsOfficerRoleID, "/")
		w.grant("tok-reader", policy.ReaderRoleID, "/")
	})}
	w.access, w.secret = w.newSecret("access", accessValue32), w.newSecret("secretkey", secretValue32)
	return w
}

func (w *vaultWorld) newSecret(name, value string) string {
	w.t.Helper()
	id := w.mkAs("tok-owner", "/v1/secrets", map[string]any{"metadata": map[string]any{"name": name}, "spec": map[string]any{"path": "vault/" + name}})
	w.expect("tok-owner", http.MethodPost, "/v1/secrets/"+id+"/value", map[string]any{"data": map[string]any{"value": value}}, http.StatusOK)
	return id
}

func (w *vaultWorld) body(edit func(spec map[string]any)) map[string]any {
	spec := map[string]any{"endpoint": "https://s3.example.com", "bucket": "backups", "accessKeySecretId": w.access, "secretKeySecretId": w.secret}
	if edit != nil {
		edit(spec)
	}
	return map[string]any{"metadata": map[string]any{"name": "nas"}, "spec": spec}
}

func (w *vaultWorld) vault(id string) resource.BackupVault {
	w.t.Helper()
	var v resource.BackupVault
	if err := json.Unmarshal(w.do("tok-owner", http.MethodGet, vaultsPath+"/"+id, nil).Body.Bytes(), &v); err != nil {
		w.t.Fatal(err)
	}
	return v
}

// makeKey asks for a key and returns it.
func (w *vaultWorld) makeKey(id string, body any) string {
	w.t.Helper()
	got := w.do("tok-owner", http.MethodPost, vaultsPath+"/"+id+"/key", body)
	var a struct {
		Key   string               `json:"key"`
		Vault resource.BackupVault `json:"vault"`
	}
	if got.Code != http.StatusCreated || json.Unmarshal(got.Body.Bytes(), &a) != nil || len(a.Key) != 64 || a.Vault.Spec.EncryptionKeySecretID == "" {
		w.t.Fatalf("create key: %d %s", got.Code, got.Body)
	}
	return a.Key
}

func (w *vaultWorld) confirm(id, last string, want int) {
	w.t.Helper()
	w.expect("tok-owner", http.MethodPost, vaultsPath+"/"+id+"/confirmkey", map[string]any{"lastCharacters": last}, want)
}

func TestSpec032_VaultsAreTheOwnersAtRoot(t *testing.T) {
	w := newVaultWorld(t)
	w.expect("tok-rootcontrib", http.MethodPost, vaultsPath, w.body(nil), http.StatusForbidden)
	// An Owner who can't read the Secrets can't have a vault use them.
	if got := w.do("tok-admin", http.MethodPost, vaultsPath, w.body(nil)); got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), "secrets/value/read") {
		t.Errorf("without the Secrets' values: %d %s", got.Code, got.Body)
	}
	id := w.mkAs("tok-owner", vaultsPath, w.body(nil))
	w.expect("tok-reader", http.MethodGet, vaultsPath+"/"+id, nil, http.StatusOK)
	w.expect("tok-nobody", http.MethodGet, vaultsPath+"/"+id, nil, http.StatusForbidden)
	for _, token := range []string{"tok-rootcontrib", "tok-reader", "tok-owner-ai"} {
		w.expect(token, http.MethodPost, vaultsPath+"/"+id+"/key", nil, http.StatusForbidden)
		w.expect(token, http.MethodPost, vaultsPath+"/"+id+"/confirmkey", map[string]any{"lastCharacters": "12345678"}, http.StatusForbidden)
	}
	w.expect("tok-rootcontrib", http.MethodDelete, vaultsPath+"/"+id, nil, http.StatusForbidden)

	// Sending the same credentials somewhere else needs their values again.
	v := w.vault(id)
	v.Spec.Region = "garage"
	w.expect("tok-admin", http.MethodPut, vaultsPath+"/"+id, v, http.StatusOK)
	v = w.vault(id)
	v.Spec.Endpoint = "https://elsewhere.example"
	w.expect("tok-admin", http.MethodPut, vaultsPath+"/"+id, v, http.StatusForbidden)

	// A Secret in use can't be deleted under the vault.
	w.expect("tok-owner", http.MethodDelete, "/v1/secrets/"+w.access, nil, http.StatusConflict)
}

func TestSpec032_VaultValidation(t *testing.T) {
	w := newVaultWorld(t)
	w.expect("tok-owner", http.MethodPost, vaultsPath, w.body(func(s map[string]any) { s["endpoint"] = "s3.example.com" }), http.StatusBadRequest)
	// Status is the server's: a client can't confirm a key with it.
	b := w.body(nil)
	b["status"] = map[string]any{"keyConfirmed": true}
	if v := w.vault(w.mkAs("tok-owner", vaultsPath, b)); v.Status.KeyConfirmed {
		t.Error("a client set keyConfirmed")
	}
}

func TestSpec032_VaultKey(t *testing.T) {
	w := newVaultWorld(t)
	id := w.mkAs("tok-owner", vaultsPath, w.body(nil))
	w.confirm(id, "12345678", http.StatusConflict) // no key yet
	lost := w.makeKey(id, nil)
	first := w.vault(id).Spec.EncryptionKeySecretID
	w.expect("tok-owner", http.MethodPost, vaultsPath+"/"+id+"/key", nil, http.StatusConflict)
	key := w.makeKey(id, map[string]any{"replace": true})
	v := w.vault(id)
	if key == lost || v.Spec.EncryptionKeySecretID == first || v.Status.KeyConfirmed {
		t.Fatalf("after a replacement: %+v", v)
	}
	// Its name was taken by the first key's Secret, so it got the next one.
	var named resource.Secret
	if err := json.Unmarshal(w.do("tok-owner", http.MethodGet, "/v1/secrets/"+v.Spec.EncryptionKeySecretID, nil).Body.Bytes(), &named); err != nil {
		t.Fatal(err)
	}
	if want := v.Metadata.Name + "-backup-key-2"; named.Metadata.Name != want {
		t.Errorf("the new key's Secret is named %q, want %q", named.Metadata.Name, want)
	}
	// The replaced key's Secret is untouched: it may be one someone brought.
	if got := w.do("tok-owner", http.MethodGet, "/v1/secrets/"+first+"/value", nil); !strings.Contains(got.Body.String(), lost) {
		t.Errorf("the first key's Secret: %s", got.Body)
	}

	w.confirm(id, key[len(key)-7:], http.StatusBadRequest)
	w.confirm(id, lost[len(lost)-9:], http.StatusUnprocessableEntity)
	w.confirm(id, "x"+key, http.StatusUnprocessableEntity)
	w.confirm(id, " "+key[len(key)-9:]+"\n", http.StatusOK)
	v = w.vault(id)
	if !v.Status.KeyConfirmed || v.Status.KeyConfirmation.By != "person:owner" {
		t.Errorf("status = %+v", v.Status)
	}
	// Confirmed, it can't be replaced or swapped.
	w.expect("tok-owner", http.MethodPost, vaultsPath+"/"+id+"/key", map[string]any{"replace": true}, http.StatusConflict)
	v.Spec.EncryptionKeySecretID = first
	w.expect("tok-owner", http.MethodPut, vaultsPath+"/"+id, v, http.StatusConflict)

	// Criterion 8: no answer, graph or audit row holds a credential or a key.
	var dump strings.Builder
	for _, p := range []string{vaultsPath, vaultsPath + "/" + id, "/v1/secrets", "/v1/graph/BackupVault/" + id + "/dependents", "/v1/approvals"} {
		dump.WriteString(w.do("tok-owner", http.MethodGet, p, nil).Body.String())
	}
	for _, table := range []string{"audit_log", "resources"} {
		dump.WriteString(dumpTable(t, w.authzWorld, table))
	}
	for name, value := range map[string]string{"access key": accessValue32, "secret key": secretValue32, "key": key, "replaced key": lost} {
		if strings.Contains(dump.String(), value) {
			t.Errorf("the %s is in an answer or the store", name)
		}
	}
	if !strings.Contains(dump.String(), id) {
		t.Error("the search covered nothing")
	}

	// Deleting the vault keeps the key.
	w.expect("tok-owner", http.MethodDelete, vaultsPath+"/"+id, nil, http.StatusNoContent)
	if got := w.do("tok-owner", http.MethodGet, "/v1/secrets/"+w.vaultKeySecret(v, key)+"/value", nil); !strings.Contains(got.Body.String(), key) {
		t.Errorf("after the vault's delete: %d %s", got.Code, got.Body)
	}
}

// Of several requests at once, one gets a key, and it's the one stored.
func TestSpec032_VaultKeysMadeAtOnce(t *testing.T) {
	w := newVaultWorld(t)
	id := w.mkAs("tok-owner", vaultsPath, w.body(nil))
	answers := make([]string, 8)
	var wg sync.WaitGroup
	for i := range answers {
		wg.Go(func() {
			if got := w.do("tok-owner", http.MethodPost, vaultsPath+"/"+id+"/key", nil); got.Code == http.StatusCreated {
				answers[i] = got.Body.String()
			}
		})
	}
	wg.Wait()
	var key string
	for _, a := range answers {
		var got struct{ Key string }
		if a == "" {
			continue
		}
		if err := json.Unmarshal([]byte(a), &got); err != nil || key != "" {
			t.Fatalf("a second key, or %v", err)
		}
		key = got.Key
	}
	if key == "" {
		t.Fatal("nobody got a key")
	}
	// Leaving the key out of an update would drop it.
	v := w.vault(id)
	v.Spec.EncryptionKeySecretID = ""
	w.expect("tok-owner", http.MethodPut, vaultsPath+"/"+id, v, http.StatusConflict)
	w.confirm(id, key[len(key)-9:], http.StatusOK)
}

// vaultKeySecret finds the Secret that holds key.
func (w *vaultWorld) vaultKeySecret(v resource.BackupVault, key string) string {
	w.t.Helper()
	var list []resource.Secret
	if err := json.Unmarshal(w.do("tok-owner", http.MethodGet, "/v1/secrets", nil).Body.Bytes(), &list); err != nil {
		w.t.Fatal(err)
	}
	for _, s := range list {
		if strings.Contains(w.do("tok-owner", http.MethodGet, "/v1/secrets/"+s.Metadata.ID+"/value", nil).Body.String(), key) {
			return s.Metadata.ID
		}
	}
	w.t.Fatalf("no Secret holds vault %s's key", v.Metadata.Name)
	return ""
}

// A new install brings the saved key of an old one.
func TestSpec032_VaultWithASavedKey(t *testing.T) {
	w := newVaultWorld(t)
	saved := "ABCD-EFGH-IJKL-MNOP-QRST-UVWX"
	good, short := w.newSecret("saved", saved), w.newSecret("short", "too-short-key")
	id := w.mkAs("tok-owner", vaultsPath, w.body(func(s map[string]any) { s["encryptionKeySecretId"] = good }))
	if w.vault(id).Status.KeyConfirmed {
		t.Error("confirmed without anyone saying so")
	}
	w.confirm(id, "QRST-UVWX", http.StatusOK)
	id = w.mkAs("tok-owner", vaultsPath, w.body(func(s map[string]any) { s["encryptionKeySecretId"] = short }))
	w.confirm(id, "hort-key", http.StatusUnprocessableEntity)
}

func dumpTable(t *testing.T, w *authzWorld, table string) string {
	t.Helper()
	rows, err := w.db.Query("SELECT * FROM " + table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for rows.Next() {
		vals, ptrs := make([]any, len(cols)), make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		for _, v := range vals {
			if b, ok := v.([]byte); ok {
				v = string(b)
			}
			if s, ok := v.(string); ok {
				out.WriteString(s + "\n")
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}
