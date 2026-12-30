package reconcile_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

func accessDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "access.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	return db
}

// signInProvider is an identity provider that keeps one stamp.
type signInProvider struct {
	calls []string
	stamp string
	drops bool // takes a stamp and doesn't keep it
	err   error
}

func (p *signInProvider) EndSignIns(_ context.Context, person string) error {
	p.calls = append(p.calls, "end "+person)
	return p.err
}

func (p *signInProvider) StampSignIns(_ context.Context, person, stamp string) (bool, error) {
	p.calls = append(p.calls, "stamp "+person)
	if p.drops {
		return true, reconcile.ErrProviderNotReady
	}
	changed := p.err == nil && p.stamp != stamp
	if changed {
		p.stamp = stamp
	}
	return changed, p.err
}

func TestPersonAccess(t *testing.T) {
	ctx := t.Context()
	people := sqlite.NewStore[resource.PersonAccessSpec, resource.PersonAccessStatus](accessDB(t), resource.KindPersonAccess)
	access := identity.NewAccess(true)
	w := reconcile.NewPersonAccessWriter(people, access)
	p := &signInProvider{}
	r := reconcile.NewPersonAccessReconciler(people, access, p)
	check := func(stamp string) error { return access.Check(identity.Principal{Subject: "ann", SignInStamp: stamp}) }
	// pass reconciles, and expects these calls and this state.
	pass := func(what string, retry bool, status resource.ConditionStatus, reason string, calls ...string) resource.PersonAccess {
		t.Helper()
		p.calls = nil
		err := r.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindPersonAccess, ID: "ann"})
		if again := (reconcile.RequeueAfter{}); errors.As(err, &again) != retry || err != nil && !retry {
			t.Errorf("%s: %v", what, err)
		}
		pa, err := people.Get(ctx, "ann")
		if err != nil {
			t.Fatal(err)
		}
		c := pa.Status.Conditions
		if !slices.Equal(p.calls, calls) || len(c) != 1 || c[0].Status != status || c[0].Reason != reason {
			t.Errorf("%s: calls %q, want %q; %+v", what, p.calls, calls, c)
		}
		return pa
	}

	// Signing out counts at once, whatever the provider does.
	p.err = reconcile.ErrProviderNotReady
	first, err := w.SignOut(ctx, "ann")
	if err != nil || first.Spec.Blocked || first.Spec.SignInStamp == "" || !errors.Is(check("old"), identity.ErrSignedOut) {
		t.Fatalf("%+v, %v", first.Spec, err)
	}
	pass("provider down", true, resource.ConditionFalse, reconcile.ReasonProviderNotReady, "end ann")
	p.err = nil
	done := pass("ended before stamped", false, resource.ConditionTrue, reconcile.ReasonSignInsEnded, "end ann", "stamp ann")
	if p.stamp != first.Spec.SignInStamp || check(p.stamp) != nil || done.Status.StampedAt == nil {
		t.Errorf("stamp %q, status %+v", p.stamp, done.Status)
	}
	if again := pass("nothing left to do", false, resource.ConditionTrue, reconcile.ReasonSignInsEnded); again.Metadata.ResourceVersion != done.Metadata.ResourceVersion {
		t.Error("written again without a change")
	}
	// A new start looks once, and puts a stamp back that somebody changed.
	r = reconcile.NewPersonAccessReconciler(people, access, p)
	p.stamp = "theirs"
	pass("changed at the provider", false, resource.ConditionTrue, reconcile.ReasonSignInsEnded, "stamp ann")
	if p.stamp != first.Spec.SignInStamp {
		t.Error("not put back")
	}

	// A provider that doesn't keep the stamp is asked again later, not at once:
	// a status written each time would be an event each time.
	if _, err := w.SignOut(ctx, "ann"); err != nil {
		t.Fatal(err)
	}
	p.drops = true
	dropped := pass("not kept", true, resource.ConditionFalse, reconcile.ReasonProviderNotReady, "end ann", "stamp ann")
	if again := pass("still not kept", true, resource.ConditionFalse, reconcile.ReasonProviderNotReady, "end ann", "stamp ann"); again.Metadata.ResourceVersion != dropped.Metadata.ResourceVersion {
		t.Error("written at every try")
	}
	p.drops = false

	// Blocking ends the sign-ins too, and once.
	blocked, err := w.Block(ctx, "ann")
	if err != nil || blocked.Spec.SignInStamp == first.Spec.SignInStamp || !errors.Is(check(blocked.Spec.SignInStamp), identity.ErrBlocked) {
		t.Fatalf("%+v, %v", blocked.Spec, err)
	}
	if again, err := w.Block(ctx, "ann"); err != nil || again.Metadata.ResourceVersion != blocked.Metadata.ResourceVersion {
		t.Errorf("blocked twice: %+v, %v", again, err)
	}
	pass("blocked", false, resource.ConditionTrue, reconcile.ReasonSignInsEnded, "end ann", "stamp ann")
	if _, err := w.Unblock(ctx, "ann"); err != nil || check(blocked.Spec.SignInStamp) != nil || !errors.Is(check(first.Spec.SignInStamp), identity.ErrSignedOut) {
		t.Errorf("unblocked: %v", err)
	}

	for reason, err := range map[string]error{reconcile.ReasonSignInsNotSupported: identity.ErrUnsupported, reconcile.ReasonSignInsPersonGone: identity.ErrUnknownSubject} {
		if _, err := w.SignOut(ctx, "ann"); err != nil {
			t.Fatal(err)
		}
		p.err = err
		status := resource.ConditionTrue
		if reason == reconcile.ReasonSignInsNotSupported {
			status = resource.ConditionFalse
		}
		pass(reason, false, status, reason, "end ann")
		pass(reason+", again", false, status, reason)
	}

	if pa, err := w.Unblock(ctx, "bob"); err != nil || pa.Metadata.ResourceVersion != 0 {
		t.Errorf("someone never blocked got a record: %+v, %v", pa, err)
	}
	if _, err := w.Block(ctx, ""); !errors.Is(err, resource.ErrValidation) {
		t.Errorf("nobody: %v", err)
	}
}

// The writer's change goes through while the reconciler writes the status.
func TestPersonAccessWriter_Conflict(t *testing.T) {
	people := sqlite.NewStore[resource.PersonAccessSpec, resource.PersonAccessStatus](accessDB(t), resource.KindPersonAccess)
	access := identity.NewAccess(true)
	s := &conflicting{PersonAccessStore: people}
	w := reconcile.NewPersonAccessWriter(s, access)
	if _, err := w.SignOut(t.Context(), "ann"); err != nil {
		t.Fatal(err)
	}
	s.conflicts = 2
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // whoever asked went away
	if _, err := w.Block(ctx, "ann"); err != nil || !access.Blocked("ann") {
		t.Errorf("%v, blocked %v", err, access.Blocked("ann"))
	}
}

type conflicting struct {
	reconcile.PersonAccessStore
	conflicts int
}

func (c *conflicting) Update(ctx context.Context, pa resource.PersonAccess) (resource.PersonAccess, error) {
	if c.conflicts > 0 {
		c.conflicts--
		pa.Metadata.ResourceVersion--
	}
	return c.PersonAccessStore.Update(ctx, pa)
}
