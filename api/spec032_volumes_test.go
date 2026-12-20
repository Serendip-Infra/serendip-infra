package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

const gib032 = int64(1) << 30

func dataVolume(size int64) resource.ComponentVolume {
	return resource.ComponentVolume{Name: "data", MountPath: "/data", SizeBytes: size}
}

// withVolumes declares volumes on web, and returns it as stored.
func (w *world026) withVolumes(t *testing.T, want int, volumes ...resource.ComponentVolume) (resource.Component, string) {
	t.Helper()
	c := w.component(t)
	c.Spec.Volumes = volumes
	return w.putComponent(t, "tok-owner", c, want)
}

func (w *world026) volumeStore() *sqlite.Store[resource.VolumeSpec, resource.VolumeStatus] {
	return sqlite.NewStore[resource.VolumeSpec, resource.VolumeStatus](w.db, resource.KindVolume).SetUniqueKey(resource.VolumeKey)
}

// storedVolume stands in for the Deployment reconciler (T006): web's Volume
// "data" in env.
func (w *world026) storedVolume(t *testing.T, env string, size int64, status resource.VolumeStatus) resource.Volume {
	t.Helper()
	v := resource.NewComponentVolume(w.component(t).Metadata, env, dataVolume(size))
	v.Status = status
	v, err := w.volumeStore().Create(context.Background(), v)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// deployTo writes a Deployment of web to env with overrides; id "" creates.
func (w *world026) deployTo(t *testing.T, id, env string, o resource.DeploymentOverrides, want int) (resource.Deployment, string) {
	t.Helper()
	method, path := http.MethodPost, "/v1/deployments"
	body := w.deployment(env, "")
	spec := body["spec"].(map[string]any)
	if id != "" {
		method, path = http.MethodPut, path+"/"+id
		var cur resource.Deployment
		if err := json.Unmarshal(w.call(t, "tok-owner", http.MethodGet, path, nil, http.StatusOK), &cur); err != nil {
			t.Fatal(err)
		}
		body["metadata"] = cur.Metadata
	}
	spec["overrides"] = o
	got := w.call(t, "tok-owner", method, path, body, want)
	if want >= 300 {
		return resource.Deployment{}, string(got)
	}
	return decodeDeployment(t, got), ""
}

func wants(t *testing.T, msg string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(msg, p) {
			t.Errorf("answer %s: want it to contain %q", msg, p)
		}
	}
}

func TestSpec032_DeclaringVolumes(t *testing.T) {
	w := newWorld026(t)
	c, _ := w.withVolumes(t, http.StatusOK, dataVolume(gib032))
	if len(c.Spec.Volumes) != 1 || c.Spec.Volumes[0] != dataVolume(gib032) {
		t.Fatalf("volumes = %+v", c.Spec.Volumes)
	}
	_, msg := w.withVolumes(t, http.StatusBadRequest, resource.ComponentVolume{Name: "data", MountPath: "/proc/x", SizeBytes: gib032})
	wants(t, msg, "mountPath", "reserved")
	// A create is checked too.
	w.call(t, "tok-owner", http.MethodPost, "/v1/components", map[string]any{
		"metadata": map[string]any{"name": "db", "ownerRefs": []any{map[string]any{"kind": "Application", "id": w.app}}},
		"spec":     map[string]any{"image": "postgres", "volumes": []any{map[string]any{"name": "data", "mountPath": "/data"}}},
	}, http.StatusBadRequest)
	// Reading a Component isn't enough to declare one.
	w.putComponent(t, "tok-reader", c, http.StatusForbidden)
}

func TestSpec032_DeploymentOverrides(t *testing.T) {
	w := newWorld026(t)
	w.withVolumes(t, http.StatusOK, dataVolume(gib032))
	_, msg := w.deployTo(t, "", w.dev, resource.DeploymentOverrides{Volumes: []resource.VolumeOverride{{Name: "logs", SizeBytes: gib032}}}, http.StatusBadRequest)
	wants(t, msg, "declares no volume")
	d, _ := w.deployTo(t, "", w.dev, resource.DeploymentOverrides{Volumes: []resource.VolumeOverride{{Name: "data", SizeBytes: 2 * gib032}}}, http.StatusCreated)
	if len(d.Spec.Overrides.Volumes) != 1 {
		t.Fatalf("overrides = %+v", d.Spec.Overrides)
	}
	// The override's volume can't be dropped from the Component under it.
	_, msg = w.withVolumes(t, http.StatusConflict)
	wants(t, msg, "Deployment web", "declares no volume", "overrides first")
}

func TestSpec032_SizeIsKept(t *testing.T) {
	w := newWorld026(t)
	w.withVolumes(t, http.StatusOK, dataVolume(gib032))
	d, _ := w.deployTo(t, "", w.dev, resource.DeploymentOverrides{}, http.StatusCreated)
	size := func(n int64) resource.DeploymentOverrides {
		return resource.DeploymentOverrides{Volumes: []resource.VolumeOverride{{Name: "data", SizeBytes: n}}}
	}

	// Before the Volume exists, any size goes.
	w.withVolumes(t, http.StatusOK, dataVolume(2*gib032))
	v := w.storedVolume(t, w.dev, 2*gib032, resource.VolumeStatus{})

	_, msg := w.withVolumes(t, http.StatusUnprocessableEntity, dataVolume(3*gib032))
	wants(t, msg, "Deployment web", "can't be resized")
	_, msg = w.deployTo(t, d.Metadata.ID, w.dev, size(3*gib032), http.StatusUnprocessableEntity)
	wants(t, msg, "can't be resized")
	// Moving the directory isn't a resize.
	w.withVolumes(t, http.StatusOK, resource.ComponentVolume{Name: "data", MountPath: "/srv", SizeBytes: 2 * gib032})
	// Another Environment hasn't one yet.
	w.deployTo(t, d.Metadata.ID, w.dev, size(2*gib032), http.StatusOK)
	w.withVolumes(t, http.StatusOK, dataVolume(gib032))

	// Storage that can grow only grows.
	v.Status.Expandable = true
	if _, err := w.volumeStore().Update(context.Background(), v); err != nil {
		t.Fatal(err)
	}
	_, msg = w.deployTo(t, d.Metadata.ID, w.dev, size(gib032), http.StatusUnprocessableEntity)
	wants(t, msg, "can only grow")
	w.deployTo(t, d.Metadata.ID, w.dev, size(4*gib032), http.StatusOK)
}

// A volume's kind of storage is kept too: its data doesn't move by itself.
func TestSpec032_StorageIsKept(t *testing.T) {
	w := newWorld026(t)
	w.withVolumes(t, http.StatusOK, dataVolume(gib032))
	d, _ := w.deployTo(t, "", w.dev, resource.DeploymentOverrides{}, http.StatusCreated)
	storage := func(s resource.VolumeStorage) resource.DeploymentOverrides {
		return resource.DeploymentOverrides{Volumes: []resource.VolumeOverride{{Name: "data", Storage: s}}}
	}
	_, msg := w.deployTo(t, d.Metadata.ID, w.dev, storage("fast"), http.StatusBadRequest)
	wants(t, msg, "storage")
	// Before the Volume exists, either goes.
	w.deployTo(t, d.Metadata.ID, w.dev, storage(resource.StorageReplicated), http.StatusOK)
	w.deployTo(t, d.Metadata.ID, w.dev, resource.DeploymentOverrides{}, http.StatusOK)
	w.storedVolume(t, w.dev, gib032, resource.VolumeStatus{})
	_, msg = w.deployTo(t, d.Metadata.ID, w.dev, storage(resource.StorageReplicated), http.StatusUnprocessableEntity)
	wants(t, msg, "local", "backup")
	// Saying what it already is changes nothing.
	w.deployTo(t, d.Metadata.ID, w.dev, storage(resource.StorageLocal), http.StatusOK)
}

// Deploying again where the data was kept needs the size it has.
func TestSpec032_RedeployFindsTheKeptSize(t *testing.T) {
	w := newWorld026(t)
	w.withVolumes(t, http.StatusOK, dataVolume(gib032))
	w.storedVolume(t, w.dev, 5*gib032, resource.VolumeStatus{})
	// With no Deployment there, the Component itself can still change.
	w.withVolumes(t, http.StatusOK, dataVolume(2*gib032))
	_, msg := w.deployTo(t, "", w.dev, resource.DeploymentOverrides{}, http.StatusUnprocessableEntity)
	wants(t, msg, "already exists", "overrides.volumes")
	w.deployTo(t, "", w.dev, resource.DeploymentOverrides{Volumes: []resource.VolumeOverride{{Name: "data", SizeBytes: 5 * gib032}}}, http.StatusCreated)
}

// Volume routes: what's the server's, spec 007's Volumes, and deletes.
func TestSpec032_VolumeRoutes(t *testing.T) {
	w := newWorld026(t)
	get := func(id string) resource.Volume {
		t.Helper()
		var v resource.Volume
		if err := json.Unmarshal(w.call(t, "tok-owner", http.MethodGet, "/v1/volumes/"+id, nil, http.StatusOK), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}

	// One made directly: no app fields, no status of the client's, and
	// otherwise spec 007's.
	w.call(t, "tok-owner", http.MethodPost, "/v1/volumes", map[string]any{"metadata": map[string]any{"name": "x"},
		"spec": map[string]any{"sizeBytes": 1, "component": w.web, "environment": w.dev, "name": "data"}}, http.StatusBadRequest)
	var own resource.Volume
	if err := json.Unmarshal(w.call(t, "tok-owner", http.MethodPost, "/v1/volumes", map[string]any{"metadata": map[string]any{"name": "own"},
		"spec": map[string]any{"sizeBytes": 5}, "status": map[string]any{"claim": "forged"}}, http.StatusCreated), &own); err != nil {
		t.Fatal(err)
	}
	if own.Status.Claim != "" {
		t.Errorf("a client's status was stored: %+v", own.Status)
	}
	own.Spec.SizeBytes = 7
	w.call(t, "tok-owner", http.MethodPut, "/v1/volumes/"+own.Metadata.ID, own, http.StatusOK)
	own = get(own.Metadata.ID)
	own.Spec.Component = w.web
	w.call(t, "tok-owner", http.MethodPut, "/v1/volumes/"+own.Metadata.ID, own, http.StatusBadRequest)
	w.call(t, "tok-owner", http.MethodDelete, "/v1/volumes/"+own.Metadata.ID, nil, http.StatusNoContent)

	// An app's.
	w.withVolumes(t, http.StatusOK, dataVolume(gib032))
	d, _ := w.deployTo(t, "", w.dev, resource.DeploymentOverrides{}, http.StatusCreated)
	id := w.storedVolume(t, w.dev, gib032, resource.VolumeStatus{Claim: "c-0", AttachedTo: d.Metadata.ID}).Metadata.ID
	v := get(id)
	v.Metadata.OwnerRefs, v.Metadata.Relationships, v.Status = nil, nil, resource.VolumeStatus{}
	v.Metadata.Labels = map[string]string{"team": "shop"}
	w.call(t, "tok-owner", http.MethodPut, "/v1/volumes/"+id, v, http.StatusOK)
	v = get(id)
	if len(v.Metadata.OwnerRefs) != 1 || len(v.Metadata.Relationships) != 1 || v.Status.Claim != "c-0" || v.Metadata.Labels["team"] != "shop" {
		t.Fatalf("after a client's write: %+v %+v; want the label changed and the edges and status kept", v.Metadata, v.Status)
	}
	v.Spec.SizeBytes++
	w.call(t, "tok-owner", http.MethodPut, "/v1/volumes/"+id, v, http.StatusBadRequest)

	// Who may delete it, and when.
	w.call(t, "tok-reader", http.MethodDelete, "/v1/volumes/"+id, nil, http.StatusForbidden)
	wants(t, string(w.call(t, "tok-owner", http.MethodDelete, "/v1/volumes/"+id, nil, http.StatusConflict)), "used by Deployment web")
	// The Deployment is named only to a caller who may read it.
	role := resource.RoleDefinition{Metadata: resource.Metadata{Name: "volume-remover"}, Spec: resource.RoleDefinitionSpec{
		RoleName: "Volume Remover", Permissions: []resource.Permission{{Actions: []string{"serendip/volumes/read", "serendip/volumes/delete"}}}, AssignableScopes: []resource.Scope{{Kind: resource.KindProject, ID: w.proj}}}}
	var made resource.RoleDefinition
	if err := json.Unmarshal(w.call(t, "tok-owner", http.MethodPost, authzPath+"roleDefinitions", role, http.StatusCreated), &made); err != nil {
		t.Fatal(err)
	}
	w.assignRole(t, "sub-nobody", made.Metadata.ID, resource.Scope{Kind: resource.KindProject, ID: w.proj})
	msg := string(w.call(t, "tok-nobody", http.MethodDelete, "/v1/volumes/"+id, nil, http.StatusConflict))
	wants(t, msg, "used by a Deployment")
	if strings.Contains(msg, d.Metadata.ID) {
		t.Errorf("the refusal names a Deployment the caller can't read: %s", msg)
	}
	// No longer declared, but still attached until the reconciler says not.
	w.withVolumes(t, http.StatusOK)
	w.call(t, "tok-owner", http.MethodDelete, "/v1/volumes/"+id, nil, http.StatusConflict)
	stored := get(id)
	stored.Status.AttachedTo = ""
	if _, err := w.volumeStore().Update(context.Background(), stored); err != nil {
		t.Fatal(err)
	}
	// Declared and about to be attached: refused as well.
	w.withVolumes(t, http.StatusOK, dataVolume(gib032))
	w.call(t, "tok-owner", http.MethodDelete, "/v1/volumes/"+id, nil, http.StatusConflict)
	// Undeployed: the data is still there, and can go.
	w.call(t, "tok-owner", http.MethodDelete, "/v1/deployments/"+d.Metadata.ID, nil, http.StatusNoContent)
	get(id)
	w.call(t, "tok-owner", http.MethodDelete, "/v1/volumes/"+id, nil, http.StatusNoContent)
}

// A cascade that takes the Deployment too takes its attached Volume.
func TestSpec032_CascadeTakesAnAttachedVolume(t *testing.T) {
	w := newWorld026(t)
	w.withVolumes(t, http.StatusOK, dataVolume(gib032))
	d, _ := w.deployTo(t, "", w.dev, resource.DeploymentOverrides{}, http.StatusCreated)
	id := w.storedVolume(t, w.dev, gib032, resource.VolumeStatus{AttachedTo: d.Metadata.ID}).Metadata.ID
	w.call(t, "tok-owner", http.MethodDelete, "/v1/components/"+w.web, nil, http.StatusConflict)
	w.call(t, "tok-owner", http.MethodDelete, "/v1/components/"+w.web+"?cascade=true", nil, http.StatusNoContent)
	w.call(t, "tok-owner", http.MethodGet, "/v1/volumes/"+id, nil, http.StatusNotFound)
}

// One pod at a time may use a volume, so a second replica is refused,
// whichever of the two is written last.
func TestSpec032_OneReplica(t *testing.T) {
	w := newWorld026(t, api.WithConfigSchemas(newFakeSchemas(t)))
	replicas := func(n int) resource.DeploymentOverrides {
		return resource.DeploymentOverrides{Config: map[string]any{"replicas": n}}
	}
	d, _ := w.deployTo(t, "", w.dev, replicas(2), http.StatusCreated)
	_, msg := w.withVolumes(t, http.StatusConflict, dataVolume(gib032))
	wants(t, msg, "Deployment web", "at most 1 replica", "overrides first")
	w.deployTo(t, d.Metadata.ID, w.dev, replicas(1), http.StatusOK)
	w.withVolumes(t, http.StatusOK, dataVolume(gib032))
	_, msg = w.deployTo(t, d.Metadata.ID, w.dev, replicas(2), http.StatusUnprocessableEntity)
	wants(t, msg, "at most 1 replica")
	w.deployTo(t, d.Metadata.ID, w.dev, replicas(0), http.StatusOK)
}
