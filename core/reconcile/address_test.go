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
	got, pass, _ := addressedAs(t, app, env, project, ports, taken...)
	return got, pass
}

// addressedAs is addressed, and a way to change the Environment and the
// app's name.
func addressedAs(t *testing.T, app, env, project string, ports []resource.ComponentPort, taken ...string) ([]string, func(...resource.ComponentPort) []string, func(env, app string, production bool)) {
	t.Helper()
	ctx := context.Background()
	s := newDeployStores(t)
	book := sqlite.NewAppAddresses(s.db)
	for i, label := range taken {
		other := s.deployment(t, s.env)
		if ok, err := book.Take(ctx, other.Metadata.ID, "p", label, false); err != nil || !ok {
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
	r := reconcile.NewDeploymentReconciler(s.deployments, s.envs, s.components, s.apps, fake).UseAddresses(book, s.projects, func(label string) bool { return strings.HasPrefix(label, "env-0123456789-") })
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
			out = append(out, strings.Join(append([]string{at.Port + "=" + at.Label}, at.Former...), " "))
		}
		return out
	}
	rename := func(env, app string, production bool) {
		t.Helper()
		e.Metadata.Name, e.Spec.Production = env, production
		if e, err = s.envs.Update(ctx, e); err != nil {
			t.Fatal(err)
		}
		c.Metadata.Name = app
		if c, err = s.components.Update(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	return pass(), pass, rename
}

// Spec 040 T019: an address follows what it's named after, and the ones
// given out before keep working. Production isn't named in it.
func TestDeploymentReconciler_AnAddressFollowsARename(t *testing.T) {
	ports := []resource.ComponentPort{{Name: "http", Port: 80, Expose: true}, {Name: "admin", Port: 81, Expose: true}}
	_, pass, rename := addressedAs(t, "web", "development", "shop", ports, "live-web-shop")
	for _, step := range []struct {
		env, app   string
		production bool
		want       []string // a trailing * is letters of its own
	}{
		{"dev", "web", false, []string{"http=dev-web-shop development-web-shop", "admin=dev-web-admin-shop development-web-admin-shop"}},
		{"dev", "web", true, []string{"http=web-shop dev-web-shop development-web-shop", "admin=web-admin-shop dev-web-admin-shop development-web-admin-shop"}},
		{"dev", "site", true, []string{"http=site-shop web-shop dev-web-shop development-web-shop", "admin=site-admin-shop web-admin-shop dev-web-admin-shop development-web-admin-shop"}},
		{"dev", "web", false, []string{"http=dev-web-shop site-shop web-shop development-web-shop", "admin=dev-web-admin-shop site-admin-shop web-admin-shop development-web-admin-shop"}},
		{"live", "web", false, []string{"http=live-web-shop-*", "admin=live-web-admin-shop *"}},
	} {
		rename(step.env, step.app, step.production)
		got := pass()
		for i, want := range step.want {
			prefix, own := strings.CutSuffix(want, "*")
			if own && !strings.HasPrefix(got[i], prefix) || !own && got[i] != want {
				t.Errorf("after %+v address %d = %q", step, i, got[i])
			}
		}
		if again := pass(); !slices.Equal(again, got) {
			t.Errorf("the next pass gave %v, want the same %v", again, got)
		}
	}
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
		"environment, app, project":    {"web", "development", open, nil, []string{"http=development-web-shop"}},
		"named like its project":       {"shop", "development", open, nil, []string{"http=development-shop"}},
		"nothing open":                 {"web", "development", open[:1], nil, nil},
		"a second open port":           {"web", "development", append(slices.Clone(open), resource.ComponentPort{Name: "admin", Port: 81, Expose: true}), nil, []string{"http=development-web-shop", "admin=development-web-admin-shop"}},
		"both, named like its project": {"shop", "development", append(slices.Clone(open), resource.ComponentPort{Name: "admin", Port: 81, Expose: true}), nil, []string{"http=development-shop", "admin=development-shop-admin"}},
		"taken by another app":         {"web", "development", open, []string{"development-web-shop"}, []string{"http=development-web-shop-*"}},
		"characters DNS refuses":       {"My_Web.App", "Dev  1", open, nil, []string{"http=dev-1-my-web-app-shop"}},
		"never an xn-- name":           {"web", "xn--dev", open, nil, []string{"http=xn-dev-web-shop"}},
		"the platform's own form":      {"org", "env-0123456789", open, nil, []string{"http=app-env-0123456789-org-shop"}},
		"longer than a label":          {strings.Repeat("a", 60), "dev", open, nil, []string{"http=dev-" + strings.Repeat("a", 50) + "-*"}},
		"nothing left of the name":     {"_", "_", open, nil, []string{"http=app-shop"}},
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
		{nil, []string{"http=dev-web-shop"}},
		{[]resource.ComponentPort{port("web", true)}, []string{"web=dev-web-shop"}},
		{[]resource.ComponentPort{port("web", false)}, nil},
		{[]resource.ComponentPort{port("web", false), port("admin", true)}, []string{"admin=dev-web-admin-shop"}},
		{[]resource.ComponentPort{port("web", true), port("admin", true)}, []string{"web=dev-web-shop", "admin=dev-web-admin-shop"}},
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
