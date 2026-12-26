package reconcile

import (
	"slices"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// What clients must update after a change of the HTTPS setting (spec 034
// criterion 12): the CA, the CLI's address, agents; nothing when nothing
// they use changed.
func TestClientUpdates(t *testing.T) {
	const fp = "b548fdb4"
	local := resource.HTTPSSpec{DomainSource: resource.DomainLocalhost}
	addr := resource.HTTPSSpec{DomainSource: resource.DomainAddressName, Domain: "192-0-2-10.sslip.io", CertificateSource: resource.CertificateInternalCA}
	own := resource.HTTPSSpec{DomainSource: resource.DomainOwn, Domain: "lab.example.com", CertificateSource: resource.CertificateInternalCA}
	acme := func(dir string) resource.HTTPSSpec {
		s := own
		s.CertificateSource, s.ACME = resource.CertificateACME, &resource.ACMESettings{Directory: dir}
		return s
	}
	staging, production := acme("https://staging.example/dir"), acme("https://production.example/dir")
	imported := own
	imported.CertificateSource = resource.CertificateImported

	tests := []struct {
		name          string
		before, after resource.HTTPSSpec
		// want are the clients named, in order; and words each action
		// must hold, by client.
		want  []string
		words map[string]string
	}{
		{name: "nothing on", before: local, after: local},
		{name: "the same setting (new credentials)", before: staging, after: staging},
		{name: "on, from localhost", before: local, after: addr,
			want: []string{ClientSignIn, ClientBrowsers, ClientCLI, ClientMCP, ClientApps, ClientAgents},
			words: map[string]string{ClientSignIn: "https://identity.192-0-2-10.sslip.io", ClientCLI: "serendip login --server https://192-0-2-10.sslip.io --ca-sha256 " + fp,
				ClientBrowsers: "trusts the internal CA (SHA-256 " + fp + ")", ClientAgents: "Nothing"}},
		{name: "an address name to an own domain, the same CA", before: addr, after: own,
			want: []string{ClientSignIn, ClientBrowsers, ClientCLI, ClientMCP, ClientApps, ClientAgents},
			words: map[string]string{ClientBrowsers: "keep trusting it", ClientCLI: "--server https://lab.example.com --ca-sha256 " + fp,
				ClientMCP: "https://lab.example.com/mcp", ClientApps: "https://{environment}-{organization}.lab.example.com"}},
		{name: "a domain given in another case isn't a move", before: own, after: func() resource.HTTPSSpec { s := own; s.Domain = "LAB.example.com"; return s }()},
		{name: "the same domain from ACME", before: own, after: production,
			want:  []string{ClientBrowsers, ClientCLI, ClientMCP, ClientAgents},
			words: map[string]string{ClientBrowsers: "public one that systems already trust", ClientCLI: "--reset-trust (a CA the machine doesn't trust already, such as a staging or test one, goes in its trust store first)"}},
		{name: "staging to production is another CA", before: staging, after: production,
			want: []string{ClientBrowsers, ClientCLI, ClientMCP, ClientAgents}},
		{name: "back to the internal CA pins it", before: imported, after: own,
			want:  []string{ClientBrowsers, ClientCLI, ClientMCP, ClientAgents},
			words: map[string]string{ClientCLI: "--reset-trust --ca-sha256 " + fp}},
		{name: "an uploaded certificate", before: own, after: imported,
			want: []string{ClientBrowsers, ClientCLI, ClientMCP, ClientAgents}, words: map[string]string{ClientBrowsers: "signed the uploaded certificate"}},
		{name: "off again", before: own, after: local,
			want:  []string{ClientSignIn, ClientBrowsers, ClientCLI, ClientMCP, ClientApps, ClientAgents},
			words: map[string]string{ClientBrowsers: "https://lab.example.com stops answering", ClientCLI: "http://localhost"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ClientUpdates(tt.before, tt.after, fp)
			var who []string
			for _, u := range got {
				who = append(who, u.Client)
				if u.Action == "" {
					t.Errorf("%s: no action", u.Client)
				}
				if w, ok := tt.words[u.Client]; ok && !strings.Contains(u.Action, w) {
					t.Errorf("%s: %q doesn't say %q", u.Client, u.Action, w)
				}
			}
			if !slices.Equal(who, tt.want) {
				t.Errorf("clients = %v, want %v", who, tt.want)
			}
		})
	}
	// No angle brackets, which JSON encoders escape (the CLI and MCP show
	// the raw answer).
	for _, tt := range tests {
		for _, u := range ClientUpdates(tt.before, tt.after, fp) {
			if strings.ContainsAny(u.Action, "<>&") {
				t.Errorf("%s: %s: %q has a character JSON escapes", tt.name, u.Client, u.Action)
			}
		}
	}
	// Without the CA's fingerprint, the CLI's line has no pin.
	for _, u := range ClientUpdates(local, own, "") {
		if strings.Contains(u.Action, "--ca-sha256") || strings.Contains(u.Action, "SHA-256 ") {
			t.Errorf("%s: %q names a fingerprint it doesn't have", u.Client, u.Action)
		}
	}
}
