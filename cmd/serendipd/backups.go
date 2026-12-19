package main

import (
	"database/sql"
	"time"

	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/providers/backup/restic"
)

// registerBackups wires the backup vaults (spec 032). Their checks share
// the notifications' address check, which keeps the cluster's own ranges
// current, and their Secret reader. Must run before engine.Run.
func registerBackups(db *sql.DB, bus event.Bus, engine *reconcile.Engine, alerts *alerting) {
	vaults := sqlite.NewStore[resource.BackupVaultSpec, resource.BackupVaultStatus](db, resource.KindBackupVault).SetBus(bus)
	secrets := sqlite.NewStore[resource.SecretSpec, resource.SecretStatus](db, resource.KindSecret)
	engine.Register(resource.KindBackupVault,
		reconcile.NewBackupVaultReconciler(vaults, secrets, reconcile.SecretStrings(alerts.secrets), restic.NewProvider(alerts.client), time.Now),
		lister(vaults, resource.KindBackupVault))
}
