package certmanager

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// The annotations cert-manager puts on an Order (T007: a Challenge has
// none, only its Order as owner).
const (
	annotationCertificateName     = "cert-manager.io/certificate-name"
	annotationCertificateRevision = "cert-manager.io/certificate-revision"
)

// served says whether name is one of the platform's Certificates, the only
// ones this provider writes or removes.
func served(name string) bool {
	switch name {
	case resource.CertificateWildcard, resource.CertificateConsole, resource.CertificateAgentChannel:
		return true
	}
	return false
}

// certificateSpec is the Certificate's spec as applied and read.
type certificateSpec struct {
	SecretName  string            `json:"secretName"`
	DNSNames    []string          `json:"dnsNames,omitempty"`
	IPAddresses []string          `json:"ipAddresses,omitempty"`
	IssuerRef   map[string]string `json:"issuerRef"`
	PrivateKey  map[string]any    `json:"privateKey,omitempty"`
}

// certificateStatus is the part of a Certificate's status read here.
type certificateStatus struct {
	Conditions             []condition `json:"conditions"`
	NotBefore              *time.Time  `json:"notBefore"`
	NotAfter               *time.Time  `json:"notAfter"`
	RenewalTime            *time.Time  `json:"renewalTime"`
	LastFailureTime        *time.Time  `json:"lastFailureTime"`
	FailedIssuanceAttempts int         `json:"failedIssuanceAttempts"`
	// Revision is the issued certificate's; absent before the first.
	Revision int `json:"revision"`
}

// certificateObject is the Certificate for spec, from issuer. Its Secret
// has its name. A new ECDSA key at each issue; the lifetime and renewal
// are the issuer's and cert-manager's defaults (renewal at two thirds,
// plan decision 2).
func certificateObject(spec reconcile.CertificateSpec, issuer string) (kubernetes.Object, error) {
	body, err := json.Marshal(certificateSpec{
		SecretName:  spec.Name,
		DNSNames:    spec.DNSNames,
		IPAddresses: spec.IPAddresses,
		IssuerRef:   map[string]string{"name": issuer, "kind": "Issuer", "group": "cert-manager.io"},
		PrivateKey:  map[string]any{"algorithm": "ECDSA", "size": 256, "rotationPolicy": "Always"},
	})
	if err != nil {
		return kubernetes.Object{}, fmt.Errorf("cert-manager: marshal Certificate %s: %w", spec.Name, err)
	}
	return kubernetes.Object{
		APIVersion: certManagerAPI,
		Kind:       "Certificate",
		Metadata: kubernetes.ObjectMeta{Name: spec.Name, Namespace: Namespace,
			Labels: map[string]string{managedBy: kubernetes.FieldManager}},
		Spec: body,
	}, nil
}

// EnsureCertificate applies spec's Certificate. cert-manager issues it,
// and issues it again when its names or issuer change. An ACME issue that
// failed because the CA hadn't caught up with itself is tried again at
// once (retryUnsettled).
func (p *Provider) EnsureCertificate(ctx context.Context, spec reconcile.CertificateSpec) error {
	if !served(spec.Name) {
		return fmt.Errorf("cert-manager: %q isn't one of the platform's certificates", spec.Name)
	}
	if len(spec.DNSNames) == 0 && len(spec.IPAddresses) == 0 {
		return fmt.Errorf("cert-manager: certificate %s names nothing", spec.Name)
	}
	issuer, err := p.issuerFor(spec.Issuer)
	if err != nil {
		return err
	}
	obj, err := certificateObject(spec, issuer)
	if err != nil {
		return err
	}
	applied, err := p.client.Apply(ctx, certificatePath(spec.Name), obj, kubernetes.FieldManager)
	if err != nil {
		return fmt.Errorf("cert-manager: apply Certificate %s: %w", spec.Name, err)
	}
	if isACMEIssuer(issuer) {
		// Failing here only means waiting for cert-manager's own next try.
		if err := p.retryUnsettled(ctx, applied); err != nil {
			log.Printf("cert-manager: certificate %s: can't ask for another try yet: %v", spec.Name, err)
		}
	}
	return nil
}

// maxUnsettledRetries bounds retryUnsettled, by cert-manager's own count of
// failed attempts (it clears the count when it issues). Each one also
// doubles the wait before cert-manager's next own try, so it stays low
// (RP-382).
const maxUnsettledRetries = 2

// unsettled says whether an ACME failure is one that the same request a
// moment later doesn't meet: Let's Encrypt answered from a server that
// hadn't yet seen the account just registered, or the challenge just
// validated. Both were met on the first issue on spec 040 T018's cluster.
// Nothing about the domain, its records or the credentials reads like this.
func unsettled(message string) bool {
	return strings.Contains(message, "No Key ID in JWS header") ||
		strings.Contains(message, "urn:ietf:params:acme:error:orderNotReady")
}

// retryUnsettled asks cert-manager to issue obj again now when its last
// issue failed as unsettled, as `cmctl renew` does. cert-manager alone
// waits an hour after a first failure, which left a new install without
// HTTPS for that long.
func (p *Provider) retryUnsettled(ctx context.Context, obj kubernetes.Object) error {
	if len(obj.Status) == 0 {
		return nil
	}
	var status certificateStatus
	if err := json.Unmarshal(obj.Status, &status); err != nil {
		return fmt.Errorf("decode its status: %w", err)
	}
	issuing := findCondition(status.Conditions, "Issuing")
	if issuing == nil || issuing.Status != "False" || issuing.Reason != "Failed" || issuing.ObservedGeneration < obj.Metadata.Generation ||
		status.FailedIssuanceAttempts > maxUnsettledRetries || !unsettled(issuing.Message) {
		return nil
	}
	now := time.Now().UTC().Truncate(time.Second)
	issuing.Status, issuing.Reason, issuing.LastTransitionTime = "True", "ManuallyTriggered", &now
	issuing.Message = "Serendip asked for another try: the CA hadn't caught up with the last one"
	// The version read makes a change by cert-manager in between a
	// conflict, never undone.
	if _, err := p.client.Patch(ctx, certificatePath(obj.Metadata.Name)+"/status", map[string]any{
		"metadata": map[string]string{"resourceVersion": obj.Metadata.ResourceVersion},
		"status":   map[string]any{"conditions": status.Conditions},
	}); err != nil {
		return err
	}
	log.Printf("cert-manager: certificate %s: the CA hadn't caught up (failed attempt %d); asked for another try", obj.Metadata.Name, status.FailedIssuanceAttempts)
	return nil
}

// RemoveCertificate deletes the Certificate name and its Secret, which
// cert-manager leaves behind. Already gone is fine.
func (p *Provider) RemoveCertificate(ctx context.Context, name string) error {
	if !served(name) {
		return fmt.Errorf("cert-manager: %q isn't one of the platform's certificates", name)
	}
	if err := p.deleteIfThere(ctx, certificatePath(name)); err != nil {
		return fmt.Errorf("cert-manager: remove Certificate %s: %w", name, err)
	}
	if err := p.deleteIfThere(ctx, secretPath(name)); err != nil {
		return fmt.Errorf("cert-manager: remove Secret %s: %w", name, err)
	}
	return nil
}

// Certificate observes name: the Certificate's conditions and dates, the
// served leaf from its Secret (names, fingerprint, dates), and, while an
// ACME issue runs, a pending challenge's reason. The names are the served
// leaf's, or the ones asked for before the first issue. The uploaded key
// pair (resource.CertificateImportedKeyPair) has no Certificate: it's
// observed from its Secret alone.
//
// Ready is cert-manager's, and also needs its condition to be about the
// latest spec and the served leaf to name everything asked for, so a
// change of names isn't Ready until it's served. Only failing to read the
// Certificate or its Secret is an error: a Secret whose certificate can't
// be read is reported as SecretInvalid, and failing to read the challenges
// leaves the reason empty.
func (p *Provider) Certificate(ctx context.Context, name string) (reconcile.CertificateObservation, error) {
	if name == resource.CertificateImportedKeyPair {
		return p.importedKeyPair(ctx)
	}
	if !served(name) {
		return reconcile.CertificateObservation{}, fmt.Errorf("cert-manager: %q isn't one of the platform's certificates", name)
	}
	obj, err := p.client.Get(ctx, certificatePath(name))
	if errors.Is(err, kubernetes.ErrNotFound) {
		return reconcile.CertificateObservation{}, nil
	}
	if err != nil {
		return reconcile.CertificateObservation{}, fmt.Errorf("cert-manager: read Certificate %s: %w", name, err)
	}
	var spec certificateSpec
	var status certificateStatus
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		return reconcile.CertificateObservation{}, fmt.Errorf("cert-manager: decode Certificate %s: %w", name, err)
	}
	if len(obj.Status) > 0 {
		if err := json.Unmarshal(obj.Status, &status); err != nil {
			return reconcile.CertificateObservation{}, fmt.Errorf("cert-manager: decode Certificate %s's status: %w", name, err)
		}
	}
	obs := observe(obj.Metadata.Generation, spec, status)
	// Only an ACME issue has challenges.
	if obs.Issuing && isACMEIssuer(spec.IssuerRef["name"]) {
		reason, err := p.challengeReason(ctx, name, status.Revision+1)
		if err != nil {
			log.Printf("cert-manager: certificate %s: its challenges can't be read, so no reason is shown: %v", name, err)
		}
		obs.ChallengeReason = reason
	}
	secretName := spec.SecretName
	if secretName == "" {
		secretName = name
	}
	leaf, invalid, err := p.leaf(ctx, secretName)
	if err != nil {
		return reconcile.CertificateObservation{}, err
	}
	withLeaf(&obs, leaf, invalid, spec)
	return obs, nil
}

// observe maps a Certificate's status (cert-manager 1.21.2, T003 and T007)
// to an observation without the leaf: Ready and Issuing from their
// conditions, the CA's last refusal from Issuing=False reason Failed and
// lastFailureTime. A condition about an older generation is left out, so
// a change isn't shown as still failing before cert-manager has looked.
func observe(generation int64, spec certificateSpec, status certificateStatus) reconcile.CertificateObservation {
	obs := reconcile.CertificateObservation{
		Found:          true,
		DNSNames:       slices.Clone(spec.DNSNames),
		IPAddresses:    slices.Clone(spec.IPAddresses),
		NotBefore:      utc(status.NotBefore),
		NotAfter:       utc(status.NotAfter),
		RenewalTime:    utc(status.RenewalTime),
		LastFailure:    utc(status.LastFailureTime),
		FailedAttempts: status.FailedIssuanceAttempts,
	}
	switch ready := findCondition(status.Conditions, "Ready"); {
	case ready == nil:
		obs.ReadyReason, obs.ReadyMessage = "Pending", "cert-manager hasn't looked at it yet"
	case ready.ObservedGeneration < generation:
		obs.ReadyReason, obs.ReadyMessage = "Pending", "cert-manager hasn't looked at its latest change yet"
	default:
		obs.Ready = ready.Status == "True"
		obs.ReadyReason, obs.ReadyMessage = ready.Reason, clip(ready.Message)
	}
	if issuing := findCondition(status.Conditions, "Issuing"); issuing != nil && issuing.ObservedGeneration >= generation {
		switch {
		case issuing.Status == "True":
			obs.Issuing, obs.IssuingSince = true, utc(issuing.LastTransitionTime)
		case issuing.Reason == "Failed":
			obs.FailureMessage = clip(issuing.Message)
		}
	}
	return obs
}

// withLeaf puts the served leaf into obs: its names, fingerprint and
// dates are what clients get. Without one, with one that can't be read
// (invalid says why), or with one that doesn't name all of spec's names,
// it isn't Ready whatever cert-manager says.
func withLeaf(obs *reconcile.CertificateObservation, leaf *x509.Certificate, invalid string, spec certificateSpec) {
	switch {
	case invalid != "":
		obs.Ready, obs.ReadyReason, obs.ReadyMessage = false, "SecretInvalid", "the Secret's certificate can't be read: "+clip(invalid)
		return
	case leaf == nil:
		if obs.Ready {
			obs.Ready, obs.ReadyReason, obs.ReadyMessage = false, "SecretMissing", "the Secret with its key pair isn't there"
		}
		return
	}
	sum := sha256.Sum256(leaf.Raw)
	obs.SHA256 = hex.EncodeToString(sum[:])
	obs.Issuer = leaf.Issuer.String()
	obs.DNSNames = slices.Clone(leaf.DNSNames)
	obs.IPAddresses = make([]string, len(leaf.IPAddresses))
	for i, ip := range leaf.IPAddresses {
		obs.IPAddresses[i] = ip.String()
	}
	obs.NotBefore, obs.NotAfter = utc(&leaf.NotBefore), utc(&leaf.NotAfter)
	if missing := notNamed(leaf, spec); len(missing) > 0 && obs.Ready {
		obs.Ready, obs.ReadyReason = false, "NamesPending"
		obs.ReadyMessage = fmt.Sprintf("the served certificate doesn't name %v yet", missing)
	}
}

// notNamed are spec's names and addresses the leaf doesn't carry.
func notNamed(leaf *x509.Certificate, spec certificateSpec) []string {
	var missing []string
	for _, n := range spec.DNSNames {
		if !slices.Contains(leaf.DNSNames, n) {
			missing = append(missing, n)
		}
	}
	for _, a := range spec.IPAddresses {
		want := net.ParseIP(a)
		if !slices.ContainsFunc(leaf.IPAddresses, func(ip net.IP) bool { return ip.Equal(want) }) {
			missing = append(missing, a)
		}
	}
	return missing
}

// leaf reads the served certificate from the Secret name: nil when the
// Secret, or a certificate in it, isn't there; invalid says why one that's
// there can't be read. Only failing to read the Secret is an error.
func (p *Provider) leaf(ctx context.Context, name string) (cert *x509.Certificate, invalid string, err error) {
	obj, err := p.client.Get(ctx, secretPath(name))
	if errors.Is(err, kubernetes.ErrNotFound) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("cert-manager: read Secret %s: %w", name, err)
	}
	var data struct {
		Cert []byte `json:"tls.crt"`
	}
	if len(obj.Data) > 0 {
		if err := json.Unmarshal(obj.Data, &data); err != nil {
			return nil, "its data doesn't decode", nil
		}
	}
	if len(data.Cert) == 0 {
		return nil, "", nil
	}
	if cert, err = firstCertificate(data.Cert); err != nil {
		return nil, err.Error(), nil
	}
	return cert, "", nil
}

// importedKeyPair observes the uploaded key pair from its Secret: Ready
// while its leaf is within its dates. Serendip never renews it.
func (p *Provider) importedKeyPair(ctx context.Context) (reconcile.CertificateObservation, error) {
	leaf, invalid, err := p.leaf(ctx, resource.CertificateImportedKeyPair)
	if err != nil || (leaf == nil && invalid == "") {
		return reconcile.CertificateObservation{}, err
	}
	obs := reconcile.CertificateObservation{Found: true}
	withLeaf(&obs, leaf, invalid, certificateSpec{})
	if leaf == nil {
		return obs, nil
	}
	now := time.Now()
	switch {
	case now.Before(leaf.NotBefore):
		obs.ReadyReason, obs.ReadyMessage = "NotYetValid", "the uploaded certificate isn't valid yet"
	case now.After(leaf.NotAfter):
		obs.ReadyReason, obs.ReadyMessage = "Expired", "the uploaded certificate has ended"
	default:
		obs.Ready, obs.ReadyReason = true, "Ready"
	}
	return obs, nil
}

// challengeReason is the reason a pending challenge of name's issue at
// revision carries, or "": a Challenge's owner is an Order, and the Order
// is annotated with the Certificate and the revision it issues (T007).
// A DNS provider refusing the record shows only here (T003).
func (p *Provider) challengeReason(ctx context.Context, name string, revision int) (string, error) {
	orders, err := p.client.List(ctx, acmePath("orders"))
	if err != nil {
		return "", fmt.Errorf("cert-manager: list Orders: %w", err)
	}
	ours := map[string]bool{}
	for _, o := range orders {
		a := o.Metadata.Annotations
		if a[annotationCertificateName] == name && a[annotationCertificateRevision] == strconv.Itoa(revision) {
			ours[o.Metadata.UID] = true
		}
	}
	if len(ours) == 0 {
		return "", nil
	}
	challenges, err := p.client.List(ctx, acmePath("challenges"))
	if err != nil {
		return "", fmt.Errorf("cert-manager: list Challenges: %w", err)
	}
	sort.Slice(challenges, func(i, j int) bool { return challenges[i].Metadata.Name < challenges[j].Metadata.Name })
	for _, c := range challenges {
		if !slices.ContainsFunc(c.Metadata.OwnerReferences, func(r kubernetes.OwnerReference) bool {
			return r.Kind == "Order" && ours[r.UID]
		}) {
			continue
		}
		var status struct {
			State  string `json:"state"`
			Reason string `json:"reason"`
		}
		if len(c.Status) > 0 {
			if err := json.Unmarshal(c.Status, &status); err != nil {
				return "", fmt.Errorf("cert-manager: decode Challenge %s's status: %w", c.Metadata.Name, err)
			}
		}
		if status.Reason != "" && status.State != "valid" {
			return clip(status.Reason), nil
		}
	}
	return "", nil
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
