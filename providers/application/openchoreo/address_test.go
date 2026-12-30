package openchoreo

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

func gatewayAnswer(accepted string) json.RawMessage {
	return mustJSON(map[string]any{"parents": []any{map[string]any{
		"parentRef": map[string]any{"name": testGateway.Name, "namespace": testGateway.Namespace},
		"conditions": []any{
			map[string]any{"type": "Accepted", "status": accepted, "reason": "NotAllowedByListeners", "message": "no"},
			map[string]any{"type": "ResolvedRefs", "status": "True"},
		},
	}}})
}

func TestPlatformLabel(t *testing.T) {
	for label, want := range map[string]bool{"env-0123456789-org": true, "development-9025-openchoreo-control-plane": true, "development-web-shop": false, "whoami-test": false} {
		if PlatformLabel(label) != want {
			t.Errorf("PlatformLabel(%q) = %v", label, !want)
		}
	}
}

// Spec 035 T040: the app's own address is a route beside the platform's,
// at the root of a host of its own, reported once the gateway has it. Until
// then, or if it never does, the platform's address is.
func TestObserveReachability_OwnAddress(t *testing.T) {
	own := routesPath + "/" + addressRouteName(componentName(testCompID), "http")
	for name, tc := range map[string]struct {
		platform map[string]any // externalURLs
		answer   json.RawMessage
		wantURL  string
		wantWhy  string
	}{
		"plain HTTP keeps the port": {map[string]any{"http": map[string]any{"scheme": "http", "host": "env-1-org.localhost", "port": 30080, "path": "/cmp-x-http"}},
			gatewayAnswer("True"), "http://development-web-shop.localhost:30080/", ""},
		"HTTPS under the domain": {map[string]any{"https": map[string]any{"scheme": "https", "host": "env-1-org.apps.example.com", "port": 443, "path": "/cmp-x-http"}},
			gatewayAnswer("True"), "https://development-web-shop.apps.example.com/", ""},
		"not taken by the gateway yet": {nil, nil, testInvokeURL, "the address development-web-shop: route for port \"http\" not yet attached to the gateway"},
		"refused by the gateway":       {nil, gatewayAnswer("False"), testInvokeURL, "the address development-web-shop: route for port \"http\": NotAllowedByListeners: no"},
	} {
		t.Run(name, func(t *testing.T) {
			_, api := deployedExposed(t, routeOpt{externalURLs: tc.platform})
			route := &api.lists[routesPath][0]
			route.Metadata.UID = "uid-1"
			route.Spec = json.RawMessage(`{"parentRefs":[{"name":"serendip-external","namespace":"kgateway-system"}],"hostnames":["env-1-org.localhost"],
				"rules":[{"matches":[{"path":{"type":"PathPrefix","value":"/cmp-x-http"}}],"filters":[{"type":"URLRewrite"}],"backendRefs":[{"kind":"Service","name":"cmp-x","port":80}]}]}`)
			if tc.answer != nil {
				api.put(own, kubernetes.Object{Metadata: kubernetes.ObjectMeta{Name: "own"}, Status: tc.answer})
			}
			p := NewProvider(newTestKubeClient(t, api.handler(t)), testGateway)
			binding := api.objects[nsItem("releasebindings", releaseBindingName(testCompID))]
			at := []reconcile.AppAddress{{Port: "http", Label: "development-web-shop", Former: []string{"old-web-shop"}}}
			observe := func() reconcile.Reachability {
				t.Helper()
				reach, err := p.observeReachability(context.Background(), projectReleaseBindingName(testAppID), testComp(exposedSpec), binding, exposedPorts(exposedSpec), at)
				if err != nil {
					t.Fatal(err)
				}
				return reach
			}
			reach := observe()
			if !reach.Reachable || reach.Message != tc.wantWhy || reach.Unsettled != (tc.answer == nil) {
				t.Fatalf("reachability = %+v, want it reachable, saying %q", reach, tc.wantWhy)
			}
			if len(reach.Endpoints) != 1 || reach.Endpoints[0] != (resource.ComponentEndpointStatus{Name: "http", URL: tc.wantURL}) {
				t.Errorf("endpoints = %+v, want %s", reach.Endpoints, tc.wantURL)
			}
			applied := api.lastApply(t, own)
			var spec map[string]json.RawMessage
			if err := json.Unmarshal(applied.Spec, &spec); err != nil {
				t.Fatal(err)
			}
			if got := string(spec["rules"]); got != `[{"backendRefs":[{"kind":"Service","name":"cmp-x","port":80}]}]` {
				t.Errorf("rules = %s, want the platform's backend and no path", got)
			}
			if !strings.HasPrefix(string(spec["hostnames"]), `["development-web-shop.`) || !strings.Contains(string(spec["parentRefs"]), "serendip-external") {
				t.Errorf("spec = %s", applied.Spec)
			}
			if got := string(spec["hostnames"]); !strings.Contains(got, `"old-web-shop.`) {
				t.Errorf("hostnames = %s, want the earlier address too", got)
			}
			if o := applied.Metadata.OwnerReferences; len(o) != 1 || o[0].UID != "uid-1" || o[0].Kind != "HTTPRoute" || o[0].Name != "r1" {
				t.Errorf("owner = %+v, want the platform's route, so both go together", o)
			}
			for k := range applied.Metadata.Labels {
				if strings.HasPrefix(k, "openchoreo.dev/") {
					t.Errorf("label %s would make it look like the platform's own", k)
				}
			}
			writes := api.writes
			if observe(); api.writes != writes {
				t.Error("a second look wrote again")
			}
		})
	}
}
