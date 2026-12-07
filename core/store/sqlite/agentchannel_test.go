package sqlite_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 031 T010: what the agent channel reads from the store.

func TestInvitations_FoundByCodeHash(t *testing.T) {
	ctx := context.Background()
	db := openMigrated(t)
	s := sqlite.NewNodeStores(db, nil)
	hash := resource.InvitationCodeHash("the-code")
	inv, err := s.Invitations.Create(ctx, resource.JoinInvitation{Metadata: resource.Metadata{Name: "i"},
		Spec:   resource.JoinInvitationSpec{ExpiresAt: time.Now().Add(time.Hour)},
		Status: resource.JoinInvitationStatus{Phase: resource.InvitationActive, CodeHash: hash}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Invitations.GetByKey(ctx, hash)
	if err != nil || got.Metadata.ID != inv.Metadata.ID {
		t.Fatalf("GetByKey = %v, %v", got.Metadata.ID, err)
	}
	for _, k := range []string{"", resource.InvitationCodeHash("other")} {
		if _, err := s.Invitations.GetByKey(ctx, k); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("GetByKey(%q) = %v, want ErrNotFound", k, err)
		}
	}
	// A store without a key finds nothing by one.
	if _, err := s.Nodes.GetByKey(ctx, hash); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("keyless store: %v", err)
	}
	err = sqlite.NewDB(db).Atomically(ctx, func(tx store.Tx) error {
		got, err := s.Invitations.GetByKeyIn(ctx, tx, hash)
		if err == nil && got.Metadata.ID != inv.Metadata.ID {
			t.Errorf("GetByKeyIn = %s", got.Metadata.ID)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestNodeNameTakenIn_IgnoresNodesThatLeft(t *testing.T) {
	ctx := context.Background()
	db := openMigrated(t)
	s := sqlite.NewNodeStores(db, nil)
	for name, phase := range map[string]resource.NodePhase{"live": resource.NodeJoined, "gone": resource.NodeRemoved,
		"refused": resource.NodeRejected, "hardware": ""} {
		if _, err := s.Nodes.Create(ctx, resource.Node{Metadata: resource.Metadata{Name: name}, Status: resource.NodeStatus{Phase: phase}}); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]bool{"live": true, "hardware": true, "gone": false, "refused": false, "new": false}
	err := sqlite.NewDB(db).Atomically(ctx, func(tx store.Tx) error {
		for name, w := range want {
			got, err := sqlite.NodeNameTakenIn(ctx, tx, db, name)
			if err != nil {
				return err
			}
			if got != w {
				t.Errorf("%s taken = %v, want %v", name, got, w)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestInstanceID_MadeOnceAndKept(t *testing.T) {
	ctx := context.Background()
	db := openMigrated(t)
	first, err := sqlite.InstanceID(ctx, db)
	if err != nil || len(first) != 32 {
		t.Fatalf("InstanceID = %q, %v", first, err)
	}
	again, err := sqlite.InstanceID(ctx, db)
	if err != nil || again != first {
		t.Errorf("second read = %q, %v; want %q", again, err, first)
	}
	if other, _ := sqlite.InstanceID(ctx, openMigrated(t)); other == first {
		t.Error("two stores share an instance ID")
	}
}
