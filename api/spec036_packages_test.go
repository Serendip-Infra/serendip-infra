package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// settingsInstaller is a package that takes one setting, every: a
// duration, "2m" by default.
type settingsInstaller struct{ nopInstaller }

func (settingsInstaller) Settings(raw json.RawMessage) (json.RawMessage, error) {
	var s struct {
		Every string `json:"every"`
	}
	if len(raw) > 0 {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&s); err != nil {
			return nil, err
		}
	}
	if s.Every == "" {
		s.Every = "2m"
	} else if _, err := time.ParseDuration(s.Every); err != nil {
		return nil, fmt.Errorf("every: %q isn't a duration", s.Every)
	}
	return json.Marshal(s)
}

// fileUsers are the Deployments with secret files, as cmd/serendipd
// lists them.
func fileUsers(ctx context.Context, q graph.Queryer) ([]reconcile.PackageUser, error) {
	users, err := sqlite.SecretFileUsers(ctx, q)
	out := make([]reconcile.PackageUser, len(users))
	for i, u := range users {
		out[i] = reconcile.PackageUser{Kind: resource.KindDeployment, ID: u.DeploymentID, Name: u.ComponentName + " in " + u.EnvironmentName}
	}
	return out, err
}

func filesCatalogue() reconcile.Catalogue {
	c := testCatalogue()
	c["files"] = reconcile.Package{Provider: "files", Capability: "files", Installer: settingsInstaller{}, Requirements: measured, Users: fileUsers}
	return c
}

type packageView036 struct {
	Provider string                  `json:"provider"`
	Users    []reconcile.PackageUser `json:"users"`
	HasUsers bool                    `json:"-"`
	Settings json.RawMessage         `json:"settings"`
}

func (w *world026) pkg(t *testing.T, name string) packageView036 {
	t.Helper()
	body := w.call(t, "tok-owner", http.MethodGet, "/v1/packages/"+name, nil, http.StatusOK)
	var v packageView036
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatal(err)
	}
	v.HasUsers = strings.Contains(string(body), `"users":`)
	return v
}

// Spec 036 plan decision 6: a package lists its users and its settings,
// takes its settings through PUT /v1/packages/{name} once installed, and
// can't be removed while a Deployment uses it.
func TestSpec036_PackageUsersAndSettings(t *testing.T) {
	w := newWorld026(t, api.WithPackages(filesCatalogue()))

	// Not installed: no users, and the defaults it would get.
	v := w.pkg(t, "files")
	if !v.HasUsers || len(v.Users) != 0 || string(v.Settings) != `{"every":"2m"}` {
		t.Fatalf("files before install = %+v", v)
	}
	// A package without users or settings shows neither.
	if body := w.call(t, "tok-owner", http.MethodGet, "/v1/packages/test-builder", nil, http.StatusOK); strings.Contains(string(body), `"users"`) || strings.Contains(string(body), `"settings"`) {
		t.Errorf("test-builder = %s", body)
	}
	w.call(t, "tok-owner", http.MethodGet, "/v1/packages/nope", nil, http.StatusNotFound)
	w.call(t, "tok-owner", http.MethodPut, "/v1/packages/nope", map[string]any{"settings": map[string]any{}}, http.StatusNotFound)
	w.call(t, "tok-owner", http.MethodPut, "/v1/packages/files", map[string]any{"settings": map[string]any{"every": "5m"}}, http.StatusConflict)

	// Settings at install are checked; so are any on a package that takes
	// none.
	bad := install("files", "files")
	bad["spec"].(map[string]any)["settings"] = map[string]any{"every": "soon"}
	w.call(t, "tok-owner", http.MethodPost, "/v1/provider-instances", bad, http.StatusBadRequest)
	none := install("test-builder", "build")
	none["spec"].(map[string]any)["settings"] = map[string]any{"every": "5m"}
	if body := w.call(t, "tok-owner", http.MethodPost, "/v1/provider-instances", none, http.StatusBadRequest); !strings.Contains(string(body), "takes no settings") {
		t.Errorf("settings on a package that takes none: %s", body)
	}
	var inst resource.ProviderInstance
	if err := json.Unmarshal(w.call(t, "tok-owner", http.MethodPost, "/v1/provider-instances", install("files", "files"), http.StatusCreated), &inst); err != nil {
		t.Fatal(err)
	}

	// Changing them: as installing is authorized, checked, and stored on
	// the instance, which the store audits.
	five := map[string]any{"settings": map[string]any{"every": "5m"}}
	w.call(t, "tok-devops", http.MethodPut, "/v1/packages/files", five, http.StatusForbidden)
	w.call(t, "tok-reader", http.MethodPut, "/v1/packages/files", five, http.StatusForbidden)
	for name, body := range map[string]any{
		"settings left out": map[string]any{},
		"a bad setting":     map[string]any{"settings": map[string]any{"every": "soon"}},
		"an unknown field":  map[string]any{"settings": map[string]any{}, "provider": "files"},
	} {
		if got := w.do("tok-owner", http.MethodPut, "/v1/packages/files", body); got.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, got.Code, got.Body)
		}
	}
	var after packageView036
	if err := json.Unmarshal(w.call(t, "tok-owner", http.MethodPut, "/v1/packages/files", five, http.StatusOK), &after); err != nil {
		t.Fatal(err)
	}
	if string(after.Settings) != `{"every":"5m"}` {
		t.Errorf("settings after the change = %s", after.Settings)
	}
	var stored resource.ProviderInstance
	json.Unmarshal(w.call(t, "tok-owner", http.MethodGet, "/v1/provider-instances/"+inst.Metadata.ID, nil, http.StatusOK), &stored)
	if string(stored.Spec.Settings) != `{"every":"5m"}` || stored.Metadata.ResourceVersion == inst.Metadata.ResourceVersion {
		t.Errorf("stored instance = %s, version %d (was %d)", stored.Spec.Settings, stored.Metadata.ResourceVersion, inst.Metadata.ResourceVersion)
	}
	var audited int
	if err := w.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE resource_id = ? AND before IS NOT NULL AND after IS NOT NULL`, inst.Metadata.ID).Scan(&audited); err != nil || audited != 1 {
		t.Errorf("audited updates = %d, %v", audited, err)
	}
	// The same settings again write nothing.
	w.call(t, "tok-owner", http.MethodPut, "/v1/packages/files", map[string]any{"settings": json.RawMessage(`{ "every" : "5m" }`)}, http.StatusOK)
	json.Unmarshal(w.call(t, "tok-owner", http.MethodGet, "/v1/provider-instances/"+inst.Metadata.ID, nil, http.StatusOK), &inst)
	if inst.Metadata.ResourceVersion != stored.Metadata.ResourceVersion {
		t.Error("unchanged settings were written again")
	}
	// {} restores the defaults.
	if err := json.Unmarshal(w.call(t, "tok-owner", http.MethodPut, "/v1/packages/files", map[string]any{"settings": map[string]any{}}, http.StatusOK), &after); err != nil || string(after.Settings) != `{"every":"2m"}` {
		t.Errorf("defaults restored = %s, %v", after.Settings, err)
	}

	// A Deployment with secret files is a user, whether they come from its
	// Component or its overrides, and holds off the removal.
	dep := w.deployment(w.dev, "web-r1")
	dep["spec"].(map[string]any)["overrides"] = map[string]any{"secretFiles": &resource.SecretFiles{Files: []resource.SecretFile{{Name: "db.conf", Secret: w.secret, Key: "password"}}}}
	d := decodeDeployment(t, w.call(t, "tok-owner", http.MethodPost, "/v1/deployments", dep, http.StatusCreated))
	other := decodeDeployment(t, w.call(t, "tok-owner", http.MethodPost, "/v1/deployments", w.deployment(w.staging, "web-r1"), http.StatusCreated))
	if v := w.pkg(t, "files"); len(v.Users) != 1 || v.Users[0].ID != d.Metadata.ID || v.Users[0].Name != "web in dev" || v.Users[0].Kind != resource.KindDeployment {
		t.Fatalf("users = %+v", v.Users)
	}
	c := w.component(t)
	c.Spec.SecretFiles = &resource.SecretFiles{Files: []resource.SecretFile{{Name: "app.conf", Secret: w.secret, Key: "config"}}}
	w.putComponent(t, "tok-owner", c, http.StatusOK)
	if v := w.pkg(t, "files"); len(v.Users) != 2 || v.Users[1].ID != other.Metadata.ID {
		t.Fatalf("users with the Component's files = %+v", v.Users)
	}
	got := w.do("tok-owner", http.MethodDelete, "/v1/provider-instances/"+inst.Metadata.ID, nil)
	if got.Code != http.StatusConflict || !strings.Contains(got.Body.String(), "web in dev") || !strings.Contains(got.Body.String(), d.Metadata.ID) || got.Header().Get("Serendip-Approval-Id") != "" {
		t.Fatalf("removal with users: %d %s", got.Code, got.Body)
	}

	// Without them it goes.
	c = w.component(t)
	c.Spec.SecretFiles = nil
	w.putComponent(t, "tok-owner", c, http.StatusOK)
	d = decodeDeployment(t, w.call(t, "tok-owner", http.MethodGet, "/v1/deployments/"+d.Metadata.ID, nil, http.StatusOK))
	d.Spec.Overrides.SecretFiles = nil
	w.call(t, "tok-owner", http.MethodPut, "/v1/deployments/"+d.Metadata.ID, d, http.StatusOK)
	if v := w.pkg(t, "files"); len(v.Users) != 0 {
		t.Fatalf("users after the files went = %+v", v.Users)
	}
	w.call(t, "tok-owner", http.MethodDelete, "/v1/provider-instances/"+inst.Metadata.ID, nil, http.StatusNoContent)
}
