package reconcile_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

func TestValidateDNSProvider(t *testing.T) {
	providers := []reconcile.DNSProviderInfo{
		{Name: "tokenDNS", Title: "A token DNS", Tested: true, Fields: []reconcile.DNSField{
			{Name: "apiToken", Secret: true, Required: true},
			{Name: "zone"},
		}},
		{Name: "updateDNS", Title: "Dynamic updates", Fields: []reconcile.DNSField{
			{Name: "nameserver", Required: true},
			{Name: "tsigKeyName", Required: true},
			{Name: "tsigSecret", Secret: true, Required: true},
			{Name: "tsigAlgorithm"},
		}},
		{Name: "ambientDNS", Title: "Credentials from the machine"},
	}
	tests := []struct {
		name        string
		dns         resource.ACMEDNS
		credentials []string
		hasStored   bool
		want        string // "" passes
	}{
		{"token given", resource.ACMEDNS{Provider: "tokenDNS"}, []string{"apiToken"}, false, ""},
		{"token stored", resource.ACMEDNS{Provider: "tokenDNS", Settings: map[string]string{"zone": "example.com"}}, nil, true, ""},
		{"token missing", resource.ACMEDNS{Provider: "tokenDNS"}, nil, false, `needs "apiToken"`},
		{"token as a setting", resource.ACMEDNS{Provider: "tokenDNS", Settings: map[string]string{"apiToken": "x"}}, nil, true, "is a secret"},
		{"unknown setting", resource.ACMEDNS{Provider: "tokenDNS", Settings: map[string]string{"region": "x"}}, nil, true, `doesn't take "region"`},
		{"unknown credential", resource.ACMEDNS{Provider: "tokenDNS"}, []string{"apiToken", "apiKey"}, false, `no credential "apiKey"`},
		{"a setting as a credential", resource.ACMEDNS{Provider: "tokenDNS"}, []string{"apiToken", "zone"}, false, `no credential "zone"`},
		{"updates, all given", resource.ACMEDNS{Provider: "updateDNS", Settings: map[string]string{"nameserver": "10.0.0.53:53", "tsigKeyName": "k"}}, []string{"tsigSecret"}, false, ""},
		{"updates, no name server", resource.ACMEDNS{Provider: "updateDNS", Settings: map[string]string{"tsigKeyName": "k"}}, []string{"tsigSecret"}, false, `needs "nameserver"`},
		{"updates, empty name server", resource.ACMEDNS{Provider: "updateDNS", Settings: map[string]string{"nameserver": "", "tsigKeyName": "k"}}, []string{"tsigSecret"}, false, `needs "nameserver"`},
		{"nothing to give", resource.ACMEDNS{Provider: "ambientDNS"}, nil, false, ""},
		{"unknown provider", resource.ACMEDNS{Provider: "otherDNS"}, nil, false, `"otherDNS" isn't one of [tokenDNS updateDNS ambientDNS]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := reconcile.ValidateDNSProvider(providers, tt.dns, tt.credentials, tt.hasStored)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("ValidateDNSProvider = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, resource.ErrValidation) || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("ValidateDNSProvider = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestGatewayTLS_On(t *testing.T) {
	if (reconcile.GatewayTLS{}).On() {
		t.Error("the zero GatewayTLS is on")
	}
	if !(reconcile.GatewayTLS{Domain: "lab.example.com"}).On() {
		t.Error("a GatewayTLS with a domain is off")
	}
}
