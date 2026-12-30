package openchoreo

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// What OpenChoreo 1.3.1 wrote after a restart, on the staging cluster (the
// first two, spec 040 T018) and on the L480 (bug #573).
const (
	gatewayNotListening = `Failed to apply resources to target plane: failed to apply resource deployment-web: proxy request failed: Patch "https://cluster-gateway.openchoreo-control-plane.svc.cluster.local:8444/api/proxy/x": dial tcp 10.43.148.110:8444: connect: connection refused`
	gatewayNotResolved  = `Failed to apply resources to target plane: failed to apply resource deployment-web: proxy request failed: Patch "https://cluster-gateway.openchoreo-control-plane.svc.cluster.local:8444/api/proxy/x": dial tcp: lookup cluster-gateway.openchoreo-control-plane.svc.cluster.local on 10.43.0.10:53: read udp 10.42.0.4:1->10.43.0.10:53: read: connection refused`
	noAgentYet          = `Failed to apply resources to target plane: failed to apply resource deployment-web: proxy request failed with status 502: no agents found for plane dataplane/default`
	webhookDown         = `Failed to apply resources to target plane: failed to apply resource deployment-web: proxy request failed with status 500: Internal error occurred: failed calling webhook "x": Post "https://x.svc:443/": dial tcp 10.43.0.9:443: connect: connection refused`
	refusedByCluster    = `Failed to apply resources to target plane: failed to apply resource deployment-web: Deployment.apps "web" is invalid: spec.template.spec.containers[0].image: Required value`
)

// An app whose cluster couldn't be reached is on its way, not failed, and
// OpenChoreo is asked to apply it now instead of in up to 17 minutes.
func TestDeploy_AppliesAgainWhenTheClusterWasUnreachable(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		reason, message string
		applied         string // the rendered release's ResourcesApplied, "" for none there
		fail            string // the method that fails on the rendered release
		want            string
		asks            int
	}{
		"the gateway didn't listen yet": {"ResourceApplyFailed", gatewayNotListening, "False", "", reconcile.ReasonProgressing, 1},
		"its name didn't resolve yet":   {"ResourceApplyFailed", gatewayNotResolved, "False", "", reconcile.ReasonProgressing, 1},
		"it had no agent yet":           {"ResourceApplyFailed", noAgentYet, "False", "", reconcile.ReasonProgressing, 1},
		"applied meanwhile":             {"ResourceApplyFailed", gatewayNotListening, "True", "", reconcile.ReasonProgressing, 0},
		"nothing rendered":              {"ResourceApplyFailed", gatewayNotListening, "", "", reconcile.ReasonProgressing, 0},
		"reading it fails":              {"ResourceApplyFailed", gatewayNotListening, "False", "GET", reconcile.ReasonProgressing, 0},
		"asking fails":                  {"ResourceApplyFailed", gatewayNotListening, "False", http.MethodPatch, reconcile.ReasonProgressing, 1},
		"a webhook of the cluster's":    {"ResourceApplyFailed", webhookDown, "False", "", reconcile.ReasonDeployFailed, 0},
		"the cluster refused it":        {"ResourceApplyFailed", refusedByCluster, "False", "", reconcile.ReasonDeployFailed, 0},
		"another failure":               {"RenderingFailed", "proxy request failed: connection refused", "False", "", reconcile.ReasonDeployFailed, 0},
	} {
		t.Run(name, func(t *testing.T) {
			api := newFakeAPI().withComponentType()
			p := NewProvider(newTestKubeClient(t, api.handler(t)), testGateway)
			deploy := func() reconcile.DeploymentObservation {
				t.Helper()
				obs, err := p.Deploy(ctx, testApp(), testComp(webSpec), testEnv(), testDeployment(resource.DeploymentSpec{}), reconcile.DeployExtras{})
				if err != nil {
					t.Fatal(err)
				}
				return obs
			}
			deploy()
			binding := api.objects[bindingPath()]
			binding.Status = mustJSON(map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "False", "reason": c.reason, "message": c.message, "observedGeneration": binding.Metadata.Generation}}})
			api.put(bindingPath(), binding)
			rendered := namespacedPath("renderedreleases") + "/" + binding.Metadata.Name
			if c.applied != "" {
				rr := binding
				rr.Kind, rr.Metadata.Annotations = "RenderedRelease", nil
				rr.Status = mustJSON(map[string]any{"conditions": []any{map[string]any{"type": "ResourcesApplied", "status": c.applied}}})
				api.put(rendered, rr)
			}
			if c.fail != "" {
				api.failPath, api.failMethod = rendered, c.fail
			}
			obs := deploy()
			if obs.Ready || obs.Reason != c.want {
				t.Errorf("= %v %q (%s), want not ready, %q", obs.Ready, obs.Reason, obs.Message, c.want)
			}
			if failed := c.want == reconcile.ReasonDeployFailed; (obs.Failure != "") != failed {
				t.Errorf("Failure = %q, want one only for a real failure", obs.Failure)
			}
			if n := api.count(http.MethodPatch + " " + rendered); n != c.asks {
				t.Errorf("asked %d times, want %d", n, c.asks)
			}
			if c.asks == 1 && c.fail == "" {
				if api.objects[rendered].Metadata.Annotations[annotationApplyAgain] == "" {
					t.Error("no annotation on the rendered release")
				}
				// Asked again within the minute: nothing more is written. A
				// pass that crosses into the next minute may ask once more.
				deploy()
				if n := api.count(http.MethodPatch + " " + rendered); n > 2 {
					t.Errorf("asked %d times in two passes", n)
				}
				// An outage that lasts is a failure, and is still retried.
				p.unreachable["dep-1"] = time.Now().Add(-unreachableLimit)
				if obs := deploy(); obs.Reason != reconcile.ReasonDeployFailed || obs.Failure != "DeployFailed" {
					t.Errorf("after %s = %q, failure %q", unreachableLimit, obs.Reason, obs.Failure)
				}
				// Reached again: the next outage has its own time.
				binding.Status = mustJSON(map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "False", "reason": "ReleaseSynced"}}})
				api.put(bindingPath(), binding)
				deploy()
				if len(p.unreachable) != 0 {
					t.Error("the outage is still counted after it ended")
				}
			}
		})
	}
}
