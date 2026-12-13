package openbao

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// fakeBaoAccess is an in-memory OpenBao for the auth, policy and role routes,
// answering as OpenBao 2.7.1 did when checked live (T004): a config write
// replaces every field, a role write changes only the fields it names, a
// missing object's GET is 404 and its DELETE succeeds.
type fakeBaoAccess struct {
	t  *testing.T
	mu sync.Mutex

	authOn   bool
	config   *kubernetesAuthConfig
	policies map[string]string
	roles    map[string]*kubernetesRole
	// writes is every request that isn't a GET, as "METHOD path".
	writes []string
	// unavailable answers every request 503 (sealed).
	unavailable bool
}

func newFakeBaoAccess(t *testing.T) (*fakeBaoAccess, *Client) {
	f := &fakeBaoAccess{t: t, policies: map[string]string{}, roles: map[string]*kubernetesRole{}}
	client, _ := newTestServerClient(t, f.serve)
	return f, client
}

func (f *fakeBaoAccess) writeLog() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.writes)
}

func (f *fakeBaoAccess) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.unavailable {
		http.Error(w, `{"errors":["Vault is sealed"]}`, http.StatusServiceUnavailable)
		return
	}
	if r.Method != http.MethodGet {
		f.writes = append(f.writes, r.Method+" "+r.URL.Path)
	}
	reply := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	}
	const rolePrefix, policyPrefix = "/v1/auth/kubernetes/role/", "/v1/sys/policies/acl/"
	switch p := r.URL.Path; {
	case p == "/v1/sys/auth" && r.Method == http.MethodGet:
		mounts := map[string]any{"token/": map[string]string{"type": "token"}}
		if f.authOn {
			mounts["kubernetes/"] = map[string]string{"type": "kubernetes"}
		}
		reply(mounts)
	case p == "/v1/sys/auth/kubernetes" && r.Method == http.MethodPost:
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		if f.authOn || body["type"] != "kubernetes" {
			http.Error(w, `{"errors":["path is already in use"]}`, http.StatusBadRequest)
			return
		}
		f.authOn = true
		w.WriteHeader(http.StatusNoContent)
	case strings.HasPrefix(p, "/v1/auth/kubernetes/") && !f.authOn:
		http.Error(w, `{"errors":["no handler for route"]}`, http.StatusNotFound)
	case p == "/v1/auth/kubernetes/config":
		switch r.Method {
		case http.MethodGet:
			if f.config == nil {
				http.NotFound(w, r)
				return
			}
			reply(map[string]any{"data": f.config})
		case http.MethodPost:
			var c kubernetesAuthConfig // a write replaces every field
			json.NewDecoder(r.Body).Decode(&c)
			f.config = &c
			w.WriteHeader(http.StatusNoContent)
		}
	case strings.HasPrefix(p, rolePrefix):
		name := strings.TrimPrefix(p, rolePrefix)
		switch r.Method {
		case http.MethodGet:
			role, ok := f.roles[name]
			if !ok {
				http.NotFound(w, r)
				return
			}
			reply(map[string]any{"data": role})
		case http.MethodPost:
			role, ok := f.roles[name]
			if !ok {
				role = &kubernetesRole{TokenType: "default", TokenBoundCIDRs: []string{}}
			}
			json.NewDecoder(r.Body).Decode(role) // fields not named are kept
			f.roles[name] = role
			w.WriteHeader(http.StatusNoContent)
		case http.MethodDelete:
			delete(f.roles, name)
			w.WriteHeader(http.StatusNoContent)
		}
	case strings.HasPrefix(p, policyPrefix):
		name := strings.TrimPrefix(p, policyPrefix)
		switch r.Method {
		case http.MethodGet:
			text, ok := f.policies[name]
			if !ok {
				http.NotFound(w, r)
				return
			}
			reply(map[string]any{"data": map[string]any{"name": name, "policy": text, "version": 1}})
		case http.MethodPut:
			var body map[string]string
			json.NewDecoder(r.Body).Decode(&body)
			f.policies[name] = body["policy"]
			w.WriteHeader(http.StatusNoContent)
		case http.MethodDelete:
			delete(f.policies, name)
			w.WriteHeader(http.StatusNoContent)
		}
	default:
		f.t.Errorf("fakeBaoAccess: unexpected %s %s", r.Method, p)
		w.WriteHeader(http.StatusInternalServerError)
	}
}

func secretWithID(id, path string) resource.Secret {
	return resource.Secret{Metadata: resource.Metadata{ID: id}, Spec: resource.SecretSpec{Path: path}}
}

const testPrincipal = "0194f1a2-7b3c-7d4e-8f90-a1b2c3d4e5f6"

func testAccess(grants ...reconcile.WorkloadGrant) reconcile.WorkloadAccess {
	return reconcile.WorkloadAccess{PrincipalID: testPrincipal, Partition: "dp-ns", Subject: "web-identity", Grants: grants}
}

func secretGrant(sec resource.Secret, access reconcile.GrantAccess) reconcile.WorkloadGrant {
	return reconcile.WorkloadGrant{Capability: reconcile.CapabilitySecrets, Resource: sec, Access: access}
}

// The policy names each Secret's exact value path, with read for a read
// grant and read, create, update for a read-write one.
func TestWorkloadPolicy_ExactPathsAndCapabilities(t *testing.T) {
	db := secretWithID("sec-a", "app/db")
	api := secretWithID("sec-b", "api-key")
	cases := []struct {
		name   string
		grants []reconcile.WorkloadGrant
		want   string
	}{
		{"no grants", nil, `{"path":{}}`},
		{"read", []reconcile.WorkloadGrant{secretGrant(db, reconcile.AccessRead)},
			`{"path":{"secret/data/sec-a/app/db":{"capabilities":["read"]}}}`},
		{"read-write", []reconcile.WorkloadGrant{secretGrant(db, reconcile.AccessReadWrite)},
			`{"path":{"secret/data/sec-a/app/db":{"capabilities":["read","create","update"]}}}`},
		{"two Secrets, sorted by path", []reconcile.WorkloadGrant{secretGrant(db, reconcile.AccessRead), secretGrant(api, reconcile.AccessReadWrite)},
			`{"path":{"secret/data/sec-a/app/db":{"capabilities":["read"]},"secret/data/sec-b/api-key":{"capabilities":["read","create","update"]}}}`},
		{"one Secret twice: the wider wins, either order",
			[]reconcile.WorkloadGrant{secretGrant(db, reconcile.AccessReadWrite), secretGrant(db, reconcile.AccessRead)},
			`{"path":{"secret/data/sec-a/app/db":{"capabilities":["read","create","update"]}}}`},
		{"quotes and HTML characters stay literal",
			[]reconcile.WorkloadGrant{secretGrant(secretWithID("sec-c", `a"b/<c>&d`), reconcile.AccessRead)},
			`{"path":{"secret/data/sec-c/a\"b/<c>&d":{"capabilities":["read"]}}}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := workloadPolicy(testAccess(c.grants...))
			if err != nil {
				t.Fatalf("workloadPolicy() = %v", err)
			}
			if got != c.want {
				t.Errorf("policy =\n%s\nwant\n%s", got, c.want)
			}
			// The text is what OpenBao stores and the read-back compares,
			// so it must come out the same every time.
			if again, _ := workloadPolicy(testAccess(c.grants...)); again != got {
				t.Errorf("policy not deterministic: %s vs %s", got, again)
			}
		})
	}
	// Same grants in the other order: same text.
	a, _ := workloadPolicy(testAccess(secretGrant(db, reconcile.AccessRead), secretGrant(db, reconcile.AccessReadWrite)))
	b, _ := workloadPolicy(testAccess(secretGrant(db, reconcile.AccessReadWrite), secretGrant(db, reconcile.AccessRead)))
	if a != b {
		t.Errorf("order changed the policy: %s vs %s", a, b)
	}
}

// No grant ever gives delete, destroy or a metadata/ path: deleting a
// value stays a Serendip operation (spec 036 plan decision 14).
func TestWorkloadPolicy_NeverDelete(t *testing.T) {
	for _, access := range []reconcile.GrantAccess{reconcile.AccessRead, reconcile.AccessReadWrite} {
		text, err := workloadPolicy(testAccess(secretGrant(secretWithID("sec-a", "x"), access)))
		if err != nil {
			t.Fatalf("%s: %v", access, err)
		}
		var doc struct {
			Path map[string]policyRule `json:"path"`
		}
		if err := json.Unmarshal([]byte(text), &doc); err != nil {
			t.Fatalf("%s: policy isn't JSON: %v", access, err)
		}
		for path, rule := range doc.Path {
			if !strings.HasPrefix(path, "secret/data/") {
				t.Errorf("%s: path %q outside secret/data/", access, path)
			}
			for _, c := range rule.Capabilities {
				if !slices.Contains([]string{"read", "create", "update"}, c) {
					t.Errorf("%s: capability %q on %s", access, c, path)
				}
			}
		}
	}
}

func TestWorkloadPolicy_Refuses(t *testing.T) {
	cases := map[string]reconcile.WorkloadGrant{
		"another capability": {Capability: "databases", Resource: secretWithID("s", "x"), Access: reconcile.AccessRead},
		"unknown access":     {Capability: reconcile.CapabilitySecrets, Resource: secretWithID("s", "x"), Access: "admin"},
		"no Secret ID":       {Capability: reconcile.CapabilitySecrets, Resource: secretWithID("", "x"), Access: reconcile.AccessRead},
		// OpenBao reads "{{" as a template, which never matches the
		// literal value (checked live in T004).
		"a template in the path": {Capability: reconcile.CapabilitySecrets, Resource: secretWithID("s", "a/{{identity.entity.id}}"), Access: reconcile.AccessRead},
	}
	for name, g := range cases {
		if _, err := workloadPolicy(testAccess(g)); !errors.Is(err, errBadWorkloadAccess) {
			t.Errorf("%s: err = %v, want errBadWorkloadAccess", name, err)
		}
	}
}

// Ensure writes the policy and a role bound to exactly one ServiceAccount
// in one namespace, with the identity's audience and only its policy.
func TestEnsureWorkloadAccess_WritesPolicyAndRole(t *testing.T) {
	f, client := newFakeBaoAccess(t)
	f.authOn = true
	p := NewProvider(client)
	a := testAccess(secretGrant(secretWithID("sec-a", "app/db"), reconcile.AccessRead))

	if err := p.EnsureWorkloadAccess(context.Background(), a); err != nil {
		t.Fatalf("EnsureWorkloadAccess() = %v", err)
	}
	name := "serendip-wl-" + testPrincipal
	if want := `{"path":{"secret/data/sec-a/app/db":{"capabilities":["read"]}}}`; f.policies[name] != want {
		t.Errorf("policy = %s, want %s", f.policies[name], want)
	}
	role := f.roles[name]
	if role == nil {
		t.Fatalf("no role %s; roles = %v", name, f.roles)
	}
	want := kubernetesRole{
		BoundServiceAccountNames:      []string{"web-identity"},
		BoundServiceAccountNamespaces: []string{"dp-ns"},
		Audience:                      "serendip-secrets",
		TokenPolicies:                 []string{name},
		TokenTTL:                      900,
		TokenMaxTTL:                   3600,
		TokenBoundCIDRs:               []string{},
		TokenType:                     "default",
	}
	if !role.equal(want) {
		t.Errorf("role = %+v, want %+v", *role, want)
	}
	// The policy is written before the role that names it.
	if got := f.writeLog(); len(got) != 2 || !strings.HasPrefix(got[0], "PUT /v1/sys/policies/acl/") || !strings.HasPrefix(got[1], "POST /v1/auth/kubernetes/role/") {
		t.Errorf("writes = %v, want the policy then the role", got)
	}
}

// An unchanged Ensure reads both back and writes nothing (criterion 11).
func TestEnsureWorkloadAccess_UnchangedWritesNothing(t *testing.T) {
	f, client := newFakeBaoAccess(t)
	f.authOn = true
	p := NewProvider(client)
	a := testAccess(secretGrant(secretWithID("sec-a", "app/db"), reconcile.AccessReadWrite))
	if err := p.EnsureWorkloadAccess(context.Background(), a); err != nil {
		t.Fatalf("first Ensure = %v", err)
	}
	before := len(f.writeLog())
	for range 3 {
		if err := p.EnsureWorkloadAccess(context.Background(), a); err != nil {
			t.Fatalf("repeat Ensure = %v", err)
		}
	}
	if got := f.writeLog()[before:]; len(got) != 0 {
		t.Errorf("unchanged Ensure wrote %v", got)
	}
}

// A grant change rewrites the policy only; the binding is unchanged.
func TestEnsureWorkloadAccess_GrantChangeRewritesPolicyOnly(t *testing.T) {
	f, client := newFakeBaoAccess(t)
	f.authOn = true
	p := NewProvider(client)
	sec := secretWithID("sec-a", "app/db")
	if err := p.EnsureWorkloadAccess(context.Background(), testAccess(secretGrant(sec, reconcile.AccessRead))); err != nil {
		t.Fatal(err)
	}
	before := len(f.writeLog())
	if err := p.EnsureWorkloadAccess(context.Background(), testAccess()); err != nil {
		t.Fatal(err)
	}
	got := f.writeLog()[before:]
	if len(got) != 1 || !strings.HasPrefix(got[0], "PUT /v1/sys/policies/acl/") {
		t.Errorf("writes = %v, want one policy write", got)
	}
	if f.policies["serendip-wl-"+testPrincipal] != `{"path":{}}` {
		t.Errorf("policy = %s, want no paths", f.policies["serendip-wl-"+testPrincipal])
	}
}

// A hand edit to the policy or to any role field Serendip owns is undone
// by the next Ensure, including fields the role write must name to reset
// (OpenBao keeps fields an update leaves out).
func TestEnsureWorkloadAccess_RestoresHandEdits(t *testing.T) {
	name := "serendip-wl-" + testPrincipal
	edits := map[string]func(f *fakeBaoAccess){
		"policy widened": func(f *fakeBaoAccess) {
			f.policies[name] = `{"path":{"secret/data/*":{"capabilities":["read","delete"]}}}`
		},
		"policy deleted": func(f *fakeBaoAccess) { delete(f.policies, name) },
		"role deleted":   func(f *fakeBaoAccess) { delete(f.roles, name) },
		"another ServiceAccount": func(f *fakeBaoAccess) {
			f.roles[name].BoundServiceAccountNames = []string{"web-identity", "other"}
		},
		"any namespace": func(f *fakeBaoAccess) { f.roles[name].BoundServiceAccountNamespaces = []string{"*"} },
		"namespace selector": func(f *fakeBaoAccess) {
			f.roles[name].BoundServiceAccountNamespaceSelector = `{"matchLabels":{"a":"b"}}`
		},
		"another audience":  func(f *fakeBaoAccess) { f.roles[name].Audience = "" },
		"another policy":    func(f *fakeBaoAccess) { f.roles[name].TokenPolicies = []string{name, "root"} },
		"periodic token":    func(f *fakeBaoAccess) { f.roles[name].TokenPeriod = 86400 },
		"longer TTL":        func(f *fakeBaoAccess) { f.roles[name].TokenMaxTTL = 0 },
		"no default policy": func(f *fakeBaoAccess) { f.roles[name].TokenNoDefaultPolicy = true },
		"CIDR bound":        func(f *fakeBaoAccess) { f.roles[name].TokenBoundCIDRs = []string{"10.0.0.0/8"} },
	}
	for what, edit := range edits {
		t.Run(what, func(t *testing.T) {
			f, client := newFakeBaoAccess(t)
			f.authOn = true
			p := NewProvider(client)
			a := testAccess(secretGrant(secretWithID("sec-a", "app/db"), reconcile.AccessRead))
			if err := p.EnsureWorkloadAccess(context.Background(), a); err != nil {
				t.Fatal(err)
			}
			wantPolicy, wantRole := f.policies[name], *f.roles[name]
			edit(f)
			before := len(f.writeLog())
			if err := p.EnsureWorkloadAccess(context.Background(), a); err != nil {
				t.Fatalf("Ensure after edit = %v", err)
			}
			if f.policies[name] != wantPolicy {
				t.Errorf("policy = %s, want %s", f.policies[name], wantPolicy)
			}
			if r := f.roles[name]; r == nil || !r.equal(wantRole) {
				t.Errorf("role = %+v, want %+v", r, wantRole)
			}
			if got := f.writeLog()[before:]; len(got) != 1 {
				t.Errorf("writes = %v, want exactly the one edited object rewritten", got)
			}
		})
	}
}

// Delete removes the role, then the policy; missing objects count as done.
func TestDeleteWorkloadAccess(t *testing.T) {
	f, client := newFakeBaoAccess(t)
	f.authOn = true
	p := NewProvider(client)
	if err := p.DeleteWorkloadAccess(context.Background(), testPrincipal); err != nil {
		t.Fatalf("Delete of missing objects = %v, want nil", err)
	}
	if err := p.EnsureWorkloadAccess(context.Background(), testAccess(secretGrant(secretWithID("sec-a", "x"), reconcile.AccessRead))); err != nil {
		t.Fatal(err)
	}
	before := len(f.writeLog())
	if err := p.DeleteWorkloadAccess(context.Background(), testPrincipal); err != nil {
		t.Fatalf("Delete = %v", err)
	}
	if len(f.policies) != 0 || len(f.roles) != 0 {
		t.Errorf("left policies %v, roles %v", f.policies, f.roles)
	}
	got := f.writeLog()[before:]
	if len(got) != 2 || !strings.HasPrefix(got[0], "DELETE /v1/auth/kubernetes/role/") || !strings.HasPrefix(got[1], "DELETE /v1/sys/policies/acl/") {
		t.Errorf("writes = %v, want the role deleted, then the policy", got)
	}
	// A DELETE answered 404 is done too.
	client404, _ := newTestServerClient(t, func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	if err := NewProvider(client404).DeleteWorkloadAccess(context.Background(), testPrincipal); err != nil {
		t.Errorf("Delete with 404 answers = %v, want nil", err)
	}
}

func TestWorkloadAccess_RefusesBadInput(t *testing.T) {
	f, client := newFakeBaoAccess(t)
	f.authOn = true
	p := NewProvider(client)
	bad := map[string]reconcile.WorkloadAccess{
		"no principal":         {Partition: "ns", Subject: "sa"},
		"principal with slash": {PrincipalID: "a/../b", Partition: "ns", Subject: "sa"},
		"uppercase principal":  {PrincipalID: "ABC", Partition: "ns", Subject: "sa"},
		"no partition":         {PrincipalID: testPrincipal, Subject: "sa"},
		"no subject":           {PrincipalID: testPrincipal, Partition: "ns"},
		"another capability": testAccess(reconcile.WorkloadGrant{Capability: "databases",
			Resource: secretWithID("s", "x"), Access: reconcile.AccessRead}),
	}
	for name, a := range bad {
		if err := p.EnsureWorkloadAccess(context.Background(), a); !errors.Is(err, errBadWorkloadAccess) {
			t.Errorf("%s: Ensure err = %v, want errBadWorkloadAccess", name, err)
		}
	}
	if err := p.DeleteWorkloadAccess(context.Background(), "x/y"); !errors.Is(err, errBadWorkloadAccess) {
		t.Errorf("Delete with a bad ID: err = %v", err)
	}
	if got := f.writeLog(); len(got) != 0 {
		t.Errorf("bad input wrote %v", got)
	}
}

// A sealed OpenBao is the capability not being ready, so the reconciler
// says ProviderNotReady and changes nothing.
func TestWorkloadAccess_UnavailableIsNotReady(t *testing.T) {
	f, client := newFakeBaoAccess(t)
	f.unavailable = true
	p := NewProvider(client)
	if err := p.EnsureWorkloadAccess(context.Background(), testAccess()); !errors.Is(err, reconcile.ErrProviderNotReady) {
		t.Errorf("Ensure err = %v, want ErrProviderNotReady", err)
	}
	if err := p.DeleteWorkloadAccess(context.Background(), testPrincipal); !errors.Is(err, reconcile.ErrProviderNotReady) {
		t.Errorf("Delete err = %v, want ErrProviderNotReady", err)
	}
}

// SignIn gives the address, the login path, the role, the audience and the
// CA; before OpenBao serves TLS (no CA) it's ErrProviderNotReady, so no pod
// gets an address it can't reach.
func TestSignIn(t *testing.T) {
	_, client := newFakeBaoAccess(t)
	p := NewProvider(client)
	if _, err := p.SignIn(context.Background(), testAccess()); !errors.Is(err, reconcile.ErrProviderNotReady) {
		t.Errorf("SignIn without TLS: err = %v, want ErrProviderNotReady", err)
	}

	ca := "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n"
	p.SetCACert(ca)
	got, err := p.SignIn(context.Background(), testAccess())
	if err != nil {
		t.Fatalf("SignIn() = %v", err)
	}
	want := reconcile.SignIn{
		Address:  "https://openbao.serendip-system.svc:8200",
		AuthPath: "auth/kubernetes/login",
		Role:     "serendip-wl-" + testPrincipal,
		Audience: "serendip-secrets",
		CACert:   ca,
	}
	if got.Address != want.Address || got.AuthPath != want.AuthPath || got.Role != want.Role || got.Audience != want.Audience || got.CACert != want.CACert {
		t.Errorf("SignIn = %+v, want %+v", got, want)
	}
	if got.Env["BAO_ADDR"] != want.Address || len(got.Env) != 1 {
		t.Errorf("Env = %v, want only BAO_ADDR", got.Env)
	}
	if len(got.CACertFileEnv) != 1 || got.CACertFileEnv[0] != "BAO_CACERT" {
		t.Errorf("CACertFileEnv = %v, want BAO_CACERT", got.CACertFileEnv)
	}
	if len(got.PodLabels) != 1 || got.PodLabels["serendip.dev/identity"] != "true" {
		t.Errorf("PodLabels = %v, want serendip.dev/identity=true", got.PodLabels)
	}
	if _, err := p.SignIn(context.Background(), reconcile.WorkloadAccess{}); !errors.Is(err, errBadWorkloadAccess) {
		t.Errorf("SignIn without a principal: err = %v", err)
	}
}

// ProviderPath is the path the policy grants.
func TestProviderPath(t *testing.T) {
	sec := secretWithID("sec-a", "app/db")
	if got := NewProvider(nil).ProviderPath(sec); got != "secret/data/sec-a/app/db" {
		t.Errorf("ProviderPath = %q", got)
	}
	policy, _ := workloadPolicy(testAccess(secretGrant(sec, reconcile.AccessRead)))
	if !strings.Contains(policy, `"`+NewProvider(nil).ProviderPath(sec)+`"`) {
		t.Errorf("policy %s doesn't grant ProviderPath", policy)
	}
}

// EnsureKubernetesAuth turns the method on and writes its config once;
// a repeat writes nothing, and a hand-edited config is reset.
func TestEnsureKubernetesAuth(t *testing.T) {
	f, client := newFakeBaoAccess(t)
	ctx := context.Background()
	if err := client.EnsureKubernetesAuth(ctx); err != nil {
		t.Fatalf("first EnsureKubernetesAuth = %v", err)
	}
	if !f.authOn || f.config == nil || !f.config.equal(kubernetesAuthConfig{KubernetesHost: "https://kubernetes.default.svc"}) {
		t.Fatalf("auth on = %v, config = %+v", f.authOn, f.config)
	}
	if got := f.writeLog(); !slices.Equal(got, []string{"POST /v1/sys/auth/kubernetes", "POST /v1/auth/kubernetes/config"}) {
		t.Errorf("writes = %v, want the method turned on, then its config", got)
	}

	before := len(f.writeLog())
	if err := client.EnsureKubernetesAuth(ctx); err != nil {
		t.Fatalf("repeat = %v", err)
	}
	if got := f.writeLog()[before:]; len(got) != 0 {
		t.Errorf("repeat wrote %v", got)
	}

	edits := map[string]func(c *kubernetesAuthConfig){
		"another host":      func(c *kubernetesAuthConfig) { c.KubernetesHost = "https://evil:6443" },
		"a CA":              func(c *kubernetesAuthConfig) { c.KubernetesCACert = "-----BEGIN CERTIFICATE-----" },
		"no local token":    func(c *kubernetesAuthConfig) { c.DisableLocalCAJWT = true },
		"a reviewer token":  func(c *kubernetesAuthConfig) { c.TokenReviewerJWTSet = true },
		"PEM keys (no TR)":  func(c *kubernetesAuthConfig) { c.PEMKeys = []string{"k"} },
		"config never made": nil,
	}
	for what, edit := range edits {
		if edit == nil {
			f.config = nil
		} else {
			edit(f.config)
		}
		before := len(f.writeLog())
		if err := client.EnsureKubernetesAuth(ctx); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if !f.config.equal(wantKubernetesAuthConfig) {
			t.Errorf("%s: config = %+v, want only the host", what, *f.config)
		}
		if got := f.writeLog()[before:]; !slices.Equal(got, []string{"POST /v1/auth/kubernetes/config"}) {
			t.Errorf("%s: writes = %v, want one config write", what, got)
		}
	}
}
