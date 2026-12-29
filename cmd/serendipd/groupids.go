package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/providers/identity/thunderid"
)

const (
	groupIDsActor = "system:group-ids"
	// groupIDsTimeout bounds one try: sign-in waits for it.
	groupIDsTimeout = 30 * time.Second
	// groupPage is how many groups one call lists.
	groupPage = 100
)

// groupIDs turns this install to groups by ID (spec 040 plan decision 5): it
// moves the role assignments that name a group, once, then has memberships
// answer from the directory. Until the move succeeds, names in tokens count
// as they did before, so no one loses access to a directory that's down.
type groupIDs struct {
	db      *sql.DB
	bus     event.Bus
	members *identity.Memberships
	// directory answers reconcile.ErrProviderNotReady until it's set up.
	directory func() (identity.Directory, error)

	mu sync.Mutex
}

// ensure does what's left to do, and logs a failure: it's called again.
func (g *groupIDs) ensure(ctx context.Context) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.members.IsByID() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, groupIDsTimeout)
	defer cancel()
	if err := g.move(ctx); err != nil {
		log.Printf("serendipd: role assignments to groups still go by the group's name, trying again: %v", err)
		return
	}
	g.members.ByID()
}

func (g *groupIDs) move(ctx context.Context) error {
	done, err := sqlite.GroupIDsMoved(ctx, g.db)
	if err != nil || done {
		return err
	}
	d, err := g.directory()
	if err != nil {
		return err
	}
	gm, ok := d.(identity.GroupManager)
	if !ok {
		return fmt.Errorf("the identity provider's directory can't list every group: %w", identity.ErrUnsupported)
	}
	groups, err := allGroups(ctx, gm)
	if err != nil {
		return err
	}
	ctx = audit.WithInterface(audit.WithActor(ctx, groupIDsActor), "serendipd")
	res, err := sqlite.MoveGroupAssignments(ctx, g.db, g.bus, findGroup(groups))
	if err != nil {
		return err
	}
	log.Printf("serendipd: role assignments name groups by ID now (%d changed)", res.Moved)
	if len(res.Missing) > 0 {
		log.Printf("serendipd: %d role assignment(s) name a group the identity provider doesn't have, or has twice, and grant nothing; an Owner should remove them or give the role again (with no Owner left, serendipd break-glass makes one): %s",
			len(res.Missing), strings.Join(res.Missing, ", "))
	}
	return nil
}

// allGroups lists every group, or fails: one left out would lose its roles.
func allGroups(ctx context.Context, gm identity.GroupManager) ([]identity.Group, error) {
	var all []identity.Group
	seen := map[string]bool{}
	for {
		page, err := gm.ListGroups(ctx, "", identity.Page{Offset: len(all), Limit: groupPage})
		if err != nil {
			return nil, err
		}
		for _, g := range page.Items {
			if seen[g.ID] {
				return nil, fmt.Errorf("%w: the groups changed while they were listed", reconcile.ErrProviderNotReady)
			}
			seen[g.ID] = true
			all = append(all, g)
		}
		switch {
		case len(all) == 0:
			// Every provider has its administrators' group: none at all is a
			// directory that isn't itself yet.
			return nil, fmt.Errorf("%w: the directory lists no groups", reconcile.ErrProviderNotReady)
		case page.Truncated, len(page.Items) == 0 && len(all) < page.Total:
			return nil, fmt.Errorf("%w: only %d of the directory's groups could be listed", reconcile.ErrProviderNotReady, len(all))
		case len(page.Items) == 0, page.Total > 0 && len(all) >= page.Total:
			return all, nil
		}
	}
}

// findGroup answers the one group an ID or a name stands for. Two groups of
// one name are told apart by no assignment, so neither gets it.
func findGroup(groups []identity.Group) sqlite.GroupFinder {
	byID := make(map[string]identity.Group, len(groups))
	for _, g := range groups {
		byID[g.ID] = g
	}
	return func(nameOrID string) (id, name string, ok bool) {
		if g, ok := byID[nameOrID]; ok {
			return g.ID, g.Name, true
		}
		if found := thunderid.GroupsNamed(groups, nameOrID); len(found) == 1 {
			return found[0].ID, found[0].Name, true
		}
		return "", "", false
	}
}
