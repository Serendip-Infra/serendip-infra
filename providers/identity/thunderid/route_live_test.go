package thunderid

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// TestEnsureRoute_Live applies sign-in's route to a real cluster, as
// serendipd's identity step does, reads it back and checks that an https
// issuer's route carries the HSTS filter; it logs the route's status, which
// may still be about the generation before. Run against a throwaway
// cluster with HTTPS on:
//
//	SERENDIP_IDENTITY_LIVE=https://identity.t034.test SERENDIP_KUBECONFIG=... go test ./providers/identity/thunderid -run Live -v
//
// then look for the header with curl. A serendipd still running an older
// build puts its own route back at its next re-ensure.
func TestEnsureRoute_Live(t *testing.T) {
	issuer := os.Getenv("SERENDIP_IDENTITY_LIVE")
	if issuer == "" {
		t.Skip("SERENDIP_IDENTITY_LIVE isn't set")
	}
	cfg, err := kubernetes.LoadConfig(os.Getenv("SERENDIP_KUBECONFIG"))
	if err != nil {
		t.Fatal(err)
	}
	client, err := kubernetes.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ep := reconcile.GatewayEndpoint{Name: "serendip-external", Namespace: "kgateway-system"}
	if err := EnsureRoute(t.Context(), client, ep, issuer); err != nil {
		t.Fatal(err)
	}
	route, err := client.Get(t.Context(), routePath)
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Rules []struct {
			Filters []routeFilter `json:"filters"`
		} `json:"rules"`
	}
	if err := json.Unmarshal(route.Spec, &spec); err != nil {
		t.Fatal(err)
	}
	if len(spec.Rules) != 1 {
		t.Fatalf("rules = %+v, want one", spec.Rules)
	}
	has := false
	for _, f := range spec.Rules[0].Filters {
		for _, h := range f.ResponseHeaderModifier.Set {
			has = has || (f.Type == "ResponseHeaderModifier" && h.Name == "Strict-Transport-Security")
		}
	}
	if want := strings.HasPrefix(issuer, "https://"); has != want {
		t.Errorf("the route sets HSTS: %v, want %v (filters %+v)", has, want, spec.Rules[0].Filters)
	}
	t.Logf("status (may predate this apply): %s", route.Status)
}
