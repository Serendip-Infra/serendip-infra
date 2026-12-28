package main

import (
	"context"
	"database/sql"
	"log"
	"time"

	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/core/terminal"
)

// endTerminalsWithin bounds ending the open terminals at a stop. What takes
// longer is ended by the next start.
const endTerminalsWithin = 20 * time.Second

// newTerminals keeps the terminal sessions (spec 035 plan decision 15), each
// checked with the server's own policy engine.
func newTerminals(db *sql.DB, opener terminal.Opener, engine *policy.Engine) *terminal.Manager {
	return terminal.NewManager(terminal.Config{
		Opener:       opener,
		Store:        sqlite.NewTerminals(db),
		Deployments:  sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment).Get,
		Environments: sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment).Get,
		Decide:       engine.Decide,
	})
}

func stopTerminals(m *terminal.Manager) {
	ctx, cancel := context.WithTimeout(context.Background(), endTerminalsWithin)
	defer cancel()
	if err := m.Stop(ctx); err != nil {
		log.Printf("serendipd: %v", err)
	}
}
