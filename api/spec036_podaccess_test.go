package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
)

// podAccess036 is a Secrets status reporter that also reports pod access.
type podAccess036 struct {
	encryption026
	restricted bool
	err        error
	asked      int
}

func (f *podAccess036) PodAccessRestricted(context.Context) (bool, error) {
	f.asked++
	return f.restricted, f.err
}

// TestSpec036SecretsStatusPodAccess: GET /v1/secrets/status says
// podAccessRestricted only when the provider's network policy is in place
// and the network layer is known to enforce policies (spec 036 plan
// decision 7); otherwise, and when either can't be read, false.
func TestSpec036SecretsStatusPodAccess(t *testing.T) {
	type status struct {
		Ready               bool   `json:"ready"`
		State               string `json:"encryptionAtRest"`
		PodAccessRestricted *bool  `json:"podAccessRestricted"`
	}
	get := func(t *testing.T, w *world026) status {
		t.Helper()
		var s status
		if err := json.Unmarshal(w.call(t, "tok-owner", http.MethodGet, "/v1/secrets/status", nil, http.StatusOK), &s); err != nil {
			t.Fatal(err)
		}
		if s.PodAccessRestricted == nil {
			t.Fatal("podAccessRestricted is missing from the answer")
		}
		return s
	}
	on := reconcile.EncryptionReport{State: reconcile.EncryptionAtRestOn, Reason: "EncryptionConfigured"}
	facts := reconcile.NetworkFacts{Plugin: "cilium", PolicyEnforcement: reconcile.PolicyEnforced}
	factsRead := true
	networking := api.WithNetworking(func() (reconcile.NetworkFacts, bool) { return facts, factsRead })

	// Without a Secrets capability, and with a provider that doesn't
	// report pod access: false.
	if s := get(t, newWorld026(t, networking)); *s.PodAccessRestricted {
		t.Errorf("without a Secrets capability: %+v", s)
	}
	if s := get(t, newWorld026(t, networking, api.WithSecretsStatus(&encryption026{rep: on}))); !s.Ready || *s.PodAccessRestricted {
		t.Errorf("a provider without the report: %+v", s)
	}

	f := &podAccess036{encryption026: encryption026{rep: on}, restricted: true}
	w := newWorld026(t, networking, api.WithSecretsStatus(f))
	if s := get(t, w); !s.Ready || s.State != "on" || !*s.PodAccessRestricted {
		t.Errorf("policy in place, enforced: %+v", s)
	}

	f.restricted = false
	if s := get(t, w); *s.PodAccessRestricted {
		t.Errorf("no policy (kindnet): %+v", s)
	}

	// The network layer not enforcing, unknown, or not read yet: the
	// provider isn't even asked.
	f.restricted = true
	for _, tc := range []struct {
		name string
		enf  reconcile.PolicyEnforcement
		read bool
	}{
		{"not enforced", reconcile.PolicyNotEnforced, true},
		{"enforcement unknown", reconcile.PolicyUnknown, true},
		{"facts not read yet", reconcile.PolicyEnforced, false},
	} {
		facts.PolicyEnforcement, factsRead = tc.enf, tc.read
		asked := f.asked
		if s := get(t, w); *s.PodAccessRestricted || f.asked != asked {
			t.Errorf("%s: %+v (provider asked %d times)", tc.name, s, f.asked-asked)
		}
	}
	facts.PolicyEnforcement, factsRead = reconcile.PolicyEnforced, true

	// The policy can't be read: false, and the capability stays ready.
	f.err = errors.New("get ciliumnetworkpolicies: 10.43.0.1:443 refused")
	if s := get(t, w); !s.Ready || *s.PodAccessRestricted {
		t.Errorf("policy unreadable: %+v", s)
	}
	f.err = nil

	// Not ready: false, and the provider isn't asked.
	f.encryption026.err = reconcile.ErrProviderNotReady
	asked := f.asked
	if s := get(t, w); s.Ready || *s.PodAccessRestricted || f.asked != asked {
		t.Errorf("not ready: %+v", s)
	}

	// Without the networking capability: false.
	f.encryption026.err = nil
	if s := get(t, newWorld026(t, api.WithSecretsStatus(f))); *s.PodAccessRestricted {
		t.Errorf("without networking facts: %+v", s)
	}
}
