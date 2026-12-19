package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

type backupsWorld struct {
	*vaultWorld
	points     *sqlite.Store[resource.RecoveryPointSpec, resource.RecoveryPointStatus]
	vaults     *sqlite.Store[resource.BackupVaultSpec, resource.BackupVaultStatus]
	vaultID    string
	volumeID   string
	deployment string
}

// newBackupsWorld has a ready vault and an app's volume in projA's prod.
// projcontrib is a Contributor at projA who may read the vault, and
// volreader one who may back up but not change Deployments.
func newBackupsWorld(t *testing.T) *backupsWorld {
	t.Helper()
	ctx := context.Background()
	people["tok-projcontrib"] = identity.Principal{Subject: "sub-projcontrib", Name: "projcontrib"}
	people["tok-projcontrib-ai"] = identity.Principal{Subject: "sub-projcontrib", Name: "projcontrib", Via: "serendip-mcp"}
	people["tok-novault"] = identity.Principal{Subject: "sub-novault", Name: "novault"}
	t.Cleanup(func() {
		delete(people, "tok-projcontrib")
		delete(people, "tok-projcontrib-ai")
		delete(people, "tok-novault")
	})
	w := &backupsWorld{vaultWorld: newVaultWorld(t)}
	w.points = sqlite.NewStore[resource.RecoveryPointSpec, resource.RecoveryPointStatus](w.db, resource.KindRecoveryPoint)
	w.vaults = sqlite.NewStore[resource.BackupVaultSpec, resource.BackupVaultStatus](w.db, resource.KindBackupVault)
	w.vaultID = w.mkAs("tok-owner", vaultsPath, w.body(nil))
	w.setVault(func(v *resource.BackupVault) {
		v.Status.KeyConfirmed = true
		v.Status.Conditions = []resource.Condition{{Type: "Ready", Status: resource.ConditionTrue, Reason: "Verified"}}
	})
	comp, err := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](w.db, resource.KindComponent).Create(ctx,
		resource.Component{Metadata: resource.Metadata{Name: "files", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindApplication, ID: w.id["app"]}}}})
	if err != nil {
		t.Fatal(err)
	}
	dep, err := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](w.db, resource.KindDeployment).Create(ctx,
		resource.Deployment{Metadata: resource.Metadata{Name: "files", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindEnvironment, ID: w.id["prod"]}}}, Spec: resource.DeploymentSpec{Component: comp.Metadata.ID}})
	if err != nil {
		t.Fatal(err)
	}
	w.deployment = dep.Metadata.ID
	v := resource.NewComponentVolume(comp.Metadata, w.id["prod"], dataVolume(gib032))
	v.Status.Claim, v.Status.AttachedTo = "vol-1-0", dep.Metadata.ID
	if v, err = sqlite.NewStore[resource.VolumeSpec, resource.VolumeStatus](w.db, resource.KindVolume).Create(ctx, v); err != nil {
		t.Fatal(err)
	}
	w.volumeID = v.Metadata.ID
	w.grantAt("tok-projcontrib", policy.ContributorRoleID, resource.Scope{Kind: resource.KindProject, ID: w.id["projA"]})
	w.grantAt("tok-projcontrib", policy.ReaderRoleID, resource.Scope{Kind: resource.KindBackupVault, ID: w.vaultID})
	w.grantAt("tok-novault", policy.ContributorRoleID, resource.Scope{Kind: resource.KindProject, ID: w.id["projA"]})
	return w
}

func (w *backupsWorld) grantAt(token, role string, at resource.Scope) {
	w.t.Helper()
	w.expect("tok-owner", http.MethodPost, "/v1/authorization/roleAssignments", map[string]any{"spec": map[string]any{
		"principal": map[string]any{"type": "person", "id": people[token].Subject}, "roleDefinitionId": role, "scope": at}}, http.StatusCreated)
}

func (w *backupsWorld) setVault(change func(*resource.BackupVault)) {
	w.t.Helper()
	v, err := w.vaults.Get(context.Background(), w.vaultID)
	if err == nil {
		change(&v)
		_, err = w.vaults.Update(context.Background(), v)
	}
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w *backupsWorld) ask(token, consistency string, want int, says string) resource.RecoveryPoint {
	w.t.Helper()
	got := w.do(token, http.MethodPost, "/v1/volumes/"+w.volumeID+"/backups", map[string]any{"vault": w.vaultID, "consistency": consistency})
	if got.Code != want || !strings.Contains(got.Body.String(), says) {
		w.t.Fatalf("%s asks for %q: %d %s, want %d with %q", token, consistency, got.Code, got.Body, want, says)
	}
	var p resource.RecoveryPoint
	_ = json.Unmarshal(got.Body.Bytes(), &p)
	return p
}

func (w *backupsWorld) end(id string) {
	w.t.Helper()
	p, err := w.points.Get(context.Background(), id)
	if err == nil {
		p.Status.Phase = resource.RecoveryPointSucceeded
		_, err = w.points.Update(context.Background(), p)
	}
	if err != nil {
		w.t.Fatal(err)
	}
}

func TestSpec032_BackupsOnDemand(t *testing.T) {
	w := newBackupsWorld(t)
	w.ask("tok-reader", "live", http.StatusForbidden, "recoverypoints/write")
	w.ask("tok-novault", "live", http.StatusForbidden, "backupvaults/read")
	w.ask("tok-projcontrib", "", http.StatusBadRequest, "consistency")
	w.ask("tok-projcontrib-ai", "stop", http.StatusForbidden, "a person asks for it")

	p := w.ask("tok-projcontrib", "stop", http.StatusCreated, "")
	if p.Status.Phase != resource.RecoveryPointQueued || p.Metadata.OwnerRefs[0].ID != w.id["projA"] || p.Spec.VolumeName != "data" ||
		p.Status.RequestedBy == nil || !strings.Contains(p.Status.StopDecision, "deployments/write at Deployment/"+w.deployment) {
		t.Errorf("backup = %+v %+v", p.Spec, p.Status)
	}
	w.ask("tok-projcontrib", "live", http.StatusConflict, "already Queued")
	w.end(p.Metadata.ID)
	second := w.ask("tok-projcontrib-ai", "live", http.StatusCreated, "")
	if second.Status.StopDecision != "" {
		t.Errorf("a live backup carries a decision to stop the app: %q", second.Status.StopDecision)
	}

	list := func(token, query string) []resource.RecoveryPoint {
		t.Helper()
		got := w.do(token, http.MethodGet, "/v1/recoverypoints"+query, nil)
		var all []resource.RecoveryPoint
		if got.Code != http.StatusOK || json.Unmarshal(got.Body.Bytes(), &all) != nil {
			t.Fatalf("list: %d %s", got.Code, got.Body)
		}
		return all
	}
	if all := list("tok-projcontrib", "?volume="+w.volumeID); len(all) != 2 || all[0].Metadata.ID != second.Metadata.ID {
		t.Errorf("the volume's backups = %d, want 2 with the newest first", len(all))
	}
	if all := list("tok-projcontrib", "?volume=another"); len(all) != 0 {
		t.Errorf("another volume's backups = %d", len(all))
	}
	if all := list("tok-nobody", ""); len(all) != 0 {
		t.Errorf("someone with no role sees %d backups", len(all))
	}
	w.expect("tok-nobody", http.MethodGet, "/v1/recoverypoints/"+p.Metadata.ID, nil, http.StatusForbidden)
	w.expect("tok-projcontrib", http.MethodGet, "/v1/recoverypoints/"+p.Metadata.ID, nil, http.StatusOK)
}

func TestSpec032_BackupNeedsAReadyVaultWithItsKeySaved(t *testing.T) {
	w := newBackupsWorld(t)
	w.setVault(func(v *resource.BackupVault) { v.Status.KeyConfirmed = false })
	w.ask("tok-projcontrib", "live", http.StatusConflict, "encryption key")
	w.setVault(func(v *resource.BackupVault) {
		v.Status.KeyConfirmed = true
		v.Status.Conditions = []resource.Condition{{Type: "Ready", Status: resource.ConditionFalse, Reason: "Unreachable", Message: "no answer"}}
	})
	w.ask("tok-projcontrib", "live", http.StatusConflict, "Unreachable")
}

// A vault with backups stays where they are, and can't be deleted.
func TestSpec032_VaultWithBackupsStays(t *testing.T) {
	w := newBackupsWorld(t)
	move := func(want int) {
		t.Helper()
		v := w.vault(w.vaultID)
		v.Spec.Prefix += "x"
		w.expect("tok-owner", http.MethodPut, vaultsPath+"/"+w.vaultID, v, want)
	}
	move(http.StatusOK)
	w.setVault(func(v *resource.BackupVault) {
		v.Status.Conditions = []resource.Condition{{Type: "Ready", Status: resource.ConditionTrue, Reason: "Verified"}}
	})
	w.end(w.ask("tok-projcontrib", "live", http.StatusCreated, "").Metadata.ID)
	move(http.StatusConflict)
	v := w.vault(w.vaultID)
	v.Spec.Region = "garage"
	w.expect("tok-owner", http.MethodPut, vaultsPath+"/"+w.vaultID, v, http.StatusOK)
	w.expect("tok-owner", http.MethodDelete, vaultsPath+"/"+w.vaultID, nil, http.StatusConflict)
}

// A client can't ask for a stop on its own.
func TestSpec032_StopIsNoRequest(t *testing.T) {
	w := newBackupsWorld(t)
	w.expect("tok-owner", http.MethodPost, "/v1/approvals", map[string]any{"spec": map[string]any{
		"action": map[string]any{"verb": "stop", "target": map[string]any{"kind": "Deployment", "id": w.deployment}}, "reason": "r"}}, http.StatusBadRequest)
}
