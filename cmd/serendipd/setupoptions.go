package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/provider"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/profiles"
	"github.com/serendip-infra/serendip-infra/providers/compute/kubernetes"
	"github.com/serendip-infra/serendip-infra/providers/networking/cilium"
)

// setupSources is what the wizard reads (spec 033 plan decision 7): the
// machines through the Compute provider, what was chosen at bootstrap, the
// profiles and the platform's measured cost. compute and detect are nil
// without a cluster, and the wizard then says the machines can't be read.
func setupSources(compute reconcile.NodeCluster, detect func(context.Context) (detectedNetwork, error)) (api.SetupSources, error) {
	ps, err := profiles.Profiles()
	if err != nil {
		return api.SetupSources{}, err
	}
	src := api.SetupSources{PlatformMiB: platformIdleMiB(), PerNodeMiB: perNodeIdleMiB()}
	for _, p := range ps {
		src.Profiles = append(src.Profiles, api.SetupProfile{Name: p.Name, MinNodes: p.MinNodes, MinControlPlanes: p.MinControlPlanes, Summary: p.Summary,
			Lacks: p.Lacks, RecommendedPackages: p.RecommendedPackages})
	}
	if compute != nil {
		src.Nodes = compute.Nodes
	}
	if compute != nil && detect != nil {
		src.Found = func(ctx context.Context) (map[string]string, error) { return foundAtBootstrap(ctx, compute, detect) }
	}
	return src, nil
}

// foundAtBootstrap names the cluster software and the pod network in use:
// each is one of the catalogue's providers, or left out when it can't be
// told (another distribution).
func foundAtBootstrap(ctx context.Context, compute reconcile.NodeCluster, detect func(context.Context) (detectedNetwork, error)) (map[string]string, error) {
	out := map[string]string{}
	nodes, err := compute.Nodes(ctx)
	if err != nil {
		return nil, fmt.Errorf("the machines can't be read: %w", err)
	}
	if len(nodes) > 0 && strings.Contains(nodes[0].Version, "+k3s") {
		out[capCompute] = "k3s"
	}
	d, err := detect(ctx)
	if err != nil {
		return nil, fmt.Errorf("the pod network can't be told: %w", err)
	}
	out[capNetworking] = d.name
	return out, nil
}

// platformIdleMiB is the always-on platform's idle memory on its first
// machine.
func platformIdleMiB() int {
	mem, _ := platformIdle()
	return mem
}

// perNodeIdleMiB is what each machine past the first adds: its own cluster
// software and the pod network's agent. It's the first machine's figure,
// which holds the control plane too, so it's on the high side for a worker.
func perNodeIdleMiB() int {
	mem, _ := provider.Total(kubernetes.ClusterRequirements, cilium.Requirements)
	return mem
}
