package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// VolumeHandler serves Volumes. Only Delete is its own, to name the
// Deployment that still uses one.
type VolumeHandler struct {
	*ResourceHandler[resource.VolumeSpec, resource.VolumeStatus]
}

func (h *VolumeHandler) Register(mux Mux) {
	mux.HandleFunc("POST /v1/volumes", h.Create)
	mux.HandleFunc("GET /v1/volumes", h.List)
	mux.HandleFunc("GET /v1/volumes/{id}", h.Get)
	mux.HandleFunc("PUT /v1/volumes/{id}", h.Update)
	mux.HandleFunc("DELETE /v1/volumes/{id}", h.Delete)
}

func (h *VolumeHandler) Delete(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	err := h.store.Delete(ctx, r.PathValue("id"), r.URL.Query().Get("cascade") == "true")
	if err == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if used, ok := errors.AsType[*sqlite.VolumeInUseError](err); ok {
		if ok, aerr := allowedAt(ctx, action(resource.KindDeployment, "read"), resource.Scope{Kind: resource.KindDeployment, ID: used.DeploymentID}); aerr == nil && ok {
			h.writeError(w, r, http.StatusConflict, "conflict", fmt.Sprintf("volume %s is used by Deployment %s (%s); undeploy it or remove the volume from its Component first",
				used.Volume, used.DeploymentName, used.DeploymentID))
			return
		}
	}
	h.writeStoreError(w, r, err)
}

// checkComponentVolumes checks a Component's declared volumes (spec 032):
// the list itself (400) and, on update, each Deployment it runs as, whose
// overrides must still fit (409) and whose Volumes keep their size (422).
func checkComponentVolumes(ctx context.Context, v workloadView, c resource.Component, current *resource.Component) error {
	if err := resource.ValidateComponentVolumes(c.Spec); err != nil {
		return err
	}
	if current == nil {
		return nil
	}
	same := slices.Equal(current.Spec.Volumes, c.Spec.Volumes)
	if same && reflect.DeepEqual(current.Spec.SecretFiles, c.Spec.SecretFiles) {
		return nil
	}
	deployments, err := v.deployments(ctx)
	if err != nil {
		return err
	}
	stored, err := v.volumes(ctx, c.Metadata.ID)
	if err != nil {
		return err
	}
	for _, d := range deployments {
		if d.Spec.Component != c.Metadata.ID {
			continue
		}
		err := resource.ValidateDeploymentVolumes(d.Spec.Overrides, c.Spec)
		if err == nil {
			err = resource.ValidateVolumeReplicas(d.Spec.Overrides, c.Spec)
		}
		if err != nil {
			return deployRefuse(http.StatusConflict, "conflict", "Deployment %s: %s; change its overrides first", readableName(ctx, d), validationText(err))
		}
		if same {
			continue
		}
		if err := checkStoredVolumes(stored, c.Spec, d.Spec.Overrides, owner(d.Metadata, resource.KindEnvironment)); err != nil {
			return deployRefuse(http.StatusUnprocessableEntity, "unprocessable", "Deployment %s: %v", readableName(ctx, d), err)
		}
	}
	return nil
}

// checkDeploymentVolumes checks d's overrides against its Component's
// volumes: the names and directories (400), at most one replica (422),
// and that a Volume already in the Environment keeps its size (422).
func checkDeploymentVolumes(ctx context.Context, v workloadView, d resource.Deployment, comp resource.Component, envID string, current *resource.Deployment) error {
	o := d.Spec.Overrides
	if err := resource.ValidateDeploymentVolumes(o, comp.Spec); err != nil {
		return err
	}
	if err := resource.ValidateVolumeReplicas(o, comp.Spec); err != nil {
		return deployRefuse(http.StatusUnprocessableEntity, "unprocessable", "%s", validationText(err))
	}
	if len(comp.Spec.Volumes) == 0 || (current != nil && slices.Equal(current.Spec.Overrides.Volumes, o.Volumes)) {
		return nil
	}
	stored, err := v.volumes(ctx, comp.Metadata.ID)
	if err != nil {
		return err
	}
	if err := checkStoredVolumes(stored, comp.Spec, o, envID); err != nil {
		return deployRefuse(http.StatusUnprocessableEntity, "unprocessable", "%v", err)
	}
	return nil
}

// checkStoredVolumes refuses a size or a kind of storage that differs from
// the Volume's already in envID, unless the storage can grow it.
func checkStoredVolumes(stored []resource.Volume, comp resource.ComponentSpec, o resource.DeploymentOverrides, envID string) error {
	for _, want := range resource.MergeVolumes(comp.Volumes, o.Volumes) {
		for _, have := range stored {
			if have.Spec.Environment != envID || have.Spec.Name != want.Name {
				continue
			}
			if is := have.Spec.Storage.Or(resource.StorageLocal); is != want.Storage.Or(resource.StorageLocal) {
				return fmt.Errorf("volume %s already exists in this Environment on %s storage, and data can't be moved between kinds of storage; keep it (overrides.volumes sets it for one Environment). To move it, back it up, delete the Volume, change the storage and restore the backup into the new one",
					want.Name, is)
			}
			if have.Spec.SizeBytes == want.SizeBytes {
				continue
			}
			if have.Status.Expandable && want.SizeBytes > have.Spec.SizeBytes {
				continue
			}
			why := "its storage can't be resized"
			if have.Status.Expandable {
				why = "it can only grow"
			}
			return fmt.Errorf("volume %s already exists in this Environment with %d bytes, and %s; keep that size (overrides.volumes sets it for one Environment), or delete the Volume and its data first",
				want.Name, have.Spec.SizeBytes, why)
		}
	}
	return nil
}

// volumeServerFields guards what only the server sets on a Volume (spec
// 032): which Component, Environment and name it's for, and for an app's
// Volume its size and its edges too, since a delete follows them.
func volumeServerFields(res, current *resource.Volume) error {
	if current == nil || !current.Spec.ForComponent() {
		if res.Spec.Component != "" || res.Spec.Environment != "" || res.Spec.Name != "" {
			return fmt.Errorf("%w: spec: component, environment and name are the server's; declare the volume on the Component instead", resource.ErrValidation)
		}
		return nil
	}
	if res.Spec != current.Spec {
		return fmt.Errorf("%w: spec: an app's volume is changed on its Component, or in the Deployment's overrides", resource.ErrValidation)
	}
	res.Metadata.OwnerRefs = current.Metadata.OwnerRefs
	res.Metadata.Relationships = current.Metadata.Relationships
	return nil
}

// validationText is err without the sentinel's prefix, for a refusal that
// has its own title.
func validationText(err error) string {
	if errors.Is(err, resource.ErrValidation) {
		return strings.TrimPrefix(err.Error(), resource.ErrValidation.Error()+": ")
	}
	return err.Error()
}
