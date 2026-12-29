package reconcile_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

type removals struct {
	identity.PeopleManager
	identity.GroupManager
	calls []string
	err   error
}

func (r *removals) RemovePerson(_ context.Context, id string) error {
	r.calls = append(r.calls, "person "+id)
	return r.err
}

func (r *removals) RemoveGroup(_ context.Context, id string) error {
	r.calls = append(r.calls, "group "+id)
	return r.err
}

func (r *removals) RemoveMember(_ context.Context, g, p string) error {
	r.calls = append(r.calls, "member "+g+" "+p)
	return r.err
}

func TestDirectoryCleanups(t *testing.T) {
	r, down := &removals{}, error(nil)
	c := reconcile.DirectoryCleanups(func() (identity.PeopleManager, identity.GroupManager, error) { return r, r, down })
	refs := map[resource.Kind]string{resource.KindPerson: "ann", resource.KindGroup: "g-1", resource.KindGroupMembership: "g-1:ann"}
	run := func(k resource.Kind) error { return c[k](t.Context(), resource.ApprovalRef{Kind: k, ID: refs[k]}) }
	for k := range refs {
		r.err, down = nil, nil
		if err := run(k); err != nil {
			t.Errorf("%s: %v", k, err)
		}
		if r.err = reconcile.ErrProviderNotReady; !errors.Is(run(k), r.err) {
			t.Errorf("%s: a failure was swallowed", k)
		}
		if down = identity.ErrUnsupported; !errors.Is(run(k), down) {
			t.Errorf("%s: no provider, and it counts as removed", k)
		}
	}
	slices.Sort(r.calls)
	if want := []string{"group g-1", "group g-1", "member g-1 ann", "member g-1 ann", "person ann", "person ann"}; !slices.Equal(r.calls, want) {
		t.Errorf("calls: %v", r.calls)
	}
	down = nil
	for _, gone := range []error{identity.ErrUnknownGroup, identity.ErrUnknownSubject} {
		if r.err = gone; run(resource.KindGroupMembership) != nil {
			t.Errorf("%v: the membership is gone with it", gone)
		}
	}
	if c[resource.KindGroupMembership](t.Context(), resource.ApprovalRef{ID: "odd"}) == nil {
		t.Error("an ID that names no membership")
	}
}

// A removal refuses the person only when its record was written too.
func TestPersonAccessWriter_Remove(t *testing.T) {
	db := accessDB(t)
	st, access := sqlite.NewStore[resource.PersonAccessSpec, resource.PersonAccessStatus](db, resource.KindPersonAccess), identity.NewAccess(false)
	w := reconcile.NewPersonAccessWriter(st, access)
	full := errors.New("full")
	remove := func(err error) error {
		return w.Remove(t.Context(), sqlite.NewDB(db), "ann", func(context.Context, store.Tx) error { return err })
	}
	if err := remove(full); !errors.Is(err, full) || access.Blocked("ann") {
		t.Fatalf("%v, blocked %v", err, access.Blocked("ann"))
	}
	if _, err := st.Get(t.Context(), "ann"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("stored though it failed: %v", err)
	}
	for range 2 { // again is the same
		if err := remove(nil); err != nil || !access.Blocked("ann") {
			t.Fatalf("%v, blocked %v", err, access.Blocked("ann"))
		}
	}
	pa, err := st.Get(t.Context(), "ann")
	if err != nil || !pa.Spec.Removed || !pa.Spec.Blocked || pa.Spec.SignInStamp == "" {
		t.Errorf("%+v, %v", pa.Spec, err)
	}
	if pa, err = w.Unblock(t.Context(), "ann"); err != nil || pa.Spec.Removed || access.Blocked("ann") {
		t.Errorf("unblocked: %+v, %v", pa.Spec, err)
	}
}
