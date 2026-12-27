package reconcile_test

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// addressed gives the names an app called app gets in an Environment
// called env, with the names in taken held by others already.
func addressed(t *testing.T, app, env, project string, ports []resource.ComponentPort, taken ...string) ([]string, func(...resource.ComponentPort) []string) {
	t.Helper()
	ctx := context.Background()
	s := newDeployStores(t)
	book := sqlite.NewAppAddresses(s.db)
	for i, label := range taken {
		other := s.deployment(t, s.env)
		if ok, err := book.Take(ctx, other.Metadata.ID, "p", label); err != nil || !ok {
			t.Fatalf("take %q (%d): %v, %v", label, i, ok, err)
		}
	}
	p, err := s.projects.Create(ctx, resource.Project{Metadata: resource.Metadata{Name: project}})
	if err != nil {
		t.Fatal(err)
	}
	e, err := s.envs.Create(ctx, resource.Environment{Metadata: resource.Metadata{Name: env, OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: p.Metadata.ID}}}})
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.apps.Create(ctx, resource.Application{Metadata: resource.Metadata{Name: "group", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: p.Metadata.ID}}}})
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.components.Create(ctx, resource.Component{Metadata: resource.Metadata{Name: app, OwnerRefs: []resource.OwnerRef{{Kind: resource.KindApplication, ID: a.Metadata.ID}}},
		Spec: resource.ComponentSpec{Image: "nginx", Ports: ports}})
	if err != nil {
		t.Fatal(err)
	}
	c.Status.Conditions = []resource.Condition{{Type: "Ready", Status: resource.ConditionTrue, Reason: "Released"}}
	if c, err = s.components.Update(ctx, c); err != nil {
		t.Fatal(err)
	}
	d, err := s.deployments.Create(ctx, resource.Deployment{Metadata: resource.Metadata{Name: "d", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindEnvironment, ID: e.Metadata.ID}}},
		Spec: resource.DeploymentSpec{Component: c.Metadata.ID}})
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeDeployments{obs: reconcile.DeploymentObservation{Release: "r1", Ready: true, Reason: reconcile.ReasonDeployed}}
	r := reconcile.NewDeploymentReconciler(s.deployments, s.envs, s.components, s.apps, fake).UseAddresses(book, s.projects)
	pass := func(change ...resource.ComponentPort) []string {
		t.Helper()
		if len(change) > 0 {
			c.Spec.Ports = change
			if c, err = s.components.Update(ctx, c); err != nil {
				t.Fatal(err)
			}
		}
		if err := r.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindDeployment, ID: d.Metadata.ID}); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, at := range fake.extras.Addresses {
			out = append(out, at.Port+"="+at.Label)
		}
		return out
	}
	return pass(), pass
}

// Spec 035 T040: a short name of the app's own, told apart from another's,
// always one DNS label, and never one of the platform's.
func TestDeploymentReconciler_GivesEachOpenPortAnAddress(t *testing.T) {
	open := []resource.ComponentPort{{Name: "metrics", Port: 9}, {Name: "http", Port: 80, Expose: true}}
	for name, tc := range map[string]struct {
		app, env string
		ports    []resource.ComponentPort
		taken    []string
		want     []string // a trailing * is letters of its own
	}{
		"the plain name":           {"web", "development", open, nil, []string{"http=web-development"}},
		"nothing open":             {"web", "development", open[:1], nil, nil},
		"a second open port":       {"web", "development", append(slices.Clone(open), resource.ComponentPort{Name: "admin", Port: 81, Expose: true}), nil, []string{"http=web-development", "admin=web-admin-development"}},
		"taken by another app":     {"web", "development", open, []string{"web-development"}, []string{"http=web-development-shop"}},
		"both taken":               {"web", "development", open, []string{"web-development", "web-development-shop"}, []string{"http=web-development-*"}},
		"characters DNS refuses":   {"My_Web.App", "Dev  1", open, nil, []string{"http=my-web-app-dev-1"}},
		"never an xn-- name":       {"xn--web", "dev", open, nil, []string{"http=xn-web-dev"}},
		"the platform's own form":  {"env-0123456789", "org", open, nil, []string{"http=app-env-0123456789-org"}},
		"longer than a label":      {strings.Repeat("a", 60), "development", open, nil, []string{"http=" + strings.Repeat("a", 54) + "-*"}},
		"nothing left of the name": {"_", "_", open, nil, []string{"http=app-1"}},
	} {
		t.Run(name, func(t *testing.T) {
			got, again := addressed(t, tc.app, tc.env, "shop", tc.ports, tc.taken...)
			if len(got) != len(tc.want) {
				t.Fatalf("addresses = %v, want %v", got, tc.want)
			}
			for i, want := range tc.want {
				prefix, own := strings.CutSuffix(want, "*")
				if own && !strings.HasPrefix(got[i], prefix) || !own && got[i] != want {
					t.Errorf("address %d = %q, want %q", i, got[i], want)
				}
				label := got[i][strings.Index(got[i], "=")+1:]
				if !regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])$`).MatchString(label) || label == "identity" {
					t.Errorf("%q isn't a DNS label apps may have", label)
				}
			}
			if next := again(); !slices.Equal(next, got) {
				t.Errorf("the next pass gave %v, want the same %v", next, got)
			}
		})
	}
}

// Links keep working when a port is renamed, closed for a while, or joined
// by another.
func TestDeploymentReconciler_AnAddressOutlivesItsPortsName(t *testing.T) {
	port := func(name string, open bool) resource.ComponentPort {
		return resource.ComponentPort{Name: name, Port: 80, Expose: open}
	}
	got, pass := addressed(t, "web", "dev", "shop", []resource.ComponentPort{port("http", true)})
	for _, step := range []struct {
		ports []resource.ComponentPort
		want  []string
	}{
		{nil, []string{"http=web-dev"}},
		{[]resource.ComponentPort{port("web", true)}, []string{"web=web-dev"}},
		{[]resource.ComponentPort{port("web", false)}, nil},
		{[]resource.ComponentPort{port("web", false), port("admin", true)}, []string{"admin=web-dev-shop"}},
		{[]resource.ComponentPort{port("web", true), port("admin", true)}, []string{"web=web-dev", "admin=web-dev-shop"}},
	} {
		if step.ports != nil {
			got = pass(step.ports...)
		}
		if !slices.Equal(got, step.want) {
			t.Errorf("with %+v the addresses are %v, want %v", step.ports, got, step.want)
		}
	}
}

type fakeBook struct {
	reconcile.AddressBook
	freed []string
}

func (f *fakeBook) Free(_ context.Context, id string) error {
	f.freed = append(f.freed, id)
	return nil
}

// A name is free only once what it led to has stopped.
func TestFreeAddresses_AfterTheUndeploy(t *testing.T) {
	book, fails := &fakeBook{}, errors.New("not yet")
	clean := reconcile.FreeAddresses(book, func(context.Context, resource.ApprovalRef) error { return fails })
	ref := resource.ApprovalRef{Kind: resource.KindDeployment, ID: "d1"}
	if err := clean(context.Background(), ref); !errors.Is(err, fails) || len(book.freed) != 0 {
		t.Errorf("a failed undeploy: %v, freed %v", err, book.freed)
	}
	fails = nil
	if err := clean(context.Background(), ref); err != nil || !slices.Equal(book.freed, []string{"d1"}) {
		t.Errorf("after the undeploy: %v, freed %v", err, book.freed)
	}
}

// An app that runs but isn't reached yet is looked at again soon.
func TestDeploymentReconciler_LooksAgainWhileAnAddressIsPending(t *testing.T) {
	s := newDeployStores(t)
	fake := &fakeDeployments{obs: reconcile.DeploymentObservation{Release: "r1", Ready: true, Reason: reconcile.ReasonDeployed, EndpointsPending: true}}
	r := reconcile.NewDeploymentReconciler(s.deployments, s.envs, s.components, s.apps, fake)
	ref := graph.ResourceRef{Kind: resource.KindDeployment, ID: s.deployment(t, s.env).Metadata.ID}
	checkRequeue(t, r.Reconcile(context.Background(), ref), true)
	fake.obs.EndpointsPending = false
	checkRequeue(t, r.Reconcile(context.Background(), ref), false)
}
