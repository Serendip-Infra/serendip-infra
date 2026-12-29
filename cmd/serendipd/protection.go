package main

import (
	"context"
	"database/sql"

	"github.com/serendip-infra/serendip-infra/api"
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
// The options are the API's part of it.
func registerProtection(engine *reconcile.Engine, db *sql.DB, kube *kubeWiring) []api.ServerOption {
	opts := []api.ServerOption{api.WithProtectionChanged(func() { engine.Enqueue(reconcile.ProtectionRef) })}
	var protector reconcile.PlatformProtector
	var whoAmI func(context.Context) (string, error)
	if kube != nil {
		p := openchoreo.NewProtector(kube.client)
		protector, whoAmI = p, kube.clusterIdentity.WhoAmI
		opts = append(opts, api.WithDirectChanges(p.DirectChanges))
	}
	r := reconcile.NewProtectionReconciler(sqlite.NewProtection(db), protector, whoAmI, kubernetes.ClusterUser)
	engine.Register(resource.KindProtection, r, func(context.Context) ([]graph.ResourceRef, error) {
		return []graph.ResourceRef{reconcile.ProtectionRef}, nil
	})
	engine.Enqueue(reconcile.ProtectionRef)
	return opts
}
