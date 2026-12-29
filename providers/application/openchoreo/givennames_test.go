package openchoreo

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// givenNames names what's in own after it; the rest has no name.
type givenNames struct {
	own   map[string]string
	given map[string]string
	err   error
}

func (g *givenNames) Of(id string) string { return g.given[id] }

func (g *givenNames) Give(_ context.Context, id, _ string, longest int) error {
	if g.err != nil {
		return g.err
	}
	if own := g.own[id]; own != "" && g.given[id] == "" {
		g.given[id] = own
		if len(own) > longest {
			return errors.New(own + " is too long")
		}
	}
	return nil
}

// Spec 035 item 51: whatever comes first, everything made for an app
// carries its name, and a delete with only the ID finds it.
func TestGivenNames(t *testing.T) {
	ctx := context.Background()
	spec := exposedSpec
	spec.Dependencies = []resource.ComponentDependency{{Component: "called", Port: "http", Env: "CALLED"}}
	app, comp, env := testApp(), testComp(spec), testEnv()
	project := resource.Project{Metadata: resource.Metadata{ID: "proj-1", Name: "shop"},
		Spec: resource.ProjectSpec{Pipeline: resource.Pipeline{Paths: []resource.PromotionPath{{From: testEnvID, To: []string{"prod"}}}}}}
	names := &givenNames{given: map[string]string{}, own: map[string]string{
		testAppID: "shop-1111", testCompID: "web-2222", testEnvID: "test-3333", "prod": "production-4444", "called": "api-5555"}}
	api := newFakeAPI().withComponentType()
	p := NewProvider(newTestKubeClient(t, api.handler(t)), testGateway).UseNames(names)

	if _, err := p.EnsureComponent(ctx, app, comp); err != nil {
		t.Fatal(err)
	}
	if err := p.EnsurePipeline(ctx, project); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Deploy(ctx, app, comp, env, testDeployment(resource.DeploymentSpec{}), reconcile.DeployExtras{}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := p.EnsureApplication(ctx, app); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		nsItem("components", "web-2222"), nsItem("projects", "shop-1111"), nsItem("environments", "test-3333"),
		nsItem("releasebindings", "web-2222-test-3333"), nsItem("projectreleasebindings", "shop-1111-test-3333"),
	} {
		if _, ok := api.objects[path]; !ok {
			t.Errorf("nothing at %s", path)
		}
	}
	var all strings.Builder
	for path, obj := range api.objects {
		all.WriteString(path + string(obj.Spec) + "\n")
	}
	for _, old := range []string{projectName(testAppID), componentName(testCompID), environmentObjectName(testEnvID), environmentObjectName("prod"), componentName("called")} {
		if strings.Contains(all.String(), old) {
			t.Errorf("%s is still used", old)
		}
	}
	for _, name := range []string{"production-4444", "api-5555"} {
		if !strings.Contains(all.String(), name) {
			t.Errorf("%s isn't referred to", name)
		}
	}

	// The records are gone: only the IDs are left.
	names.own = nil
	if err := errors.Join(
		p.DeleteComponent(ctx, resource.Component{Metadata: resource.Metadata{ID: testCompID}}),
		p.DeleteApplication(ctx, resource.Application{Metadata: resource.Metadata{ID: testAppID}}),
		p.DeleteEnvironment(ctx, resource.Environment{Metadata: resource.Metadata{ID: testEnvID}}),
	); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{nsItem("components", "web-2222"), nsItem("projects", "shop-1111"), nsItem("environments", "test-3333")} {
		if _, ok := api.objects[path]; ok {
			t.Errorf("%s outlived its delete", path)
		}
	}
}

// An app from before names were given keeps its objects, also beside a new
// Environment.
func TestGivenNames_OldAppInNewEnvironment(t *testing.T) {
	names := &givenNames{given: map[string]string{}, own: map[string]string{testEnvID: "test-3333"}}
	api := newFakeAPI().withComponentType()
	p := NewProvider(newTestKubeClient(t, api.handler(t)), testGateway).UseNames(names)
	deploy(t, p, testDeployment(resource.DeploymentSpec{}))
	if _, ok := api.objects[nsItem("releasebindings", componentName(testCompID)+"-test-3333")]; !ok {
		t.Error("the old app's binding isn't named after its old name and the new Environment's")
	}
}

// A name that couldn't be kept stops the write: the object would get another
// name on the next pass.
func TestGivenNames_FailureWritesNothing(t *testing.T) {
	ctx := context.Background()
	failed := errors.New("disk full")
	api := newFakeAPI().withComponentType()
	p := NewProvider(newTestKubeClient(t, api.handler(t)), testGateway).UseNames(&givenNames{err: failed})
	project := resource.Project{Spec: resource.ProjectSpec{Pipeline: resource.Pipeline{Paths: []resource.PromotionPath{{From: testEnvID, To: []string{"prod"}}}}}}
	_, errComp := p.EnsureComponent(ctx, testApp(), testComp(webSpec))
	_, _, _, errApp := p.EnsureApplication(ctx, testApp())
	_, errDeploy := p.Deploy(ctx, testApp(), testComp(webSpec), testEnv(), testDeployment(resource.DeploymentSpec{}), reconcile.DeployExtras{})
	_, errRelease := p.CreateRelease(ctx, testComp(webSpec))
	_, errPlace := p.VolumePlace(ctx, testComp(webSpec), testEnv())
	for i, err := range []error{errComp, errApp, errDeploy, errRelease, errPlace, p.EnsureEnvironment(ctx, testEnv()), p.EnsurePipeline(ctx, project)} {
		if !errors.Is(err, failed) {
			t.Errorf("call %d = %v, want the failure", i, err)
		}
	}
	if api.writes != 0 {
		t.Errorf("%d writes", api.writes)
	}
}

func TestGivenNames_SamplerFindsThem(t *testing.T) {
	names := &givenNames{given: map[string]string{"c": "web-2222", "e": "test-3333"}}
	s := NewSampler(nil, nil, nil).UseNames(names)
	idx := s.names.holderIndex([]resource.Deployment{deployment("new", "c", "e"), deployment("old", "o", "e")})
	var got []string
	for _, k := range []holderKey{{"web-2222", "test-3333"}, {componentName("o"), "test-3333"}} {
		got = append(got, idx[k])
	}
	if !slices.Equal(got, []string{"new", "old"}) {
		t.Errorf("held by %v", got)
	}
}
