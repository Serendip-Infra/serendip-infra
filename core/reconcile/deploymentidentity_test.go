package reconcile_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// identityPlatform is a DeploymentProvider with pod identities, writing
// what it's asked to the shared log.
type identityPlatform struct {
	fakeDeployments
	log       *[]string
	ensureErr error
	deleteErr error
	gave      []*reconcile.PodIdentity // extras.Identity, per Deploy
	ensured   int
	filesErr  error
	files     []*reconcile.PodSecretFiles // EnsureSecretFiles' files, per call
}

func (p *identityPlatform) Deploy(ctx context.Context, app resource.Application, comp resource.Component, env resource.Environment, d resource.Deployment, extras reconcile.DeployExtras) (reconcile.DeploymentObservation, error) {
	*p.log = append(*p.log, "deploy")
	p.gave = append(p.gave, extras.Identity)
	return p.fakeDeployments.Deploy(ctx, app, comp, env, d, extras)
}

func (p *identityPlatform) EnsureIdentity(_ context.Context, comp resource.Component, _ resource.Environment, _ resource.Deployment, caCert string) (reconcile.PlatformIdentity, error) {
	if p.ensureErr != nil {
		return reconcile.PlatformIdentity{}, p.ensureErr
	}
	if caCert != "CA" {
		return reconcile.PlatformIdentity{}, errors.New("no CA given")
	}
	p.ensured++
	return reconcile.PlatformIdentity{Partition: "dp-ns", Subject: comp.Metadata.Name + "-identity"}, nil
}

func (p *identityPlatform) DeleteIdentity(_ context.Context, comp resource.Component, d resource.Deployment) error {
	*p.log = append(*p.log, "deleteIdentity:"+comp.Metadata.ID+"/"+d.Metadata.ID)
	return p.deleteErr
}

func (p *identityPlatform) EnsureSecretFiles(_ context.Context, _ resource.Component, _ resource.Environment, _ resource.Deployment, files *reconcile.PodSecretFiles) error {
	if files == nil {
		*p.log = append(*p.log, "deleteFiles")
	} else {
		*p.log = append(*p.log, "ensureFiles")
	}
	if p.filesErr != nil {
		return p.filesErr
	}
	p.files = append(p.files, files)
	return nil
}

// accessStore is a Secrets provider with workload access: it holds one
// version of access per principal and counts the writes a real provider
// would make (it writes only on a difference).
type accessStore struct {
	valueStore
	log       *[]string
	signErr   error
	ensureErr error
	deleteErr error
	held      map[string]string
	writes    int
	last      reconcile.WorkloadAccess
	sourceErr error
}

func (a *accessStore) EnsureWorkloadAccess(_ context.Context, w reconcile.WorkloadAccess) error {
	if a.ensureErr != nil {
		return a.ensureErr
	}
	a.last = w
	if v := reconcile.WorkloadAccessVersion(w); a.held[w.PrincipalID] != v {
		a.held[w.PrincipalID] = v
		a.writes++
	}
	return nil
}

func (a *accessStore) DeleteWorkloadAccess(_ context.Context, principalID string) error {
	*a.log = append(*a.log, "deleteAccess:"+principalID)
	if a.deleteErr != nil {
		return a.deleteErr
	}
	delete(a.held, principalID)
	return nil
}

func (a *accessStore) SecretFilesSource(_ context.Context, w reconcile.WorkloadAccess, files []reconcile.SecretFileRef) (reconcile.MountSource, error) {
	if a.sourceErr != nil {
		return reconcile.MountSource{}, a.sourceErr
	}
	params := map[string]string{"role": "wl-" + w.PrincipalID}
	for _, f := range files {
		params[f.Name] = f.Secret.Metadata.ID + "#" + f.Key
	}
	return reconcile.MountSource{Provider: "store", Parameters: params}, nil
}

func (a *accessStore) SignIn(_ context.Context, w reconcile.WorkloadAccess) (reconcile.SignIn, error) {
	if a.signErr != nil {
		return reconcile.SignIn{}, a.signErr
	}
	return reconcile.SignIn{Address: "https://store", AuthPath: "auth/login", Role: "wl-" + w.PrincipalID, Audience: "aud", CACert: "CA"}, nil
}

type identityFixture struct {
	*deployStores
	ctx       context.Context
	log       []string
	secrets   store.Store[resource.SecretSpec, resource.SecretStatus]
	assign    store.Store[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus]
	authz     *policy.Engine
	platform  *identityPlatform
	access    *accessStore
	r         *reconcile.DeploymentReconciler
	d         resource.Deployment
	principal string
	app       string
}

// newIdentityFixture builds a Deployment of a released Component with its
// identity on, its principal in status as the API leaves it.
func newIdentityFixture(t *testing.T) *identityFixture {
	t.Helper()
	s := newDeployStores(t)
	f := &identityFixture{deployStores: s, ctx: audit.WithActor(context.Background(), "system:reconciler"),
		secrets: sqlite.NewStore[resource.SecretSpec, resource.SecretStatus](s.db, resource.KindSecret),
		assign:  sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](s.db, resource.KindRoleAssignment),
	}
	f.platform = &identityPlatform{log: &f.log,
		fakeDeployments: fakeDeployments{obs: reconcile.DeploymentObservation{Release: "r1", Ready: true, Reason: reconcile.ReasonDeployed}}}
	f.access = &accessStore{log: &f.log, valueStore: valueStore{values: map[string]map[string]any{}}, held: map[string]string{}}
	defs := sqlite.NewStore[resource.RoleDefinitionSpec, resource.RoleDefinitionStatus](s.db, resource.KindRoleDefinition)
	f.authz = policy.NewEngine(f.assign, defs, graph.NewSQLiteGraph(s.db).Owners)
	revoke := reconcile.IdentityRevoker(f.access, func(ctx context.Context, principalID, reason string) (int, error) {
		f.log = append(f.log, "deleteAssignments:"+principalID)
		return sqlite.DeleteAssignmentsToPrincipal(ctx, s.db, nil, resource.PrincipalWorkload, principalID, reason)
	})
	f.r = reconcile.NewDeploymentReconciler(s.deployments, s.envs, s.components, s.apps, f.platform).
		UseSecrets(f.secrets, f.access).UseIdentity(f.authz, revoke)
	f.app = s.comp.Metadata.OwnerRefs[0].ID
	f.principal = id.New()
	d, err := s.deployments.Create(f.ctx, resource.Deployment{
		Metadata: resource.Metadata{Name: "web", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindEnvironment, ID: s.env}}},
		Spec:     resource.DeploymentSpec{Component: s.comp.Metadata.ID, Identity: &resource.DeploymentIdentity{Type: resource.IdentitySystemAssigned}},
		Status:   resource.DeploymentStatus{Identity: &resource.DeploymentIdentityStatus{PrincipalID: f.principal}},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.d = d
	return f
}

// secret makes a Secret under owner (nil: at "/").
func (f *identityFixture) secret(t *testing.T, name string, owner *resource.OwnerRef) string {
	t.Helper()
	m := resource.Metadata{Name: name}
	if owner != nil {
		m.OwnerRefs = []resource.OwnerRef{*owner}
	}
	sec, err := f.secrets.Create(f.ctx, resource.Secret{Metadata: m, Spec: resource.SecretSpec{Path: name}})
	if err != nil {
		t.Fatal(err)
	}
	return sec.Metadata.ID
}

// grant assigns role to the fixture's workload at scope.
func (f *identityFixture) grant(t *testing.T, role string, scope resource.Scope) {
	t.Helper()
	_, err := f.assign.Create(f.ctx, resource.RoleAssignment{
		Metadata: resource.Metadata{Name: "wl-" + scope.ID + "-" + role[len(role)-2:]},
		Spec: resource.RoleAssignmentSpec{Principal: resource.PrincipalRef{Type: resource.PrincipalWorkload, ID: f.principal},
			RoleDefinitionID: role, Scope: scope},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.authz.Invalidate()
}

// reconcile runs one pass, failing on anything but a requeue or want.
func (f *identityFixture) reconcile(t *testing.T, want error) resource.Deployment {
	t.Helper()
	err := f.r.Reconcile(f.ctx, graph.ResourceRef{Kind: resource.KindDeployment, ID: f.d.Metadata.ID})
	var rq reconcile.RequeueAfter
	switch {
	case want != nil:
		if !errors.Is(err, want) {
			t.Fatalf("Reconcile = %v, want %v", err, want)
		}
	case err != nil && !errors.As(err, &rq):
		t.Fatal(err)
	}
	d, err := f.deployments.Get(f.ctx, f.d.Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func (f *identityFixture) setIdentity(t *testing.T, on bool) {
	t.Helper()
	d, err := f.deployments.Get(f.ctx, f.d.Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	typ := resource.IdentityNone
	if on {
		typ = resource.IdentitySystemAssigned
	}
	d.Spec.Identity = &resource.DeploymentIdentity{Type: typ}
	if _, err := f.deployments.Update(f.ctx, d); err != nil {
		t.Fatal(err)
	}
}

func grantsOf(a reconcile.WorkloadAccess) map[string]reconcile.GrantAccess {
	out := map[string]reconcile.GrantAccess{}
	for _, g := range a.Grants {
		out[g.Resource.Metadata.ID] = g.Access
	}
	return out
}

func TestIdentity_GrantsFollowAssignmentsWithinReach(t *testing.T) {
	type assignment struct {
		role  string
		scope func(ids map[string]string) resource.Scope
	}
	at := func(kind resource.Kind, name string) func(map[string]string) resource.Scope {
		return func(ids map[string]string) resource.Scope { return resource.Scope{Kind: kind, ID: ids[name]} }
	}
	root := func(map[string]string) resource.Scope { return resource.RootScope }
	user, officer := policy.SecretsUserRoleID, policy.SecretsOfficerRoleID
	for _, tc := range []struct {
		name   string
		assign []assignment
		want   map[string]reconcile.GrantAccess // by Secret name
	}{
		{name: "no assignment", want: map[string]reconcile.GrantAccess{}},
		{name: "User at one Secret", assign: []assignment{{user, at(resource.KindSecret, "a")}},
			want: map[string]reconcile.GrantAccess{"a": reconcile.AccessRead}},
		{name: "Officer at one Secret gives read-write", assign: []assignment{{officer, at(resource.KindSecret, "a")}},
			want: map[string]reconcile.GrantAccess{"a": reconcile.AccessReadWrite}},
		{name: "User at the Project covers its Secrets, the Application's too", assign: []assignment{{user, at(resource.KindProject, "project")}},
			want: map[string]reconcile.GrantAccess{"a": reconcile.AccessRead, "b": reconcile.AccessRead, "inApp": reconcile.AccessRead}},
		{name: "User at / is cut to the Project and /", assign: []assignment{{user, root}},
			want: map[string]reconcile.GrantAccess{"a": reconcile.AccessRead, "b": reconcile.AccessRead, "inApp": reconcile.AccessRead, "atRoot": reconcile.AccessRead}},
		{name: "User at the Project and Officer at one Secret", assign: []assignment{{user, at(resource.KindProject, "project")}, {officer, at(resource.KindSecret, "b")}},
			want: map[string]reconcile.GrantAccess{"a": reconcile.AccessRead, "b": reconcile.AccessReadWrite, "inApp": reconcile.AccessRead}},
		{name: "another Project's Secret is never granted", assign: []assignment{{officer, at(resource.KindSecret, "other")}, {user, at(resource.KindProject, "otherProject")}},
			want: map[string]reconcile.GrantAccess{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newIdentityFixture(t)
			other, err := f.projects.Create(f.ctx, resource.Project{Metadata: resource.Metadata{Name: "q"}})
			if err != nil {
				t.Fatal(err)
			}
			ids := map[string]string{"project": f.proj, "otherProject": other.Metadata.ID}
			ids["a"] = f.secret(t, "a", &resource.OwnerRef{Kind: resource.KindProject, ID: f.proj})
			ids["b"] = f.secret(t, "b", &resource.OwnerRef{Kind: resource.KindProject, ID: f.proj})
			ids["inApp"] = f.secret(t, "in-app", &resource.OwnerRef{Kind: resource.KindApplication, ID: f.app})
			ids["atRoot"] = f.secret(t, "at-root", nil)
			ids["other"] = f.secret(t, "other", &resource.OwnerRef{Kind: resource.KindProject, ID: other.Metadata.ID})
			for _, a := range tc.assign {
				f.grant(t, a.role, a.scope(ids))
			}
			d := f.reconcile(t, nil)

			want := map[string]reconcile.GrantAccess{}
			for name, access := range tc.want {
				want[ids[name]] = access
			}
			got := grantsOf(f.access.last)
			if len(got) != len(want) {
				t.Fatalf("grants %v, want %v", got, want)
			}
			for id, access := range want {
				if got[id] != access {
					t.Errorf("grant on %s = %q, want %q", id, got[id], access)
				}
			}
			if !slices.IsSortedFunc(f.access.last.Grants, func(a, b reconcile.WorkloadGrant) int {
				return strings.Compare(a.Resource.Metadata.ID, b.Resource.Metadata.ID)
			}) {
				t.Error("grants aren't sorted")
			}
			if a := f.access.last; a.PrincipalID != f.principal || a.Partition != "dp-ns" || a.Subject != "web-identity" {
				t.Errorf("access binding %+v", a)
			}
			st := d.Status.Identity
			if st == nil || st.PrincipalID != f.principal || st.PlatformIdentity != "dp-ns/web-identity" ||
				st.AccessVersion != reconcile.WorkloadAccessVersion(f.access.last) {
				t.Errorf("identity status %+v", st)
			}
			if c := cond(d, "IdentityReady"); c == nil || c.Status != resource.ConditionTrue || c.Reason != reconcile.ReasonIdentityReady {
				t.Errorf("IdentityReady %+v", c)
			}
			if c := cond(d, "Ready"); c == nil || c.Status != resource.ConditionTrue {
				t.Errorf("Ready %+v", c)
			}
			pod := f.platform.gave[len(f.platform.gave)-1]
			if pod == nil || pod.Subject != "web-identity" || pod.SignIn.Role != "wl-"+f.principal || pod.SignIn.CACert != "CA" {
				t.Errorf("Deploy's identity %+v", pod)
			}
		})
	}
}

func TestIdentity_UnchangedPassWritesNothing(t *testing.T) {
	f := newIdentityFixture(t)
	a := f.secret(t, "a", &resource.OwnerRef{Kind: resource.KindProject, ID: f.proj})
	f.grant(t, policy.SecretsUserRoleID, resource.Scope{Kind: resource.KindSecret, ID: a})
	first := f.reconcile(t, nil)
	writes := f.access.writes
	for range 3 {
		d := f.reconcile(t, nil)
		if d.Metadata.ResourceVersion != first.Metadata.ResourceVersion {
			t.Fatalf("an unchanged pass wrote the Deployment: version %d, was %d", d.Metadata.ResourceVersion, first.Metadata.ResourceVersion)
		}
	}
	if f.access.writes != writes || writes != 1 {
		t.Errorf("access writes %d, want 1", f.access.writes)
	}

	// A new assignment is a change: one write, and a new version in status.
	b := f.secret(t, "b", &resource.OwnerRef{Kind: resource.KindProject, ID: f.proj})
	f.grant(t, policy.SecretsOfficerRoleID, resource.Scope{Kind: resource.KindSecret, ID: b})
	d := f.reconcile(t, nil)
	if f.access.writes != 2 || d.Status.Identity.AccessVersion == first.Status.Identity.AccessVersion {
		t.Errorf("after a new grant: writes %d, version %q (was %q)", f.access.writes, d.Status.Identity.AccessVersion, first.Status.Identity.AccessVersion)
	}
}

func TestIdentity_ProvidersDownChangeNothing(t *testing.T) {
	for _, tc := range []struct {
		name   string
		break_ func(f *identityFixture)
		reason string
	}{
		{name: "secrets capability not ready", break_: func(f *identityFixture) { f.access.signErr = reconcile.ErrProviderNotReady }, reason: reconcile.ReasonProviderNotReady},
		{name: "secrets capability not ready for the access", break_: func(f *identityFixture) { f.access.ensureErr = reconcile.ErrProviderNotReady }, reason: reconcile.ReasonProviderNotReady},
		{name: "platform not ready", break_: func(f *identityFixture) { f.platform.ensureErr = reconcile.ErrProviderNotReady }, reason: reconcile.ReasonProviderNotReady},
		{name: "secrets capability without identities", break_: func(f *identityFixture) { f.access.signErr = reconcile.ErrIdentityUnsupported }, reason: reconcile.ReasonUnsupported},
		{name: "platform without identities", break_: func(f *identityFixture) { f.platform.ensureErr = reconcile.ErrIdentityUnsupported }, reason: reconcile.ReasonUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newIdentityFixture(t)
			before := f.reconcile(t, nil)
			deploys, writes := len(f.platform.gave), f.access.writes
			tc.break_(f)
			d := f.reconcile(t, nil)
			c := cond(d, "IdentityReady")
			if c == nil || c.Reason != tc.reason || c.Status == resource.ConditionTrue {
				t.Fatalf("IdentityReady %+v, want reason %s", c, tc.reason)
			}
			if r := cond(d, "Ready"); r == nil || r.Status == resource.ConditionTrue || r.Reason != tc.reason {
				t.Errorf("Ready %+v", r)
			}
			// The pods keep what they have: no Deploy, no access write, and the
			// identity's status as it was.
			if len(f.platform.gave) != deploys || f.access.writes != writes {
				t.Errorf("deploys %d (was %d), access writes %d (was %d)", len(f.platform.gave), deploys, f.access.writes, writes)
			}
			if *d.Status.Identity != *before.Status.Identity {
				t.Errorf("identity status %+v, was %+v", d.Status.Identity, before.Status.Identity)
			}
		})
	}
}

func TestIdentity_FailureNamesTheStepNotTheProvidersWords(t *testing.T) {
	f := newIdentityFixture(t)
	f.access.ensureErr = errors.New("policy write refused: token s.abc123 lacks capability")
	d := f.reconcile(t, f.access.ensureErr)
	c := cond(d, "IdentityReady")
	if c == nil || c.Reason != reconcile.ReasonIdentityFailed || c.Status != resource.ConditionFalse {
		t.Fatalf("IdentityReady %+v", c)
	}
	if strings.Contains(c.Message, "s.abc123") || !strings.Contains(c.Message, "giving the identity its access") {
		t.Errorf("message %q", c.Message)
	}
	if len(f.platform.gave) != 0 {
		t.Error("deployed without the identity's access")
	}
}

func TestIdentity_PendingDeploysWithoutIt(t *testing.T) {
	f := newIdentityFixture(t)
	f.platform.ensureErr = reconcile.ErrIdentityPending
	err := f.r.Reconcile(f.ctx, graph.ResourceRef{Kind: resource.KindDeployment, ID: f.d.Metadata.ID})
	var rq reconcile.RequeueAfter
	if !errors.As(err, &rq) {
		t.Fatalf("Reconcile = %v, want a requeue", err)
	}
	d, _ := f.deployments.Get(f.ctx, f.d.Metadata.ID)
	if len(f.platform.gave) != 1 || f.platform.gave[0] != nil {
		t.Fatalf("Deploy's identities %v, want one Deploy without", f.platform.gave)
	}
	if c := cond(d, "IdentityReady"); c == nil || c.Reason != reconcile.ReasonIdentityPending {
		t.Errorf("IdentityReady %+v", c)
	}
	if c := cond(d, "Ready"); c == nil || c.Status != resource.ConditionFalse || c.Reason != reconcile.ReasonIdentityPending {
		t.Errorf("Ready %+v: running without its identity isn't Ready", c)
	}
	f.platform.ensureErr = nil
	d = f.reconcile(t, nil)
	if f.platform.gave[1] == nil || cond(d, "IdentityReady").Status != resource.ConditionTrue {
		t.Errorf("the next pass gave %v, IdentityReady %+v", f.platform.gave[1], cond(d, "IdentityReady"))
	}
}

func TestIdentity_NeedsNewRelease(t *testing.T) {
	f := newIdentityFixture(t)
	f.platform.obs = reconcile.DeploymentObservation{Reason: reconcile.ReasonNeedsNewRelease, Message: "release r1 predates it"}
	d := f.reconcile(t, nil)
	if c := cond(d, "IdentityReady"); c == nil || c.Reason != reconcile.ReasonNeedsNewRelease || c.Status != resource.ConditionFalse {
		t.Errorf("IdentityReady %+v", c)
	}
	// With no secret variables, their condition doesn't appear (T007).
	if c := cond(d, "SecretEnvDelivered"); c != nil {
		t.Errorf("SecretEnvDelivered %+v, want none", c)
	}
}

func TestIdentity_TurnedOffIsRemovedInOrderOnce(t *testing.T) {
	f := newIdentityFixture(t)
	a := f.secret(t, "a", &resource.OwnerRef{Kind: resource.KindProject, ID: f.proj})
	f.grant(t, policy.SecretsUserRoleID, resource.Scope{Kind: resource.KindSecret, ID: a})
	f.grant(t, policy.SecretsOfficerRoleID, resource.Scope{Kind: resource.KindProject, ID: f.proj})
	f.reconcile(t, nil)
	f.setIdentity(t, false)

	// The secrets capability is down: the identity waits, still held.
	f.access.deleteErr = reconcile.ErrProviderNotReady
	f.log = nil
	d := f.reconcile(t, nil)
	if d.Status.Identity == nil || d.Status.Identity.PrincipalID != f.principal {
		t.Fatalf("identity %+v: cleared before its access went", d.Status.Identity)
	}
	if c := cond(d, "IdentityReady"); c == nil || c.Reason != reconcile.ReasonProviderNotReady {
		t.Errorf("IdentityReady %+v", c)
	}
	if f.platform.gave[len(f.platform.gave)-1] != nil {
		t.Error("deployed with the turned-off identity")
	}

	f.access.deleteErr = nil
	f.log = nil
	d = f.reconcile(t, nil)
	comp := f.comp.Metadata.ID
	want := []string{"deploy", "deleteAccess:" + f.principal, "deleteAssignments:" + f.principal, "deleteIdentity:" + comp + "/" + f.d.Metadata.ID}
	if !slices.Equal(f.log, want) {
		t.Errorf("order %v, want %v", f.log, want)
	}
	if d.Status.Identity != nil || cond(d, "IdentityReady") != nil {
		t.Errorf("identity %+v, condition %+v: not cleared", d.Status.Identity, cond(d, "IdentityReady"))
	}
	left, err := f.assign.List(f.ctx, store.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Errorf("%d role assignments left", len(left))
	}
	if len(f.access.held) != 0 {
		t.Errorf("access left: %v", f.access.held)
	}

	// Done: the next pass removes nothing and writes nothing.
	f.log = nil
	again := f.reconcile(t, nil)
	if !slices.Equal(f.log, []string{"deploy"}) || again.Metadata.ResourceVersion != d.Metadata.ResourceVersion {
		t.Errorf("after the removal: calls %v, version %d (was %d)", f.log, again.Metadata.ResourceVersion, d.Metadata.ResourceVersion)
	}
}

func TestIdentity_RemovalFailureIsRetried(t *testing.T) {
	f := newIdentityFixture(t)
	f.reconcile(t, nil)
	f.setIdentity(t, false)
	boom := errors.New("boom")
	f.platform.deleteErr = boom
	d := f.reconcile(t, boom)
	if d.Status.Identity == nil {
		t.Fatal("identity cleared after a failed removal")
	}
	if c := cond(d, "IdentityReady"); c == nil || c.Reason != reconcile.ReasonIdentityFailed {
		t.Errorf("IdentityReady %+v", c)
	}
	f.platform.deleteErr = nil
	if d = f.reconcile(t, nil); d.Status.Identity != nil {
		t.Errorf("identity %+v after the retry", d.Status.Identity)
	}
}

func TestIdentity_NotWiredIsUnsupported(t *testing.T) {
	f := newIdentityFixture(t)
	f.r = reconcile.NewDeploymentReconciler(f.deployments, f.envs, f.components, f.apps, f.platform).UseSecrets(f.secrets, f.access)
	d := f.reconcile(t, nil)
	if c := cond(d, "IdentityReady"); c == nil || c.Reason != reconcile.ReasonUnsupported {
		t.Errorf("IdentityReady %+v", c)
	}
	if len(f.platform.gave) != 0 {
		t.Error("deployed without the identity")
	}
}

func TestIdentity_WatchAccessWakesIdentities(t *testing.T) {
	f := newIdentityFixture(t)
	plain := f.deployment(t, f.env)
	f.reconcile(t, nil)
	if err := f.r.Reconcile(f.ctx, graph.ResourceRef{Kind: resource.KindDeployment, ID: plain.Metadata.ID}); err != nil {
		var rq reconcile.RequeueAfter
		if !errors.As(err, &rq) {
			t.Fatal(err)
		}
	}
	bus := event.NewInProcessBus()
	var woken []string
	var calls []string
	stop := f.r.WatchAccess(bus, func(ref graph.ResourceRef) { woken = append(woken, ref.ID) }, func() { calls = append(calls, "invalidate") })
	defer stop()

	only := []string{f.d.Metadata.ID}
	for _, tc := range []struct {
		ev   event.Event
		want []string
	}{
		{event.Event{Type: event.EventCreated, Kind: resource.KindRoleAssignment, ID: "ra1"}, only},
		{event.Event{Type: event.EventDeleted, Kind: resource.KindRoleAssignment, ID: "ra1"}, only},
		{event.Event{Type: event.EventCreated, Kind: resource.KindSecret, ID: "s1"}, only},
		{event.Event{Type: event.EventDeleted, Kind: resource.KindSecret, ID: "s1"}, only},
		{event.Event{Type: event.EventUpdated, Kind: resource.KindSecret, ID: "s1"}, nil},
		{event.Event{Type: event.EventUpdated, Kind: resource.KindComponent, ID: "c1"}, nil},
	} {
		woken, calls = nil, nil
		bus.Publish(tc.ev)
		if !slices.Equal(woken, tc.want) {
			t.Errorf("%s %s woke %v, want %v", tc.ev.Type, tc.ev.Kind, woken, tc.want)
		}
		if invalidated := len(calls) > 0; invalidated != (tc.ev.Kind == resource.KindRoleAssignment) {
			t.Errorf("%s %s: invalidate calls %v", tc.ev.Type, tc.ev.Kind, calls)
		}
	}

	// Once the identity's removed, nothing wakes it.
	f.setIdentity(t, false)
	f.reconcile(t, nil)
	f.reconcile(t, nil)
	woken = nil
	bus.Publish(event.Event{Type: event.EventCreated, Kind: resource.KindRoleAssignment, ID: "ra2"})
	if len(woken) != 0 {
		t.Errorf("woke %v after the identity went", woken)
	}
}

func TestUndeployCleanup_RemovesTheIdentity(t *testing.T) {
	var log []string
	platform := &identityPlatform{log: &log}
	access := &accessStore{log: &log, held: map[string]string{"p1": "v"}}
	removed := 0
	revoke := reconcile.IdentityRevoker(access, func(_ context.Context, principalID, reason string) (int, error) {
		log = append(log, "deleteAssignments:"+principalID)
		if !strings.Contains(reason, "d1 was deleted") {
			t.Errorf("reason %q", reason)
		}
		removed++
		return 1, nil
	})
	spec, _ := json.Marshal(resource.DeploymentSpec{Component: "c1"})
	clean := reconcile.UndeployCleanup(platform, revoke)
	ctx := context.Background()
	if err := clean(ctx, resource.ApprovalRef{Kind: resource.KindDeployment, ID: "d1", LastSpec: spec, PrincipalID: "p1"}); err != nil {
		t.Fatal(err)
	}
	want := []string{"deleteAccess:p1", "deleteAssignments:p1", "deleteIdentity:c1/d1"}
	if !slices.Equal(log, want) || len(platform.undeployed) != 1 || len(access.held) != 0 {
		t.Errorf("calls %v (want %v), undeployed %d, access %v", log, want, len(platform.undeployed), access.held)
	}

	// Without a principal there's no identity to remove.
	log = nil
	if err := clean(ctx, resource.ApprovalRef{Kind: resource.KindDeployment, ID: "d2"}); err != nil || len(log) != 0 {
		t.Errorf("err %v, calls %v", err, log)
	}

	// A step that can't run yet is retried; the others still ran.
	log = nil
	access.deleteErr = reconcile.ErrProviderNotReady
	err := clean(ctx, resource.ApprovalRef{Kind: resource.KindDeployment, ID: "d1", LastSpec: spec, PrincipalID: "p1"})
	if !errors.Is(err, reconcile.ErrProviderNotReady) || !slices.Equal(log, want) {
		t.Errorf("err %v, calls %v", err, log)
	}
}

func TestIdentityRevoker_UnsupportedIsDone(t *testing.T) {
	var log []string
	access := &accessStore{log: &log, deleteErr: reconcile.ErrIdentityUnsupported}
	revoke := reconcile.IdentityRevoker(access, func(context.Context, string, string) (int, error) { return 0, nil })
	if err := revoke(context.Background(), "p1", "why"); err != nil {
		t.Errorf("revoke = %v", err)
	}
	// A Secrets capability without workload access at all: only the
	// assignments go.
	called := false
	revoke = reconcile.IdentityRevoker(&valueStore{}, func(context.Context, string, string) (int, error) { called = true; return 0, nil })
	if err := revoke(context.Background(), "p1", "why"); err != nil || !called {
		t.Errorf("revoke = %v, assignments removed %v", err, called)
	}
}

// A turned-off identity whose pass can't deploy (the Component isn't
// Ready) loses its access at once, but keeps its platform identity, and
// its principal in status, until a pass has run the pods without it.
func TestIdentity_TurnedOffKeepsThePlatformIdentityUntilDeployed(t *testing.T) {
	f := newIdentityFixture(t)
	f.reconcile(t, nil)
	f.setIdentity(t, false)
	f.released(t, false)
	f.log = nil
	d := f.reconcile(t, nil)
	want := []string{"deleteAccess:" + f.principal, "deleteAssignments:" + f.principal}
	if !slices.Equal(f.log, want) {
		t.Errorf("calls %v, want %v: access revoked, no Deploy, platform identity kept", f.log, want)
	}
	if d.Status.Identity == nil || d.Status.Identity.PrincipalID != f.principal {
		t.Fatalf("identity %+v: cleared while the pods may still use it", d.Status.Identity)
	}
	if c := cond(d, "IdentityReady"); c == nil || c.Reason != reconcile.ReasonIdentityPending {
		t.Errorf("IdentityReady %+v", c)
	}

	f.released(t, true)
	f.log = nil
	d = f.reconcile(t, nil)
	want = []string{"deploy", "deleteAccess:" + f.principal, "deleteAssignments:" + f.principal,
		"deleteIdentity:" + f.comp.Metadata.ID + "/" + f.d.Metadata.ID}
	if !slices.Equal(f.log, want) || d.Status.Identity != nil {
		t.Errorf("calls %v (want %v), identity %+v", f.log, want, d.Status.Identity)
	}
}
