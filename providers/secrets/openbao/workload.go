package openbao

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
)

// Workload access (spec 036 plan decision 4): each identity gets one ACL
// policy and one Kubernetes auth role, both named workloadName(principal).
// Core works out the grants; this file turns them into OpenBao paths.

const (
	// workloadAudience is the audience a pod's projected token carries.
	// Only OpenBao accepts it, so the token is useless against the API
	// server.
	workloadAudience = "serendip-secrets"
	// workloadTokenTTL and workloadTokenMaxTTL bound the OpenBao token a
	// login gives. Removing access deletes the policy, which ends what an
	// issued token may do at once; the TTL only bounds the token itself.
	workloadTokenTTL    = 15 * time.Minute
	workloadTokenMaxTTL = time.Hour
	// workloadNamePrefix starts every identity's policy and role name.
	workloadNamePrefix = "serendip-wl-"
	// maxPrincipalIDLen bounds a principal ID used in a name.
	maxPrincipalIDLen = 64
	// WorkloadPodLabel marks a pod with an identity, so the network policy
	// in front of OpenBao (spec 036 plan decision 7) lets it in. Anyone who
	// may create a pod can set it: the Kubernetes sign-in and the role
	// remain the gate.
	WorkloadPodLabel = "serendip.dev/identity"
)

var _ reconcile.WorkloadAccessProvider = (*Provider)(nil)

// errBadWorkloadAccess is a WorkloadAccess this provider can't turn into
// access rules: a caller's mistake, not OpenBao's.
var errBadWorkloadAccess = errors.New("openbao: workload access")

// workloadName is the policy and role name for an identity.
func workloadName(principalID string) string {
	return workloadNamePrefix + principalID
}

// checkPrincipalID refuses an ID that couldn't be a policy or role name
// segment: principal IDs are UUIDs (core/id), so lowercase letters, digits
// and hyphens only.
func checkPrincipalID(id string) error {
	if id == "" || len(id) > maxPrincipalIDLen {
		return fmt.Errorf("%w: principal ID must be 1 to %d characters", errBadWorkloadAccess, maxPrincipalIDLen)
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return fmt.Errorf("%w: principal ID %q may hold only lowercase letters, digits and hyphens", errBadWorkloadAccess, id)
		}
	}
	return nil
}

// policyRule is one path's rule in an ACL policy.
type policyRule struct {
	Capabilities []string `json:"capabilities"`
}

var (
	readCapabilities = []string{"read"}
	// readWriteCapabilities write a new version of a value (spec 036 plan
	// decision 14). Never delete, destroy or any metadata/ path: deleting
	// a Secret stays a Serendip operation behind its approval.
	readWriteCapabilities = []string{"read", "create", "update"}
)

// workloadPolicy is the ACL policy for a's grants, in OpenBao's JSON
// policy form, so no path is quoted by hand. The same grants always give
// the same text (paths sorted, no HTML escaping), which is what the
// read-back compares.
//
// A grant names a Secret, and its path is the Secret's own value
// (valuePath). Policy syntax in a user's path (RP-204):
//   - A trailing "*" or a "+" segment widens the rule only within the
//     Secret's own prefix: storageKey starts with the Secret's ID, and
//     a Secret path has no empty, "." or ".." segment. No other value
//     lives there, and the literal value still matches.
//   - "{{" makes the path a template, which never matches the literal
//     value (checked live in T004), so such a grant is refused rather
//     than written as a rule that silently grants nothing.
func workloadPolicy(a reconcile.WorkloadAccess) (string, error) {
	paths := map[string]policyRule{}
	for _, g := range a.Grants {
		if g.Capability != reconcile.CapabilitySecrets {
			return "", fmt.Errorf("%w: OpenBao gives no access for capability %q", errBadWorkloadAccess, g.Capability)
		}
		var caps []string
		switch g.Access {
		case reconcile.AccessRead:
			caps = readCapabilities
		case reconcile.AccessReadWrite:
			caps = readWriteCapabilities
		default:
			return "", fmt.Errorf("%w: unknown access %q for Secret %s", errBadWorkloadAccess, g.Access, g.Resource.Metadata.ID)
		}
		if g.Resource.Metadata.ID == "" {
			return "", fmt.Errorf("%w: a grant names a Secret without an ID", errBadWorkloadAccess)
		}
		path := valuePath(g.Resource)
		if strings.Contains(path, "{{") {
			return "", fmt.Errorf("%w: Secret %s's path holds \"{{\", which OpenBao reads as a policy template, so a workload can't be given it", errBadWorkloadAccess, g.Resource.Metadata.ID)
		}
		// Two grants on one Secret: the wider wins.
		if prev, ok := paths[path]; ok && len(prev.Capabilities) > len(caps) {
			continue
		}
		paths[path] = policyRule{Capabilities: caps}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(map[string]any{"path": paths}); err != nil {
		return "", fmt.Errorf("openbao: encode policy: %w", err)
	}
	return string(bytes.TrimSuffix(buf.Bytes(), []byte("\n"))), nil
}

// workloadRole is the Kubernetes auth role for a: exactly one
// ServiceAccount in one namespace, tokens with workloadAudience only, and
// only a's own policy. Every other field is set to OpenBao's default, so
// a hand edit (a namespace selector, a periodic token) is undone.
func workloadRole(a reconcile.WorkloadAccess) kubernetesRole {
	return kubernetesRole{
		BoundServiceAccountNames:      []string{a.Subject},
		BoundServiceAccountNamespaces: []string{a.Partition},
		Audience:                      workloadAudience,
		TokenPolicies:                 []string{workloadName(a.PrincipalID)},
		TokenTTL:                      int64(workloadTokenTTL / time.Second),
		TokenMaxTTL:                   int64(workloadTokenMaxTTL / time.Second),
		TokenBoundCIDRs:               []string{},
		TokenType:                     "default",
	}
}

func checkWorkloadAccess(a reconcile.WorkloadAccess) error {
	if err := checkPrincipalID(a.PrincipalID); err != nil {
		return err
	}
	if a.Partition == "" || a.Subject == "" {
		return fmt.Errorf("%w: principal %s has no platform identity yet", errBadWorkloadAccess, a.PrincipalID)
	}
	return nil
}

// EnsureWorkloadAccess makes a's policy and role match a. Each is read
// back and written only on a difference, so an unchanged call is two GETs
// and a hand edit or a rebuilt OpenBao is repaired. The policy goes first:
// a role never names a policy that doesn't exist yet.
func (p *Provider) EnsureWorkloadAccess(ctx context.Context, a reconcile.WorkloadAccess) error {
	if err := checkWorkloadAccess(a); err != nil {
		return err
	}
	policy, err := workloadPolicy(a)
	if err != nil {
		return err
	}
	name := workloadName(a.PrincipalID)
	role := workloadRole(a)
	return p.retried(ctx, func() error {
		got, found, err := p.client.ReadPolicy(ctx, name)
		if err != nil {
			return fmt.Errorf("openbao: read policy %s: %w", name, err)
		}
		if !found || got != policy {
			if err := p.client.WritePolicy(ctx, name, policy); err != nil {
				return fmt.Errorf("openbao: write policy %s: %w", name, err)
			}
		}
		gotRole, found, err := p.client.ReadKubernetesRole(ctx, name)
		if err != nil {
			return fmt.Errorf("openbao: read role %s: %w", name, err)
		}
		if !found || !gotRole.equal(role) {
			if err := p.client.WriteKubernetesRole(ctx, name, role); err != nil {
				return fmt.Errorf("openbao: write role %s: %w", name, err)
			}
		}
		return nil
	})
}

// DeleteWorkloadAccess removes an identity's role, so no new login works,
// then its policy, which ends what tokens already issued may reach. Both
// missing counts as done.
func (p *Provider) DeleteWorkloadAccess(ctx context.Context, principalID string) error {
	if err := checkPrincipalID(principalID); err != nil {
		return err
	}
	name := workloadName(principalID)
	return p.retried(ctx, func() error {
		if err := p.client.DeleteKubernetesRole(ctx, name); err != nil {
			return fmt.Errorf("openbao: delete role %s: %w", name, err)
		}
		if err := p.client.DeletePolicy(ctx, name); err != nil {
			return fmt.Errorf("openbao: delete policy %s: %w", name, err)
		}
		return nil
	})
}

// workloadAddress is OpenBao as pods reach it, through its Service.
var workloadAddress = fmt.Sprintf("https://%s.%s.svc:%d", ServiceName, Namespace, ListenPort)

// errNoTLS is SignIn before OpenBao serves TLS: pods reach it only over
// TLS, with the CA its certificate chains to.
var errNoTLS = fmt.Errorf("%w: the secrets store doesn't serve TLS yet, so pods can't sign in to it", reconcile.ErrProviderNotReady)

// SignIn is how a's pods sign in: Kubernetes auth with a's role, over TLS
// with the CA. BAO_ADDR and BAO_CACERT let OpenBao's (and Vault's)
// standard clients find it, and trust it, unchanged. The pods carry
// WorkloadPodLabel. It calls nothing: the role is EnsureWorkloadAccess's.
// Without the CA (OpenBao not on TLS yet) it's ErrProviderNotReady, so no
// pod is given an address it can't reach.
func (p *Provider) SignIn(_ context.Context, a reconcile.WorkloadAccess) (reconcile.SignIn, error) {
	if err := checkPrincipalID(a.PrincipalID); err != nil {
		return reconcile.SignIn{}, err
	}
	ca := p.caCertPEM()
	if ca == "" {
		return reconcile.SignIn{}, errNoTLS
	}
	return reconcile.SignIn{
		Address:       workloadAddress,
		AuthPath:      "auth/" + KubernetesAuthMount + "/login",
		Role:          workloadName(a.PrincipalID),
		Audience:      workloadAudience,
		CACert:        ca,
		Env:           map[string]string{"BAO_ADDR": workloadAddress},
		CACertFileEnv: []string{"BAO_CACERT"},
		PodLabels:     map[string]string{WorkloadPodLabel: "true"},
	}, nil
}
