package openbao

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Encryption at rest is read from what the API server actually does (bug
// #403, RP-096). Its /metrics count every Secret it writes to storage, by
// the transformer that wrote it:
//
//	apiserver_storage_transformation_operations_total{resource="secrets",
//	  status="OK",transformation_type="to_storage",
//	  transformer_prefix="k8s:enc:aescbc:v1:"} 77
//
// A "k8s:enc:…" prefix is an encrypting provider, and "identity" is plain.
// Changing the setting needs an API server restart, which resets the
// counters, so they describe the current setting. An API server with no
// encryption configuration records no transformations at all (kind).
//
// spec 026 read K3s's node annotation k3s.io/encryption-config-hash
// instead, but K3s sets it once and never changes it, so `on` outlived
// `k3s secrets-encrypt disable` (checked on the L480, 2026-11-28).
const (
	transformationMetric = "apiserver_storage_transformation_operations_total{"
	encryptingPrefix     = "k8s:enc:"
	identityPrefix       = "identity"
	// probeSecret is written when the API server hasn't stored a Secret
	// since it started, so the counters have something to say. It holds
	// no data.
	probeSecret = "serendip-encryption-probe"
	// encryptionCacheFor bounds how often /metrics (megabytes on a busy
	// node) is read: the console asks every minute.
	encryptionCacheFor = 5 * time.Minute
)

// Reasons EncryptionAtRest answers with.
const (
	reasonEncrypting           = "EncryptingWrites"
	reasonPlainWrites          = "PlainWrites"
	reasonNoEncryptionConfig   = "NoEncryptionConfig"
	reasonMixedWrites          = "MixedWrites"
	reasonMetricsNotReadable   = "MetricsNotReadable"
	reasonNoSecretWritesProbed = "NoSecretWrites"
)

// encryptionCache holds the last cluster answer.
type encryptionCache struct {
	mu     sync.Mutex
	at     time.Time
	report reconcile.EncryptionReport
}

// WithCluster gives the Provider the cluster its delivered values rest in,
// for EncryptionAtRest. Without it the report is unknown.
func (p *Provider) WithCluster(c *kubernetes.Client) *Provider {
	p.cluster = c
	return p
}

var _ reconcile.EncryptionReporter = (*Provider)(nil)

// EncryptionAtRest asks OpenBao's health first: sealed, uninitialized or
// unreachable is the capability not being ready (spec 026 T009 F3), so
// GET /v1/secrets/status's ready follows OpenBao, not only serendipd's
// start. With WithUnseal, a sealed OpenBao is unsealed first. Then it
// reports how the cluster's API server stores Secrets (above), at most
// once every encryptionCacheFor.
func (p *Provider) EncryptionAtRest(ctx context.Context) (reconcile.EncryptionReport, error) {
	if p.client != nil {
		h, err := p.client.Health(ctx)
		if err != nil {
			return reconcile.EncryptionReport{}, notReady(err)
		}
		// Sealed is a chance to unseal (plan decision 13): a status read
		// then recovers OpenBao, as a value read would.
		if (h.Sealed || !h.Initialized) && !p.recovered(ctx) {
			return reconcile.EncryptionReport{}, errSecretsStoreUnavailable
		}
	}
	if p.cluster == nil {
		return reconcile.EncryptionNotReported(), nil
	}
	// The lock is held across the read, so concurrent status reads wait
	// for one answer rather than each streaming /metrics; ctx bounds it.
	p.enc.mu.Lock()
	defer p.enc.mu.Unlock()
	if !p.enc.at.IsZero() && time.Since(p.enc.at) < encryptionCacheFor {
		return p.enc.report, nil
	}
	r, err := p.clusterEncryption(ctx)
	if err != nil {
		return reconcile.EncryptionReport{}, err
	}
	p.enc.at, p.enc.report = time.Now(), r
	return r, nil
}

// clusterEncryption reads the counters, and when no Secret has been
// written since the API server started, writes the probe and reads again.
func (p *Provider) clusterEncryption(ctx context.Context) (reconcile.EncryptionReport, error) {
	ops, err := p.secretWrites(ctx)
	if isForbidden(err) {
		return reconcile.EncryptionReport{
			State:   reconcile.EncryptionAtRestUnknown,
			Reason:  reasonMetricsNotReadable,
			Message: "the cluster's API server doesn't let Serendip read its metrics, so how it stores Secrets isn't known",
		}, nil
	}
	if err != nil {
		return reconcile.EncryptionReport{}, fmt.Errorf("openbao: encryption at rest: read API server metrics: %w", err)
	}
	if r, ok := encryptionFromWrites(ops); ok {
		return r, nil
	}
	probe := kubernetes.Object{APIVersion: "v1", Kind: "Secret",
		Metadata: kubernetes.ObjectMeta{Name: probeSecret, Namespace: Namespace,
			Annotations: map[string]string{"serendip.dev/probed-at": time.Now().UTC().Format(time.RFC3339Nano)}}}
	if _, err := p.cluster.Apply(ctx, "/api/v1/namespaces/"+Namespace+"/secrets/"+probeSecret, probe, "serendipd"); err != nil {
		return reconcile.EncryptionReport{
			State:   reconcile.EncryptionAtRestUnknown,
			Reason:  reasonNoSecretWritesProbed,
			Message: "the API server hasn't stored a Secret since it started, and Serendip couldn't write one to find out",
		}, nil
	}
	if ops, err = p.secretWrites(ctx); err != nil {
		return reconcile.EncryptionReport{}, fmt.Errorf("openbao: encryption at rest: read API server metrics: %w", err)
	}
	if r, ok := encryptionFromWrites(ops); ok {
		return r, nil
	}
	// A Secret was just stored and no transformer counted it: the API
	// server has no encryption configuration.
	return reconcile.EncryptionReport{
		State:   reconcile.EncryptionAtRestOff,
		Reason:  reasonNoEncryptionConfig,
		Message: "the cluster's API server has no encryption configuration, so Secrets rest unencrypted in its datastore",
	}, nil
}

// secretWrites streams the API server's /metrics and returns the Secret
// writes it counted, by transformer prefix. Only matching lines are kept.
func (p *Provider) secretWrites(ctx context.Context) (map[string]float64, error) {
	body, err := p.cluster.Stream(ctx, "/metrics")
	if err != nil {
		return nil, err
	}
	defer body.Close()
	return parseSecretWrites(body)
}

func parseSecretWrites(r io.Reader) (map[string]float64, error) {
	ops := map[string]float64{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, transformationMetric) {
			continue
		}
		labels, value, ok := strings.Cut(strings.TrimPrefix(line, transformationMetric), "} ")
		if !ok {
			continue
		}
		l := metricLabels(labels)
		if l["resource"] != "secrets" || l["transformation_type"] != "to_storage" || l["status"] != "OK" {
			continue
		}
		n, err := strconv.ParseFloat(strings.Fields(value)[0], 64)
		if err != nil || n <= 0 {
			continue
		}
		ops[l["transformer_prefix"]] += n
	}
	return ops, sc.Err()
}

// metricLabels parses `a="x",b="y"` (values here hold no quotes or commas).
func metricLabels(s string) map[string]string {
	out := map[string]string{}
	for _, kv := range strings.Split(s, ",") {
		k, v, ok := strings.Cut(kv, "=")
		if ok {
			out[k] = strings.Trim(v, `"`)
		}
	}
	return out
}

// encryptionFromWrites decides from the counted writes; false means none
// were counted, so it can't tell yet.
func encryptionFromWrites(ops map[string]float64) (reconcile.EncryptionReport, bool) {
	var providers []string
	for prefix := range ops {
		if name, ok := strings.CutPrefix(prefix, encryptingPrefix); ok {
			providers = append(providers, strings.SplitN(name, ":", 2)[0])
		}
	}
	slices.Sort(providers)
	providers = slices.Compact(providers)
	plain := ops[identityPrefix] > 0
	switch {
	case len(providers) > 0 && !plain:
		return reconcile.EncryptionReport{
			State:  reconcile.EncryptionAtRestOn,
			Reason: reasonEncrypting,
			Message: fmt.Sprintf("the API server encrypts every Secret it has written since it started (%s). Secrets written before encryption was turned on stay plain until rewritten; "+
				"on K3s the key is on the server's own disk, so this protects a copied datastore, not a stolen disk", strings.Join(providers, ", ")),
		}, true
	case plain && len(providers) == 0:
		return reconcile.EncryptionReport{
			State:   reconcile.EncryptionAtRestOff,
			Reason:  reasonPlainWrites,
			Message: "the API server stores Secrets unencrypted (its encryption configuration starts with identity); operations.md, \"Secrets encryption at rest\", turns it on",
		}, true
	case plain:
		return reconcile.EncryptionReport{
			State:   reconcile.EncryptionAtRestUnknown,
			Reason:  reasonMixedWrites,
			Message: "since it started, the API server has stored some Secrets encrypted and some plain, so some may be unencrypted",
		}, true
	}
	return reconcile.EncryptionReport{}, false
}

func isForbidden(err error) bool {
	var se *kubernetes.StatusError
	return errors.As(err, &se) && (se.Code == 401 || se.Code == 403)
}
