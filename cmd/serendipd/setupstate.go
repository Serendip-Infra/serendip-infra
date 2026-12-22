package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// readinessNotSetUp is each platform capability's readiness while the
// install waits for its first setup (spec 033).
const readinessNotSetUp = "NotSetUp"

// clusterHasAdmin says whether the cluster already holds the identity
// service's administrator: nil when there's no cluster.
type clusterHasAdmin func(context.Context) (bool, error)

// decideSetup reads this install's setup state, recognising one from
// before spec 033 on first sight (plan decision 2). It answers nil when it
// can't tell: the store holds no install, and the cluster can't be read.
// Then nothing is held back and nothing is recorded, and the next start
// decides. The decision is recorded, and audited, as serendipd.
func decideSetup(ctx context.Context, db *sql.DB, hasAdmin clusterHasAdmin) (*resource.Setup, error) {
	s, err := sqlite.Setup(ctx, db)
	if err != nil || s != nil {
		return s, err
	}
	ctx = audit.WithInterface(audit.WithActor(ctx, "serendipd"), "bootstrap")
	reason, err := installHeld(ctx, db)
	if err != nil {
		return nil, err
	}
	if reason == "" {
		if hasAdmin == nil {
			log.Print("serendipd: setup: no cluster configured, so whether this install was set up can't be told; nothing is held back")
			return nil, nil
		}
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		found, err := hasAdmin(cctx)
		cancel()
		if err != nil {
			log.Printf("serendipd: setup: can't tell whether this install was set up, the cluster can't be read (%v); nothing is held back, the next start decides", err)
			return nil, nil
		}
		if found {
			reason = "the cluster already holds the sign-in administrator"
		}
	}
	next := resource.Setup{State: resource.SetupNotSetUp}
	if reason != "" {
		next = resource.Setup{State: resource.SetupDone, Adopted: reason}
	}
	saved, err := sqlite.SaveSetup(ctx, db, next)
	if err != nil {
		return nil, fmt.Errorf("setup: record the state: %w", err)
	}
	if reason != "" {
		log.Printf("serendipd: setup: this install was set up before setup was recorded (%s)", reason)
	}
	return &saved, nil
}

// installHeld says why the store already holds an install, or "" if it
// doesn't: a restore, any Project, or any package.
func installHeld(ctx context.Context, db *sql.DB) (string, error) {
	restored, err := sqlite.PlatformRestore(ctx, db)
	if err != nil {
		return "", err
	}
	if restored != nil {
		return "it was restored from a platform backup", nil
	}
	counts, err := sqlite.CountKinds(ctx, db)
	if err != nil {
		return "", err
	}
	if n := counts[string(resource.KindProject)]; n > 0 {
		return fmt.Sprintf("the store holds %d Projects", n), nil
	}
	if n := counts[string(resource.KindProviderInstance)]; n > 0 {
		return fmt.Sprintf("the store holds %d packages", n), nil
	}
	return "", nil
}

// setupHeldBack says whether a setup state holds the platform back.
func setupHeldBack(s *resource.Setup) bool {
	return s != nil && (s.State == resource.SetupNotSetUp || s.State == resource.SetupRestoring)
}
