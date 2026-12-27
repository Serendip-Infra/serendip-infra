package main

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/providers/ai/llamacpp"
	"github.com/serendip-infra/serendip-infra/providers/application/openchoreo"
	buildplane "github.com/serendip-infra/serendip-infra/providers/build/openchoreo"
	"github.com/serendip-infra/serendip-infra/providers/gateway/kgateway"
	"github.com/serendip-infra/serendip-infra/providers/identity/thunderid"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
	obsplane "github.com/serendip-infra/serendip-infra/providers/observability/openchoreo"
	"github.com/serendip-infra/serendip-infra/providers/secrets/openbao"
	"github.com/serendip-infra/serendip-infra/providers/storage/localpath"
)

// platformNamespaces is serendipd's costPlatformNamespaces
// (cmd/serendipd/wiring.go), which a command can't import.
func platformNamespaces() []string {
	return []string{
		"kube-system",
		openbao.Namespace, localpath.Namespace, thunderid.Namespace, kgateway.Namespace,
		openchoreo.CertManagerNamespace, openchoreo.ControlPlaneNamespace, openchoreo.DataPlaneNamespace,
		obsplane.PlaneNamespace,
		buildplane.PlaneNamespace, buildplane.BuildsNamespace, buildplane.RunNamespace,
		llamacpp.Namespace,
	}
}

// tickTime is one tick's cost.
type tickTime struct {
	Wall time.Duration `json:"wallNs"`
	// CPU is the process's user and system time over the tick; 0 where
	// it can't be read.
	CPU time.Duration `json:"cpuNs"`
	// Holders and Nodes are what the sample held.
	Holders, Nodes int
	// The tick's phases, wall time: the cluster reads (with the world
	// added), the holder snapshots, and the store's write.
	Read, Snapshots, Apply time.Duration
	// ReadCPU is the process's CPU time over the cluster reads.
	ReadCPU time.Duration
}

// runSample ticks the real collector n times over the real sampler plus
// the world, timing each. The first tick has no interval to apply (no
// earlier sample), so it's run and left out.
func runSample(ctx context.Context, db *sql.DB, w world, kubeconfig string, n int) ([]tickTime, error) {
	cfg, err := kubernetes.LoadConfig(kubeconfig)
	if err != nil {
		return nil, fmt.Errorf("load kubeconfig: %w", err)
	}
	client, err := kubernetes.NewClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("build client: %w", err)
	}
	deployments := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment)
	names, err := sqlite.LoadPlatformNames(ctx, db)
	if err != nil {
		return nil, err
	}
	list := func(ctx context.Context) ([]resource.Deployment, error) {
		return deployments.List(ctx, store.ListOptions{})
	}
	sampler := &countingSampler{inner: realPlusSynth{real: openchoreo.NewSampler(client, list, platformNamespaces()).UseNames(names), deps: w.Deployments}}
	holders := reconcile.StoreCostHolders{
		Deployments:  deployments,
		Components:   sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent),
		Applications: sqlite.NewStore[resource.ApplicationSpec, resource.ApplicationStatus](db, resource.KindApplication),
		Environments: sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment),
		Projects:     sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject),
	}
	costs := &timedCosts{CostStore: sqlite.NewCosts(db)}
	timedH := &timedHolders{inner: holders}
	collector := reconcile.NewCostCollector(sampler, costs, timedH, time.Now)

	// Marks 5 minutes apart from now, as the collector's own loop ticks;
	// the tick itself runs at once.
	at := time.Now().UTC().Truncate(reconcile.CostSampleEvery)
	var out []tickTime
	for i := range n + 1 {
		cpu0, _ := processCPU()
		t0 := time.Now()
		if err := collector.Tick(ctx, at); err != nil {
			return out, fmt.Errorf("tick %d: %w", i, err)
		}
		wall := time.Since(t0)
		cpu1, ok := processCPU()
		if i > 0 {
			t := tickTime{Wall: wall, Holders: sampler.holders, Nodes: sampler.nodes,
				Read: sampler.took, Snapshots: timedH.took, Apply: costs.took, ReadCPU: sampler.cpu}
			if ok {
				t.CPU = cpu1 - cpu0
			}
			out = append(out, t)
		}
		at = at.Add(reconcile.CostSampleEvery)
		time.Sleep(time.Second) // let the runtime settle between ticks
	}
	return out, nil
}

// countingSampler notes the size of the last sample and how long it took.
type countingSampler struct {
	inner          reconcile.ResourceSampler
	holders, nodes int
	took, cpu      time.Duration
}

func (c *countingSampler) Sample(ctx context.Context) (reconcile.ClusterSample, error) {
	t0 := time.Now()
	cpu0, _ := processCPU()
	s, err := c.inner.Sample(ctx)
	c.took = time.Since(t0)
	cpu1, _ := processCPU()
	c.cpu = cpu1 - cpu0
	c.nodes, c.holders = len(s.Nodes), 0
	for _, n := range s.Nodes {
		c.holders += len(n.Holders)
	}
	return s, err
}

// median of ds; 0 for none.
func median(ds []time.Duration) time.Duration {
	if len(ds) == 0 {
		return 0
	}
	s := slices.Clone(ds)
	slices.Sort(s)
	if len(s)%2 == 1 {
		return s[len(s)/2]
	}
	return (s[len(s)/2-1] + s[len(s)/2]) / 2
}

// timedCosts times the store's ApplySample.
type timedCosts struct {
	store.CostStore
	took time.Duration
}

func (c *timedCosts) ApplySample(ctx context.Context, s store.CostSample) (store.CostApplied, error) {
	t0 := time.Now()
	defer func() { c.took = time.Since(t0) }()
	return c.CostStore.ApplySample(ctx, s)
}

// timedHolders times the holder snapshots' reads.
type timedHolders struct {
	inner reconcile.CostHolderResolver
	took  time.Duration
}

func (h *timedHolders) CostHolders(ctx context.Context, ids []string) ([]store.CostHolder, error) {
	t0 := time.Now()
	defer func() { h.took = time.Since(t0) }()
	return h.inner.CostHolders(ctx, ids)
}
