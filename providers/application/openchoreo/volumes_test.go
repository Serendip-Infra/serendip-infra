package openchoreo

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

var testVolumes = []reconcile.PodVolume{{Name: "data", Claim: "vol-1-0", MountPath: "/data"}}

func livePath() string {
	return "/apis/apps/v1/namespaces/" + testDataPlaneNS + "/deployments/web-live"
}

func claimPath(name string) string {
	return "/api/v1/namespaces/" + testDataPlaneNS + "/persistentvolumeclaims/" + name
}

// volumeWorld is an app running in an Environment with a rolling update.
func volumeWorld(t *testing.T) (*fakeAPI, *Provider) {
	t.Helper()
	api := newFakeAPI().withComponentType().withDataPlaneNamespace()
	api.selectLists = true
	api.putLive("RollingUpdate", "")
	return api, NewProvider(newTestKubeClient(t, api.handler(t)), testGateway)
}

func podSpecWith(claim string) map[string]any {
	if claim == "" {
		return map[string]any{}
	}
	return map[string]any{"volumes": []any{map[string]any{"name": "vol-data", "persistentVolumeClaim": map[string]any{"claimName": claim}}}}
}

func workloadLabels() map[string]string {
	return map[string]string{labelOCComponent: componentName(testCompID), labelOCEnvironment: environmentObjectName(testEnvID)}
}

func (f *fakeAPI) putLive(strategy, claim string) {
	f.put(livePath(), kubernetes.Object{Metadata: kubernetes.ObjectMeta{Name: "web-live", Namespace: testDataPlaneNS, Labels: workloadLabels()},
		Spec: mustJSON(map[string]any{"strategy": map[string]any{"type": strategy}, "template": map[string]any{"spec": podSpecWith(claim)}})})
}

func (f *fakeAPI) strategy(t *testing.T) string {
	t.Helper()
	var s struct{ Strategy struct{ Type string } }
	if err := json.Unmarshal(f.objects[livePath()].Spec, &s); err != nil {
		t.Fatal(err)
	}
	return s.Strategy.Type
}

func deployVolumes(t *testing.T, p *Provider, x reconcile.DeployExtras) reconcile.DeploymentObservation {
	t.Helper()
	obs, err := p.Deploy(context.Background(), testApp(), testComp(webSpec), testEnv(), testDeployment(resource.DeploymentSpec{}), x)
	if err != nil {
		t.Fatal(err)
	}
	return obs
}

func TestDeploy_VolumesSwitchTheStrategyThenBind(t *testing.T) {
	api, p := volumeWorld(t)
	deployVolumes(t, p, reconcile.DeployExtras{Volumes: testVolumes})
	if got := api.strategy(t); got != "Recreate" {
		t.Errorf("strategy = %s, want Recreate", got)
	}
	// rollingUpdate goes with it, or the platform's apply is refused.
	if !strings.Contains(string(api.lastPatch), `"rollingUpdate":null`) {
		t.Errorf("patch = %s", api.lastPatch)
	}
	patch, bind := slices.Index(api.calls, "PATCH "+livePath()), slices.Index(api.calls, "APPLY "+bindingPath())
	if patch < 0 || bind < patch {
		t.Errorf("the binding (call %d) must follow the patch (call %d)", bind, patch)
	}
	got, _ := json.Marshal(bindingOf(t, api).ComponentTypeEnvironmentConfigs[volumesProperty])
	if want := `[{"claimName":"vol-1-0","mountPath":"/data","name":"data"}]`; string(got) != want {
		t.Errorf("binding's volumes = %s, want %s", got, want)
	}
	// Local storage is writable as it is, so the pod is as it was.
	if _, ok := bindingOf(t, api).ComponentTypeEnvironmentConfigs[volumeGroupProperty]; ok {
		t.Error("local storage set the volumes' group")
	}
	// Again: nothing to switch.
	n := api.count("PATCH")
	deployVolumes(t, p, reconcile.DeployExtras{Volumes: testVolumes})
	if api.count("PATCH") != n {
		t.Error("a second pass patched the workload again")
	}
}

// Storage that's a filesystem of its own is root's until the pod's group is
// given it, and a release from before that can't take it.
func TestDeploy_OwnFilesystemIsGivenToTheAppsGroup(t *testing.T) {
	api, p := volumeWorld(t)
	own := []reconcile.PodVolume{{Name: "data", Claim: "vol-1-0", MountPath: "/data", OwnFilesystem: true}}
	deployVolumes(t, p, reconcile.DeployExtras{Volumes: own})
	if got, _ := json.Marshal(bindingOf(t, api).ComponentTypeEnvironmentConfigs[volumeGroupProperty]); string(got) != "64032" {
		t.Errorf("group = %s", got)
	}
	old := kubernetes.Object{Spec: json.RawMessage(`{"componentType":{"spec":{"environmentConfigs":{"openAPIV3Schema":{"properties":{"serendipVolumes":{}}}}}}}`)}
	if !releaseTakesVolumes(old, testVolumes) || releaseTakesVolumes(old, own) {
		t.Error("a release from before the group takes local volumes only")
	}
}

// An app without volumes costs no extra read, and its binding is as before.
func TestDeploy_WithoutVolumesTouchesNothing(t *testing.T) {
	api, p := volumeWorld(t)
	deployVolumes(t, p, reconcile.DeployExtras{})
	if _, ok := bindingOf(t, api).ComponentTypeEnvironmentConfigs[volumesProperty]; ok {
		t.Error("the binding names the volumes property")
	}
	for _, c := range api.calls {
		if strings.Contains(c, "/apps/v1/") || strings.Contains(c, "/pods") || strings.Contains(c, "persistentvolumeclaims") {
			t.Errorf("unexpected call %s", c)
		}
	}
}

func TestDeploy_DetachWaitsForThePods(t *testing.T) {
	api, p := volumeWorld(t)
	detach := reconcile.DeployExtras{DetachClaims: []string{"vol-1-0"}}
	podPath := "/api/v1/namespaces/" + testDataPlaneNS + "/pods/web-live-x"
	api.putLive("Recreate", "vol-1-0")
	api.put(podPath, kubernetes.Object{Metadata: kubernetes.ObjectMeta{Name: "web-live-x", Namespace: testDataPlaneNS, Labels: workloadLabels()}, Spec: mustJSON(podSpecWith("vol-1-0"))})
	// The template still mounts it.
	if obs := deployVolumes(t, p, detach); len(obs.DetachedClaims) != 0 || api.strategy(t) != "Recreate" {
		t.Errorf("template still has it: detached %v, strategy %s", obs.DetachedClaims, api.strategy(t))
	}
	// The template doesn't, its old pod does.
	api.putLive("Recreate", "")
	if obs := deployVolumes(t, p, detach); len(obs.DetachedClaims) != 0 {
		t.Errorf("a pod still has it: detached %v", obs.DetachedClaims)
	}
	delete(api.objects, podPath)
	if obs := deployVolumes(t, p, detach); !slices.Equal(obs.DetachedClaims, []string{"vol-1-0"}) || api.strategy(t) != "RollingUpdate" {
		t.Errorf("no one has it: detached %v, strategy %s", obs.DetachedClaims, api.strategy(t))
	}
	// One of two removed: the app still has a volume, so it keeps Recreate.
	api.putLive("Recreate", "vol-2-0")
	obs := deployVolumes(t, p, reconcile.DeployExtras{Volumes: []reconcile.PodVolume{{Name: "b", Claim: "vol-2-0", MountPath: "/b"}}, DetachClaims: []string{"vol-1-0"}})
	if len(obs.DetachedClaims) != 1 || api.strategy(t) != "Recreate" {
		t.Errorf("one of two: detached %v, strategy %s", obs.DetachedClaims, api.strategy(t))
	}
}

func TestDeploy_VolumesNeedANewerRelease(t *testing.T) {
	api, p := volumeWorld(t)
	old := componentName(testCompID) + "-old"
	api.put(nsItem("componentreleases", old), kubernetes.Object{Metadata: kubernetes.ObjectMeta{Name: old},
		Spec: mustJSON(map[string]any{"owner": ownerRef{ComponentName: componentName(testCompID)}})})
	obs, err := p.Deploy(context.Background(), testApp(), testComp(webSpec), testEnv(), testDeployment(resource.DeploymentSpec{Release: old}), reconcile.DeployExtras{Volumes: testVolumes})
	if err != nil || obs.Reason != reconcile.ReasonNeedsNewRelease || obs.Message != releaseNeedsNewVolumesMessage {
		t.Errorf("Deploy = %+v, %v", obs, err)
	}
	if _, bound := api.objects[bindingPath()]; bound || api.strategy(t) != "RollingUpdate" {
		t.Error("a refused release changed the platform")
	}
}

// Undeploying the last app of an Application must not take its data.
func TestUndeploy_KeepsThePlaceWhileItHoldsAClaim(t *testing.T) {
	api, p := volumeWorld(t)
	ctx := context.Background()
	deployVolumes(t, p, reconcile.DeployExtras{Volumes: testVolumes})
	// The platform reports the namespace; the apply above kept it.
	api.put(claimPath("vol-1-0"), kubernetes.Object{Metadata: kubernetes.ObjectMeta{Name: "vol-1-0", Namespace: testDataPlaneNS}})
	prb := api.objects[prbPath()]

	// Claims that can't be read stop the undeploy: nothing is deleted.
	api.failPath = "/api/v1/namespaces/" + testDataPlaneNS + "/persistentvolumeclaims"
	if err := p.Undeploy(ctx, testDeployment(resource.DeploymentSpec{})); err == nil {
		t.Error("undeployed without knowing whether the namespace holds data")
	}
	api.failPath = ""
	if _, ok := api.objects[prbPath()]; !ok {
		t.Fatal("the place was deleted")
	}
	// In use, it isn't released.
	if err := p.ReleaseVolumePlaces(ctx, testEnvID); err != nil || api.objects[prbPath()].Metadata.Name != prb.Metadata.Name {
		t.Errorf("released a place in use: %v", err)
	}
	if err := p.Undeploy(ctx, testDeployment(resource.DeploymentSpec{})); err != nil {
		t.Fatal(err)
	}
	if _, ok := api.objects[bindingPath()]; ok {
		t.Error("still bound")
	}
	if _, ok := api.objects[prbPath()]; !ok {
		t.Fatal("the namespace's binding went, and the data with it")
	}
	if err := p.ReleaseVolumePlaces(ctx, testEnvID); err != nil {
		t.Fatal(err)
	}
	if _, ok := api.objects[prbPath()]; !ok {
		t.Fatal("released a place that holds a claim")
	}
	delete(api.objects, claimPath("vol-1-0"))
	if err := p.ReleaseVolumePlaces(ctx, "another-env"); err != nil || api.objects[prbPath()].Metadata.Name == "" {
		t.Errorf("another Environment's release took it: %v", err)
	}
	for range 2 {
		if err := p.ReleaseVolumePlaces(ctx, testEnvID); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := api.objects[prbPath()]; ok {
		t.Error("the empty place is still there")
	}
}
