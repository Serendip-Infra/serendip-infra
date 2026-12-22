package openbao

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sync/atomic"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Provider implements core/reconcile.SecretsProvider by wrapping a
// *Client -- translating a resource.Secret's Spec.Path (core/resource
// never says "mount", that's this package's own concept) into the
// ReadSecret/WriteSecret/DeleteSecret calls Client already has (spec
// 008). No new wire-protocol code -- this is composition, not a new
// client. Mirrors providers/storage/localpath.Provider's naming and
// placement exactly.
type Provider struct {
	client *Client
	// cluster, when set (WithCluster), is read by EncryptionAtRest, and
	// used to stop and start OpenBao for a platform backup (state.go).
	cluster *kubernetes.Client
	// unseal, when set (WithUnseal), unseals OpenBao again after its pod
	// restarts.
	unseal *unsealer
	// enc caches EncryptionAtRest's cluster answer (encryptionCacheFor).
	enc encryptionCache
	// caCert is the PEM CA OpenBao's TLS certificate chains to, given to
	// pods by SignIn; unset until SetCACert. CertReloader may change it
	// while SignIn reads it.
	caCert atomic.Pointer[string]
	// audit is the opt-in workload audit's state (audit.go).
	audit auditState
}

// NewProvider builds a Provider around client. Every Secret this
// Provider touches lives under DefaultKVMount -- this spec has no
// per-Secret mount selection (ADR 0009/spec 008 established one
// deployment-wide KV v2 mount; multiple mounts is out of scope).
func NewProvider(client *Client) *Provider {
	return &Provider{client: client}
}

var _ reconcile.SecretsProvider = (*Provider)(nil)

// SetCACert sets the PEM CA OpenBao's certificate chains to (Deployer's
// CACert), which SignIn gives pods. Safe to call while the Provider serves.
func (p *Provider) SetCACert(caPEM string) {
	p.caCert.Store(&caPEM)
}

// caCertPEM is the CA SetCACert last set, or "".
func (p *Provider) caCertPEM() string {
	if ca := p.caCert.Load(); ca != nil {
		return *ca
	}
	return ""
}

// storageKey is where a Secret's value lives in the KV mount: under the
// Secret's own ID, then its human path. Two Secret resources can never
// address the same value, so the authorization decided on one Secret
// covers exactly that Secret's value (spec 017 T011: a path alone, shared
// across the deployment, let a Secret in one project alias another
// project's value). Values written before this change, at the bare path,
// aren't read: falling back to them would reopen the alias.
//
// The ID is escaped as one segment, so even an ID containing "/" could
// never read as a separator (the client escapes each segment again, which
// keeps the mapping one-to-one).
func storageKey(sec resource.Secret) string {
	return url.PathEscape(sec.Metadata.ID) + "/" + sec.Spec.Path
}

// Exists reports whether a value currently exists at sec.Spec.Path,
// mapping ErrSecretNotFound to (false, nil) -- "doesn't exist" is the
// expected, non-error outcome for a Secret that's never been written
// to, not a failure.
func (p *Provider) Exists(ctx context.Context, sec resource.Secret) (bool, error) {
	err := p.retried(ctx, func() error {
		_, err := p.client.ReadSecret(ctx, DefaultKVMount, storageKey(sec))
		return err
	})
	if errors.Is(err, ErrSecretNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (p *Provider) WriteValue(ctx context.Context, sec resource.Secret, value map[string]any) error {
	_, err := p.WriteValueVersioned(ctx, sec, value)
	return err
}

var _ reconcile.SecretValueVersioner = (*Provider)(nil)

// WriteValueVersioned writes like WriteValue, answering the KV v2 version
// the write made, so Serendip's own writes are told from a workload's
// (spec 036 plan decision 14).
func (p *Provider) WriteValueVersioned(ctx context.Context, sec resource.Secret, value map[string]any) (int64, error) {
	var version int64
	err := p.retried(ctx, func() error {
		var err error
		version, err = p.client.WriteSecret(ctx, DefaultKVMount, storageKey(sec), value)
		return err
	})
	return version, err
}

// ValueVersion is the current KV v2 version of sec's value, from its
// metadata, which holds no value: 0 when there's none (never written,
// deleted or destroyed). One GET, in place of Exists' read.
func (p *Provider) ValueVersion(ctx context.Context, sec resource.Secret) (int64, error) {
	var meta SecretMetadata
	err := p.retried(ctx, func() error {
		var err error
		meta, _, err = p.client.ReadSecretMetadata(ctx, DefaultKVMount, storageKey(sec))
		return err
	})
	if err != nil {
		return 0, err
	}
	return meta.LiveVersion(), nil
}

func (p *Provider) ReadValue(ctx context.Context, sec resource.Secret) (map[string]any, error) {
	var v map[string]any
	err := p.retried(ctx, func() error {
		var err error
		v, err = p.client.ReadSecret(ctx, DefaultKVMount, storageKey(sec))
		return err
	})
	return v, err
}

func (p *Provider) Delete(ctx context.Context, sec resource.Secret) error {
	return p.retried(ctx, func() error { return p.client.DeleteSecret(ctx, DefaultKVMount, storageKey(sec)) })
}

var _ reconcile.SecretLocator = (*Provider)(nil)

// ProviderPath is where sec's value lives, as an application reading it
// itself names it (spec 036 plan decision 4): a location, never a value.
// It's the path a workload's policy grants (workloadPolicy).
func (p *Provider) ProviderPath(sec resource.Secret) string {
	return valuePath(sec)
}

// valuePath is sec's value's logical path in OpenBao: what policies name
// and what a client reads. The client escapes it again for a URL.
func valuePath(sec resource.Secret) string {
	return DefaultKVMount + "/data/" + storageKey(sec)
}

// notReady reports OpenBao being unavailable as the capability not being
// ready, so callers say so (a 503, a "not ready" condition) instead of
// failing: it passes once OpenBao is back (spec 026 T009 F2). The cause
// isn't kept: a 503's detail is the error's text, and OpenBao's or the
// API server's answer names cluster internals.
func notReady(err error) error {
	if errors.Is(err, ErrUnavailable) {
		return errSecretsStoreUnavailable
	}
	return err
}

// errSecretsStoreUnavailable is what callers see while OpenBao is
// unreachable, sealed or uninitialized.
var errSecretsStoreUnavailable = fmt.Errorf("%w: the secrets store isn't answering, or is sealed", reconcile.ErrProviderNotReady)
