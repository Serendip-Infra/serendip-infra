package reconcile_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Spec 036 T010: writes by workloads are noticed.

// versionedSecrets is a Secrets provider that numbers values, as KV v2
// does: each write makes the next version.
type versionedSecrets struct {
	fakeSecretsProvider
	version      int64
	versionErr   error
	versionCalls int
	path         string
	// unnumbered: writes answer no version (0), as an answer without one.
	unnumbered bool
}

func (v *versionedSecrets) ValueVersion(context.Context, resource.Secret) (int64, error) {
	v.versionCalls++
	return v.version, v.versionErr
}

func (v *versionedSecrets) WriteValueVersioned(ctx context.Context, sec resource.Secret, value map[string]any) (int64, error) {
	if err := v.WriteValue(ctx, sec, value); err != nil {
		return 0, err
	}
	v.version++
	if v.unnumbered {
		return 0, nil
	}
	return v.version, nil
}

func (v *versionedSecrets) ProviderPath(sec resource.Secret) string { return v.path }

// secretWrites is one Secret under a versioned provider, with the wake-ups
// its reconciler made.
type secretWrites struct {
	ctx      context.Context
	secrets  store.Store[resource.SecretSpec, resource.SecretStatus]
	provider *versionedSecrets
	r        *reconcile.SecretReconciler
	id       string
	woken    []string
	writable map[string]bool
}

func newSecretWrites(t *testing.T) *secretWrites {
	t.Helper()
	secrets, _ := newSecretTestStoreAndDB(t)
	sec, err := secrets.Create(context.Background(), resource.Secret{
		Metadata: resource.Metadata{Name: "a"}, Spec: resource.SecretSpec{Path: "app/a"},
	})
	if err != nil {
		t.Fatal(err)
	}
	w := &secretWrites{ctx: context.Background(), secrets: secrets, provider: &versionedSecrets{path: "kv/data/a"},
		id: sec.Metadata.ID, writable: map[string]bool{}}
	w.r = reconcile.NewSecretReconciler(secrets, w.provider).
		OnValueWritten(func(_ context.Context, id string) { w.woken = append(w.woken, id) }).
		UseWorkloadWriters(func(id string) bool { return w.writable[id] })
	return w
}

func (w *secretWrites) reconcile(t *testing.T) resource.Secret {
	t.Helper()
	if err := w.r.Reconcile(w.ctx, graph.ResourceRef{Kind: resource.KindSecret, ID: w.id}); err != nil {
		t.Fatalf("Reconcile = %v", err)
	}
	return w.get(t)
}

func (w *secretWrites) get(t *testing.T) resource.Secret {
	t.Helper()
	sec, err := w.secrets.Get(w.ctx, w.id)
	if err != nil {
		t.Fatal(err)
	}
	return sec
}

func reachable(sec resource.Secret) string {
	for _, c := range sec.Status.Conditions {
		if c.Type == "Reachable" {
			return string(c.Status) + "/" + c.Reason
		}
	}
	return ""
}

// The version read replaces the existence check: one provider read per
// pass, the value never read; the provider path is recorded.
func TestSecretWrites_VersionReplacesExists(t *testing.T) {
	w := newSecretWrites(t)
	sec := w.reconcile(t)
	if got := reachable(sec); got != "False/NoValueWritten" {
		t.Errorf("Reachable = %s", got)
	}
	if w.provider.versionCalls != 1 || w.provider.existsCalls != 0 || w.provider.readCalls != 0 {
		t.Errorf("version reads %d, exists %d, value reads %d; want 1, 0, 0", w.provider.versionCalls, w.provider.existsCalls, w.provider.readCalls)
	}
	if sec.Status.ProviderPath != "kv/data/a" || sec.Status.ValueVersion != 0 || sec.Status.LastSyncedAt != nil {
		t.Errorf("status %+v", sec.Status)
	}
	if len(w.woken) != 0 {
		t.Errorf("woken %v for no value", w.woken)
	}

	// A provider not set up yet answers no path: the recorded one stays.
	w.provider.path = ""
	if again := w.reconcile(t); again.Status.ProviderPath != "kv/data/a" || again.Metadata.ResourceVersion != sec.Metadata.ResourceVersion {
		t.Errorf("path %q, resourceVersion %d (was %d)", again.Status.ProviderPath, again.Metadata.ResourceVersion, sec.Metadata.ResourceVersion)
	}
}

// Serendip's own write records its version, so the next pass doesn't take
// it for someone else's; an unchanged version writes nothing.
func TestSecretWrites_OwnWriteAndUnchangedVersionWriteNothing(t *testing.T) {
	w := newSecretWrites(t)
	w.reconcile(t)
	written, err := w.r.WriteValue(w.ctx, w.id, map[string]any{"k": "v1"})
	if err != nil {
		t.Fatal(err)
	}
	if written.Status.ValueVersion != 1 || written.Status.LastWrittenBy == nil || written.Status.LastWrittenBy.Type != resource.WriterSerendip {
		t.Fatalf("after WriteValue: version %d, writer %+v", written.Status.ValueVersion, written.Status.LastWrittenBy)
	}
	if len(w.woken) != 1 {
		t.Fatalf("woken %v, want the write's wake-up", w.woken)
	}
	for range 3 {
		sec := w.reconcile(t)
		if sec.Metadata.ResourceVersion != written.Metadata.ResourceVersion {
			t.Fatalf("an unchanged version wrote: resourceVersion %d, was %d", sec.Metadata.ResourceVersion, written.Metadata.ResourceVersion)
		}
	}
	if len(w.woken) != 1 {
		t.Errorf("woken %v, want no more", w.woken)
	}
}

// A moved version is a write Serendip didn't make: lastSyncedAt moves, the
// users are woken, and the writer is a workload's only on a Secret some
// identity may write (unknown otherwise).
func TestSecretWrites_MovedVersionWakesTheUsers(t *testing.T) {
	for _, tc := range []struct {
		name       string
		writable   bool
		wantWriter *resource.ValueWriter
	}{
		{name: "a Secret an identity may write", writable: true, wantWriter: &resource.ValueWriter{Type: resource.WriterWorkload}},
		{name: "a Secret no identity may write", writable: false, wantWriter: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newSecretWrites(t)
			w.writable[w.id] = tc.writable
			written, err := w.r.WriteValue(w.ctx, w.id, map[string]any{"k": "v1"})
			if err != nil {
				t.Fatal(err)
			}
			// Aged, so the move is seen however coarse the clock is.
			then := time.Now().Add(-time.Hour)
			written.Status.LastSyncedAt = &then
			if _, err := w.secrets.Update(w.ctx, written); err != nil {
				t.Fatal(err)
			}
			w.woken = nil
			w.provider.version = 2 // a write through the provider's own API
			sec := w.reconcile(t)
			if sec.Status.ValueVersion != 2 || sec.Status.LastSyncedAt == nil || !sec.Status.LastSyncedAt.After(then) {
				t.Errorf("version %d, lastSyncedAt %v (the write's %v)", sec.Status.ValueVersion, sec.Status.LastSyncedAt, then)
			}
			if got, want := sec.Status.LastWrittenBy, tc.wantWriter; (got == nil) != (want == nil) || (got != nil && *got != *want) {
				t.Errorf("lastWrittenBy %+v, want %+v", got, want)
			}
			if len(w.woken) != 1 || w.woken[0] != w.id {
				t.Errorf("woken %v, want [%s]", w.woken, w.id)
			}
			if got := reachable(sec); got != "True/ValueExists" {
				t.Errorf("Reachable = %s", got)
			}
			// Noticed once.
			w.reconcile(t)
			if len(w.woken) != 1 {
				t.Errorf("woken %v after a second pass", w.woken)
			}
		})
	}
}

// A first value written by a workload (no write through Serendip at all)
// is noticed, so the Deployments waiting for it get it.
func TestSecretWrites_FirstValueByAWorkload(t *testing.T) {
	w := newSecretWrites(t)
	w.writable[w.id] = true
	w.reconcile(t)
	w.provider.version = 1
	sec := w.reconcile(t)
	if sec.Status.LastSyncedAt == nil || sec.Status.ValueVersion != 1 || reachable(sec) != "True/ValueExists" || len(w.woken) != 1 {
		t.Errorf("status %+v, woken %v", sec.Status, w.woken)
	}
}

// A value Serendip wrote before versions were recorded is the baseline:
// recorded, with no wake-up and lastSyncedAt kept, so the upgrade rolls
// nothing (criterion 13).
func TestSecretWrites_UpgradeBaselineRollsNothing(t *testing.T) {
	w := newSecretWrites(t)
	old := w.get(t)
	then := time.Now().Add(-time.Hour).Truncate(time.Second)
	old.Status.LastSyncedAt = &then
	if _, err := w.secrets.Update(w.ctx, old); err != nil {
		t.Fatal(err)
	}
	w.writable[w.id] = true
	w.provider.version = 3
	sec := w.reconcile(t)
	if sec.Status.ValueVersion != 3 || !sec.Status.LastSyncedAt.Equal(then) || sec.Status.LastWrittenBy != nil || len(w.woken) != 0 {
		t.Errorf("status %+v, woken %v", sec.Status, w.woken)
	}
	w.provider.version = 4
	if sec := w.reconcile(t); sec.Status.ValueVersion != 4 || len(w.woken) != 1 {
		t.Errorf("after the baseline a move is noticed: version %d, woken %v", sec.Status.ValueVersion, w.woken)
	}
}

// No value (deleted outside Serendip) keeps the recorded version, so a value
// written again is still noticed.
func TestSecretWrites_NoValueKeepsTheVersion(t *testing.T) {
	w := newSecretWrites(t)
	if _, err := w.r.WriteValue(w.ctx, w.id, map[string]any{"k": "v"}); err != nil {
		t.Fatal(err)
	}
	w.woken = nil
	w.provider.version = 0
	sec := w.reconcile(t)
	if reachable(sec) != "False/NoValueWritten" || sec.Status.ValueVersion != 1 || len(w.woken) != 0 {
		t.Errorf("status %+v, woken %v", sec.Status, w.woken)
	}
	w.provider.version = 1 // KV numbering restarts after a full delete
	if sec := w.reconcile(t); reachable(sec) != "True/ValueExists" || len(w.woken) != 0 {
		t.Errorf("the same version again isn't a write: %s, woken %v", reachable(sec), w.woken)
	}
	w.provider.version = 2
	if w.reconcile(t); len(w.woken) != 1 {
		t.Errorf("woken %v", w.woken)
	}
}

// A provider handle without versions falls back to Exists.
func TestSecretWrites_UnsupportedFallsBackToExists(t *testing.T) {
	w := newSecretWrites(t)
	w.provider.versionErr = reconcile.ErrValueVersionsUnsupported
	w.provider.exists = true
	sec := w.reconcile(t)
	if reachable(sec) != "True/ValueExists" || w.provider.existsCalls != 1 || sec.Status.ValueVersion != 0 || len(w.woken) != 0 {
		t.Errorf("Reachable %s, exists calls %d, status %+v, woken %v", reachable(sec), w.provider.existsCalls, sec.Status, w.woken)
	}
}

// A version read that fails changes nothing about the value and wakes no one.
func TestSecretWrites_FailedReadNoticesNothing(t *testing.T) {
	w := newSecretWrites(t)
	if _, err := w.r.WriteValue(w.ctx, w.id, map[string]any{"k": "v"}); err != nil {
		t.Fatal(err)
	}
	w.woken = nil
	w.provider.version, w.provider.versionErr = 5, errors.New("connection refused")
	sec := w.reconcile(t)
	if reachable(sec) != "Unknown/CheckFailed" || sec.Status.ValueVersion != 1 || len(w.woken) != 0 {
		t.Errorf("Reachable %s, version %d, woken %v", reachable(sec), sec.Status.ValueVersion, w.woken)
	}
}

// racingSecrets bumps the record before the first Update it's asked for,
// as a reconcile pass landing between WriteValue's two steps does.
type racingSecrets struct {
	store.Store[resource.SecretSpec, resource.SecretStatus]
	raced bool
}

func (s *racingSecrets) Update(ctx context.Context, sec resource.Secret) (resource.Secret, error) {
	if !s.raced {
		s.raced = true
		cur, err := s.Store.Get(ctx, sec.Metadata.ID)
		if err != nil {
			return resource.Secret{}, err
		}
		cur.Status.ProviderPath = "raced"
		if _, err := s.Store.Update(ctx, cur); err != nil {
			return resource.Secret{}, err
		}
	}
	return s.Store.Update(ctx, sec)
}

// A written value whose status update loses a race is recorded from a
// fresh read, not answered as a conflict (RP-014).
func TestSecretWrites_WriteValueRetriesALostStatusUpdate(t *testing.T) {
	w := newSecretWrites(t)
	racing := &racingSecrets{Store: w.secrets}
	r := reconcile.NewSecretReconciler(racing, w.provider)
	got, err := r.WriteValue(w.ctx, w.id, map[string]any{"k": "v"})
	if err != nil {
		t.Fatalf("WriteValue = %v, want the retry to succeed", err)
	}
	if got.Status.ProviderPath != "raced" || got.Status.ValueVersion != 1 || got.Status.LastSyncedAt == nil ||
		got.Status.LastWrittenBy == nil || got.Status.LastWrittenBy.Type != resource.WriterSerendip {
		t.Errorf("status %+v", got.Status)
	}
	if w.provider.writeCalls != 1 {
		t.Errorf("value writes %d, want 1 (only the status is retried)", w.provider.writeCalls)
	}
}

// A write whose answer has no version reads it, so the next pass doesn't
// take Serendip's own write for someone else's (contract review, T010).
func TestSecretWrites_UnnumberedAnswerReadsTheVersion(t *testing.T) {
	w := newSecretWrites(t)
	w.provider.unnumbered = true
	w.writable[w.id] = true
	got, err := w.r.WriteValue(w.ctx, w.id, map[string]any{"k": "v"})
	if err != nil || got.Status.ValueVersion != 1 {
		t.Fatalf("WriteValue = version %d, %v; want 1", got.Status.ValueVersion, err)
	}
	w.woken = nil
	if sec := w.reconcile(t); sec.Status.LastWrittenBy == nil || sec.Status.LastWrittenBy.Type != resource.WriterSerendip || len(w.woken) != 0 {
		t.Errorf("writer %+v, woken %v: Serendip's write taken for another's", sec.Status.LastWrittenBy, w.woken)
	}
}

// alwaysRacing loses every status update to another change.
type alwaysRacing struct {
	store.Store[resource.SecretSpec, resource.SecretStatus]
}

func (s alwaysRacing) Update(context.Context, resource.Secret) (resource.Secret, error) {
	return resource.Secret{}, store.ErrConflict
}

// A conflict that outlasts the retries still says the value was written.
func TestSecretWrites_LostRecordingSaysTheValueWasWritten(t *testing.T) {
	w := newSecretWrites(t)
	r := reconcile.NewSecretReconciler(alwaysRacing{w.secrets}, w.provider)
	_, err := r.WriteValue(w.ctx, w.id, map[string]any{"k": "v"})
	if !errors.Is(err, store.ErrConflict) || !strings.Contains(err.Error(), "the value was written") {
		t.Errorf("WriteValue = %v, want a conflict saying the value was written", err)
	}
	if w.provider.writeCalls != 1 {
		t.Errorf("value writes %d, want 1", w.provider.writeCalls)
	}
}

// The Deployment reconciler records which Secrets each identity was given
// write access to, and forgets them when the identity is turned off or the
// Deployment is gone; a pass that gives nothing keeps the last access.
func TestIdentity_WorkloadMayWriteFollowsTheAccessGiven(t *testing.T) {
	f := newIdentityFixture(t)
	a := f.secret(t, "a", &resource.OwnerRef{Kind: resource.KindProject, ID: f.proj})
	b := f.secret(t, "b", &resource.OwnerRef{Kind: resource.KindProject, ID: f.proj})
	f.grant(t, policy.SecretsOfficerRoleID, resource.Scope{Kind: resource.KindSecret, ID: a})
	f.grant(t, policy.SecretsUserRoleID, resource.Scope{Kind: resource.KindSecret, ID: b})
	if f.r.WorkloadMayWrite(a) {
		t.Fatal("writable before any pass")
	}
	f.reconcile(t, nil)
	if !f.r.WorkloadMayWrite(a) || f.r.WorkloadMayWrite(b) {
		t.Fatalf("may write a %v (want true), b %v (want false)", f.r.WorkloadMayWrite(a), f.r.WorkloadMayWrite(b))
	}

	f.access.signErr = reconcile.ErrProviderNotReady
	f.reconcile(t, nil)
	if !f.r.WorkloadMayWrite(a) {
		t.Error("a pass that gave nothing dropped the access")
	}
	f.access.signErr = nil

	f.setIdentity(t, false)
	f.reconcile(t, nil)
	if f.r.WorkloadMayWrite(a) {
		t.Error("still writable after the identity was turned off")
	}

	g := newIdentityFixture(t)
	c := g.secret(t, "c", &resource.OwnerRef{Kind: resource.KindProject, ID: g.proj})
	g.grant(t, policy.SecretsOfficerRoleID, resource.Scope{Kind: resource.KindSecret, ID: c})
	g.reconcile(t, nil)
	if !g.r.WorkloadMayWrite(c) {
		t.Fatal("not writable after the pass")
	}
	approved := store.WithApproval(g.ctx, store.ApprovalIntent{Approval: resource.Approval{
		Spec:   resource.ApprovalSpec{Action: resource.ApprovalAction{Verb: resource.ApprovalVerbDelete, Target: resource.Scope{Kind: resource.KindDeployment, ID: g.d.Metadata.ID}}},
		Status: resource.ApprovalStatus{Phase: resource.ApprovalApproved},
	}})
	if err := g.deployments.Delete(approved, g.d.Metadata.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := g.r.Reconcile(g.ctx, graph.ResourceRef{Kind: resource.KindDeployment, ID: g.d.Metadata.ID}); err != nil {
		t.Fatal(err)
	}
	if g.r.WorkloadMayWrite(c) {
		t.Error("still writable after the Deployment was deleted")
	}
}
