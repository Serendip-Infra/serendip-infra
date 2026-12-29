package openchoreo

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

func stopTarget() (resource.Component, resource.Environment) {
	return resource.Component{Metadata: resource.Metadata{ID: testCompID, OwnerRefs: []resource.OwnerRef{{Kind: resource.KindApplication, ID: testAppID}}}},
		resource.Environment{Metadata: resource.Metadata{ID: testEnvID}}
}

func TestStopAndStartApp(t *testing.T) {
	api, p := volumeWorld(t)
	ctx := context.Background()
	comp, env := stopTarget()
	path := namespacedPath("releasebindings") + "/" + objectNames{}.deploymentBindingName(testCompID, testEnvID)
	api.put(path, kubernetes.Object{Metadata: kubernetes.ObjectMeta{Name: objectNames{}.deploymentBindingName(testCompID, testEnvID)},
		Spec: mustJSON(map[string]any{"releaseName": "r1", "componentTypeEnvironmentConfigs": map[string]any{"replicas": 1, "imagePullPolicy": "Always"}})})
	config := func() map[string]any {
		var s struct {
			Config map[string]any `json:"componentTypeEnvironmentConfigs"`
		}
		if err := json.Unmarshal(api.objects[path].Spec, &s); err != nil {
			t.Fatal(err)
		}
		return s.Config
	}
	if err := p.StopApp(ctx, comp, env); err != nil {
		t.Fatal(err)
	}
	if c := config(); c["replicas"] != float64(0) || c["imagePullPolicy"] != "Always" {
		t.Errorf("stopped: %v", c)
	}
	if err := p.StartApp(ctx, comp, env); err != nil {
		t.Fatal(err)
	}
	if c := config(); c["replicas"] != nil || c["imagePullPolicy"] != "Always" {
		t.Errorf("started: %v, want the type's own default back", c)
	}
	// One undeployed meanwhile has nothing to stop or start.
	delete(api.objects, path)
	if err := p.StartApp(ctx, comp, env); err != nil {
		t.Errorf("an app that's gone: %v", err)
	}
}

func TestAppState(t *testing.T) {
	comp, env := stopTarget()
	for name, tc := range map[string]struct {
		replicas, ready int
		observed        int64
		pod             bool
		want            reconcile.AppState
	}{
		"serving":                         {1, 1, 2, true, reconcile.AppState{Ready: true}},
		"starting":                        {1, 0, 2, true, reconcile.AppState{}},
		"a pod missing for a moment":      {1, 0, 2, false, reconcile.AppState{}},
		"scaled to 0, not yet acted on":   {0, 1, 1, false, reconcile.AppState{}},
		"scaled to 0, its pod stopping":   {0, 0, 2, true, reconcile.AppState{}},
		"scaled to 0, with no pod left":   {0, 0, 2, false, reconcile.AppState{Stopped: true}},
		"scaled to 0, an old ready count": {0, 1, 2, true, reconcile.AppState{}},
	} {
		t.Run(name, func(t *testing.T) {
			api, p := volumeWorld(t)
			api.put(livePath(), kubernetes.Object{Metadata: kubernetes.ObjectMeta{Name: "web-live", Namespace: testDataPlaneNS, Labels: workloadLabels(), Generation: 2},
				Spec: mustJSON(map[string]any{"replicas": tc.replicas}), Status: mustJSON(map[string]any{"observedGeneration": tc.observed, "readyReplicas": tc.ready})})
			if tc.pod {
				api.put("/api/v1/namespaces/"+testDataPlaneNS+"/pods/web-1", kubernetes.Object{Metadata: kubernetes.ObjectMeta{Name: "web-1", Namespace: testDataPlaneNS, Labels: workloadLabels()}})
			}
			got, err := p.AppState(context.Background(), comp, env)
			if err != nil || got != tc.want {
				t.Errorf("got %+v, %v, want %+v", got, err, tc.want)
			}
		})
	}
}
