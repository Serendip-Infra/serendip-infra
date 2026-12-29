package reconcile_test

import (
	"context"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Spec 035 T041: an app that runs with nothing listening says so, and what
// its image says; what can't be told changes nothing.
func TestDeploymentReconciler_SaysWhenNothingAnswers(t *testing.T) {
	s := newDeployStores(t)
	ctx := context.Background()
	fake := &fakeDeployments{}
	r := reconcile.NewDeploymentReconciler(s.deployments, s.envs, s.components, s.apps, fake)
	id := s.deployment(t, s.env).Metadata.ID
	for _, step := range []struct {
		name  string
		obs   reconcile.DeploymentObservation
		image int32
		want  string
	}{
		{"not known yet", reconcile.DeploymentObservation{Ready: true}, 0, ""},
		{"nothing listens", reconcile.DeploymentObservation{Ready: true, AnswerKnown: true, SilentPort: 8080}, 0, "Nothing answers on port 8080."},
		{"the image says another", reconcile.DeploymentObservation{Ready: true, AnswerKnown: true, SilentPort: 8080}, 80, "Nothing answers on port 8080. The image says it listens on 80."},
		{"can't tell", reconcile.DeploymentObservation{Ready: true}, 80, "Nothing answers on port 8080. The image says it listens on 80."},
		{"it answers", reconcile.DeploymentObservation{Ready: true, AnswerKnown: true}, 80, ""},
		{"nothing listens again", reconcile.DeploymentObservation{Ready: true, AnswerKnown: true, SilentPort: 80}, 80, "Nothing answers on port 80."},
		{"another image's port", reconcile.DeploymentObservation{Ready: true, AnswerKnown: true, SilentPort: 8080, Image: "pinned"}, 80, "Nothing answers on port 8080."},
		{"another release, not known yet", reconcile.DeploymentObservation{Ready: true, Release: "r2"}, 80, ""},
		{"and nothing listens there either", reconcile.DeploymentObservation{Ready: true, Release: "r2", AnswerKnown: true, SilentPort: 80}, 80, "Nothing answers on port 80."},
		{"it doesn't run", reconcile.DeploymentObservation{}, 80, ""},
	} {
		c, err := s.components.Get(ctx, s.comp.Metadata.ID)
		if err != nil {
			t.Fatal(err)
		}
		c.Status.ImagePort = step.image
		if _, err = s.components.Update(ctx, c); err != nil {
			t.Fatal(err)
		}
		if step.obs.Release == "" {
			step.obs.Release = "r1"
		}
		step.obs.Reason = reconcile.ReasonDeployed
		fake.obs = step.obs
		if err := r.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindDeployment, ID: id}); err != nil {
			t.Fatal(err)
		}
		d, err := s.deployments.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, c := range d.Status.Conditions {
			if c.Type == "Answering" {
				got = c.Message
				if c.Status != resource.ConditionFalse {
					t.Errorf("%s: Answering is %s", step.name, c.Status)
				}
			}
		}
		if got != step.want {
			t.Errorf("%s: %q, want %q", step.name, got, step.want)
		}
	}
}
