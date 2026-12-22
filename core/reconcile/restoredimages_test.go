package reconcile_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// fakeImageStore keeps a resumed restore's Images in memory.
type fakeImageStore struct {
	images  []resource.RestoreImage
	reads   int
	saveErr error // the next save fails with it
}

func (s *fakeImageStore) RestoredImages(context.Context) ([]resource.RestoreImage, error) {
	s.reads++
	return slices.Clone(s.images), nil
}

func (s *fakeImageStore) SaveRestoredImage(_ context.Context, img resource.RestoreImage) error {
	if err := s.saveErr; err != nil {
		s.saveErr = nil
		return err
	}
	i := slices.IndexFunc(s.images, func(o resource.RestoreImage) bool { return o.Component == img.Component && o.Image == img.Image })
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
	if rb.Spec.Commit != commitA || !strings.HasPrefix(rb.Metadata.Name, "rebuild-after-restore-aaaaaaaaaaaa-") {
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

// A restore of a restored install carries the earlier restore's rebuild,
// Succeeded, for an image this registry may not have. It isn't taken for
// this restore's: the image is built again, and the apps wait for it.
func TestRestoredImages_EarlierRestoresRebuildIsNotTaken(t *testing.T) {
	f := newRestoredFixture(t, publicSource(), nil)
	old, err := f.builds.Create(f.ctx, resource.Build{
		Metadata: resource.Metadata{Name: "rebuild-after-restore-aaaaaaaaaaaa", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindComponent, ID: f.comp.Metadata.ID}}},
		Spec:     resource.BuildSpec{Commit: commitA},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.succeed(old.Metadata.ID, commitA, builtImage)
	f.mustReconcileBuild(old.Metadata.ID)
	// This restore resumed after it.
	time.Sleep(2 * time.Millisecond)
	f.images.images[0].Since = time.Now().UTC()
	time.Sleep(2 * time.Millisecond)
	f.mustReconcileComp()
	img := f.image()
	if img.State != resource.ImageRebuilding || img.Build == old.Metadata.ID || len(f.listBuilds()) != 3 {
		t.Fatalf("image %+v, %d builds; want Rebuilding with a new build", img, len(f.listBuilds()))
	}
	f.wantHeld(reconcile.ReasonRebuildingAfterRestore)
}

// A pass whose save was lost made the rebuild already: the next finds it,
// and makes no second.
func TestRestoredImages_LostSaveMakesNoSecondBuild(t *testing.T) {
	f := newRestoredFixture(t, publicSource(), nil)
	f.images.saveErr = errors.New("disk full")
	if err := f.reconcileComp(); err == nil {
		t.Fatal("a pass whose save failed answered nil")
	}
	bs := f.listBuilds()
	if img := f.image(); img.State != resource.ImageChecking || len(bs) != 2 {
		t.Fatalf("after the lost save: image %+v, %d builds", img, len(bs))
	}
	f.mustReconcileComp()
	if img := f.image(); img.State != resource.ImageRebuilding || len(f.listBuilds()) != 2 || f.build(img.Build).Metadata.Name != bs[1].Metadata.Name {
		t.Fatalf("the next pass: image %+v, %d builds; want the one made before", img, len(f.listBuilds()))
	}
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
	got, err := reconcile.PlanRestoredImages(ctx, at, s.components, s.deployments, builds, nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("with no Deployment: %+v, %v", got, err)
	}
	s.deployment(t, s.env)
	got, err = reconcile.PlanRestoredImages(ctx, at, s.components, s.deployments, builds, nil)
	want := resource.RestoreImage{Component: c.Metadata.ID, Image: builtImage, Commit: commitA, State: resource.ImageChecking, Since: at.UTC()}
	if err != nil || len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Fatalf("plan = %+v, %v; want %+v", got, err, want)
	}

	// Deployments pinned to releases (spec 038 T014a): an older image is
	// its own entry, at its own commit; a release of the current image
	// joins the current entry; one the backup doesn't hold is left out.
	oldImage := "localhost:5000/serendip/cmp-x:bbbbbbbbbbbb"
	releases := []resource.SavedRelease{{Component: c.Metadata.ID, Name: "rel-old", Image: oldImage}, {Component: c.Metadata.ID, Name: "rel-cur", Image: builtImage}}
	for _, rel := range []string{"rel-old", "rel-cur", "rel-gone", "rel-old"} {
		env, err := s.envs.Create(ctx, resource.Environment{Metadata: resource.Metadata{Name: "e-" + rel + id.New()[30:], OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: s.proj}}}})
		if err != nil {
			t.Fatal(err)
		}
		d := s.deployment(t, env.Metadata.ID)
		d.Spec.Release = rel
		if _, err := s.deployments.Update(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	got, err = reconcile.PlanRestoredImages(ctx, at, s.components, s.deployments, builds, releases)
	cur := want
	cur.Releases = []string{"rel-cur"}
	old := resource.RestoreImage{Component: c.Metadata.ID, Image: oldImage, Commit: commitB, State: resource.ImageChecking, Since: at.UTC(), Pinned: true, Releases: []string{"rel-old"}}
	if err != nil || len(got) != 2 || !reflect.DeepEqual(got[0], cur) || !reflect.DeepEqual(got[1], old) {
		t.Fatalf("plan with pinned releases = %+v, %v; want %+v and %+v", got, err, cur, old)
	}
}

// An older image that only a pinned Deployment runs is built again at its
// own commit (spec 038 T014a). Its Build never becomes the Component's own
// image, nor settles the Component's image, and only that Deployment waits
// for it.
func TestRestoredImages_PinnedOlderImage(t *testing.T) {
	f := newRestoredFixture(t, publicSource(), nil)
	const oldImage = "localhost:5000/serendip/cmp-x:bbbbbbbbbbbb"
	pinned := resource.RestoreImage{Component: f.comp.Metadata.ID, Image: oldImage, Commit: commitB, State: resource.ImageChecking,
		Since: f.image().Since, Pinned: true, Releases: []string{"rel-old"}}
	f.images.images = append(f.images.images, pinned)
	f.ri = reconcile.NewRestoredImages(f.images)
	f.cr = reconcile.NewComponentReconciler(f.s.components, f.s.apps, f.platform).WithBuilds(f.builds, f.checker, f.creds).UseRestoredImages(f.ri)
	reconcile.SetComponentClock(f.cr, func() time.Time { return f.now })
	ctx := context.Background()

	f.mustReconcileComp()
	cur, old := f.images.images[0], f.images.images[1]
	if cur.State != resource.ImageRebuilding || old.State != resource.ImageRebuilding || cur.Build == old.Build {
		t.Fatalf("images %+v / %+v; want each rebuilding by its own build", cur, old)
	}
	if b := f.build(old.Build); b.Spec.Commit != commitB {
		t.Fatalf("the older image's build is of %s, want %s", b.Spec.Commit, commitB)
	}
	for release, want := range map[string]bool{"": true, "rel-old": true, "rel-other": false} {
		if _, held, _ := f.ri.Held(ctx, f.comp.Metadata.ID, release); held != want {
			t.Errorf("a Deployment pinned to %q held = %v, want %v", release, held, want)
		}
	}

	// Builds run one at a time per Component: the Component's own ends
	// first, and settles its own image alone.
	time.Sleep(2 * time.Millisecond)
	f.succeed(cur.Build, commitA, builtImage)
	f.mustReconcileBuild(cur.Build)
	f.mustReconcileBuild(old.Build)
	f.mustReconcileComp()
	cur, old = f.images.images[0], f.images.images[1]
	if cur.State != resource.ImageRebuilt || old.State != resource.ImageRebuilding {
		t.Fatalf("after the Component's own build: %+v / %+v", cur, old)
	}
	f.wantRunning()
	if _, held, _ := f.ri.Held(ctx, f.comp.Metadata.ID, "rel-old"); !held {
		t.Error("the pinned Deployment doesn't wait for its image")
	}

	// Then the older image's, which ends later: it settles that image, and
	// the Component still runs its own, not the newer-built older one.
	time.Sleep(2 * time.Millisecond)
	f.now = f.now.Add(time.Minute)
	f.succeed(old.Build, commitB, oldImage)
	f.mustReconcileBuild(old.Build)
	f.mustReconcileComp()
	if old = f.images.images[1]; old.State != resource.ImageRebuilt {
		t.Fatalf("older image %+v", old)
	}
	if _, held, _ := f.ri.Held(ctx, f.comp.Metadata.ID, "rel-old"); held {
		t.Error("the pinned Deployment still waits for its rebuilt image")
	}
	f.wantRunning()
	// A restart reads which builds were the older image's from the store.
	f.ri = reconcile.NewRestoredImages(f.images)
	f.cr = reconcile.NewComponentReconciler(f.s.components, f.s.apps, f.platform).WithBuilds(f.builds, f.checker, f.creds).UseRestoredImages(f.ri)
	reconcile.SetComponentClock(f.cr, func() time.Time { return f.now })
	f.mustReconcileComp()
	f.wantRunning()
}

// While an older, pinned image is awaited, a Build that makes it is never
// the Component's own, even one the reconciler didn't start; the
// Component's own image's Builds stay (contract review of T014a).
func TestRestoredImages_OwnBuildsLeavesOutPinnedImages(t *testing.T) {
	const oldImage = "localhost:5000/serendip/cmp-x:bbbbbbbbbbbb"
	st := &fakeImageStore{images: []resource.RestoreImage{
		{Component: "c", Image: builtImage, State: resource.ImageRebuilding},
		{Component: "c", Image: oldImage, State: resource.ImageChecking, Pinned: true, Releases: []string{"rel-old"}},
	}}
	ri := reconcile.NewRestoredImages(st)
	mk := func(id, image string) resource.Build {
		return resource.Build{Metadata: resource.Metadata{ID: id}, Status: resource.BuildStatus{Phase: resource.BuildSucceeded, Image: image}}
	}
	own, err := ri.OwnBuilds(context.Background(), []resource.Build{mk("mine", builtImage), mk("users", oldImage), mk("running", "")})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, b := range own {
		ids = append(ids, b.Metadata.ID)
	}
	if !slices.Equal(ids, []string{"mine", "running"}) {
		t.Fatalf("own builds %v, want [mine running]", ids)
	}
}
