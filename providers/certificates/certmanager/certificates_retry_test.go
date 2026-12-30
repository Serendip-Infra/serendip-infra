package certmanager

import (
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// The two failures a new staging cluster met at Let's Encrypt (spec 040
// T018), as cert-manager 1.21.2 wrote them.
const (
	accountNotSeen = `The certificate request has failed to complete and will be retried: Failed to wait for order resource "serendip-wildcard-1-2500079080" to become ready: order is in "errored" state: Failed to fetch authorization: 400 urn:ietf:params:acme:error:malformed: Unable to validate JWS :: No Key ID in JWS header`
	orderNotSeen   = `The certificate request has failed to complete and will be retried: Failed to wait for order resource "serendip-wildcard-1-2500079080" to become ready: order is in "errored" state: Failed to finalize Order: 403 urn:ietf:params:acme:error:orderNotReady: Order's status ("pending") is not acceptable for finalization`
)

// An ACME issue that failed because the CA hadn't caught up is asked for
// again at once, a few times; any other failure waits as cert-manager does.
func TestEnsureCertificateRetriesUnsettled(t *testing.T) {
	refused := fixture(t, "certificate-refused")["status"].(map[string]any)["conditions"].([]any)[1].(map[string]any)["message"].(string)
	for name, c := range map[string]struct {
		message    string
		attempts   float64
		generation float64 // the condition's; the Certificate's is 1
		internal   bool
		fail       int
		want       bool
	}{
		"the account wasn't seen yet":  {message: accountNotSeen, attempts: 1, generation: 1, want: true},
		"the challenge, our last try":  {message: orderNotSeen, attempts: 2, generation: 1, want: true},
		"failed too often":             {message: orderNotSeen, attempts: 3, generation: 1},
		"refused by policy":            {message: refused, attempts: 1, generation: 1},
		"about an older spec":          {message: accountNotSeen, attempts: 1, generation: 0},
		"not from ACME":                {message: accountNotSeen, attempts: 1, generation: 1, internal: true},
		"the write fails, still fine":  {message: accountNotSeen, attempts: 1, generation: 1, fail: 500},
		"cert-manager was there first": {message: accountNotSeen, attempts: 1, generation: 1, fail: 409},
	} {
		t.Run(name, func(t *testing.T) {
			p, api := newTestProvider(t)
			s, which := acmeSettings, reconcile.IssuerPlatform
			if c.internal {
				which = reconcile.IssuerInternalCA
			}
			if err := p.EnsureIssuer(ctx, reconcile.IssuerSpec{Source: resource.CertificateACME, ACME: &s}); err != nil {
				t.Fatal(err)
			}
			spec := reconcile.CertificateSpec{Name: resource.CertificateWildcard, DNSNames: []string{"*.lab.example.com"}, Issuer: which}
			if err := p.EnsureCertificate(ctx, spec); err != nil {
				t.Fatal(err)
			}
			path := certificatePath(spec.Name)
			obj, _ := api.get(path)
			ready := map[string]any{"type": "Ready", "status": "False", "reason": "DoesNotExist", "message": "m", "observedGeneration": 1.0, "lastTransitionTime": "2026-12-30T00:38:39Z"}
			obj["status"] = map[string]any{"failedIssuanceAttempts": c.attempts, "lastFailureTime": "2026-12-30T00:38:49Z", "conditions": []any{ready,
				map[string]any{"type": "Issuing", "status": "False", "reason": "Failed", "message": c.message, "observedGeneration": c.generation, "lastTransitionTime": "2026-12-30T00:38:49Z"}}}
			meta(obj)["resourceVersion"] = "42"
			api.put(path, obj)
			if c.fail != 0 {
				api.fail = map[string]int{"PATCH " + path + "/status": c.fail}
			}

			if err := p.EnsureCertificate(ctx, spec); err != nil {
				t.Fatalf("EnsureCertificate() = %v", err)
			}
			obj, _ = api.get(path)
			status := objectOf(t, obj)
			obs, err := p.Certificate(ctx, spec.Name)
			if err != nil {
				t.Fatal(err)
			}
			if obs.Issuing != c.want {
				t.Fatalf("issuing again = %v, want %v; status %s", obs.Issuing, c.want, status.Status)
			}
			if obs.ReadyReason != "DoesNotExist" || obs.FailedAttempts != int(c.attempts) {
				t.Errorf("the rest of the status changed: %s", status.Status)
			}
			// Asked for once: the next pass leaves it to cert-manager.
			asked := api.count("PATCH " + path + "/status")
			if err := p.EnsureCertificate(ctx, spec); err != nil {
				t.Fatal(err)
			}
			if again := api.count("PATCH " + path + "/status"); c.want && again != asked {
				t.Errorf("asked %d times while an issue runs", again)
			}
		})
	}
}
