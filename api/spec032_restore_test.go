package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

func TestSpec032_Restore(t *testing.T) {
	ctx := context.Background()
	w := newBackupsWorld(t)
	people["tok-backup"] = identity.Principal{Subject: "sub-backup", Name: "backup"}
	t.Cleanup(func() { delete(people, "tok-backup") })
	w.grantAt("tok-backup", policy.BackupContributorRoleID, resource.Scope{Kind: resource.KindProject, ID: w.id["projA"]})
	volumes := sqlite.NewStore[resource.VolumeSpec, resource.VolumeStatus](w.db, resource.KindVolume)
	vol, err := volumes.Get(ctx, w.volumeID)
	if err != nil {
		t.Fatal(err)
	}
	good := w.ask("tok-projcontrib", "live", http.StatusCreated, "").Metadata.ID
	p, err := w.points.Get(ctx, good)
	if err != nil {
		t.Fatal(err)
	}
	over := func(token, point string, want int, says string) string {
		t.Helper()
		got := w.do(token, http.MethodPost, "/v1/approvals", map[string]any{"reason": "lost files",
			"action": map[string]any{"verb": "restore", "target": map[string]any{"kind": "Volume", "id": w.volumeID}, "recoveryPoint": point}})
		if got.Code != want || !strings.Contains(got.Body.String(), says) {
			t.Fatalf("%s restores %s over the volume: %d %s, want %d with %q", token, point, got.Code, got.Body, want, says)
		}
		return got.Body.String()
	}
	into := func(token string, body map[string]any, want int, says string) {
		t.Helper()
		got := w.do(token, http.MethodPost, "/v1/recoverypoints/"+good+"/restore", body)
		if got.Code != want || !strings.Contains(got.Body.String(), says) {
			t.Fatalf("%s restores into %v: %d %s, want %d with %q", token, body, got.Code, got.Body, want, says)
		}
	}

	over("tok-projcontrib", good, http.StatusConflict, "didn't succeed")
	p.Status.Phase, p.Status.Snapshot, p.Status.Settled = resource.RecoveryPointSucceeded, "s1", true
	if _, err := w.points.Update(ctx, p); err != nil {
		t.Fatal(err)
	}
	over("tok-owner", "nope", http.StatusBadRequest, "not found")
	over("tok-projcontrib", "", http.StatusBadRequest, "recoveryPoint")
	over("tok-backup", good, http.StatusForbidden, "serendip/volumes/restore/action")
	// An assistant's waits for a person; a person's own is decided by their role.
	if got := over("tok-projcontrib-ai", good, http.StatusCreated, `"phase":"Pending"`); !strings.Contains(got, `"restartsApp":true`) {
		t.Errorf("the preview doesn't say the app restarts: %s", got)
	}

	// Into a new volume.
	into("tok-backup", nil, http.StatusBadRequest, "same Project")
	comps := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](w.db, resource.KindComponent)
	c, err := comps.Get(ctx, vol.Spec.Component)
	if err != nil {
		t.Fatal(err)
	}
	again := dataVolume(gib032)
	again.Name, again.MountPath = "again", "/again"
	app, err := sqlite.NewStore[resource.ApplicationSpec, resource.ApplicationStatus](w.db, resource.KindApplication).Create(ctx,
		resource.Application{Metadata: resource.Metadata{Name: "shop", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: w.id["projA"]}}}})
	if err != nil {
		t.Fatal(err)
	}
	c.Metadata.OwnerRefs = []resource.OwnerRef{{Kind: resource.KindApplication, ID: app.Metadata.ID}}
	if c, err = comps.Update(ctx, c); err != nil {
		t.Fatal(err)
	}
	into("tok-backup", nil, http.StatusConflict, "declares no volume")
	c.Spec.Volumes = []resource.ComponentVolume{dataVolume(gib032), again}
	if _, err := comps.Update(ctx, c); err != nil {
		t.Fatal(err)
	}
	into("tok-backup", nil, http.StatusConflict, w.volumeID)
	into("tok-projcontrib-ai", map[string]any{"name": "again"}, http.StatusForbidden, "a person asks for it")
	into("tok-backup", map[string]any{"name": "again", "environment": "elsewhere"}, http.StatusForbidden, "recoverypoints/restore/action")
	into("tok-owner", map[string]any{"name": "again", "environment": "elsewhere"}, http.StatusBadRequest, "not found")
	into("tok-backup", map[string]any{"name": "again"}, http.StatusCreated, `"phase":"Queued"`)
	all, err := volumes.List(ctx, store.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range all {
		if v.Spec.Name == "again" && v.Status.Restore.Claim != "vol-"+v.Metadata.ID+"-1" {
			t.Errorf("Volume %s's storage is named %q", v.Metadata.ID, v.Status.Restore.Claim)
		}
	}
	into("tok-backup", map[string]any{"name": "again"}, http.StatusConflict, "already")
}
