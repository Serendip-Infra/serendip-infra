package certmanager

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// maxDNSAnswer caps a DNS provider's answer read by the check.
const maxDNSAnswer = 1 << 20

// CheckDNSCredentials checks, before anything is issued, that credentials
// reach a zone holding domain through dns's provider (plan decision 1).
// With no credentials given, the stored ones in dns.CredentialsSecret are
// checked. Only Cloudflare can be checked; the others answer
// reconcile.ErrDNSCheckUnsupported.
//
// The check writes nothing. For Cloudflare it finds the zone as
// cert-manager's solver does (the longest suffix of domain first), which
// needs Zone - Zone - Read, then lists the zone's TXT records, which needs
// DNS Read or Edit. Whether the token may also write can't be told without
// writing; a token that can only read fails at the first issue, as
// RenewalFailed with Cloudflare's reason.
func (p *Provider) CheckDNSCredentials(ctx context.Context, dns resource.ACMEDNS, credentials map[string][]byte, domain string) error {
	given := make([]string, 0, len(credentials))
	for k := range credentials {
		given = append(given, k)
	}
	if err := reconcile.ValidateDNSProvider(p.DNSProviders(), dns, given, dns.CredentialsSecret != ""); err != nil {
		return err
	}
	if dns.Provider != "cloudflare" {
		return reconcile.ErrDNSCheckUnsupported
	}
	token := credentials["apiToken"]
	if len(token) == 0 {
		stored, err := p.material(ctx, dns.CredentialsSecret)
		if err != nil {
			return err
		}
		if stored == nil || len(stored.Data["apiToken"]) == 0 {
			return fmt.Errorf("%w: acme.dns.credentials: no Cloudflare API token is given or stored", resource.ErrValidation)
		}
		token = stored.Data["apiToken"]
	}
	// Trimmed as PutDNSCredentials stores it.
	return p.checkCloudflare(ctx, string(bytes.TrimSpace(token)), domain)
}

// cloudflareZone is a zone in Cloudflare's answer.
type cloudflareZone struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// checkCloudflare finds domain's zone and lists its TXT records with
// token.
func (p *Provider) checkCloudflare(ctx context.Context, token, domain string) error {
	var zoneID, zone string
	for _, candidate := range zoneCandidates(domain) {
		var zones []cloudflareZone
		if err := p.cloudflareGet(ctx, token, "/zones?name="+url.QueryEscape(candidate), &zones); err != nil {
			return fmt.Errorf("Cloudflare refused the token while looking for the zone %s (it needs Zone - Zone - Read on the zone): %w", candidate, err)
		}
		if i := slices.IndexFunc(zones, func(z cloudflareZone) bool { return strings.EqualFold(z.Name, candidate) }); i >= 0 {
			zoneID, zone = zones[i].ID, zones[i].Name
			break
		}
	}
	if zoneID == "" {
		return fmt.Errorf("the token sees no Cloudflare zone that holds %s; it needs Zone - Zone - Read on that zone", domain)
	}
	var records []json.RawMessage
	if err := p.cloudflareGet(ctx, token, "/zones/"+url.PathEscape(zoneID)+"/dns_records?type=TXT&per_page=5", &records); err != nil {
		return fmt.Errorf("the token can see the zone %s but not its DNS records (it needs Zone - DNS - Edit on it): %w", zone, err)
	}
	return nil
}

// zoneCandidates are domain and its parents down to two labels, longest
// first: lab.example.com, example.com.
func zoneCandidates(domain string) []string {
	labels := strings.Split(strings.TrimSuffix(domain, "."), ".")
	var out []string
	for i := 0; i+1 < len(labels); i++ {
		out = append(out, strings.Join(labels[i:], "."))
	}
	return out
}

// cloudflareGet GETs path from Cloudflare's API with token and decodes the
// envelope's result into result. Cloudflare says whether a call worked in
// the body's success, so that's what's read; its errors are quoted (code
// and message), never the token.
func (p *Provider) cloudflareGet(ctx context.Context, token, path string, result any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.cloudflare+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := p.dnsHTTP.Do(req)
	if err != nil {
		return fmt.Errorf("Cloudflare's API didn't answer: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDNSAnswer+1))
	if err != nil {
		return fmt.Errorf("read Cloudflare's answer: %w", err)
	}
	if len(body) > maxDNSAnswer {
		return fmt.Errorf("Cloudflare's answer is over %d bytes", maxDNSAnswer)
	}
	var envelope struct {
		Success bool `json:"success"`
		Errors  []struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return fmt.Errorf("Cloudflare answered HTTP %d with no API answer", resp.StatusCode)
	}
	if !envelope.Success || resp.StatusCode >= 300 {
		if len(envelope.Errors) == 0 {
			return fmt.Errorf("Cloudflare answered HTTP %d", resp.StatusCode)
		}
		msgs := make([]string, len(envelope.Errors))
		for i, e := range envelope.Errors {
			msgs[i] = clip(fmt.Sprintf("%d %s", e.Code, e.Message))
		}
		return fmt.Errorf("Cloudflare answered HTTP %d: %s", resp.StatusCode, strings.Join(msgs, "; "))
	}
	if len(envelope.Result) > 0 && string(envelope.Result) != "null" {
		if err := json.Unmarshal(envelope.Result, result); err != nil {
			return fmt.Errorf("decode Cloudflare's answer: %w", err)
		}
	}
	return nil
}
