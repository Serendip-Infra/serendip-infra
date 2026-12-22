package reconcile_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// fakeReleaseStore keeps a restore's releases in memory.
type fakeReleaseStore struct {
	backupAt time.Time
	rs       []resource.SavedRelease
	reads    int
}

func (s *fakeReleaseStore) RestoredReleases(context.Context) (time.Time, []resource.SavedRelease, error) {
	s.reads++
	out := make([]resource.SavedRelease, 0, len(s.rs))
	for _, r := range s.rs {
		r.Content = nil
		out = append(out, r)
	}
	return s.backupAt, out, nil
}

func (s *fakeReleaseStore) ReleasesToPut(_ context.Context, comp string) ([]resource.SavedRelease, error) {
	var out []resource.SavedRelease
	for _, r := range s.rs {
		if r.Component == comp {
			out = append(out, r)
		}
	}
	return out, nil
}

func (s *fakeReleaseStore) MarkReleasesPut(_ context.Context, comp string, _ time.Time) error {
	for i := range s.rs {
		if s.rs[i].Component == comp {
			s.rs[i].Put = true
		}
	}
	return nil
}

// keepingPlatform is fakeAppPlatform that keeps releases.
type keepingPlatform struct {
	fakeAppPlatform
	put    map[string][]string // by Component
	putErr error
}

func (k *keepingPlatform) SaveReleases(context.Context, []resource.Component) ([]resource.SavedRelease, error) {
	return nil, nil
}

func (k *keepingPlatform) PutReleases(_ context.Context, comp resource.Component, rs []resource.SavedRelease) error {
	if k.putErr != nil {
		return k.putErr
	}
	for _, r := range rs {
		k.put[comp.Metadata.ID] = append(k.put[comp.Metadata.ID], r.Name)
	}
	return nil
}

func savedOf(comp string, names ...string) []resource.SavedRelease {
	var out []resource.SavedRelease
	for _, n := range names {
		out = append(out, resource.SavedRelease{Component: comp, Name: n, Created: time.Now().UTC(), Content: json.RawMessage(`{}`)})
	}
	return out
}

// The Component puts its releases back once, after the resume, and its
// Deployment waits until it has.
func TestRestoredReleases_PutBeforeTheAppsRun(t *testing.T) {
	ctx := context.Background()
	s := newDeployStores(t)
	app, err := s.apps.Get(ctx, ownerOf(s.comp))
	if err != nil {
		t.Fatal(err)
	}
	app.Status.Conditions = []resource.Condition{{Type: "Ready", Status: resource.ConditionTrue, Reason: "x"}}
	if _, err := s.apps.Update(ctx, app); err != nil {
		t.Fatal(err)
	}
	saved := &fakeReleaseStore{backupAt: time.Now(), rs: append(savedOf(s.comp.Metadata.ID, "rel-1", "rel-2"), savedOf("other", "rel-9")...)}
	rr := reconcile.NewRestoredReleases(saved)
	platform := &keepingPlatform{fakeAppPlatform: fakeAppPlatform{comp: ensureResult{ready: true, reason: reconcile.ReasonDeployed}}, put: map[string][]string{}}
	cr := reconcile.NewComponentReconciler(s.components, s.apps, platform).UseRestoredReleases(rr)
	fake := &fakeDeployments{obs: reconcile.DeploymentObservation{Release: "rel-2", Ready: true, Reason: reconcile.ReasonDeployed}}
	dr := reconcile.NewDeploymentReconciler(s.deployments, s.envs, s.components, s.apps, fake).UseRestoredReleases(rr)
	d := s.deployment(t, s.env)
	dref := graph.ResourceRef{Kind: resource.KindDeployment, ID: d.Metadata.ID}
	cref := graph.ResourceRef{Kind: resource.KindComponent, ID: s.comp.Metadata.ID}

	// The restored Component still says Ready: the Deployment waits anyway.
	if err := dr.Reconcile(ctx, dref); err != nil && !isRequeue(err) {
		t.Fatal(err)
	}
	got, _ := s.deployments.Get(ctx, d.Metadata.ID)
	if c := readyOf(got.Status.Conditions, "Ready"); len(fake.ran) != 0 || c.Reason != reconcile.ReasonWaitingForComponent || !strings.Contains(c.Message, "releases are being put back") {
		t.Fatalf("before the put: ran %d times, Ready %+v", len(fake.ran), c)
	}

	// A failed put is said on the Component, which its apps wait for, and
	// nothing is marked.
	platform.putErr = errors.New("release rel-1 from the backup isn't one of component x's")
	if err := cr.Reconcile(ctx, cref); err != nil && !isRequeue(err) {
		t.Fatal(err)
	}
	comp, _ := s.components.Get(ctx, s.comp.Metadata.ID)
	if c := readyOf(comp.Status.Conditions, "Ready"); c.Status != resource.ConditionFalse || c.Reason != reconcile.ReasonEnsureFailed || !strings.Contains(c.Message, "rel-1") {
		t.Fatalf("after a failed put the Component's Ready = %+v", c)
	}
	if saved.rs[0].Put {
		t.Fatal("marked put after a failed put")
	}
	platform.putErr = nil
	for range 2 {
		if err := cr.Reconcile(ctx, cref); err != nil && !isRequeue(err) {
			t.Fatal(err)
		}
	}
	if got := platform.put[s.comp.Metadata.ID]; len(got) != 2 || got[0] != "rel-1" || got[1] != "rel-2" || len(platform.put) != 1 {
		t.Fatalf("put %v, want rel-1 and rel-2 once, of this Component only", platform.put)
	}
	if !saved.rs[0].Put || !saved.rs[1].Put || saved.rs[2].Put {
		t.Fatalf("marked %+v", saved.rs)
	}
	if err := dr.Reconcile(ctx, dref); err != nil && !isRequeue(err) {
		t.Fatal(err)
	}
	if len(fake.ran) != 1 {
		t.Fatalf("after the put: ran %d times, want once", len(fake.ran))
	}
	if saved.reads != 1 {
		t.Errorf("the store was read %d times, want once", saved.reads)
	}
}

// A pinned release that doesn't exist, which the backup didn't hold, says
// so and names it. One it held, another Component's, one of a Component
// made after the backup, or an install never restored, keeps the
// platform's own words. A backup of a format without releases holds none.
func TestRestoredReleases_PinnedReleaseNotInTheBackup(t *testing.T) {
	ctx := context.Background()
	backup := time.Now().Add(time.Hour)
	for name, c := range map[string]struct {
		backupAt   time.Time
		saved      []resource.SavedRelease
		missing    bool // the platform says it doesn't exist
		wantReason string
	}{
		"not in the backup":         {backup, savedOf("", "rel-1"), true, reconcile.ReasonReleaseNotRestored},
		"a backup with no releases": {backup, nil, true, reconcile.ReasonReleaseNotRestored},
		"in the backup":             {backup, savedOf("", "rel-old"), true, reconcile.ReasonUnsupported},
		"another Component's":       {backup, savedOf("", "rel-1"), false, reconcile.ReasonUnsupported},
		"made after the backup":     {time.Now().Add(-time.Hour), savedOf("", "rel-1"), true, reconcile.ReasonUnsupported},
		"never restored":            {time.Time{}, nil, true, reconcile.ReasonUnsupported},
	} {
		t.Run(name, func(t *testing.T) {
			s := newDeployStores(t)
			for i := range c.saved {
				c.saved[i].Component, c.saved[i].Put = s.comp.Metadata.ID, true
			}
			rr := reconcile.NewRestoredReleases(&fakeReleaseStore{backupAt: c.backupAt, rs: c.saved})
			fake := &fakeDeployments{obs: reconcile.DeploymentObservation{Reason: reconcile.ReasonUnsupported, ReleaseMissing: c.missing, Message: `release "rel-old" doesn't exist`}}
			dr := reconcile.NewDeploymentReconciler(s.deployments, s.envs, s.components, s.apps, fake).UseRestoredReleases(rr)
			d := s.deployment(t, s.env)
			d.Spec.Release = "rel-old"
			if _, err := s.deployments.Update(ctx, d); err != nil {
				t.Fatal(err)
			}
			if err := dr.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindDeployment, ID: d.Metadata.ID}); err != nil && !isRequeue(err) {
				t.Fatal(err)
			}
			got, _ := s.deployments.Get(ctx, d.Metadata.ID)
			cond := readyOf(got.Status.Conditions, "Ready")
			if cond.Reason != c.wantReason || !strings.Contains(cond.Message, `"rel-old"`) {
				t.Errorf("Ready %+v, want %s naming the release", cond, c.wantReason)
			}
		})
	}
}

func ownerOf(c resource.Component) string {
	for _, o := range c.Metadata.OwnerRefs {
		if o.Kind == resource.KindApplication {
			return o.ID
		}
	}
	return ""
}
