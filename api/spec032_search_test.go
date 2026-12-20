package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Searching a vault (spec 032 T014) is a person's, with rights over the
// vault, and its answer names every Project's apps.
func TestSpec032_VaultSearch(t *testing.T) {
	w := newVaultWorld(t)
	id := w.mkAs("tok-owner", vaultsPath, w.body(nil))
	path := vaultsPath + "/" + id + "/search"
	w.expect("tok-owner", http.MethodPost, path, nil, http.StatusConflict) // no key yet
	key := w.makeKey(id, nil)
	w.expect("tok-owner", http.MethodPost, path, nil, http.StatusConflict) // not confirmed
	w.confirm(id, key[len(key)-9:], http.StatusOK)

	for _, token := range []string{"tok-rootcontrib", "tok-reader", "tok-owner-ai", "tok-nobody"} {
		w.expect(token, http.MethodPost, path, nil, http.StatusForbidden)
	}
	w.expect("tok-owner", http.MethodPost, path, map[string]any{"volumes": []string{"; reboot"}}, http.StatusBadRequest)
	w.expect("tok-owner", http.MethodPost, path, map[string]any{"project": "gone"}, http.StatusBadRequest)

	// Rights over the vault alone don't reach into a Project.
	w.expect("tok-owner", http.MethodPost, "/v1/authorization/roleAssignments", map[string]any{"spec": map[string]any{
		"principal": map[string]any{"type": "person", "id": people["tok-nobody"].Subject}, "roleDefinitionId": policy.OwnerRoleID,
		"scope": resource.Scope{Kind: resource.KindBackupVault, ID: id}}}, http.StatusCreated)
	project := w.mkAs("tok-owner", "/v1/projects", map[string]any{"metadata": map[string]any{"name": "new"}, "spec": map[string]any{}})
	if got := w.do("tok-nobody", http.MethodPost, path, map[string]any{"project": project}); got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), "recoverypoints/write") {
		t.Errorf("into a Project without rights there: %d %s", got.Code, got.Body)
	}

	w.expect("tok-owner", http.MethodPost, path, map[string]any{"project": project}, http.StatusAccepted)
	s := w.vault(id).Status.Search
	if s == nil || s.Project != project || s.Phase != resource.VaultSearchQueued || s.RequestedBy == nil {
		t.Fatalf("search = %+v", s)
	}
	w.expect("tok-owner", http.MethodPost, path, nil, http.StatusConflict) // one at a time

	// Who may only read the vault doesn't see what's in it, alone or in the
	// list.
	for _, p := range []string{vaultsPath + "/" + id, vaultsPath} {
		if got := w.do("tok-reader", http.MethodGet, p, nil); got.Code != http.StatusOK || strings.Contains(got.Body.String(), `"search"`) {
			t.Errorf("a reader at %s: %d %s", p, got.Code, got.Body)
		}
	}
	// Saving the vault from such a read doesn't drop it.
	v := w.vault(id)
	v.Status.Search = nil
	v.Spec.Region = "garage"
	w.expect("tok-owner", http.MethodPut, vaultsPath+"/"+id, v, http.StatusOK)
	if w.vault(id).Status.Search == nil {
		t.Error("a save dropped the search")
	}
}
