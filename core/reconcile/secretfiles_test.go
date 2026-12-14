package reconcile_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Secret files (spec 036 plan decision 5): SecretFilesDelivered, its
// reasons in order, Ready, and the files' source given to the platform only
// when Deploy runs.

const filesValue = "s3cr3t-value" // never in a condition or status

type filesFixture struct {
	*identityFixture
	pkg reconcile.SecretFilesState
	a   string // Secret a, in the Project, with a value
}

// newFilesFixture is a Deployment with its identity on, Secrets User at its
// Project, the secret-files package ready, and its Component mounting
// Secret a's key "password" as db-password.
func newFilesFixture(t *testing.T) *filesFixture {
	t.Helper()
	f := &filesFixture{identityFixture: newIdentityFixture(t),
		pkg: reconcile.SecretFilesState{Installed: true, Ready: true, Refresh: "files refresh within about 3m30s of a change"}}
	f.r.UseSecretFiles(func(context.Context) (reconcile.SecretFilesState, error) { return f.pkg, nil })
	f.a = f.secret(t, "a", &resource.OwnerRef{Kind: resource.KindProject, ID: f.proj})
	f.write(t, f.a, map[string]any{"password": filesValue, "user": "app"})
	f.grant(t, policy.SecretsUserRoleID, resource.Scope{Kind: resource.KindProject, ID: f.proj})
	f.setFiles(t, resource.SecretFile{Name: "db-password", Secret: f.a, Key: "password"})
	return f
}

// write gives Secret sid value, as a write through Serendip does: the
// value in the provider, the time in its status.
func (f *filesFixture) write(t *testing.T, sid string, value map[string]any) {
	t.Helper()
	f.access.values[sid] = value
	sec, err := f.secrets.Get(f.ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if w := sec.Status.LastSyncedAt; w != nil && !now.After(*w) {
		now = w.Add(time.Millisecond)
	}
	sec.Status.LastSyncedAt = &now
	if _, err := f.secrets.Update(f.ctx, sec); err != nil {
		t.Fatal(err)
	}
}

// setFiles makes the Component mount files (none: no secret files).
func (f *filesFixture) setFiles(t *testing.T, files ...resource.SecretFile) {
	t.Helper()
	comp, err := f.components.Get(f.ctx, f.comp.Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	comp.Spec.SecretFiles = nil
	if len(files) > 0 {
		comp.Spec.SecretFiles = &resource.SecretFiles{Files: files}
	}
	if _, err := f.components.Update(f.ctx, comp); err != nil {
		t.Fatal(err)
	}
}

func (f *filesFixture) count(what string) int {
	n := 0
	for _, l := range f.log {
		if l == what {
			n++
		}
	}
	return n
}

// noValue fails if d's status holds the value anywhere.
func noValue(t *testing.T, d resource.Deployment) {
	t.Helper()
	b, err := json.Marshal(d.Status)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), filesValue) {
		t.Fatalf("the value is in the Deployment's status: %s", b)
	}
}

func TestSecretFiles_Delivered(t *testing.T) {
	f := newFilesFixture(t)
	d := f.reconcile(t, nil)
	noValue(t, d)
	c := cond(d, "SecretFilesDelivered")
	if c == nil || c.Status != resource.ConditionTrue || c.Reason != reconcile.ReasonSecretFilesDelivered ||
		c.Message != "1 file(s) in /etc/serendip/secrets; files refresh within about 3m30s of a change" {
		t.Fatalf("SecretFilesDelivered %+v", c)
	}
	if r := cond(d, "Ready"); r == nil || r.Status != resource.ConditionTrue {
		t.Errorf("Ready %+v", r)
	}
	// The source goes to the platform first, then Deploy mounts it.
	if i, j := slices.Index(f.log, "ensureFiles"), slices.Index(f.log, "deploy"); i < 0 || j < i {
		t.Errorf("log %v: the files' source isn't given before Deploy", f.log)
	}
	files := f.platform.files[len(f.platform.files)-1]
	if files == nil || files.MountPath != resource.DefaultSecretFilesPath || files.Source.Provider != "store" ||
		files.Source.Parameters["db-password"] != f.a+"#password" || files.Source.Parameters["role"] != "wl-"+f.principal {
		t.Fatalf("EnsureSecretFiles got %+v", files)
	}
	pod := f.platform.gave[len(f.platform.gave)-1]
	if pod == nil || pod.Files == nil || pod.Files.MountPath != files.MountPath || pod.Files.Source.Provider != "store" {
		t.Fatalf("Deploy's identity %+v", pod)
	}
	sec, err := f.secrets.Get(f.ctx, f.a)
	if err != nil {
		t.Fatal(err)
	}
	if st := d.Status.SecretFiles; st == nil || st.ValueChangedAt == nil || !st.ValueChangedAt.Equal(*sec.Status.LastSyncedAt) {
		t.Errorf("status.secretFiles %+v, want valueChangedAt %v", st, sec.Status.LastSyncedAt)
	}
	// An override moves the directory and adds a file, per Environment.
	d.Spec.Overrides.SecretFiles = &resource.SecretFiles{MountPath: "/etc/app",
		Files: []resource.SecretFile{{Name: "db-user", Secret: f.a, Key: "user"}}}
	if _, err := f.deployments.Update(f.ctx, d); err != nil {
		t.Fatal(err)
	}
	d = f.reconcile(t, nil)
	if c := cond(d, "SecretFilesDelivered"); c == nil || c.Message != "2 file(s) in /etc/app; files refresh within about 3m30s of a change" {
		t.Errorf("with the override: %+v", c)
	}
	if got := f.platform.files[len(f.platform.files)-1]; got.MountPath != "/etc/app" || got.Source.Parameters["db-user"] != f.a+"#user" {
		t.Errorf("with the override, EnsureSecretFiles got %+v", got)
	}
}

// Each cause, in plan decision 5's order, leaves the Deployment not Ready
// with a condition naming the cause (never a value), keeps the running pods
// as they are unless the cause itself means they must change, and fixing
// the cause alone clears it.
func TestSecretFiles_EachCauseAndItsFix(t *testing.T) {
	type fixture = filesFixture
	for _, tc := range []struct {
		name   string
		break_ func(t *testing.T, f *fixture)
		fix    func(t *testing.T, f *fixture)
		status resource.ConditionStatus
		reason string
		names  string // the message names it
		deploy bool   // whether the broken pass still deploys
		err    bool   // whether Reconcile returns the failure
	}{
		{name: "the package isn't installed",
			break_: func(_ *testing.T, f *fixture) { f.pkg.Installed, f.pkg.Ready = false, false },
			fix:    func(_ *testing.T, f *fixture) { f.pkg.Installed, f.pkg.Ready = true, true },
			status: resource.ConditionFalse, reason: reconcile.ReasonPackageNotInstalled, names: "secret-files package"},
		{name: "the package isn't ready",
			break_: func(_ *testing.T, f *fixture) { f.pkg.Ready = false },
			fix:    func(_ *testing.T, f *fixture) { f.pkg.Ready = true },
			status: resource.ConditionUnknown, reason: reconcile.ReasonProviderNotReady, names: "secret-files package"},
		{name: "no role on a Secret at /",
			break_: func(t *testing.T, f *fixture) {
				b := f.secret(t, "b", nil)
				f.write(t, b, map[string]any{"k": filesValue})
				f.setFiles(t, resource.SecretFile{Name: "db-password", Secret: f.a, Key: "password"}, resource.SecretFile{Name: "b", Secret: b, Key: "k"})
			},
			fix: func(t *testing.T, f *fixture) {
				f.grant(t, policy.SecretsUserRoleID, resource.Scope{Kind: resource.KindSecret, ID: f.secretNamed(t, "b")})
			},
			status: resource.ConditionFalse, reason: reconcile.ReasonNotAuthorized, names: `file b, key "k"`},
		{name: "the Secret has no value",
			break_: func(t *testing.T, f *fixture) {
				c := f.secret(t, "c", &resource.OwnerRef{Kind: resource.KindProject, ID: f.proj})
				f.setFiles(t, resource.SecretFile{Name: "db-password", Secret: f.a, Key: "password"}, resource.SecretFile{Name: "c", Secret: c, Key: "k"})
			},
			fix:    func(t *testing.T, f *fixture) { f.write(t, f.secretNamed(t, "c"), map[string]any{"k": filesValue}) },
			status: resource.ConditionFalse, reason: reconcile.ReasonSecretHasNoValue, names: `file c, key "k"`},
		{name: "the key isn't in the value",
			break_: func(t *testing.T, f *fixture) {
				f.setFiles(t, resource.SecretFile{Name: "db-password", Secret: f.a, Key: "password"}, resource.SecretFile{Name: "extra", Secret: f.a, Key: "missing"})
			},
			fix: func(t *testing.T, f *fixture) {
				f.write(t, f.a, map[string]any{"password": filesValue, "missing": filesValue})
			},
			status: resource.ConditionFalse, reason: reconcile.ReasonFileKeyNotFound, names: `key "missing" (for file extra)`},
		{name: "the Secrets capability isn't ready to sign in",
			break_: func(_ *testing.T, f *fixture) { f.access.signErr = reconcile.ErrProviderNotReady },
			fix:    func(_ *testing.T, f *fixture) { f.access.signErr = nil },
			status: resource.ConditionUnknown, reason: reconcile.ReasonProviderNotReady, names: "secrets capability"},
		{name: "the Secrets capability isn't ready to read a changed value",
			break_: func(t *testing.T, f *fixture) {
				f.access.err = reconcile.ErrProviderNotReady
				f.write(t, f.a, map[string]any{"password": filesValue + "2"})
			},
			fix:    func(_ *testing.T, f *fixture) { f.access.err = nil },
			status: resource.ConditionUnknown, reason: reconcile.ReasonProviderNotReady, names: "secrets capability"},
		{name: "a value can't be read",
			break_: func(t *testing.T, f *fixture) {
				f.access.err = errors.New("store says no: " + filesValue)
				f.write(t, f.a, map[string]any{"password": filesValue + "2"})
			},
			fix:    func(_ *testing.T, f *fixture) { f.access.err = nil },
			status: resource.ConditionUnknown, reason: reconcile.ReasonSecretReadFailed, names: "can't read Secret"},
		{name: "the source can't be made",
			break_: func(_ *testing.T, f *fixture) { f.access.sourceErr = errors.New("boom") },
			fix:    func(_ *testing.T, f *fixture) { f.access.sourceErr = nil },
			status: resource.ConditionFalse, reason: reconcile.ReasonIdentityFailed, names: "source failed", err: true},
		{name: "the platform can't take the source",
			break_: func(_ *testing.T, f *fixture) { f.platform.filesErr = errors.New("boom") },
			fix:    func(_ *testing.T, f *fixture) { f.platform.filesErr = nil },
			status: resource.ConditionFalse, reason: reconcile.ReasonIdentityFailed, names: "on the platform failed", err: true},
		{name: "the platform isn't ready",
			break_: func(_ *testing.T, f *fixture) { f.platform.filesErr = reconcile.ErrProviderNotReady },
			fix:    func(_ *testing.T, f *fixture) { f.platform.filesErr = nil },
			status: resource.ConditionUnknown, reason: reconcile.ReasonProviderNotReady, names: "application platform"},
		{name: "the environment can't hold them yet",
			break_: func(_ *testing.T, f *fixture) { f.platform.filesErr = reconcile.ErrIdentityPending },
			fix:    func(_ *testing.T, f *fixture) { f.platform.filesErr = nil },
			status: resource.ConditionUnknown, reason: reconcile.ReasonPending, names: "environment", deploy: true},
		{name: "the release predates identities",
			break_: func(_ *testing.T, f *fixture) {
				f.platform.obs = reconcile.DeploymentObservation{Reason: reconcile.ReasonNeedsNewRelease, Message: "deploy a newer release"}
			},
			fix: func(_ *testing.T, f *fixture) {
				f.platform.obs = reconcile.DeploymentObservation{Release: "r1", Ready: true, Reason: reconcile.ReasonDeployed}
			},
			status: resource.ConditionFalse, reason: reconcile.ReasonNeedsNewRelease, names: "newer release", deploy: true},
		{name: "a pod can't mount them",
			break_: func(_ *testing.T, f *fixture) {
				f.platform.obs = reconcile.DeploymentObservation{Release: "r1", Reason: reconcile.ReasonProgressing, Failure: "FailedMount", SecretFilesMountFailed: true}
			},
			fix: func(_ *testing.T, f *fixture) {
				f.platform.obs = reconcile.DeploymentObservation{Release: "r1", Ready: true, Reason: reconcile.ReasonDeployed}
			},
			status: resource.ConditionFalse, reason: reconcile.ReasonMountFailed, names: "FailedMount", deploy: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFilesFixture(t)
			if c := cond(f.reconcile(t, nil), "SecretFilesDelivered"); c == nil || c.Status != resource.ConditionTrue {
				t.Fatalf("before: %+v", c)
			}
			deploys, ensures := f.count("deploy"), f.count("ensureFiles")
			tc.break_(t, f)
			var want error
			if tc.err {
				want = errors.New("any")
			}
			d := f.reconcileErr(t, want)
			noValue(t, d)
			c := cond(d, "SecretFilesDelivered")
			if c == nil || c.Status != tc.status || c.Reason != tc.reason || !strings.Contains(c.Message, tc.names) {
				t.Fatalf("SecretFilesDelivered %+v, want %s %s naming %q", c, tc.status, tc.reason, tc.names)
			}
			if r := cond(d, "Ready"); r == nil || r.Status == resource.ConditionTrue {
				t.Errorf("Ready %+v, want not Ready", r)
			}
			if got := f.count("deploy") - deploys; tc.deploy != (got > 0) {
				t.Errorf("deploys on the broken pass: %d, want any: %v", got, tc.deploy)
			}
			if !tc.deploy && tc.reason != reconcile.ReasonIdentityFailed && tc.reason != reconcile.ReasonProviderNotReady && f.count("ensureFiles") != ensures {
				t.Errorf("a held pass gave the platform the source: %v", f.log)
			}

			tc.fix(t, f)
			d = f.reconcile(t, nil)
			if c := cond(d, "SecretFilesDelivered"); c == nil || c.Status != resource.ConditionTrue || c.Reason != reconcile.ReasonSecretFilesDelivered {
				t.Errorf("after the fix: %+v", c)
			}
			if r := cond(d, "Ready"); r == nil || r.Status != resource.ConditionTrue {
				t.Errorf("after the fix, Ready %+v", r)
			}
		})
	}
}

// reconcileErr is reconcile, where want non-nil means any error.
func (f *filesFixture) reconcileErr(t *testing.T, want error) resource.Deployment {
	t.Helper()
	if want == nil {
		return f.reconcile(t, nil)
	}
	if err := f.r.Reconcile(f.ctx, graph.ResourceRef{Kind: resource.KindDeployment, ID: f.d.Metadata.ID}); err == nil {
		t.Fatal("Reconcile = nil, want the failure")
	}
	d, err := f.deployments.Get(f.ctx, f.d.Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// secretNamed is the ID of the Secret named name.
func (f *filesFixture) secretNamed(t *testing.T, name string) string {
	t.Helper()
	all, err := f.secrets.List(f.ctx, store.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range all {
		if s.Metadata.Name == name {
			return s.Metadata.ID
		}
	}
	t.Fatalf("no Secret %s", name)
	return ""
}

// A Secret named by a file that's gone (the delete guard makes it rare).
func TestSecretFiles_SecretNotFound(t *testing.T) {
	f := newFilesFixture(t)
	gone := id.New()
	f.setFiles(t, resource.SecretFile{Name: "db-password", Secret: f.a, Key: "password"}, resource.SecretFile{Name: "x", Secret: gone, Key: "k"})
	d := f.reconcile(t, nil)
	c := cond(d, "SecretFilesDelivered")
	if c == nil || c.Status != resource.ConditionFalse || c.Reason != reconcile.ReasonFileSecretNotFound || !strings.Contains(c.Message, gone) {
		t.Fatalf("SecretFilesDelivered %+v", c)
	}
	if f.count("deploy") != 0 || f.count("ensureFiles") != 0 {
		t.Errorf("log %v: held back, nothing should reach the platform", f.log)
	}
}

// With the identity off, nothing can mount the files: the pods run without
// them, and turning the identity on (with a role) delivers them.
func TestSecretFiles_IdentityOff(t *testing.T) {
	f := newFilesFixture(t)
	d, err := f.deployments.Get(f.ctx, f.d.Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	d.Spec.Identity = nil
	d.Status.Identity = nil
	if d, err = f.deployments.Update(f.ctx, d); err != nil {
		t.Fatal(err)
	}
	d = f.reconcile(t, nil)
	c := cond(d, "SecretFilesDelivered")
	if c == nil || c.Status != resource.ConditionFalse || c.Reason != reconcile.ReasonIdentityOff {
		t.Fatalf("SecretFilesDelivered %+v", c)
	}
	if r := cond(d, "Ready"); r == nil || r.Status != resource.ConditionFalse || r.Reason != reconcile.ReasonIdentityOff {
		t.Errorf("Ready %+v", r)
	}
	if f.count("deploy") != 1 || f.platform.gave[0] != nil || f.count("ensureFiles") != 0 {
		t.Errorf("log %v, identity %+v: want one Deploy with no identity and no source", f.log, f.platform.gave)
	}

	// Turned on, as the API does: a new principal in status.
	d.Spec.Identity = &resource.DeploymentIdentity{Type: resource.IdentitySystemAssigned}
	d.Status.Identity = &resource.DeploymentIdentityStatus{PrincipalID: f.principal}
	if _, err := f.deployments.Update(f.ctx, d); err != nil {
		t.Fatal(err)
	}
	d = f.reconcile(t, nil)
	if c := cond(d, "SecretFilesDelivered"); c == nil || c.Status != resource.ConditionTrue {
		t.Errorf("after turning it on: %+v", c)
	}
}

// Values are read only when the references or a named Secret's last write
// change; an unchanged pass reads nothing and writes nothing; a write moves
// valueChangedAt.
func TestSecretFiles_ReadsOnlyOnChange(t *testing.T) {
	f := newFilesFixture(t)
	first := f.reconcile(t, nil)
	if f.access.reads != 1 {
		t.Fatalf("reads %d, want 1", f.access.reads)
	}
	for range 3 {
		if d := f.reconcile(t, nil); d.Metadata.ResourceVersion != first.Metadata.ResourceVersion {
			t.Fatalf("an unchanged pass wrote the Deployment: version %d, was %d", d.Metadata.ResourceVersion, first.Metadata.ResourceVersion)
		}
	}
	if f.access.reads != 1 {
		t.Errorf("unchanged passes read values: %d reads", f.access.reads)
	}
	f.write(t, f.a, map[string]any{"password": filesValue + "2"})
	d := f.reconcile(t, nil)
	if f.access.reads != 2 {
		t.Errorf("after a write: %d reads, want 2", f.access.reads)
	}
	if !d.Status.SecretFiles.ValueChangedAt.After(*first.Status.SecretFiles.ValueChangedAt) {
		t.Errorf("valueChangedAt %v didn't move from %v", d.Status.SecretFiles.ValueChangedAt, first.Status.SecretFiles.ValueChangedAt)
	}
	// A key found missing isn't read again until something changes.
	f.setFiles(t, resource.SecretFile{Name: "x", Secret: f.a, Key: "missing"})
	f.reconcile(t, nil)
	f.reconcile(t, nil)
	if f.access.reads != 3 {
		t.Errorf("a missing key was read again: %d reads, want 3", f.access.reads)
	}
}

// The last file going: the pods roll without the mount, then the source is
// removed, and the condition and status go. A pass whose Deploy fails keeps
// them, so the removal is retried.
func TestSecretFiles_RemovedOnceDeployedWithout(t *testing.T) {
	f := newFilesFixture(t)
	f.reconcile(t, nil)
	f.setFiles(t)
	f.platform.err = errors.New("platform down")
	d := f.reconcile(t, nil)
	if f.count("deleteFiles") != 0 || cond(d, "SecretFilesDelivered") == nil || d.Status.SecretFiles == nil {
		t.Fatalf("removed before a Deploy ran without them: log %v, status %+v", f.log, d.Status)
	}
	f.platform.err = nil
	f.log = nil
	d = f.reconcile(t, nil)
	if !slices.Equal(f.log, []string{"deploy", "deleteFiles"}) {
		t.Errorf("log %v, want Deploy then the source's removal", f.log)
	}
	if pod := f.platform.gave[len(f.platform.gave)-1]; pod == nil || pod.Files != nil {
		t.Errorf("Deploy's identity %+v, want no files", pod)
	}
	if cond(d, "SecretFilesDelivered") != nil || d.Status.SecretFiles != nil {
		t.Errorf("status still has the files: %+v", d.Status)
	}
	if r := cond(d, "Ready"); r == nil || r.Status != resource.ConditionTrue {
		t.Errorf("Ready %+v", r)
	}
	f.log = nil
	f.reconcile(t, nil)
	if f.count("deleteFiles") != 0 {
		t.Errorf("removed again: %v", f.log)
	}
}

// Without the package wired, files are unsupported; without files, nothing
// about them is written or asked.
func TestSecretFiles_UnsupportedAndAbsent(t *testing.T) {
	f := newIdentityFixture(t)
	d := f.reconcile(t, nil)
	if cond(d, "SecretFilesDelivered") != nil || d.Status.SecretFiles != nil || slices.Contains(f.log, "ensureFiles") || slices.Contains(f.log, "deleteFiles") {
		t.Fatalf("no files, yet: log %v, status %+v", f.log, d.Status)
	}
	a := f.secret(t, "a", &resource.OwnerRef{Kind: resource.KindProject, ID: f.proj})
	comp, err := f.components.Get(f.ctx, f.comp.Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	comp.Spec.SecretFiles = &resource.SecretFiles{Files: []resource.SecretFile{{Name: "x", Secret: a, Key: "k"}}}
	if _, err := f.components.Update(f.ctx, comp); err != nil {
		t.Fatal(err)
	}
	d = f.reconcile(t, nil)
	if c := cond(d, "SecretFilesDelivered"); c == nil || c.Reason != reconcile.ReasonUnsupported {
		t.Errorf("without the package wired: %+v", c)
	}
}

// Secret variables that can't be delivered hold Deploy back: the files'
// source isn't touched, so the pods keep what they mount, and the files
// wait for the Deployment to run with them.
func TestSecretFiles_HeldBySecretVariables(t *testing.T) {
	f := newFilesFixture(t)
	f.reconcile(t, nil)
	ensures, deploys := f.count("ensureFiles"), f.count("deploy")
	noValueYet := f.secret(t, "novalue", &resource.OwnerRef{Kind: resource.KindProject, ID: f.proj})
	comp, err := f.components.Get(f.ctx, f.comp.Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	comp.Spec.SecretEnv = []resource.ComponentSecretEnv{{Env: "TOKEN", Secret: noValueYet, Key: "k"}}
	if _, err := f.components.Update(f.ctx, comp); err != nil {
		t.Fatal(err)
	}
	d := f.reconcile(t, nil)
	if f.count("ensureFiles") != ensures || f.count("deploy") != deploys {
		t.Errorf("log %v: a held pass reached the platform", f.log)
	}
	if c := cond(d, "SecretFilesDelivered"); c == nil || c.Status != resource.ConditionUnknown || c.Reason != reconcile.ReasonPending {
		t.Errorf("SecretFilesDelivered %+v, want Unknown Pending", c)
	}
}

// A failed removal of the source keeps the condition and status and
// returns the failure, so it's retried; the next pass that succeeds clears
// them.
func TestSecretFiles_RemovalRetried(t *testing.T) {
	f := newFilesFixture(t)
	f.reconcile(t, nil)
	f.setFiles(t)
	f.platform.filesErr = errors.New("api server says no")
	d := f.reconcileErr(t, errors.New("any"))
	if cond(d, "SecretFilesDelivered") == nil || d.Status.SecretFiles == nil {
		t.Fatalf("a failed removal cleared the status: %+v", d.Status)
	}
	f.platform.filesErr = nil
	f.log = nil
	d = f.reconcile(t, nil)
	if f.count("deleteFiles") != 1 || cond(d, "SecretFilesDelivered") != nil || d.Status.SecretFiles != nil {
		t.Errorf("after the retry: log %v, status %+v", f.log, d.Status)
	}
}
