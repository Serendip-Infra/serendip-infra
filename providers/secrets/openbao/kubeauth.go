package openbao

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
)

// Kubernetes auth (spec 036 plan decision 4): pods sign in to OpenBao with
// a projected ServiceAccount token, and OpenBao checks it with the API
// server's TokenReview, as its own ServiceAccount (Deployer). Facts checked
// live in T001 and T004 are in VERSIONS.md.

const (
	// KubernetesAuthMount is where the Kubernetes auth method is mounted.
	KubernetesAuthMount = "kubernetes"
	// kubernetesHost is the API server as OpenBao's pod reaches it. With
	// nothing else configured, OpenBao reviews tokens with its pod's own
	// ServiceAccount token and CA, which it re-reads as they rotate.
	kubernetesHost = "https://kubernetes.default.svc"
)

// authMountsResponse is the subset of /v1/sys/auth this package reads:
// the mounts by path, at the top level like /v1/sys/mounts
// (mountsResponse).
type authMountsResponse map[string]json.RawMessage

// kubernetesAuthConfig is the part of auth/kubernetes/config Serendip
// sets, with every field that would change whom OpenBao asks or how it
// checks a token, so a hand edit to any of them is undone.
type kubernetesAuthConfig struct {
	KubernetesHost      string   `json:"kubernetes_host"`
	KubernetesCACert    string   `json:"kubernetes_ca_cert"`
	DisableLocalCAJWT   bool     `json:"disable_local_ca_jwt"`
	TokenReviewerJWTSet bool     `json:"token_reviewer_jwt_set"`
	PEMKeys             []string `json:"pem_keys"`
}

func (c kubernetesAuthConfig) equal(o kubernetesAuthConfig) bool {
	return c.KubernetesHost == o.KubernetesHost && c.KubernetesCACert == o.KubernetesCACert &&
		c.DisableLocalCAJWT == o.DisableLocalCAJWT && c.TokenReviewerJWTSet == o.TokenReviewerJWTSet &&
		slices.Equal(c.PEMKeys, o.PEMKeys)
}

// wantKubernetesAuthConfig is the config Serendip keeps: only the host.
var wantKubernetesAuthConfig = kubernetesAuthConfig{KubernetesHost: kubernetesHost}

// EnsureKubernetesAuth turns on the Kubernetes auth method at
// KubernetesAuthMount if it's off, and writes its config if it differs
// from Serendip's. Safe to repeat: an unchanged OpenBao gets two GETs and
// no write. A config write replaces every field, so writing only the host
// also resets one edited by hand (a reviewer JWT, a CA, PEM keys).
func (c *Client) EnsureKubernetesAuth(ctx context.Context) error {
	var mounts authMountsResponse
	if _, err := c.getJSON(ctx, "/v1/sys/auth", &mounts); err != nil {
		return fmt.Errorf("list auth methods: %w", err)
	}
	if _, on := mounts[KubernetesAuthMount+"/"]; !on {
		if err := c.send(ctx, http.MethodPost, "/v1/sys/auth/"+KubernetesAuthMount, map[string]string{"type": "kubernetes"}); err != nil {
			return fmt.Errorf("turn on Kubernetes auth: %w", err)
		}
	}

	var got struct {
		Data kubernetesAuthConfig `json:"data"`
	}
	found, err := c.getJSON(ctx, "/v1/auth/"+KubernetesAuthMount+"/config", &got)
	if err != nil {
		return fmt.Errorf("read Kubernetes auth config: %w", err)
	}
	if found && got.Data.equal(wantKubernetesAuthConfig) {
		return nil
	}
	if err := c.send(ctx, http.MethodPost, "/v1/auth/"+KubernetesAuthMount+"/config", map[string]string{"kubernetes_host": kubernetesHost}); err != nil {
		return fmt.Errorf("write Kubernetes auth config: %w", err)
	}
	return nil
}

// kubernetesRole is a Kubernetes auth role as Serendip keeps it: every
// field that says who may sign in and what the token may do, so a hand
// edit to any of them is undone. A role update only changes the fields it
// names, so a write sends all of them. alias_name_source is left out on
// purpose: it names the identity alias a login makes and grants nothing,
// and changing it on a role in use would split the alias.
type kubernetesRole struct {
	BoundServiceAccountNames             []string `json:"bound_service_account_names"`
	BoundServiceAccountNamespaces        []string `json:"bound_service_account_namespaces"`
	BoundServiceAccountNamespaceSelector string   `json:"bound_service_account_namespace_selector"`
	Audience                             string   `json:"audience"`
	TokenPolicies                        []string `json:"token_policies"`
	TokenTTL                             int64    `json:"token_ttl"`
	TokenMaxTTL                          int64    `json:"token_max_ttl"`
	TokenExplicitMaxTTL                  int64    `json:"token_explicit_max_ttl"`
	TokenPeriod                          int64    `json:"token_period"`
	TokenNumUses                         int64    `json:"token_num_uses"`
	TokenBoundCIDRs                      []string `json:"token_bound_cidrs"`
	TokenStrictlyBindIP                  bool     `json:"token_strictly_bind_ip"`
	TokenNoDefaultPolicy                 bool     `json:"token_no_default_policy"`
	TokenType                            string   `json:"token_type"`
}

func (r kubernetesRole) equal(o kubernetesRole) bool {
	return slices.Equal(r.BoundServiceAccountNames, o.BoundServiceAccountNames) &&
		slices.Equal(r.BoundServiceAccountNamespaces, o.BoundServiceAccountNamespaces) &&
		r.BoundServiceAccountNamespaceSelector == o.BoundServiceAccountNamespaceSelector &&
		r.Audience == o.Audience &&
		slices.Equal(r.TokenPolicies, o.TokenPolicies) &&
		r.TokenTTL == o.TokenTTL && r.TokenMaxTTL == o.TokenMaxTTL &&
		r.TokenExplicitMaxTTL == o.TokenExplicitMaxTTL && r.TokenPeriod == o.TokenPeriod &&
		r.TokenNumUses == o.TokenNumUses &&
		slices.Equal(r.TokenBoundCIDRs, o.TokenBoundCIDRs) &&
		r.TokenStrictlyBindIP == o.TokenStrictlyBindIP &&
		r.TokenNoDefaultPolicy == o.TokenNoDefaultPolicy &&
		r.TokenType == o.TokenType
}

func kubernetesRolePath(name string) string {
	return "/v1/auth/" + KubernetesAuthMount + "/role/" + url.PathEscape(name)
}

// ReadKubernetesRole reads a role; found is false when there's none.
func (c *Client) ReadKubernetesRole(ctx context.Context, name string) (role kubernetesRole, found bool, err error) {
	var got struct {
		Data kubernetesRole `json:"data"`
	}
	found, err = c.getJSON(ctx, kubernetesRolePath(name), &got)
	return got.Data, found, err
}

// WriteKubernetesRole creates or replaces a role.
func (c *Client) WriteKubernetesRole(ctx context.Context, name string, role kubernetesRole) error {
	return c.send(ctx, http.MethodPost, kubernetesRolePath(name), role)
}

// DeleteKubernetesRole removes a role. A missing one counts as done.
func (c *Client) DeleteKubernetesRole(ctx context.Context, name string) error {
	return c.send(ctx, http.MethodDelete, kubernetesRolePath(name), nil)
}
