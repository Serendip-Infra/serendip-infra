package main

import (
	"context"
	"database/sql"
	"time"

	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/providers/backup/restic"
)

// registerBackups wires the backup vaults, the backups, their policies and
// restores (spec 032), and the backups of Serendip itself. The vaults' checks share the notifications' address check,
// which keeps the cluster's own ranges current, and their Secret reader.
// It returns the clean-ups that delete a backup, and a platform backup,
// from the vault when its record is deleted on purpose, and the platform's
// backups. Must run before engine.Run.
func registerBackups(db *sql.DB, dbPath string, bus event.Bus, engine *reconcile.Engine, alerts *alerting, kube *kubeWiring) (forget, forgetPlatform reconcile.CleanupFunc, _ *reconcile.PlatformRecoveryPointReconciler) {
	provider := restic.NewProvider(alerts.client).WithCluster(kube.client)
	read := reconcile.SecretStrings(alerts.secrets)
	vaults := sqlite.NewStore[resource.BackupVaultSpec, resource.BackupVaultStatus](db, resource.KindBackupVault).SetBus(bus)
	secrets := sqlite.NewStore[resource.SecretSpec, resource.SecretStatus](db, resource.KindSecret).SetResourceUniqueKey(resource.SecretKey)
	projects := sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject)
	approvals := sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](db, resource.KindApproval).SetBus(bus)
	points := sqlite.NewStore[resource.RecoveryPointSpec, resource.RecoveryPointStatus](db, resource.KindRecoveryPoint).SetBus(bus).SetDeleteGuard(sqlite.RecoveryPointDeleteGuard)
	// An install that a restore replaced writes nothing to its vault (spec
	// 038 plan decision 7).
	guard := &reconcile.VaultGuard{Marks: sqlite.VaultMarks{DB: db}, Marker: provider, Now: time.Now,
		Taken: func(id string) { engine.Enqueue(graph.ResourceRef{Kind: resource.KindBackupVault, ID: id}) }}
	engine.Register(resource.KindBackupVault,
		reconcile.NewBackupVaultReconciler(vaults, secrets, read, provider, time.Now).
			UseGuard(guard).
			UseSearch(reconcile.SearchStores{Points: points, Projects: projects, Unsettled: func(ctx context.Context) ([]resource.Approval, error) {
				return sqlite.ListApprovals(ctx, db, sqlite.ApprovalQuery{Unsettled: true})
			}}),
		lister(vaults, resource.KindBackupVault))
	volumes := sqlite.NewStore[resource.VolumeSpec, resource.VolumeStatus](db, resource.KindVolume).SetBus(bus).SetUniqueKey(resource.VolumeKey)
	envs := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment)
	engine.Register(resource.KindRecoveryPoint, reconcile.NewRecoveryPointReconciler(reconcile.RecoveryPointStores{
		Points:       points,
		Deployments:  sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment).SetBus(bus),
		Approvals:    approvals,
		Atomic:       sqlite.NewDB(db),
		Volumes:      volumes,
		Vaults:       vaults,
		Components:   sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent),
		Environments: envs,
		Applications: sqlite.NewStore[resource.ApplicationSpec, resource.ApplicationStatus](db, resource.KindApplication),
		Projects:     projects,
		Secrets:      secrets,
	}, read, provider, kube.deployments, engine.Enqueue, time.Now).UseGuard(guard), lister(points, resource.KindRecoveryPoint))

	policies := sqlite.NewStore[resource.BackupPolicySpec, resource.BackupPolicyStatus](db, resource.KindBackupPolicy).SetBus(bus)
	engine.Register(resource.KindBackupPolicy, reconcile.NewBackupPolicyReconciler(reconcile.BackupPolicyStores{
		Policies: policies, Points: points, NewPoints: points, Atomic: sqlite.NewDB(db), Volumes: volumes, Environments: envs,
	}, time.Now), lister(policies, resource.KindBackupPolicy))
	access := reconcile.VaultAccess{Vaults: vaults, Secrets: secrets, Read: read, Guard: guard}
	kube.volumes.UseRestores(access, provider, engine.Enqueue)
	forgetPlatform, platformBackups := registerPlatformBackups(db, dbPath, bus, engine, access, provider, kube)
	return reconcile.BackupForget(access, points, provider), forgetPlatform, platformBackups
}
