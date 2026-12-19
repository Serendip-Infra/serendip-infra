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

// registerBackups wires the backup vaults and the backups (spec 032). The
// vaults' checks share the notifications' address check, which keeps the
// cluster's own ranges current, and their Secret reader. Must run before
// engine.Run.
func registerBackups(db *sql.DB, bus event.Bus, engine *reconcile.Engine, alerts *alerting, kube *kubeWiring) {
	provider := restic.NewProvider(alerts.client).WithCluster(kube.client)
	read := reconcile.SecretStrings(alerts.secrets)
	vaults := sqlite.NewStore[resource.BackupVaultSpec, resource.BackupVaultStatus](db, resource.KindBackupVault).SetBus(bus)
	secrets := sqlite.NewStore[resource.SecretSpec, resource.SecretStatus](db, resource.KindSecret)
	engine.Register(resource.KindBackupVault,
		reconcile.NewBackupVaultReconciler(vaults, secrets, read, provider, time.Now),
		lister(vaults, resource.KindBackupVault))

	points := sqlite.NewStore[resource.RecoveryPointSpec, resource.RecoveryPointStatus](db, resource.KindRecoveryPoint).SetBus(bus)
	engine.Register(resource.KindRecoveryPoint, reconcile.NewRecoveryPointReconciler(reconcile.RecoveryPointStores{
		Points:       points,
		Deployments:  sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment).SetBus(bus),
		Approvals:    sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](db, resource.KindApproval).SetBus(bus),
		Atomic:       sqlite.NewDB(db),
		Volumes:      sqlite.NewStore[resource.VolumeSpec, resource.VolumeStatus](db, resource.KindVolume).SetBus(bus).SetUniqueKey(resource.VolumeKey),
		Vaults:       vaults,
		Components:   sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent),
		Environments: sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment),
		Secrets:      secrets,
	}, read, provider, kube.deployments, engine.Enqueue, time.Now), lister(points, resource.KindRecoveryPoint))
}
