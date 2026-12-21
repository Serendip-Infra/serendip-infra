package reconcile_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// fakeImageStore keeps a resumed restore's Images in memory.
type fakeImageStore struct {
	images []resource.RestoreImage
	reads  int
}

func (s *fakeImageStore) RestoredImages(context.Context) ([]resource.RestoreImage, error) {
	s.reads++
	return slices.Clone(s.images), nil
}

func (s *fakeImageStore) SaveRestoredImage(_ context.Context, img resource.RestoreImage) error {
	i := slices.IndexFunc(s.images, func(o resource.RestoreImage) bool { return o.Component == img.Component })
	if i < 0 {
		return store.ErrNotFound
	}
	s.images[i] = img
	return nil
}

// checkingBuilds is fakeBuilds that can say whether an image is there.
type checkingBuilds struct {
	*fakeBuilds
	present  map[string]bool
	checkErr error
	checked  []string
}

func (c *checkingBuilds) ImageExists(_ context.Context, image string) (bool, error) {
	c.checked = append(c.checked, image)
	return c.present[image], c.checkErr
}

const builtImage = "localhost:5000/serendip/cmp-x:aaaaaaaaaaaa"

// restoredFixture is a source Component whose build of commitA made
// builtImage, as a restored store has it, with the resume's Image to
// look for.
type restoredFixture struct {
	*buildFixture
	checker *checkingBuilds
	images  *fakeImageStore
	ri      *reconcile.RestoredImages
	first   resource.Build
}

func newRestoredFixture(t *testing.T, src resource.ComponentSource, img func(*resource.RestoreImage)) *restoredFixture {
	t.Helper()
	f := &restoredFixture{buildFixture: newBuildFixture(t, src)}
	f.checker = &checkingBuilds{fakeBuilds: f.provider, present: map[string]bool{}}
	f.first = f.firstBuild()
	f.succeed(f.first.Metadata.ID, commitA, builtImage)
	f.mustReconcileBuild(f.first.Metadata.ID)
	f.mustReconcileComp()
	if got := f.component().Status.Image; got != builtImage {
		t.Fatalf("before the restore the Component runs %q", got)
	}
	// The resume, after the first build.
	time.Sleep(2 * time.Millisecond)
	r := resource.RestoreImage{Component: f.comp.Metadata.ID, Image: builtImage, Commit: commitA, State: resource.ImageChecking, Since: time.Now().UTC()}
	if img != nil {
		img(&r)
	}
	time.Sleep(2 * time.Millisecond)
	f.images = &fakeImageStore{images: []resource.RestoreImage{r}}
	f.ri = reconcile.NewRestoredImages(f.images)
	f.cr = reconcile.NewComponentReconciler(f.s.components, f.s.apps, f.platform).WithBuilds(f.builds, f.checker, f.creds).UseRestoredImages(f.ri)
	reconcile.SetComponentClock(f.cr, func() time.Time { return f.now })
	return f
}

func (f *restoredFixture) image() resource.RestoreImage {
	return f.images.images[0]
}

func (f *restoredFixture) wantHeld(reason string) {
	f.t.Helper()
	c := f.component()
	built := readyOf(c.Status.Conditions, "Built")
	if c.Status.Image != "" || built.Status != resource.ConditionFalse || built.Reason != reason {
		f.t.Fatalf("Component: image %q, Built %+v; want no image and %s", c.Status.Image, built, reason)
	}
	if ready := readyOf(c.Status.Conditions, "Ready"); ready.Status == resource.ConditionTrue {
		f.t.Fatalf("Component Ready while its image is held: %+v", ready)
	}
}

func (f *restoredFixture) wantRunning() {
	f.t.Helper()
	c := f.component()
	if c.Status.Image != builtImage || readyOf(c.Status.Conditions, "Built").Status != resource.ConditionTrue {
		f.t.Fatalf("Component: image %q, Built %+v; want it running %s", c.Status.Image, readyOf(c.Status.Conditions, "Built"), builtImage)
	}
}

// An image that came back isn't built again.
func TestRestoredImages_PresentIsNotBuilt(t *testing.T) {
	f := newRestoredFixture(t, publicSource(), nil)
	f.checker.present[builtImage] = true
	f.mustReconcileComp()
	if img := f.image(); img.State != resource.ImagePresent || len(f.listBuilds()) != 1 {
		t.Fatalf("image %+v, %d builds; want Present and no new build", img, len(f.listBuilds()))
	}
	f.wantRunning()
	// Settled, it's never asked about again.
	f.mustReconcileComp()
	if len(f.checker.checked) != 1 {
		t.Errorf("asked the registry %d times, want once", len(f.checker.checked))
	}
}

// A gone image is built again at the same commit; the apps wait for it,
// then run the same image again.
func TestRestoredImages_GoneIsBuiltAgain(t *testing.T) {
	f := newRestoredFixture(t, publicSource(), nil)
	f.mustReconcileComp()
	img := f.image()
	bs := f.listBuilds()
	if img.State != resource.ImageRebuilding || len(bs) != 2 {
		t.Fatalf("image %+v, %d builds; want Rebuilding with a second build", img, len(bs))
	}
	rb := f.build(img.Build)
	if rb.Spec.Commit != commitA || rb.Metadata.Name != "rebuild-after-restore-aaaaaaaaaaaa" {
		t.Fatalf("the rebuild = %s at %q, want commit A", rb.Metadata.Name, rb.Spec.Commit)
	}
	f.wantHeld(reconcile.ReasonRebuildingAfterRestore)
	// Another pass, with the build still running, makes no other build.
	f.mustReconcileComp()
	if len(f.listBuilds()) != 2 {
		t.Fatalf("%d builds after another pass", len(f.listBuilds()))
	}
	f.mustReconcileBuild(rb.Metadata.ID)
	f.succeed(rb.Metadata.ID, commitA, builtImage)
	f.mustReconcileBuild(rb.Metadata.ID)
	f.mustReconcileComp()
	if img := f.image(); img.State != resource.ImageRebuilt {
		t.Fatalf("after the rebuild: %+v", img)
	}
	f.wantRunning()
}

// A rebuild that fails names the source and keeps the apps waiting,
// rather than run an image that isn't there; a build that succeeds later,
// whoever starts it, ends that.
func TestRestoredImages_FailedRebuildNamesTheSource(t *testing.T) {
	src := resource.ComponentSource{Repository: "https://git.example.com/org/web.git", Branch: "release"}
	f := newRestoredFixture(t, src, nil)
	f.mustReconcileComp()
	rb := f.image().Build
	f.provider.runs[rb] = reconcile.BuildObservation{Phase: resource.BuildFailed, Message: "repository not found"}
	f.mustReconcileBuild(rb)
	f.mustReconcileComp()
	img := f.image()
	if img.State != resource.ImageLost {
		t.Fatalf("after a failed rebuild: %+v", img)
	}
	f.wantHeld(reconcile.ReasonImageLost)
	msg := readyOf(f.component().Status.Conditions, "Built").Message
	for _, want := range []string{"git.example.com/org/web.git", "release", commitA, "repository not found", "start a new build"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the message %q doesn't name %q", msg, want)
		}
	}
	// Someone starts a new build of a later commit, and it succeeds.
	b := f.trigger(commitB)
	f.succeed(b.Metadata.ID, commitB, "localhost:5000/serendip/cmp-x:bbbbbbbbbbbb")
	f.mustReconcileBuild(b.Metadata.ID)
	f.mustReconcileComp()
	if img := f.image(); img.State != resource.ImageRebuilt {
		t.Fatalf("after a later build: %+v", img)
	}
	if c := f.component(); c.Status.Image != "localhost:5000/serendip/cmp-x:bbbbbbbbbbbb" {
		t.Errorf("runs %q, want the new build's image", c.Status.Image)
	}
}

// With no build of its image known, there's nothing to build again.
func TestRestoredImages_NoCommitIsLost(t *testing.T) {
	f := newRestoredFixture(t, publicSource(), func(img *resource.RestoreImage) { img.Commit = "" })
	f.mustReconcileComp()
	if img := f.image(); img.State != resource.ImageLost || img.Build != "" || len(f.listBuilds()) != 1 {
		t.Fatalf("image %+v, %d builds; want Lost and no build", img, len(f.listBuilds()))
	}
	f.wantHeld(reconcile.ReasonImageLost)
}

// While the registry can't be asked, the apps wait, and it's asked again.
func TestRestoredImages_RegistryUnreachableWaits(t *testing.T) {
	f := newRestoredFixture(t, publicSource(), nil)
	f.checker.checkErr = errors.New("registry starting")
	f.mustReconcileComp()
	if img := f.image(); img.State != resource.ImageChecking || len(f.listBuilds()) != 1 {
		t.Fatalf("image %+v; want still Checking, no build", img)
	}
	f.wantHeld(reconcile.ReasonCheckingImage)
	f.checker.checkErr = nil
	f.checker.present[builtImage] = true
	f.mustReconcileComp()
	f.wantRunning()
}

// A Deployment of a held Component isn't applied, even before the
// Component's reconciler has run since the resume; an install never
// restored reads the store once.
func TestDeploymentReconciler_WaitsForARestoredImage(t *testing.T) {
	s := newDeployStores(t)
	ctx := context.Background()
	src := publicSource()
	c := s.comp
	c.Spec.Image, c.Spec.Source = "", &src
	c.Status.Image = builtImage
	var err error
	if s.comp, err = s.components.Update(ctx, c); err != nil {
		t.Fatal(err)
	}
	images := &fakeImageStore{images: []resource.RestoreImage{{Component: c.Metadata.ID, Image: builtImage, Commit: commitA, State: resource.ImageRebuilding, Build: "b1"}}}
	fake := &fakeDeployments{obs: reconcile.DeploymentObservation{Release: "r1", Ready: true, Reason: reconcile.ReasonDeployed}}
	r := reconcile.NewDeploymentReconciler(s.deployments, s.envs, s.components, s.apps, fake).UseRestoredImages(reconcile.NewRestoredImages(images))
	d := s.deployment(t, s.env)
	ref := graph.ResourceRef{Kind: resource.KindDeployment, ID: d.Metadata.ID}
	if err := r.Reconcile(ctx, ref); err != nil && !isRequeue(err) {
		t.Fatal(err)
	}
	got, _ := s.deployments.Get(ctx, d.Metadata.ID)
	cond := readyOf(got.Status.Conditions, "Ready")
	if len(fake.ran) != 0 || cond.Reason != reconcile.ReasonWaitingForComponent || !strings.Contains(cond.Message, "b1") {
		t.Fatalf("held image: released %d times, Ready %+v", len(fake.ran), cond)
	}

	// Never restored: released, and the store read once only.
	none := &fakeImageStore{}
	r = reconcile.NewDeploymentReconciler(s.deployments, s.envs, s.components, s.apps, fake).UseRestoredImages(reconcile.NewRestoredImages(none))
	for range 2 {
		if err := r.Reconcile(ctx, ref); err != nil && !isRequeue(err) {
			t.Fatal(err)
		}
	}
	if len(fake.ran) != 2 || none.reads != 1 {
		t.Errorf("never restored: released %d times, store read %d times", len(fake.ran), none.reads)
	}
}

// The resume lists each source Component that runs, with the commit that
// made its image.
func TestPlanRestoredImages(t *testing.T) {
	s := newDeployStores(t)
	ctx := context.Background()
	builds := sqlite.NewStore[resource.BuildSpec, resource.BuildStatus](s.db, resource.KindBuild)
	src := publicSource()
	c := s.comp
	c.Spec.Image, c.Spec.Source = "", &src
	c.Status.Image = builtImage
	var err error
	if s.comp, err = s.components.Update(ctx, c); err != nil {
		t.Fatal(err)
	}
	owned := []resource.OwnerRef{{Kind: resource.KindComponent, ID: c.Metadata.ID}}
	for _, b := range []struct{ commit, image string }{{commitB, "localhost:5000/serendip/cmp-x:bbbbbbbbbbbb"}, {commitA, builtImage}} {
		made, err := builds.Create(ctx, resource.Build{Metadata: resource.Metadata{Name: "b", OwnerRefs: owned}})
		if err != nil {
			t.Fatal(err)
		}
		made.Status = resource.BuildStatus{Phase: resource.BuildSucceeded, Commit: b.commit, Image: b.image, FinishedAt: time.Now()}
		if _, err := builds.Update(ctx, made); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Now()
	got, err := reconcile.PlanRestoredImages(ctx, at, s.components, s.deployments, builds)
	if err != nil || len(got) != 0 {
		t.Fatalf("with no Deployment: %+v, %v", got, err)
	}
	s.deployment(t, s.env)
	got, err = reconcile.PlanRestoredImages(ctx, at, s.components, s.deployments, builds)
	want := resource.RestoreImage{Component: c.Metadata.ID, Image: builtImage, Commit: commitA, State: resource.ImageChecking, Since: at.UTC()}
	if err != nil || len(got) != 1 || got[0] != want {
		t.Fatalf("plan = %+v, %v; want %+v", got, err, want)
	}
}
