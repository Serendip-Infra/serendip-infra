package certmanager

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"maps"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

const (
	secretTypeTLS    = "kubernetes.io/tls"
	secretTypeOpaque = "Opaque"
)

// secretObject is a Secret as applied: Object has no type field.
type secretObject struct {
	APIVersion string                `json:"apiVersion"`
	Kind       string                `json:"kind"`
	Metadata   kubernetes.ObjectMeta `json:"metadata"`
	Type       string                `json:"type,omitempty"`
	Data       map[string][]byte     `json:"data,omitempty"`
}

// PutKeyPair stores an uploaded key pair as the TLS Secret name, replacing
// any (plan decision 2). The pair was checked by the API; it's checked
// again here so a mismatched pair never reaches the gateway.
func (p *Provider) PutKeyPair(ctx context.Context, name string, certPEM, keyPEM []byte) error {
	if _, err := tls.X509KeyPair(certPEM, keyPEM); err != nil {
		return fmt.Errorf("cert-manager: the key pair for %s doesn't load: %w", name, err)
	}
	return p.putSecret(ctx, name, secretTypeTLS, map[string][]byte{"tls.crt": certPEM, "tls.key": keyPEM}, false)
}

// PutDNSCredentials stores a DNS provider's credentials as the Secret
// name, one key per credential. With keepOthers a key stored before and
// left out now stays; without it the Secret holds values alone (the
// whole Secret is applied, so a key left out is removed). Each value is
// stored without surrounding whitespace (a token read from a file ends in
// a newline), which none of the credentials on offer has on purpose.
func (p *Provider) PutDNSCredentials(ctx context.Context, name string, values map[string][]byte, keepOthers bool) error {
	if len(values) == 0 {
		return fmt.Errorf("cert-manager: no credentials to store in %s", name)
	}
	trimmed := make(map[string][]byte, len(values))
	for k, v := range values {
		if trimmed[k] = bytes.TrimSpace(v); len(trimmed[k]) == 0 {
			return fmt.Errorf("%w: acme.dns.credentials: %q is empty", resource.ErrValidation, k)
		}
	}
	return p.putSecret(ctx, name, secretTypeOpaque, trimmed, keepOthers)
}

// RemoveSecret removes a Secret that PutKeyPair or PutDNSCredentials
// stored. Gone already is fine; a Secret they didn't store is refused.
func (p *Provider) RemoveSecret(ctx context.Context, name string) error {
	existing, err := p.material(ctx, name)
	if err != nil {
		return err
	}
	if existing == nil {
		return nil
	}
	if err := p.deleteIfThere(ctx, secretPath(name)); err != nil {
		return fmt.Errorf("cert-manager: remove Secret %s: %w", name, err)
	}
	return nil
}

// HasMaterial says whether PutKeyPair or PutDNSCredentials stored name. A
// Secret by that name that this package didn't store is an error, as for
// the others.
func (p *Provider) HasMaterial(ctx context.Context, name string) (bool, error) {
	existing, err := p.material(ctx, name)
	return existing != nil, err
}

// putSecret applies the Secret name with typ and data, after checking that
// a Secret already there is one of this package's, of the same type. With
// keep, the keys already there that data doesn't name stay.
func (p *Provider) putSecret(ctx context.Context, name, typ string, data map[string][]byte, keep bool) error {
	existing, err := p.material(ctx, name)
	if err != nil {
		return err
	}
	if existing != nil && existing.Type != typ {
		return fmt.Errorf("cert-manager: Secret %s/%s is of type %s, not %s; remove it first", Namespace, name, existing.Type, typ)
	}
	if keep && existing != nil {
		merged := make(map[string][]byte, len(existing.Data)+len(data))
		maps.Copy(merged, existing.Data)
		maps.Copy(merged, data)
		data = merged
	}
	err = p.client.ApplyRaw(ctx, secretPath(name), secretObject{
		APIVersion: "v1",
		Kind:       "Secret",
		Metadata: kubernetes.ObjectMeta{Name: name, Namespace: Namespace, Labels: map[string]string{
			materialLabel: "true", managedBy: kubernetes.FieldManager,
		}},
		Type: typ,
		Data: data,
	}, kubernetes.FieldManager)
	if err != nil {
		return fmt.Errorf("cert-manager: store Secret %s: %w", name, err)
	}
	return nil
}

// material reads the Secret name: nil when there's none, an error when
// it's there but this package didn't store it (so it's left alone).
func (p *Provider) material(ctx context.Context, name string) (*secretObject, error) {
	raw, err := p.client.GetRaw(ctx, secretPath(name))
	if errors.Is(err, kubernetes.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cert-manager: read Secret %s: %w", name, err)
	}
	var s secretObject
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("cert-manager: decode Secret %s: %w", name, err)
	}
	if s.Metadata.Labels[materialLabel] != "true" {
		return nil, fmt.Errorf("cert-manager: %w (it has no %s label)", &reconcile.ForeignMaterialError{Secret: reconcile.SecretRef{Namespace: Namespace, Name: name}}, materialLabel)
	}
	return &s, nil
}
