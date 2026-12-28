package main

import (
	"context"
	"database/sql"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/providers/application/openchoreo"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// registerProtection registers the protection setting's reconciler (spec 035
// T027). It doesn't wait for the application platform: the rules hold from
// the engine's first pass, before there's anything to protect. kube is nil
// without a cluster, and the status then says so.
func registerProtection(engine *reconcile.Engine, db *sql.DB, kube *kubeWiring) {
	var protector reconcile.PlatformProtector
	var whoAmI func(context.Context) (string, error)
	if kube != nil {
		protector, whoAmI = openchoreo.NewProtector(kube.client), kube.clusterIdentity.WhoAmI
	}
	r := reconcile.NewProtectionReconciler(sqlite.NewProtection(db), protector, whoAmI, kubernetes.ClusterUser)
	engine.Register(resource.KindProtection, r, func(context.Context) ([]graph.ResourceRef, error) {
		return []graph.ResourceRef{reconcile.ProtectionRef}, nil
	})
	engine.Enqueue(reconcile.ProtectionRef)
}
