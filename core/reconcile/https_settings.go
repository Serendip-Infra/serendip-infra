package reconcile

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// HTTPSSettings changes the platform's HTTPS setting for the API and setup
// (spec 034 plan decisions 2, 4 and 13). It checks a change against the DNS
// providers on offer, writes the secrets that come with it (a DNS
// provider's credentials, an uploaded key pair) to their Secrets through
// the Certificates provider, and stores the rest, which the HTTPS
// reconciler applies. Like SecretReconciler.WriteValue, the API calls it
// directly: the caller wants to know whether its secret was taken, and the
// secret never passes through the store.
type HTTPSSettings struct {
	store    store.HTTPSStore
	material CertificateMaterial
	dns      DNSValidator
	now      func() time.Time
	canServe func() error
	// mu serialises changes, so a secret written for one change is never
	// stored with another's spec.
	mu sync.Mutex
	// stagedMu guards staged, apart from mu: a change holds mu across a
	// cluster call, which mustn't hold up setup's confirm or the reconciler.
	stagedMu sync.Mutex
	// staged is secret material setup took with its choices.
	staged *StagedMaterial
	// onChange is told of every change, for the HTTPS reconciler.
	onChange atomic.Pointer[func()]
}

// HTTPSSettingsOptions are NewHTTPSSettings' parts.
type HTTPSSettingsOptions struct {
	Store store.HTTPSStore
	// Material and DNS are the Certificates provider's; nil without one,
	// when a change that needs either is ErrProviderNotReady.
	Material CertificateMaterial
	DNS      DNSValidator
	Now      func() time.Time
	// CanServe, when set, says why this process couldn't serve HTTPS (nil
	// when it can): a change that turns HTTPS on is refused then, when it's
	// made rather than at the next start (spec 034 plan decision 11). A
	// change to localhost is always taken.
	CanServe func() error
}

// NewHTTPSSettings returns the setting's writer.
func NewHTTPSSettings(o HTTPSSettingsOptions) *HTTPSSettings {
	if o.Now == nil {
		o.Now = time.Now
	}
	return &HTTPSSettings{store: o.Store, material: o.Material, dns: o.DNS, now: o.Now, canServe: o.CanServe}
}

// HTTPSChange is a change to the setting, as a client sends it.
type HTTPSChange struct {
	Spec resource.HTTPSSpec
	// Credentials are the DNS provider's secret fields by name. A value of
	// resource.SecretSet keeps the stored one.
	Credentials map[string][]byte
	// Generation, when set, must be the stored one (store.ErrConflict
	// otherwise); nil changes whatever is stored.
	Generation *int64
}

// PreparedHTTPS is a change made ready to store: the spec normalised, with
// the credentials Secret named when there are credentials, and the new
// credentials.
type PreparedHTTPS struct {
	Spec        resource.HTTPSSpec
	Credentials map[string][]byte
	// HasStored says the stored credentials go on being used: those
	// Credentials doesn't replace stay.
	HasStored bool
}

// CredentialNames are p's new credentials' names, sorted.
func (p PreparedHTTPS) CredentialNames() []string {
	return slices.Sorted(maps.Keys(p.Credentials))
}

// OnChange sets f to be called after each change and each Stage, to
// wake the HTTPS reconciler. f may run with the change lock held: it must
// not block, nor call back into h.
func (h *HTTPSSettings) OnChange(f func()) { h.onChange.Store(&f) }

// changed tells OnChange's f.
func (h *HTTPSSettings) changed() {
	if f := h.onChange.Load(); f != nil {
		(*f)()
	}
}

// Get reads the setting.
func (h *HTTPSSettings) Get(ctx context.Context) (resource.HTTPSSetting, error) {
	return h.store.GetHTTPS(ctx)
}

// DNSProviders are the DNS providers on offer; none without a Certificates
// provider.
func (h *HTTPSSettings) DNSProviders() []DNSProviderInfo {
	if h.dns == nil {
		return nil
	}
	return h.dns.DNSProviders()
}

// Prepare checks c against cur, the stored setting, without writing
// anything: the domain normalised, the spec's rules, the DNS provider's
// settings and credentials. The credentials Secret is Serendip's to name: a
// spec may leave it out or name resource.CertificateDNSCredentials. The
// stored credentials go on being used while the DNS provider and its
// settings stay the same: those c doesn't replace stay (sent as
// resource.SecretSet, or left out). A change of either needs every
// credential again, so stored ones are never sent to a server a setting
// newly names (T022's review).
func (h *HTTPSSettings) Prepare(c HTTPSChange, cur resource.HTTPSSetting) (PreparedHTTPS, error) {
	spec := c.Spec
	spec.Domain = resource.NormalizeDomain(spec.Domain)
	out := PreparedHTTPS{Credentials: map[string][]byte{}}
	if stored := cur.Spec.ACME; stored != nil && spec.ACME != nil {
		out.HasStored = stored.DNS.CredentialsSecret != "" && stored.DNS.Provider == spec.ACME.DNS.Provider &&
			maps.Equal(stored.DNS.Settings, spec.ACME.DNS.Settings)
	}
	for k, v := range c.Credentials {
		if string(v) == resource.SecretSet {
			if spec.ACME != nil && !out.HasStored {
				return out, fmt.Errorf("%w: acme.dns.credentials.%s: nothing stored to keep (the DNS provider or its settings changed): give every credential again",
					resource.ErrValidation, k)
			}
			continue
		}
		v = bytes.TrimSpace(v)
		if len(v) == 0 {
			return out, fmt.Errorf("%w: acme.dns.credentials.%s: empty", resource.ErrValidation, k)
		}
		out.Credentials[k] = v
	}
	if spec.ACME != nil {
		a := *spec.ACME
		a.DNS.Settings = maps.Clone(a.DNS.Settings)
		if a.DNS.CredentialsSecret != "" && a.DNS.CredentialsSecret != resource.CertificateDNSCredentials {
			return out, fmt.Errorf("%w: acme.dns.credentialsSecret: Serendip names the credentials Secret (%s); leave it out",
				resource.ErrValidation, resource.CertificateDNSCredentials)
		}
		a.DNS.CredentialsSecret = ""
		if len(out.Credentials) > 0 || out.HasStored {
			a.DNS.CredentialsSecret = resource.CertificateDNSCredentials
		}
		spec.ACME = &a
	} else if len(out.Credentials) > 0 {
		return out, fmt.Errorf("%w: acme.dns.credentials: only the %s source takes credentials", resource.ErrValidation, resource.CertificateACME)
	}
	if err := spec.Validate(); err != nil {
		return out, err
	}
	if spec.On() && h.canServe != nil {
		if err := h.canServe(); err != nil {
			return out, fmt.Errorf("%w: %v", resource.ErrValidation, err)
		}
	}
	if spec.ACME != nil {
		if h.dns == nil {
			return out, fmt.Errorf("%w: the Certificates provider isn't set up, so the %s source's DNS providers aren't known", ErrProviderNotReady, resource.CertificateACME)
		}
		if err := ValidateDNSProvider(h.dns.DNSProviders(), spec.ACME.DNS, out.CredentialNames(), out.HasStored); err != nil {
			return out, err
		}
	}
	out.Spec = spec
	return out, nil
}

// keepFound makes a change that keeps the stored DNS credentials keep
// ones that exist; the caller holds mu. The spec naming their Secret
// doesn't say it was written: setup's staged credentials, not written yet,
// join those p sends and go with them; with none staged and no Secret,
// p needs every credential, as when nothing was stored (T022's contract
// review).
func (h *HTTPSSettings) keepFound(ctx context.Context, p *PreparedHTTPS) error {
	h.stagedMu.Lock()
	var staged map[string][]byte
	if h.staged != nil {
		staged = h.staged.DNSCredentials
	}
	h.stagedMu.Unlock()
	if len(staged) > 0 {
		for k, v := range staged {
			if _, ok := p.Credentials[k]; !ok {
				p.Credentials[k] = v
			}
		}
		p.HasStored = false
		return nil
	}
	has, err := h.material.HasMaterial(ctx, resource.CertificateDNSCredentials)
	if err != nil {
		return opaque("read the DNS credentials", resource.CertificateDNSCredentials, err)
	}
	if has {
		return nil
	}
	if err := ValidateDNSProvider(h.dns.DNSProviders(), p.Spec.ACME.DNS, p.CredentialNames(), false); err != nil {
		return fmt.Errorf("%w (none is stored to keep: give every credential again)", err)
	}
	p.HasStored = false
	return nil
}

// Put stores c: the new credentials go to their Secret first, then the
// spec, with the credentials' names for the audit. Everything that can
// refuse the change (the generation, the spec, the provider's fields) is
// checked before the Secret is written; a store failure after it leaves
// the new credentials in their Secret, said in the error (RP-315), and the
// same change sent again stores it. It also answers the spec it replaced,
// as read under its lock, for what clients must update (ClientUpdates).
func (h *HTTPSSettings) Put(ctx context.Context, c HTTPSChange) (resource.HTTPSSetting, resource.HTTPSSpec, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	cur, err := h.current(ctx, c.Generation)
	if err != nil {
		return resource.HTTPSSetting{}, resource.HTTPSSpec{}, err
	}
	p, err := h.Prepare(c, cur)
	if err != nil {
		return resource.HTTPSSetting{}, resource.HTTPSSpec{}, err
	}
	if len(p.Credentials) > 0 {
		if h.material == nil {
			return resource.HTTPSSetting{}, resource.HTTPSSpec{}, fmt.Errorf("%w: the Certificates provider isn't set up to keep the DNS credentials", ErrProviderNotReady)
		}
		if p.HasStored {
			if err := h.keepFound(ctx, &p); err != nil {
				return resource.HTTPSSetting{}, resource.HTTPSSpec{}, err
			}
		}
		if err := h.material.PutDNSCredentials(ctx, resource.CertificateDNSCredentials, p.Credentials, p.HasStored); err != nil {
			return resource.HTTPSSetting{}, resource.HTTPSSpec{}, opaque("write the DNS credentials", resource.CertificateDNSCredentials, err)
		}
		// Newer than anything setup staged: the reconciler mustn't write
		// the wizard's over them.
		h.dropStaged(func(m *StagedMaterial) { m.DNSCredentials = nil })
	}
	s, err := h.store.PutHTTPS(ctx, p.Spec, cur.Generation, p.CredentialNames())
	if err != nil && len(p.Credentials) > 0 {
		log.Printf("https: the DNS credentials are written, but the setting wasn't stored (send the change again): %v", err)
		return resource.HTTPSSetting{}, resource.HTTPSSpec{}, fmt.Errorf("https: the DNS credentials are written, but the setting wasn't stored: %w", err)
	}
	if err == nil {
		h.dropUnread(p.Spec)
		h.changed()
	}
	return s, cur.Spec, err
}

// Import checks an uploaded certificate and key (resource.
// ParseImportedCertificate), refuses one that doesn't cover the domain
// while the source is imported, then stores the key pair in its Secret and
// the certificate's record.
func (h *HTTPSSettings) Import(ctx context.Context, certPEM, keyPEM []byte, generation *int64) (resource.HTTPSSetting, error) {
	now := h.now().UTC()
	rec, err := resource.ParseImportedCertificate(certPEM, keyPEM, now)
	if err != nil {
		return resource.HTTPSSetting{}, err
	}
	rec.SecretName, rec.ImportedBy, rec.ImportedAt = resource.CertificateImportedKeyPair, audit.ActorFrom(ctx), now
	h.mu.Lock()
	defer h.mu.Unlock()
	cur, err := h.current(ctx, generation)
	if err != nil {
		return resource.HTTPSSetting{}, err
	}
	// Checked before the Secret is replaced: the gateway serves it.
	if cur.Spec.CertificateSource == resource.CertificateImported {
		if err := rec.Covers(cur.Spec.Domain); err != nil {
			return resource.HTTPSSetting{}, err
		}
	}
	if h.material == nil {
		return resource.HTTPSSetting{}, fmt.Errorf("%w: the Certificates provider isn't set up to keep the key pair", ErrProviderNotReady)
	}
	if err := h.material.PutKeyPair(ctx, rec.SecretName, certPEM, keyPEM); err != nil {
		return resource.HTTPSSetting{}, opaque("write the uploaded key pair", resource.CertificateImportedKeyPair, err)
	}
	h.dropStaged(func(m *StagedMaterial) { m.CertPEM, m.KeyPEM = nil, nil })
	s, err := h.store.SetImportedCertificate(ctx, rec, cur.Generation)
	if err != nil {
		// The Secret holds the new pair under the old record: the HTTPS
		// reconciler reports the difference (RP-315).
		log.Printf("https: the uploaded key pair is written, but its record wasn't stored (upload it again): %v", err)
		return resource.HTTPSSetting{}, fmt.Errorf("https: the uploaded key pair is written, but its record wasn't stored: %w", err)
	}
	h.changed()
	return s, nil
}

// RemoveImported removes the uploaded certificate's record (ctx carries
// its Approval: store.HTTPSStore.RemoveImportedCertificate), then its key
// pair. The record is what counts: a key pair left behind by a failed
// removal is logged, and the HTTPS reconciler removes a key pair with no
// record.
func (h *HTTPSSettings) RemoveImported(ctx context.Context) (resource.HTTPSSetting, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s, err := h.store.RemoveImportedCertificate(ctx)
	if err != nil {
		return resource.HTTPSSetting{}, err
	}
	h.dropStaged(func(m *StagedMaterial) { m.CertPEM, m.KeyPEM = nil, nil })
	if h.material != nil {
		if err := h.material.RemoveSecret(ctx, resource.CertificateImportedKeyPair); err != nil {
			log.Printf("https: the uploaded certificate's record is removed, but not its key pair (the HTTPS reconciler retries): %v", err)
		}
	}
	h.changed()
	return s, nil
}

// RemoveOrphans removes the secrets no setting uses, for the HTTPS
// reconciler once every step has moved off them: the uploaded key pair
// when no certificate is on record, and the DNS credentials when the
// stored source doesn't read them. It holds the change lock and reads the
// setting under it, so a change writing its secret before its record is
// never undone, and it leaves alone what's staged. A Secret by either name
// that Serendip didn't store isn't its to remove: nothing to do (a change
// that would use it is refused, naming it), so the clean-up isn't retried
// for ever (T022's review).
func (h *HTTPSSettings) RemoveOrphans(ctx context.Context) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.material == nil {
		return nil
	}
	s, err := h.store.GetHTTPS(ctx)
	if err != nil {
		return err
	}
	h.stagedMu.Lock()
	var staged StagedMaterial
	if h.staged != nil {
		staged = *h.staged
	}
	h.stagedMu.Unlock()
	var errs []error
	if s.Imported == nil && len(staged.CertPEM) == 0 {
		if err := h.material.RemoveSecret(ctx, resource.CertificateImportedKeyPair); err != nil && !errors.Is(err, ErrForeignMaterial) {
			errs = append(errs, fmt.Errorf("the uploaded key pair: %w", err))
		}
	}
	if (s.Spec.ACME == nil || s.Spec.ACME.DNS.CredentialsSecret == "") && len(staged.DNSCredentials) == 0 {
		if err := h.material.RemoveSecret(ctx, resource.CertificateDNSCredentials); err != nil && !errors.Is(err, ErrForeignMaterial) {
			errs = append(errs, fmt.Errorf("the DNS credentials: %w", err))
		}
	}
	return errors.Join(errs...)
}

// opaque is a provider's failure to keep a secret, as the API may answer
// it: ErrProviderNotReady stays itself (503); anything else loses its
// kind, so its text, which might quote what it was given, is never a
// 400's body, only logged with a 500.
func opaque(what, name string, err error) error {
	if errors.Is(err, ErrProviderNotReady) {
		return err
	}
	if errors.Is(err, ErrForeignMaterial) {
		log.Printf("https: %s: %v", what, err)
		where := name
		var fm *ForeignMaterialError
		if errors.As(err, &fm) {
			where = fm.Secret.Namespace + "/" + fm.Secret.Name
		}
		return fmt.Errorf("https: %s: the cluster already has a Secret %s: %w: remove it, then send the change again", what, where, ErrForeignMaterial)
	}
	return fmt.Errorf("https: %s: %v", what, err)
}

// current is the stored setting, if generation (when set) is still its.
func (h *HTTPSSettings) current(ctx context.Context, generation *int64) (resource.HTTPSSetting, error) {
	cur, err := h.store.GetHTTPS(ctx)
	if err != nil {
		return resource.HTTPSSetting{}, err
	}
	if generation != nil && *generation != cur.Generation {
		return resource.HTTPSSetting{}, fmt.Errorf("https: generation %d, stored %d: %w", *generation, cur.Generation, store.ErrConflict)
	}
	return cur, nil
}

// CredentialsView is what an answer shows of spec's DNS credentials: each
// credential the DNS provider reads (DNSField.Needed) as
// resource.SecretSet, when the credentials Secret is named. Nil otherwise,
// or when the providers aren't known.
func (h *HTTPSSettings) CredentialsView(spec resource.HTTPSSpec) map[string]string {
	if spec.ACME == nil || spec.ACME.DNS.CredentialsSecret == "" || h.dns == nil {
		return nil
	}
	providers := h.dns.DNSProviders()
	i := slices.IndexFunc(providers, func(p DNSProviderInfo) bool { return p.Name == spec.ACME.DNS.Provider })
	if i < 0 {
		return nil
	}
	out := map[string]string{}
	for _, f := range providers[i].Fields {
		if f.Secret && f.Needed(spec.ACME.DNS.Settings) {
			out[f.Name] = resource.SecretSet
		}
	}
	return out
}

// StagedMaterial is the secret material setup's confirm took with its
// choices (spec 034 plan decision 14): the DNS credentials, or an uploaded
// key pair. Setup can't write it (only the HTTPS reconciler mutates the
// cluster after the gate opens, constitution 3), so it's held in memory,
// never stored, until the HTTPS reconciler's first pass writes it. Lost
// with a restart, which the reconciler reports as missing credentials or
// a missing key pair, to enter again.
type StagedMaterial struct {
	DNSCredentials  map[string][]byte
	CertPEM, KeyPEM []byte
}

// empty says there's nothing in m to write.
func (m StagedMaterial) empty() bool {
	return len(m.DNSCredentials) == 0 && len(m.CertPEM) == 0 && len(m.KeyPEM) == 0
}

// Stage holds m for the HTTPS reconciler, replacing anything staged.
func (h *HTTPSSettings) Stage(m StagedMaterial) {
	h.stagedMu.Lock()
	h.staged = &m
	h.stagedMu.Unlock()
	h.changed()
}

// TakeStaged hands over what setup staged, once, without writing it:
// WriteStaged is the reconciler's way.
func (h *HTTPSSettings) TakeStaged() (StagedMaterial, bool) {
	h.stagedMu.Lock()
	defer h.stagedMu.Unlock()
	if h.staged == nil {
		return StagedMaterial{}, false
	}
	m := *h.staged
	h.staged = nil
	return m, true
}

// WriteStaged writes what setup staged: the HTTPS reconciler's first
// pass calls it. It holds the change lock, so no change comes between
// taking the material and writing it, and a change's newer credentials or
// key pair are never overwritten with the wizard's. What it couldn't write
// stays staged for the next pass. It answers whether anything was written.
func (h *HTTPSSettings) WriteStaged(ctx context.Context) (bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	m, ok := h.TakeStaged()
	if !ok {
		return false, nil
	}
	if h.material == nil {
		h.restage(m)
		return false, fmt.Errorf("%w: the Certificates provider isn't set up to keep what setup took", ErrProviderNotReady)
	}
	if len(m.DNSCredentials) > 0 {
		if err := h.material.PutDNSCredentials(ctx, resource.CertificateDNSCredentials, m.DNSCredentials, false); err != nil {
			h.restage(m)
			return false, err
		}
		m.DNSCredentials = nil
	}
	if len(m.CertPEM) > 0 {
		if err := h.material.PutKeyPair(ctx, resource.CertificateImportedKeyPair, m.CertPEM, m.KeyPEM); err != nil {
			h.restage(m)
			return true, err
		}
	}
	return true, nil
}

// restage puts back what WriteStaged couldn't write, unless setup staged
// something newer meanwhile.
func (h *HTTPSSettings) restage(m StagedMaterial) {
	h.stagedMu.Lock()
	defer h.stagedMu.Unlock()
	if h.staged == nil && !m.empty() {
		h.staged = &m
	}
}

// dropUnread takes out of what's staged what spec, just stored, doesn't
// read: setup's DNS credentials once the source doesn't name them, and its
// key pair once the source isn't the uploaded certificate (entered again
// to go back, as after a restart). Material no setting reads mustn't hold
// every step back while it can't be written (T022's review).
func (h *HTTPSSettings) dropUnread(spec resource.HTTPSSpec) {
	h.dropStaged(func(m *StagedMaterial) {
		if spec.ACME == nil || spec.ACME.DNS.CredentialsSecret == "" {
			m.DNSCredentials = nil
		}
		if spec.CertificateSource != resource.CertificateImported {
			m.CertPEM, m.KeyPEM = nil, nil
		}
	})
}

// dropStaged takes out of what's staged what a change has just written
// newer; nothing is left staged once it's all gone.
func (h *HTTPSSettings) dropStaged(drop func(*StagedMaterial)) {
	h.stagedMu.Lock()
	defer h.stagedMu.Unlock()
	if h.staged == nil {
		return
	}
	drop(h.staged)
	if h.staged.empty() {
		h.staged = nil
	}
}
