package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

const policiesPath = "/v1/backuppolicies"

func (w *backupsWorld) policyDoc(change func(*resource.BackupPolicy)) resource.BackupPolicy {
	p := resource.BackupPolicy{
		Metadata: resource.Metadata{OwnerRefs: []resource.OwnerRef{{Kind: resource.KindVolume, ID: w.volumeID}}},
		Spec: resource.BackupPolicySpec{Vault: w.vaultID, Keep: 3, Consistency: resource.BackupLive,
			Schedule: resource.BackupSchedule{Frequency: resource.BackupDaily, At: "02:00", TimeZone: "UTC"}},
	}
	if change != nil {
		change(&p)
	}
	return p
}

func (w *backupsWorld) save(token string, p resource.BackupPolicy, want int, says string) resource.BackupPolicy {
	w.t.Helper()
	method, path := http.MethodPost, policiesPath
	if p.Metadata.ID != "" {
		method, path = http.MethodPut, policiesPath+"/"+p.Metadata.ID
	}
	got := w.do(token, method, path, p)
	if got.Code != want || !strings.Contains(got.Body.String(), says) {
		w.t.Fatalf("%s %s by %s: %d %s, want %d with %q", method, path, token, got.Code, got.Body, want, says)
	}
	var out resource.BackupPolicy
	_ = json.Unmarshal(got.Body.Bytes(), &out)
	return out
}

func TestSpec032_BackupPolicies(t *testing.T) {
	w := newBackupsWorld(t)
	stop := func(p *resource.BackupPolicy) { p.Spec.Consistency = resource.BackupStop }
	w.save("tok-reader", w.policyDoc(nil), http.StatusForbidden, "backuppolicies/write")
	w.save("tok-novault", w.policyDoc(nil), http.StatusForbidden, "backupvaults/read")
	// Keeping fewer deletes backups, so an assistant can't save one at all.
	w.save("tok-projcontrib-ai", w.policyDoc(nil), http.StatusForbidden, "")
	w.save("tok-projcontrib", w.policyDoc(func(p *resource.BackupPolicy) { p.Spec.Keep = 0 }), http.StatusBadRequest, "keep")

	p := w.save("tok-projcontrib", w.policyDoc(func(p *resource.BackupPolicy) {
		stop(p)
		p.Status.StopDecision = "allow: forged"
	}), http.StatusCreated, "")
	if p.Status.Since.IsZero() || p.Status.SavedBy == nil || !strings.Contains(p.Status.StopDecision, "deployments/write at Deployment/"+w.deployment) {
		t.Errorf("status = %+v", p.Status)
	}
	w.save("tok-projcontrib", w.policyDoc(nil), http.StatusConflict, "already has a backup policy")

	// Its schedule starts over when that changes, not when another field does.
	since := p.Status.Since
	p.Spec.Keep = 5
	if p = w.save("tok-projcontrib", p, http.StatusOK, ""); !p.Status.Since.Equal(since) {
		t.Error("changing keep restarted the schedule")
	}
	p.Spec.Schedule.At = "03:00"
	if p = w.save("tok-projcontrib", p, http.StatusOK, ""); !p.Status.Since.After(since) {
		t.Error("a new time would make up for a backup due before it was set")
	}
	moved := p
	moved.Metadata.OwnerRefs = []resource.OwnerRef{{Kind: resource.KindVolume, ID: "another"}}
	w.save("tok-owner", moved, http.StatusConflict, "stays with its Volume")

	// It can be turned off while its vault is down.
	w.setVault(func(v *resource.BackupVault) { v.Status.Conditions[0].Status = resource.ConditionFalse })
	off := false
	p.Spec.Enabled = &off
	if p = w.save("tok-projcontrib", p, http.StatusOK, ""); p.Status.StopDecision != "" {
		t.Error("a policy that's off keeps a decision to stop the app")
	}
	w.expect("tok-owner", http.MethodDelete, vaultsPath+"/"+w.vaultID, nil, http.StatusConflict)
	w.expect("tok-projcontrib", http.MethodDelete, policiesPath+"/"+p.Metadata.ID, nil, http.StatusNoContent)
	w.expect("tok-owner", http.MethodDelete, vaultsPath+"/"+w.vaultID, nil, http.StatusNoContent)
}

// Backup Contributor schedules backups, but may not stop the app for one or
// delete one.
func TestSpec032_BackupContributor(t *testing.T) {
	w := newBackupsWorld(t)
	w.grantAt("tok-nobody", policy.BackupContributorRoleID, resource.Scope{Kind: resource.KindProject, ID: w.id["projA"]})
	w.save("tok-nobody", w.policyDoc(nil), http.StatusForbidden, "backupvaults/read")
	w.grantAt("tok-nobody", policy.ReaderRoleID, resource.Scope{Kind: resource.KindBackupVault, ID: w.vaultID})
	w.save("tok-nobody", w.policyDoc(func(p *resource.BackupPolicy) { p.Spec.Consistency = resource.BackupStop }), http.StatusForbidden, "deployments/write")
	pol := w.save("tok-nobody", w.policyDoc(nil), http.StatusCreated, "")
	p := w.ask("tok-nobody", "live", http.StatusCreated, "")
	w.settled(p.Metadata.ID)
	// Keeping fewer than there are is deleting.
	for range 2 {
		q := w.ask("tok-nobody", "live", http.StatusCreated, "")
		w.settled(q.Metadata.ID)
		q, err := w.points.Get(context.Background(), q.Metadata.ID)
		if err != nil {
			t.Fatal(err)
		}
		q.Spec.Policy = pol.Metadata.ID
		if _, err := w.points.Update(context.Background(), q); err != nil {
			t.Fatal(err)
		}
	}
	pol.Spec.Keep = 2
	pol = w.save("tok-nobody", pol, http.StatusOK, "")
	pol.Spec.Keep = 1
	w.save("tok-nobody", pol, http.StatusForbidden, "recoverypoints/delete")
	w.save("tok-projcontrib", pol, http.StatusOK, "")
	w.expect("tok-nobody", http.MethodDelete, "/v1/recoverypoints/"+p.Metadata.ID, nil, http.StatusForbidden)
}

func (w *backupsWorld) settled(id string) {
	w.t.Helper()
	w.end(id)
	p, err := w.points.Get(context.Background(), id)
	if err == nil {
		p.Status.Settled = true
		_, err = w.points.Update(context.Background(), p)
	}
	if err != nil {
		w.t.Fatal(err)
	}
}

func TestSpec032_DeleteABackup(t *testing.T) {
	w := newBackupsWorld(t)
	p := w.ask("tok-projcontrib", "live", http.StatusCreated, "")
	at := "/v1/recoverypoints/" + p.Metadata.ID
	w.expect("tok-projcontrib", http.MethodDelete, at, nil, http.StatusConflict) // it's being made
	w.settled(p.Metadata.ID)
	w.expect("tok-reader", http.MethodDelete, at, nil, http.StatusForbidden)
	w.expect("tok-projcontrib-ai", http.MethodDelete, at, nil, http.StatusForbidden)
	w.expect("tok-projcontrib", http.MethodDelete, at, nil, http.StatusNoContent)
	// Its files are still being deleted, which takes the vault.
	w.expect("tok-owner", http.MethodDelete, vaultsPath+"/"+w.vaultID, nil, http.StatusConflict)
	if _, err := w.db.Exec(`UPDATE resources SET status = json_set(status, '$.executedAt', '2026-01-01T00:00:00Z') WHERE kind = 'Approval'`); err != nil {
		t.Fatal(err)
	}
	w.expect("tok-owner", http.MethodDelete, vaultsPath+"/"+w.vaultID, nil, http.StatusNoContent)
}
