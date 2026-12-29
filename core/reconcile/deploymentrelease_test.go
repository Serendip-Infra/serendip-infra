package reconcile_test

import (
	"context"
	"errors"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

type failingNumbers struct{ err error }

func (f failingNumbers) Number(context.Context, string, string) error { return f.err }

// Spec 035 T006: a release is numbered when it first runs, not when it's
// only being rolled out, and keeps its number when it comes back.
func TestDeploymentReconciler_NumbersReleasesThatRan(t *testing.T) {
	s := newDeployStores(t)
	ctx := context.Background()
	fake := &fakeDeployments{}
	numbers := sqlite.NewReleaseNumbers(s.db)
	r := reconcile.NewDeploymentReconciler(s.deployments, s.envs, s.components, s.apps, fake).NumberReleases(numbers)
	d := s.deployment(t, s.env)
	ref := graph.ResourceRef{Kind: resource.KindDeployment, ID: d.Metadata.ID}
	pass := func(release string, ready bool) resource.Deployment {
		t.Helper()
		fake.obs = reconcile.DeploymentObservation{Release: release, Ready: ready, Reason: reconcile.ReasonDeployed}
		if !ready {
			fake.obs.Reason = reconcile.ReasonProgressing
		}
		checkRequeue(t, r.Reconcile(ctx, ref), !ready)
		got, err := s.deployments.Get(ctx, d.Metadata.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	first := pass("r1", true)
	if first.Status.ReleasedAt == nil {
		t.Error("no releasedAt for the first release")
	}
	if again := pass("r1", true); again.Metadata.ResourceVersion != first.Metadata.ResourceVersion {
		t.Error("a pass with nothing new wrote the Deployment")
	}
	broken := pass("broken", false)
	if broken.Status.Release != "r1" || broken.Status.RollingOut != "broken" {
		t.Errorf("a failing rollout: release %q, rolling out %q; want r1 and broken", broken.Status.Release, broken.Status.RollingOut)
	}
	if unknown := pass("", false); unknown.Status.RollingOut != "broken" {
		t.Errorf("a pass that saw no release changed rollingOut to %q", unknown.Status.RollingOut)
	}
	if back := pass("r1", false); back.Status.RollingOut != "" {
		t.Errorf("rollingOut = %q while r1, the release that runs, isn't ready", back.Status.RollingOut)
	}
	second := pass("r2", true)
	if second.Status.RollingOut != "" {
		t.Errorf("rollingOut = %q once r2 runs", second.Status.RollingOut)
	}
	if second.Status.ReleasedAt == nil || second.Status.ReleasedAt.Before(*first.Status.ReleasedAt) {
		t.Errorf("releasedAt = %v after %v", second.Status.ReleasedAt, first.Status.ReleasedAt)
	}
	pass("r1", true) // a rollback
	got, err := numbers.Of(ctx, []string{d.Spec.Component})
	if err != nil {
		t.Fatal(err)
	}
	if n := got[d.Spec.Component]; len(n) != 2 || n["r1"] != 1 || n["r2"] != 2 {
		t.Errorf("numbers = %v, want r1: 1 and r2: 2", n)
	}
}

// A release that can't be numbered isn't recorded as running yet: the pass
// fails and is retried.
func TestDeploymentReconciler_RetriesWhenNumberingFails(t *testing.T) {
	s := newDeployStores(t)
	ctx := context.Background()
	fake := &fakeDeployments{obs: reconcile.DeploymentObservation{Release: "r1", Ready: true, Reason: reconcile.ReasonDeployed}}
	boom := errors.New("disk full")
	r := reconcile.NewDeploymentReconciler(s.deployments, s.envs, s.components, s.apps, fake).NumberReleases(failingNumbers{boom})
	d := s.deployment(t, s.env)
	if err := r.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindDeployment, ID: d.Metadata.ID}); !errors.Is(err, boom) {
		t.Errorf("Reconcile = %v, want the numbering's error", err)
	}
	if got, _ := s.deployments.Get(ctx, d.Metadata.ID); got.Status.Release != "" {
		t.Errorf("release %q recorded without its number", got.Status.Release)
	}
}
