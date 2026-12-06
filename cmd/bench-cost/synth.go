package main

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
)

const (
	mib = int64(1) << 20
	gib = int64(1) << 30
)

// requests is the i-th Deployment's requests: 100–500 millicores and
// 128–640 MiB, so the lines differ.
func requests(i int) cost.Quantities {
	return cost.Quantities{CPUMilli: int64(100 + 100*(i%5)), MemoryBytes: int64(128+128*(i%5)) * mib}
}

// synthNode is a node shaped like the L480: 8 threads, 8 GiB.
func synthNode(name, uid string) reconcile.NodeSample {
	return reconcile.NodeSample{Name: name, UID: uid,
		Capacity:    cost.Quantities{CPUMilli: 8000, MemoryBytes: 8 * gib},
		Allocatable: cost.Quantities{CPUMilli: 8000, MemoryBytes: 8*gib - 400*mib}}
}

// addHolders adds each Deployment's requests to node, and sorts its
// holders as the sampler's contract says.
func addHolders(n *reconcile.NodeSample, deps []deployment) {
	for _, d := range deps {
		n.Holders = append(n.Holders, reconcile.HolderSample{Holder: d.ID, Requests: requests(d.Index)})
	}
	slices.SortFunc(n.Holders, func(a, b reconcile.HolderSample) int { return cmp.Compare(a.Holder, b.Holder) })
}

// claims gives every fifth Deployment a 1 GiB volume on its node.
func claims(deps []deployment, nodeOf func(i int) string) []reconcile.ClaimSample {
	var out []reconcile.ClaimSample
	for _, d := range deps {
		if d.Index%5 == 0 {
			out = append(out, reconcile.ClaimSample{UID: "claim-" + d.ID, NodeUID: nodeOf(d.Index), Holder: d.ID, Bytes: gib})
		}
	}
	return out
}

// yearSampler is the year's cluster: two nodes, the platform and a little
// unattributed on the first, the Deployments split between them.
type yearSampler struct {
	deps []deployment
}

func (s yearSampler) Sample(context.Context) (reconcile.ClusterSample, error) {
	a, b := synthNode("bench-node-a", "bench-node-a"), synthNode("bench-node-b", "bench-node-b")
	half := len(s.deps) / 2
	a.Holders = []reconcile.HolderSample{
		{Holder: cost.HolderPlatform, Requests: cost.Quantities{CPUMilli: 2100, MemoryBytes: 4 * gib}},
		{Holder: cost.HolderUnattributed, Requests: cost.Quantities{CPUMilli: 50, MemoryBytes: 64 * mib}},
	}
	addHolders(&a, s.deps[:half])
	addHolders(&b, s.deps[half:])
	return reconcile.ClusterSample{Nodes: []reconcile.NodeSample{a, b},
		Claims: claims(s.deps, func(i int) string { return map[bool]string{true: a.UID, false: b.UID}[i < half] })}, nil
}

// realPlusSynth is the real cluster's sample with the world added: half
// the Deployments on its first node, the rest on a synthetic second one.
type realPlusSynth struct {
	real reconcile.ResourceSampler
	deps []deployment
}

func (s realPlusSynth) Sample(ctx context.Context) (reconcile.ClusterSample, error) {
	out, err := s.real.Sample(ctx)
	if err != nil || len(out.Nodes) == 0 {
		return out, err
	}
	half := len(s.deps) / 2
	first := &out.Nodes[0]
	addHolders(first, s.deps[:half])
	b := synthNode("bench-node-b", "bench-node-b")
	addHolders(&b, s.deps[half:])
	out.Nodes = append(out.Nodes, b)
	out.Claims = append(out.Claims, claims(s.deps, func(i int) string {
		if i < half {
			return first.UID
		}
		return b.UID
	})...)
	return out, nil
}

// halfUse answers half of each Deployment's requests as its use.
type halfUse struct {
	byKey map[reconcile.WorkloadKey]cost.Quantities
}

func newHalfUse(deps []deployment) halfUse {
	u := halfUse{byKey: map[reconcile.WorkloadKey]cost.Quantities{}}
	for _, d := range deps {
		r := requests(d.Index)
		u.byKey[reconcile.WorkloadKey{ComponentID: d.Component, EnvironmentID: d.Environment}] =
			cost.Quantities{CPUMilli: r.CPUMilli / 2, MemoryBytes: r.MemoryBytes / 2}
	}
	return u
}

func (u halfUse) UsageByWorkload(_ context.Context, keys []reconcile.WorkloadKey, _, _ time.Time) (map[reconcile.WorkloadKey]cost.Quantities, error) {
	out := make(map[reconcile.WorkloadKey]cost.Quantities, len(keys))
	for _, k := range keys {
		if q, ok := u.byKey[k]; ok {
			out[k] = q
		}
	}
	return out, nil
}
