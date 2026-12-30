package sqlite_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/core/store/storetest"
)

// A removal is one record: the Approval, the end of the person's roles, and
// the entry, or nothing.
func TestDirectoryRecords_RemoveIn(t *testing.T) {
	w := newApprovalWorld(t)
	d := sqlite.NewDirectoryRecords(w.db, nil)
	roles := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](w.db, resource.KindRoleAssignment)
	for _, p := range []resource.PrincipalRef{{Type: resource.PrincipalPerson, ID: "ann"}, {Type: resource.PrincipalPerson, ID: "bob"}, {Type: resource.PrincipalGroup, ID: "ann"}} {
		if _, err := roles.Create(t.Context(), resource.RoleAssignment{Metadata: resource.Metadata{Name: "r"},
			Spec: resource.RoleAssignmentSpec{Principal: p, RoleDefinitionID: "reader", Scope: resource.RootScope}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.PasswordLinkMade(t.Context(), "ann", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	remove := func(ctx context.Context, also error) error {
		return sqlite.NewDB(w.db).Atomically(ctx, func(tx store.Tx) error {
			return errors.Join(d.RemoveIn(ctx, tx, resource.KindPerson, "ann", "ann", resource.PersonEntry{Username: "ann"}), also)
		})
	}
	left := func() int {
		t.Helper()
		all, err := roles.List(t.Context(), store.ListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return len(all)
	}

	ctx := storetest.Approved(t.Context(), resource.KindPerson, "ann", false)
	stop := errors.New("stop")
	for name, tt := range map[string]struct {
		ctx  context.Context
		also error
		want error
	}{
		"no approval":        {t.Context(), nil, store.ErrNoApproval},
		"another's approval": {storetest.Approved(t.Context(), resource.KindPerson, "bob", false), nil, nil},
		"another kind's":     {storetest.Approved(t.Context(), resource.KindGroup, "ann", false), nil, nil},
		"rolled back":        {ctx, stop, stop},
	} {
		if err := remove(tt.ctx, tt.also); err == nil || tt.want != nil && !errors.Is(err, tt.want) {
			t.Errorf("%s: %v", name, err)
		}
		if left() != 3 || len(w.listApprovals(t)) != 0 {
			t.Fatalf("%s: something was written", name)
		}
	}

	if err := remove(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if left() != 2 {
		t.Errorf("%d assignments left, want bob's and the group's", left())
	}
	got := w.listApprovals(t)
	if len(got) != 1 || got[0].Status.Phase != resource.ApprovalExecuted || len(got[0].Status.BlastRadius) != 2 {
		t.Fatalf("approvals: %+v", got)
	}
	open, err := d.Removing(t.Context())
	if err != nil || len(open) != 1 || !open[resource.Scope{Kind: resource.KindPerson, ID: "ann"}] {
		t.Errorf("removing: %v, %v", open, err)
	}
	if links, err := d.PasswordLinks(t.Context(), time.Now()); err != nil || len(links) != 0 {
		t.Errorf("links: %v, %v", links, err)
	}
	// Once cleaned up, it's no longer under way.
	a := got[0]
	for i := range a.Status.BlastRadius {
		a.Status.BlastRadius[i].CleanedUp = true
	}
	if _, err := w.approvals.Update(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	if open, err := d.Removing(t.Context()); err != nil || len(open) != 0 {
		t.Errorf("removing, once it's done: %v, %v", open, err)
	}
}

func TestDirectoryRecords_PasswordLinks(t *testing.T) {
	d := sqlite.NewDirectoryRecords(newApprovalWorld(t).db, nil)
	now := time.Now()
	for p, at := range map[string]time.Time{"ann": now.Add(time.Hour), "bob": now.Add(-time.Second), "cat": now.Add(time.Minute)} {
		if err := d.PasswordLinkMade(t.Context(), p, at); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.PasswordLinkGone(t.Context(), "cat"); err != nil {
		t.Fatal(err)
	}
	if got, err := d.PasswordLinks(t.Context(), now); err != nil || len(got) != 1 || !got["ann"].Equal(now.Add(time.Hour).Truncate(time.Microsecond)) && got["ann"].Sub(now.Add(time.Hour)).Abs() > time.Second {
		t.Errorf("%v, %v; want only the one that still works", got, err)
	}
}
