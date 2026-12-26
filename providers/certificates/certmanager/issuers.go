package certmanager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// dnsField is a DNS provider's setting or credential, and where it goes in
// cert-manager's solver.
type dnsField struct {
	reconcile.DNSField
	// key is the solver's field: the setting's own name, or the secret's
	// reference (…SecretRef). An optional credential's reference is
	// rendered only when the setting it goes with (DNSField.With) is set.
	key string
}

// dnsProvider is one of cert-manager's built-in DNS-01 solvers. name is
// the solver's key in the Issuer (cert-manager 1.21.2's CRD, T007).
type dnsProvider struct {
	name, title string
	tested      bool
	fields      []dnsField
}

func setting(name, description string, required bool) dnsField {
	return dnsField{DNSField: reconcile.DNSField{Name: name, Required: required, Description: description}, key: name}
}

func credential(name, key, description string, required bool) dnsField {
	return dnsField{DNSField: reconcile.DNSField{Name: name, Secret: true, Required: required, Description: description}, key: key}
}

// dnsProviders are cert-manager 1.21.2's built-in DNS-01 solvers (plan
// decision 2), without webhooks. Cloudflare is tested live (T019) and
// RFC2136 on the kind test bed (T003, T018); the others are supported by
// cert-manager, not tested here.
var dnsProviders = []dnsProvider{
	{name: "cloudflare", title: "Cloudflare", tested: true, fields: []dnsField{
		credential("apiToken", "apiTokenSecretRef", "An API token with Zone - DNS - Edit and Zone - Zone - Read on the zone that holds the domain, and no other zone", true),
	}},
	{name: "route53", title: "Amazon Route 53", fields: []dnsField{
		setting("region", "The AWS region, such as us-east-1", false),
		setting("hostedZoneID", "The hosted zone's ID; found from the domain when empty", false),
		setting("role", "An IAM role's ARN to assume, if the keys are for another account", false),
		credential("accessKeyID", "accessKeyIDSecretRef", "An access key ID allowed to change records in the hosted zone", true),
		credential("secretAccessKey", "secretAccessKeySecretRef", "The access key's secret", true),
	}},
	{name: "cloudDNS", title: "Google Cloud DNS", fields: []dnsField{
		setting("project", "The Google Cloud project that holds the zone", true),
		setting("hostedZoneName", "The managed zone's name; found from the domain when empty", false),
		credential("serviceAccountKey", "serviceAccountSecretRef", "A service account's JSON key with the DNS Administrator role", true),
	}},
	{name: "azureDNS", title: "Azure DNS", fields: []dnsField{
		setting("subscriptionID", "The subscription that holds the zone", true),
		setting("resourceGroupName", "The zone's resource group", true),
		setting("tenantID", "The service principal's tenant", true),
		setting("clientID", "The service principal's application (client) ID", true),
		setting("hostedZoneName", "The zone's name; found from the domain when empty", false),
		setting("environment", "AzurePublicCloud (the default), AzureChinaCloud, AzureGermanCloud or AzureUSGovernmentCloud", false),
		credential("clientSecret", "clientSecretSecretRef", "The service principal's client secret, with DNS Zone Contributor on the zone", true),
	}},
	{name: "digitalocean", title: "DigitalOcean", fields: []dnsField{
		credential("token", "tokenSecretRef", "A personal access token with write access to the domain", true),
	}},
	{name: "akamai", title: "Akamai Edge DNS", fields: []dnsField{
		setting("serviceConsumerDomain", "The API client's host, such as akab-….luna.akamaiapis.net", true),
		credential("clientToken", "clientTokenSecretRef", "The API client's client token", true),
		credential("clientSecret", "clientSecretSecretRef", "The API client's client secret", true),
		credential("accessToken", "accessTokenSecretRef", "The API client's access token", true),
	}},
	{name: "rfc2136", title: "RFC 2136 (BIND and other DNS servers)", tested: true, fields: []dnsField{
		setting("nameserver", "The primary DNS server's address and port, such as 192.0.2.53:53", true),
		setting("tsigKeyName", "The TSIG key's name, when updates are signed", false),
		setting("tsigAlgorithm", "The TSIG algorithm, such as HMACSHA256", false),
		setting("protocol", "TCP or UDP (the default)", false),
		{DNSField: reconcile.DNSField{Name: "tsigSecret", Secret: true, With: "tsigKeyName", Description: "The TSIG key's secret, base64, as in the server's key file"},
			key: "tsigSecretSecretRef"},
	}},
	{name: "acmeDNS", title: "ACME-DNS", fields: []dnsField{
		setting("host", "The ACME-DNS server's URL", true),
		credential("account", "accountSecretRef", "The JSON with the accounts registered for the domain", true),
	}},
}

// DNSProviders lists the DNS providers the ACME source can write challenge
// records through. The answer is the caller's to keep.
func (p *Provider) DNSProviders() []reconcile.DNSProviderInfo {
	out := make([]reconcile.DNSProviderInfo, len(dnsProviders))
	for i, d := range dnsProviders {
		fields := make([]reconcile.DNSField, len(d.fields))
		for j, f := range d.fields {
			fields[j] = f.DNSField
		}
		out[i] = reconcile.DNSProviderInfo{Name: d.name, Title: d.title, Tested: d.tested, Fields: fields}
	}
	return out
}

func findDNSProvider(name string) (dnsProvider, bool) {
	i := slices.IndexFunc(dnsProviders, func(d dnsProvider) bool { return d.name == name })
	if i < 0 {
		return dnsProvider{}, false
	}
	return dnsProviders[i], true
}

// solver is the Issuer's dns01 solver for dns: the settings as they are,
// each credential as a reference into dns.CredentialsSecret, under the
// credential's own name.
func solver(dns resource.ACMEDNS) (map[string]any, error) {
	d, ok := findDNSProvider(dns.Provider)
	if !ok {
		return nil, fmt.Errorf("%w: acme.dns.provider: %q isn't offered", resource.ErrValidation, dns.Provider)
	}
	block := map[string]any{}
	for _, f := range d.fields {
		switch {
		case !f.Secret:
			if v := dns.Settings[f.Name]; v != "" {
				block[f.key] = v
			}
		case f.Needed(dns.Settings):
			if dns.CredentialsSecret == "" {
				return nil, fmt.Errorf("%w: acme.dns: %s needs its credentials Secret for %q", resource.ErrValidation, d.name, f.Name)
			}
			block[f.key] = map[string]string{"name": dns.CredentialsSecret, "key": f.Name}
		}
	}
	return map[string]any{"dns01": map[string]any{d.name: block}}, nil
}

// acmeIssuer is the ACME source's Issuer, named name.
func (p *Provider) acmeIssuer(name string, a resource.ACMESettings) (kubernetes.Object, error) {
	s, err := solver(a.DNS)
	if err != nil {
		return kubernetes.Object{}, err
	}
	acme := map[string]any{
		"server":              a.Directory,
		"privateKeySecretRef": map[string]string{"name": ACMEAccountSecret},
		"solvers":             []any{s},
	}
	if a.Email != "" {
		acme["email"] = a.Email
	}
	if len(p.acmeCA) > 0 {
		acme["caBundle"] = p.acmeCA // base64 in JSON, as the CRD wants
	}
	spec, err := json.Marshal(map[string]any{"acme": acme})
	if err != nil {
		return kubernetes.Object{}, fmt.Errorf("cert-manager: marshal Issuer %s: %w", name, err)
	}
	return kubernetes.Object{
		APIVersion: certManagerAPI,
		Kind:       "Issuer",
		Metadata: kubernetes.ObjectMeta{Name: name, Namespace: Namespace,
			Labels: map[string]string{managedBy: kubernetes.FieldManager}},
		Spec: spec,
	}, nil
}

// EnsureIssuer makes the issuer for spec's source current:
//   - internalCA: the Secrets capability's CA Issuer must be Ready. It's
//     read, never written.
//   - acme: the Issuer ACMEIssuer(directory), applied. Once cert-manager
//     has looked at this generation, a Ready=False (the directory
//     unreachable, the account refused) is an error with cert-manager's
//     reason.
//   - imported, or none (localhost): no issuer.
//
// Every other ACME Issuer Serendip made (another directory's, or any for
// another source) is removed; the account key stays (ACMEAccountSecret).
// Until EnsureIssuer succeeds, the platform's issuer is unknown, so a
// certificate can't be pointed at the issuer of a source being left.
func (p *Provider) EnsureIssuer(ctx context.Context, spec reconcile.IssuerSpec) error {
	p.mu.Lock()
	p.issuerKnown = false
	p.mu.Unlock()
	var issuer string
	switch spec.Source {
	case resource.CertificateACME:
		if spec.ACME == nil {
			return fmt.Errorf("%w: the acme source needs its settings", resource.ErrValidation)
		}
		if err := reconcile.ValidateDNSProvider(p.DNSProviders(), spec.ACME.DNS, nil, spec.ACME.DNS.CredentialsSecret != ""); err != nil {
			return err
		}
		name := ACMEIssuer(spec.ACME.Directory)
		obj, err := p.acmeIssuer(name, *spec.ACME)
		if err != nil {
			return err
		}
		applied, err := p.client.Apply(ctx, issuerPath(name), obj, kubernetes.FieldManager)
		if err != nil {
			return fmt.Errorf("cert-manager: apply Issuer %s: %w", name, err)
		}
		if err := issuerReady(applied, false); err != nil {
			return err
		}
		issuer = name
	case resource.CertificateInternalCA:
		obj, err := p.client.Get(ctx, issuerPath(InternalCAIssuer))
		if errors.Is(err, kubernetes.ErrNotFound) {
			return fmt.Errorf("cert-manager: the internal CA's Issuer %s isn't there yet; the Secrets capability's setup makes it", InternalCAIssuer)
		}
		if err != nil {
			return fmt.Errorf("cert-manager: read Issuer %s: %w", InternalCAIssuer, err)
		}
		if err := issuerReady(obj, true); err != nil {
			return err
		}
		issuer = InternalCAIssuer
	case resource.CertificateImported, resource.CertificateNone:
	default:
		return fmt.Errorf("%w: certificate source %q", resource.ErrValidation, spec.Source)
	}
	if err := p.removeACMEIssuers(ctx, issuer); err != nil {
		return err
	}
	p.mu.Lock()
	p.platformIssuer, p.issuerKnown = issuer, true
	p.mu.Unlock()
	return nil
}

// removeACMEIssuers removes the ACME Issuers Serendip made but keep. With
// no Issuer kind yet (cert-manager not installed), there's none to remove.
func (p *Provider) removeACMEIssuers(ctx context.Context, keep string) error {
	list, err := p.client.List(ctx, fmt.Sprintf("/apis/cert-manager.io/v1/namespaces/%s/issuers?labelSelector=%s", Namespace,
		url.QueryEscape(managedBy+"="+kubernetes.FieldManager)))
	var status *kubernetes.StatusError
	if errors.As(err, &status) && status.Code == http.StatusNotFound {
		return nil
	}
	if err != nil {
		return fmt.Errorf("cert-manager: list Issuers: %w", err)
	}
	for _, o := range list {
		if n := o.Metadata.Name; n != keep && isACMEIssuer(n) {
			if err := p.deleteIfThere(ctx, issuerPath(n)); err != nil {
				return fmt.Errorf("cert-manager: remove Issuer %s: %w", n, err)
			}
		}
	}
	return nil
}

// issuerReady reads an Issuer's Ready condition. A condition about an
// older generation, or none yet, passes unless mustBeReady (an issuer
// someone else made, which should be ready by now).
func issuerReady(obj kubernetes.Object, mustBeReady bool) error {
	var status struct {
		Conditions []condition `json:"conditions"`
	}
	if len(obj.Status) > 0 {
		if err := json.Unmarshal(obj.Status, &status); err != nil {
			return fmt.Errorf("cert-manager: decode Issuer %s's status: %w", obj.Metadata.Name, err)
		}
	}
	c := findCondition(status.Conditions, "Ready")
	current := c != nil && c.ObservedGeneration >= obj.Metadata.Generation
	switch {
	case current && c.Status == "True":
		return nil
	case current:
		return fmt.Errorf("cert-manager: Issuer %s isn't ready: %s: %s", obj.Metadata.Name, c.Reason, clip(c.Message))
	case mustBeReady:
		return fmt.Errorf("cert-manager: Issuer %s isn't ready yet", obj.Metadata.Name)
	}
	return nil
}

// issuerFor is the Issuer a certificate comes from.
func (p *Provider) issuerFor(which reconcile.CertificateIssuer) (string, error) {
	switch which {
	case reconcile.IssuerInternalCA:
		return InternalCAIssuer, nil
	case reconcile.IssuerPlatform:
		p.mu.Lock()
		issuer, known := p.platformIssuer, p.issuerKnown
		p.mu.Unlock()
		switch {
		case !known:
			return "", errors.New("cert-manager: the platform's issuer isn't known yet; EnsureIssuer runs first")
		case issuer == "":
			return "", errors.New("cert-manager: the platform's certificate source has no issuer (imported, or none)")
		}
		return issuer, nil
	}
	return "", fmt.Errorf("cert-manager: unknown issuer %q", which)
}
