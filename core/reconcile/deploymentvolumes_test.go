package reconcile_test

import (
	"context"
	"errors"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// volumePlatform is a platform that mounts volumes.
type volumePlatform struct {
	fakeDeployments
	fakePlacer
	extras []reconcile.DeployExtras
}

func (p *volumePlatform) Deploy(ctx context.Context, app resource.Application, comp resource.Component, env resource.Environment, d resource.Deployment, x reconcile.DeployExtras) (reconcile.DeploymentObservation, error) {
	p.extras = append(p.extras, x)
	return p.fakeDeployments.Deploy(ctx, app, comp, env, d, x)
}

type volumesWorld struct {
	*deployStores
	volumes *sqlite.Store[resource.VolumeSpec, resource.VolumeStatus]
	p       *volumePlatform
	r       *reconcile.DeploymentReconciler
	d       resource.Deployment
}

func newVolumesWorld(t *testing.T) *volumesWorld {
	t.Helper()
	w := &volumesWorld{deployStores: newDeployStores(t), p: &volumePlatform{}}
	w.p.obs = reconcile.DeploymentObservation{Release: "r1", Ready: true, Reason: reconcile.ReasonDeployed}
	w.volumes = sqlite.NewStore[resource.VolumeSpec, resource.VolumeStatus](w.db, resource.KindVolume)
	w.r = reconcile.NewDeploymentReconciler(w.deployments, w.envs, w.components, w.apps, w.p).UseVolumes(w.volumes)
	w.declare(t, resource.ComponentVolume{Name: "data", MountPath: "/data", SizeBytes: 1 << 30})
	w.d = w.deployment(t, w.env)
	return w
}

func (w *volumesWorld) declare(t *testing.T, vs ...resource.ComponentVolume) {
	t.Helper()
	c, err := w.components.Get(context.Background(), w.comp.Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	c.Spec.Volumes = vs
	if w.comp, err = w.components.Update(context.Background(), c); err != nil {
		t.Fatal(err)
	}
}

func (w *volumesWorld) pass(t *testing.T, requeue bool) {
	t.Helper()
	checkRequeue(t, w.r.Reconcile(context.Background(), graph.ResourceRef{Kind: resource.KindDeployment, ID: w.d.Metadata.ID}), requeue)
}

func (w *volumesWorld) only(t *testing.T) resource.Volume {
	t.Helper()
	all, err := w.volumes.List(context.Background(), store.ListOptions{Kind: resource.KindVolume})
	if err != nil || len(all) != 1 {
		t.Fatalf("Volumes = %d, %v, want 1", len(all), err)
	}
	return all[0]
}

func (w *volumesWorld) setVolume(t *testing.T, change func(*resource.VolumeStatus)) {
	t.Helper()
	v := w.only(t)
	change(&v.Status)
	if _, err := w.volumes.Update(context.Background(), v); err != nil {
		t.Fatal(err)
	}
}

// cond is the Deployment's VolumesReady as "status reason", and Ready's reason.
func (w *volumesWorld) cond(t *testing.T) (volumes, ready string) {
	t.Helper()
	d, err := w.deployments.Get(context.Background(), w.d.Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range d.Status.Conditions {
		switch c.Type {
		case "VolumesReady":
			volumes = string(c.Status) + " " + c.Reason
		case "Ready":
			ready = c.Reason
		}
	}
	return volumes, ready
}

func TestDeploymentVolumes_FirstDeployMakesAttachesAndMounts(t *testing.T) {
	w := newVolumesWorld(t)
	w.pass(t, false) // nowhere to make the storage yet, so Deploy makes the place
	v := w.only(t)
	if v.Spec.Component != w.comp.Metadata.ID || v.Spec.Environment != w.env || v.Status.AttachedTo != w.d.Metadata.ID {
		t.Fatalf("Volume = %+v %+v", v.Spec, v.Status)
	}
	want := reconcile.PodVolume{Name: "data", Claim: reconcile.ClaimName(v.Metadata.ID, 0), MountPath: "/data"}
	if len(w.p.extras) != 1 || len(w.p.extras[0].Volumes) != 1 || w.p.extras[0].Volumes[0] != want {
		t.Fatalf("Deploy got %+v, want %+v", w.p.extras, want)
	}
	if vols, _ := w.cond(t); vols != "True Mounted" {
		t.Errorf("VolumesReady = %q", vols)
	}
	// A restore's claim is mounted instead.
	w.setVolume(t, func(s *resource.VolumeStatus) { s.Claim = "vol-restored-1" })
	w.pass(t, false)
	if got := w.p.extras[1].Volumes[0].Claim; got != "vol-restored-1" {
		t.Errorf("claim = %s, want the Volume's own", got)
	}
	// Nothing changed: nothing written.
	before, _ := w.deployments.Get(context.Background(), w.d.Metadata.ID)
	w.pass(t, false)
	if after, _ := w.deployments.Get(context.Background(), w.d.Metadata.ID); after.Metadata.ResourceVersion != before.Metadata.ResourceVersion {
		t.Error("a no-change pass wrote the Deployment")
	}
}

// A running app isn't stopped for a volume whose storage isn't there.
func TestDeploymentVolumes_HoldsUntilTheStorageIsMade(t *testing.T) {
	w := newVolumesWorld(t)
	w.p.place = "ns-dev"
	w.pass(t, true)
	if vols, ready := w.cond(t); len(w.p.extras) != 0 || vols != "False VolumesPending" || ready != "VolumesPending" {
		t.Errorf("deploys %d, VolumesReady %q, Ready %q", len(w.p.extras), vols, ready)
	}
	w.setVolume(t, func(s *resource.VolumeStatus) { s.Claim = "c-0" })
	w.pass(t, false)
	if len(w.p.extras) != 1 {
		t.Errorf("deploys = %d, want 1 once the claim exists", len(w.p.extras))
	}
	// Missing data isn't started over.
	w.setVolume(t, func(s *resource.VolumeStatus) {
		s.Conditions = []resource.Condition{{Type: "Bound", Status: resource.ConditionFalse, Reason: reconcile.ReasonDataMissing, Message: "gone"}}
	})
	w.pass(t, false)
	if vols, _ := w.cond(t); len(w.p.extras) != 1 || vols != "False DataMissing" {
		t.Errorf("deploys %d, VolumesReady %q", len(w.p.extras), vols)
	}
}

func TestDeploymentVolumes_DetachOnlyOnceNoPodHasIt(t *testing.T) {
	w := newVolumesWorld(t)
	w.pass(t, false)
	w.declare(t)
	w.released(t, true)
	w.pass(t, true)
	last := w.p.extras[len(w.p.extras)-1]
	claim := reconcile.ClaimName(w.only(t).Metadata.ID, 0)
	if len(last.Volumes) != 0 || len(last.DetachClaims) != 1 || last.DetachClaims[0] != claim {
		t.Errorf("Deploy got %+v", last)
	}
	if vols, _ := w.cond(t); vols != "False Detaching" || w.only(t).Status.AttachedTo != w.d.Metadata.ID {
		t.Errorf("VolumesReady %q, attached to %q: a pod still has it", vols, w.only(t).Status.AttachedTo)
	}
	w.p.obs.DetachedClaims = []string{claim}
	w.pass(t, false)
	if vols, _ := w.cond(t); vols != "" || w.only(t).Status.AttachedTo != "" {
		t.Errorf("VolumesReady %q, attached to %q, want neither", vols, w.only(t).Status.AttachedTo)
	}
	w.pass(t, false)
	if n := len(w.p.extras[len(w.p.extras)-1].DetachClaims); n != 0 {
		t.Errorf("still detaching %d", n)
	}
}

// A Deployment made again finds the first one's data.
func TestDeploymentVolumes_RedeployFindsTheData(t *testing.T) {
	w := newVolumesWorld(t)
	ctx := context.Background()
	w.pass(t, false)
	first := w.only(t)
	if _, err := w.db.ExecContext(ctx, `DELETE FROM resources WHERE id = ?`, w.d.Metadata.ID); err != nil {
		t.Fatal(err)
	}
	w.pass(t, false) // the deleted one lets go
	if got := w.only(t).Status.AttachedTo; got != "" {
		t.Errorf("attached to %q after its Deployment went", got)
	}
	// And one that never saw the delete doesn't block the next.
	w.setVolume(t, func(s *resource.VolumeStatus) { s.AttachedTo = "gone" })
	w.d = w.deployment(t, w.env)
	w.pass(t, false)
	if v := w.only(t); v.Metadata.ID != first.Metadata.ID || v.Status.AttachedTo != w.d.Metadata.ID {
		t.Errorf("Volume %s attached to %q, want %s and the new Deployment", v.Metadata.ID, v.Status.AttachedTo, first.Metadata.ID)
	}
}

func TestDeploymentVolumes_UnsupportedPlatform(t *testing.T) {
	w := newVolumesWorld(t)
	fake := &fakeDeployments{}
	w.r = reconcile.NewDeploymentReconciler(w.deployments, w.envs, w.components, w.apps, fake).UseVolumes(w.volumes)
	w.pass(t, false)
	if vols, _ := w.cond(t); len(fake.deployed) != 0 || vols != "False Unsupported" {
		t.Errorf("deploys %d, VolumesReady %q", len(fake.deployed), vols)
	}
}

func TestVolumeCleanup_ReleasesThePlaceOnceGone(t *testing.T) {
	f, p := &fakeClaims{}, &fakePlacer{}
	clean := reconcile.VolumeCleanup(f, p)
	ref := resource.ApprovalRef{Kind: resource.KindVolume, ID: "v1", LastSpec: []byte(`{"sizeBytes":1,"component":"c","environment":"e1","name":"data"}`)}
	if err := clean(context.Background(), ref); err == nil || len(p.released) != 0 {
		t.Errorf("storage still there: %v, released %v", err, p.released)
	}
	f.gone = true
	if err := clean(context.Background(), ref); err != nil || len(p.released) != 1 || p.released[0] != "e1" {
		t.Errorf("gone: %v, released %v", err, p.released)
	}
	p.err = errors.New("boom")
	if err := clean(context.Background(), ref); err == nil {
		t.Error("a failed release must be retried")
	}
}
