package certmanager

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Serendip's own backup carries the Secrets the certificates come from
// (spec 034 plan decision 15): the internal CA's key pair, the ACME
// account's key, the DNS provider's credentials and an uploaded key pair, as
// they are in their Secrets. A restore writes them back before serendipd
// starts, so the same CA signs the new machine's certificates and every
// client that trusts it, the agents included, still does.

const (
	// savedFormat is the layout of what SaveSecrets answers.
	savedFormat = 1
	// issuedLabel is on every Secret cert-manager issues.
	issuedLabel = "controller.cert-manager.io/fao"
	// issuerNameAnnotation and issuerKindAnnotation name the issuer of a
	// Secret cert-manager issued.
	issuerNameAnnotation = "cert-manager.io/issuer-name"
	issuerKindAnnotation = "cert-manager.io/issuer-kind"
)

// savedNames are the Secrets that are saved, in the order a restore writes
// them back.
var savedNames = []string{InternalCAIssuer, ACMEAccountSecret, resource.CertificateDNSCredentials, resource.CertificateImportedKeyPair}

// savedMetadata are the label and annotation keys a saved Secret keeps:
// cert-manager's, which tell it the Secret is the one its Certificate
// issued, and Serendip's.
var savedMetadata = []string{"cert-manager.io/", "controller.cert-manager.io/", "serendip.dev/", managedBy}

// savedSecret is one Secret as SaveSecrets keeps it.
type savedSecret struct {
	Name        string            `json:"name"`
	Type        string            `json:"type"`
	Labels      map[string]string `json:"labels,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
	Data        map[string][]byte `json:"data"`
}

type savedSecrets struct {
	Format  int           `json:"format"`
	Secrets []savedSecret `json:"secrets"`
}

// isMaterial says whether name is a Secret PutKeyPair or PutDNSCredentials
// stores. The other two are cert-manager's.
func isMaterial(name string) bool {
	return name == resource.CertificateDNSCredentials || name == resource.CertificateImportedKeyPair
}

// SaveSecrets reads the Secrets a restore needs, as JSON: the platform
// backup's https-secrets.json. One that isn't there is left out, and so is
// a DNS credentials or key pair Secret this package didn't store (the HTTPS
// reconciler reports that one). One that's there but can't be used fails
// the save, since its restore would fail.
func (p *Provider) SaveSecrets(ctx context.Context) ([]byte, error) {
	out := savedSecrets{Format: savedFormat, Secrets: []savedSecret{}}
	for _, name := range savedNames {
		s, err := p.readSecret(ctx, name)
		if err != nil {
			return nil, err
		}
		if s == nil || (isMaterial(name) && s.Metadata.Labels[materialLabel] != "true") {
			continue
		}
		saved := savedSecret{Name: name, Type: s.Type, Labels: keptMetadata(s.Metadata.Labels),
			Annotations: keptMetadata(s.Metadata.Annotations), Data: s.Data}
		if err := saved.check(); err != nil {
			return nil, fmt.Errorf("cert-manager: Secret %s/%s can't be saved for a restore: %w", Namespace, name, err)
		}
		out.Secrets = append(out.Secrets, saved)
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("cert-manager: encode the saved Secrets: %w", err)
	}
	return b, nil
}

func keptMetadata(m map[string]string) map[string]string {
	var out map[string]string
	for k, v := range m {
		if slices.ContainsFunc(savedMetadata, func(prefix string) bool { return strings.HasPrefix(k, prefix) }) {
			if out == nil {
				out = map[string]string{}
			}
			out[k] = v
		}
	}
	return out
}

// check says whether s can be written back and used: the CA's and an
// uploaded pair's key matches its certificate, the CA's is a CA's, and the
// others hold something.
func (s savedSecret) check() error {
	switch s.Name {
	case InternalCAIssuer, resource.CertificateImportedKeyPair:
		if s.Type != secretTypeTLS {
			return fmt.Errorf("it's of type %q, not %s", s.Type, secretTypeTLS)
		}
		if _, err := tls.X509KeyPair(s.Data["tls.crt"], s.Data["tls.key"]); err != nil {
			return fmt.Errorf("its key pair doesn't load: %w", err)
		}
		if s.Name == InternalCAIssuer {
			cert, err := firstCertificate(s.Data["tls.crt"])
			if err != nil {
				return err
			}
			if !cert.IsCA {
				return errors.New("its certificate isn't a CA's")
			}
		}
	case ACMEAccountSecret:
		if len(s.Data["tls.key"]) == 0 {
			return errors.New("it has no tls.key")
		}
	case resource.CertificateDNSCredentials:
		if len(s.Data) == 0 {
			return errors.New("it holds no credentials")
		}
	default:
		return errors.New("it isn't one of the certificates' Secrets")
	}
	if s.Type != secretTypeTLS && s.Type != secretTypeOpaque {
		return fmt.Errorf("it's of type %q", s.Type)
	}
	return nil
}

// RestoredSecrets is what RestoreSecrets did.
type RestoredSecrets struct {
	// Written are the Secrets it wrote, and Unchanged those that were
	// there as saved.
	Written, Unchanged []string
	// Reissued are the Secrets of certificates another internal CA had
	// signed here, which it removed for cert-manager to issue again from
	// the restored one.
	Reissued []string
}

// RestoreSecrets writes back what SaveSecrets read, in serendipd's restore
// before serendipd starts on the new cluster (plan decision 15). It can be
// run again: a Secret that's there as saved isn't written.
//
// On a new cluster nothing is there, and once cert-manager runs it takes
// each restored Secret for the one its Certificate issued, so the internal
// CA's certificate stays the same, byte for byte, as the fingerprints the
// agents and the CLI pinned need. Where an empty Serendip ran first, its
// own CA is there. The restored one replaces it: its Certificate is removed
// first, so cert-manager doesn't issue a new certificate for the restored key
// (serendipd applies the Certificate again at its start), then its Secret,
// with whatever metadata it had, so the restored one is written whole. What
// that CA signed is removed too, and issued again from the restored one.
// A DNS credentials or key pair Secret that this package didn't store is
// refused, as PutKeyPair refuses it.
func (p *Provider) RestoreSecrets(ctx context.Context, saved []byte) (RestoredSecrets, error) {
	var in savedSecrets
	if err := json.Unmarshal(saved, &in); err != nil {
		// Without the cause on purpose: a JSON error can quote the input,
		// which holds keys.
		return RestoredSecrets{}, errors.New("cert-manager: the saved Secrets can't be read")
	}
	if in.Format != savedFormat {
		return RestoredSecrets{}, fmt.Errorf("cert-manager: the saved Secrets are of format %d, and this Serendip reads format %d", in.Format, savedFormat)
	}
	byName := map[string]savedSecret{}
	for _, s := range in.Secrets {
		if _, twice := byName[s.Name]; twice {
			return RestoredSecrets{}, fmt.Errorf("cert-manager: the saved Secrets have %s twice", s.Name)
		}
		if err := s.check(); err != nil {
			return RestoredSecrets{}, fmt.Errorf("cert-manager: the saved Secret %s can't be restored: %w", s.Name, err)
		}
		s.Labels, s.Annotations = keptMetadata(s.Labels), keptMetadata(s.Annotations)
		byName[s.Name] = s
	}
	var done RestoredSecrets
	for _, name := range savedNames {
		s, ok := byName[name]
		if !ok {
			continue
		}
		wrote, err := p.restoreSecret(ctx, s)
		if err != nil {
			return done, err
		}
		if wrote {
			done.Written = append(done.Written, name)
		} else {
			done.Unchanged = append(done.Unchanged, name)
		}
	}
	if ca, ok := byName[InternalCAIssuer]; ok {
		reissued, err := p.removeSignedByAnother(ctx, ca.Data["tls.crt"])
		done.Reissued = reissued
		if err != nil {
			return done, err
		}
	}
	return done, nil
}

// restoreSecret writes s back unless it's there as saved.
func (p *Provider) restoreSecret(ctx context.Context, s savedSecret) (wrote bool, err error) {
	existing, err := p.readSecret(ctx, s.Name)
	if err != nil {
		return false, err
	}
	if existing != nil {
		if isMaterial(s.Name) && existing.Metadata.Labels[materialLabel] != "true" {
			return false, fmt.Errorf("cert-manager: Secret %s/%s is there and wasn't stored for certificates (no %s label): remove it, then restore again", Namespace, s.Name, materialLabel)
		}
		if existing.Type == s.Type && sameData(existing.Data, s.Data) && hasAll(existing.Metadata.Labels, s.Labels) &&
			hasAll(existing.Metadata.Annotations, s.Annotations) {
			return false, nil
		}
		replaced := s.Name == InternalCAIssuer && !sameData(existing.Data, s.Data)
		if replaced {
			// Another install's CA. Its Certificate would see a key that
			// doesn't match its request and issue a new certificate. Once
			// it's gone nothing issues into the Secret, which goes too, so
			// none of its metadata (an owner reference) stays.
			if err := p.deleteIfThere(ctx, certificatePath(InternalCAIssuer)); err != nil {
				return false, fmt.Errorf("cert-manager: remove Certificate %s, whose CA is replaced: %w", InternalCAIssuer, err)
			}
		}
		if replaced || existing.Type != s.Type { // a Secret's type can't change
			if err := p.deleteIfThere(ctx, secretPath(s.Name)); err != nil {
				return false, fmt.Errorf("cert-manager: remove Secret %s, to write the saved one whole: %w", s.Name, err)
			}
		}
	}
	err = p.client.ApplyRaw(ctx, secretPath(s.Name), secretObject{
		APIVersion: "v1",
		Kind:       "Secret",
		Metadata:   kubernetes.ObjectMeta{Name: s.Name, Namespace: Namespace, Labels: s.Labels, Annotations: s.Annotations},
		Type:       s.Type,
		Data:       s.Data,
	}, kubernetes.FieldManager)
	if err != nil {
		return false, fmt.Errorf("cert-manager: restore Secret %s: %w", s.Name, err)
	}
	return true, nil
}

// hasAll says whether have holds every key of want, with the same value:
// cert-manager may add its own beside the saved ones.
func hasAll(have, want map[string]string) bool {
	for k, v := range want {
		if w, ok := have[k]; !ok || w != v {
			return false
		}
	}
	return true
}

func sameData(a, b map[string][]byte) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || !bytes.Equal(v, w) {
			return false
		}
	}
	return true
}

// removeSignedByAnother removes the Secrets of certificates the internal CA
// Issuer issued that don't name caPEM's certificate as their CA: another
// install's CA signed them. A ca.crt that's missing or can't be read counts
// as another's: the Secret is cert-manager's, and each one's Certificate makes
// cert-manager issue it again from the restored CA, so nothing is lost. The
// list is one page, every issued Secret in serendip-system with its data: a
// handful.
func (p *Provider) removeSignedByAnother(ctx context.Context, caPEM []byte) ([]string, error) {
	ca, err := firstCertificate(caPEM)
	if err != nil {
		return nil, err
	}
	raw, err := p.client.GetRaw(ctx, fmt.Sprintf("/api/v1/namespaces/%s/secrets?labelSelector=%s", Namespace, url.QueryEscape(issuedLabel+"=true")))
	if err != nil {
		return nil, fmt.Errorf("cert-manager: list the issued Secrets: %w", err)
	}
	var list struct {
		Items []secretObject `json:"items"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("cert-manager: decode the issued Secrets: %w", err)
	}
	var removed []string
	for _, s := range list.Items {
		a := s.Metadata.Annotations
		if s.Metadata.Name == InternalCAIssuer || a[issuerNameAnnotation] != InternalCAIssuer || (a[issuerKindAnnotation] != "" && a[issuerKindAnnotation] != "Issuer") {
			continue
		}
		if signer, err := firstCertificate(s.Data["ca.crt"]); err == nil && signer.Equal(ca) {
			continue
		}
		if err := p.deleteIfThere(ctx, secretPath(s.Metadata.Name)); err != nil {
			return removed, fmt.Errorf("cert-manager: remove Secret %s, signed by another CA: %w", s.Metadata.Name, err)
		}
		removed = append(removed, s.Metadata.Name)
	}
	slices.Sort(removed)
	return removed, nil
}

// readSecret reads the Secret name, nil when there's none.
func (p *Provider) readSecret(ctx context.Context, name string) (*secretObject, error) {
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
	return &s, nil
}
