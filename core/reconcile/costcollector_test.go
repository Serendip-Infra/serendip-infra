package reconcile_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// ct0 is an hour's start, 2026-12-01 10:00 UTC.
var ct0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// fakeSampler returns its current sample, or err.
type fakeSampler struct {
	s   reconcile.ClusterSample
	err error
}

func (f *fakeSampler) Sample(context.Context) (reconcile.ClusterSample, error) { return f.s, f.err }

// noHolders resolves no snapshots.
type noHolders struct{}

func (noHolders) CostHolders(context.Context, []string) ([]store.CostHolder, error) { return nil, nil }

// cores is one 8-core node with dep-1 requesting n cores.
func cores(n int64) reconcile.ClusterSample {
	return reconcile.ClusterSample{Nodes: []reconcile.NodeSample{{
		Name: "node-a", UID: "uid-a",
		Capacity:    cost.Quantities{CPUMilli: 8000, MemoryBytes: 16 << 30},
		Allocatable: cost.Quantities{CPUMilli: 8000, MemoryBytes: 16 << 30},
		Holders:     []reconcile.HolderSample{{Holder: "dep-1", Requests: cost.Quantities{CPUMilli: n * 1000, MemoryBytes: 1 << 30}}},
	}}}
}

type costFixture struct {
	t       *testing.T
	ctx     context.Context
	db      *sql.DB
	costs   *sqlite.Costs
	sampler *fakeSampler
}

func newCostFixture(t *testing.T) *costFixture {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "costs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	return &costFixture{t: t, ctx: ctx, db: db, costs: sqlite.NewCosts(db), sampler: &fakeSampler{}}
}

// collector is a new collector (a fresh process) on the fixture's store.
func (f *costFixture) collector() *reconcile.CostCollector {
	return reconcile.NewCostCollector(f.sampler, f.costs, noHolders{}, nil)
}

func (f *costFixture) tick(c *reconcile.CostCollector, at time.Time) {
	f.t.Helper()
	if err := c.Tick(f.ctx, at); err != nil {
		f.t.Fatalf("Tick(%s): %v", at.Format(time.TimeOnly), err)
	}
}

// cpu reads dep-1's CPU request seconds per hour.
func (f *costFixture) cpu() map[int64]int64 {
	f.t.Helper()
	rows, err := f.costs.Rows(f.ctx, store.CostQuery{From: 0, To: 1 << 40})
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[int64]int64{}
	for _, r := range rows {
		if r.Holder == "dep-1" {
			out[r.Period] += r.Requests.CPUMilli
		}
	}
	return out
}

// covered reads node A's covered seconds per hour.
func (f *costFixture) covered() map[int64]int64 {
	f.t.Helper()
	rows, err := f.costs.NodeRows(f.ctx, store.CostQuery{From: 0, To: 1 << 40})
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[int64]int64{}
	for _, r := range rows {
		out[r.Period] = r.CoveredSeconds
	}
	return out
}

const coreHour = 1000 * 3600 // millicore-seconds

// Criterion 11: 2 cores for 30 minutes then 4 cores for 30 minutes is 3
// core-hours, each interval valued at the sample that starts it.
func TestCostCollector_TimeWeighted(t *testing.T) {
	f := newCostFixture(t)
	c := f.collector()
	h := ct0.Unix() / 3600
	f.sampler.s = cores(2)
	for m := 0; m < 30; m += 5 {
		f.tick(c, ct0.Add(time.Duration(m)*time.Minute))
	}
	f.sampler.s = cores(4)
	for m := 30; m <= 60; m += 5 {
		f.tick(c, ct0.Add(time.Duration(m)*time.Minute))
	}
	if got := f.cpu(); got[h] != 3*coreHour || len(got) != 1 {
		t.Errorf("cpu = %v, want hour %d = %d (3 core-hours)", got, h, 3*coreHour)
	}
	if got := f.covered(); got[h] != 3600 {
		t.Errorf("covered = %v, want 3600 s", got)
	}
}

// Criterion 11: an interval crossing an hour edge is split at it. Aligned
// marks only cross one through a capped interval: here two failed samples
// make 15 minutes, of which the last 10 are applied, 5 on each side.
func TestCostCollector_SplitsAtHourEdges(t *testing.T) {
	f := newCostFixture(t)
	c := f.collector()
	h := ct0.Unix() / 3600
	f.sampler.s = cores(2)
	f.tick(c, ct0.Add(50*time.Minute))
	f.sampler.err = errors.New("cluster unreachable")
	for _, m := range []time.Duration{55, 60} {
		if err := c.Tick(f.ctx, ct0.Add(m*time.Minute)); err == nil {
			t.Fatal("a failed sample returned no error")
		}
	}
	f.sampler.err = nil
	f.tick(c, ct0.Add(65*time.Minute))
	if want := map[int64]int64{h: 2 * 1000 * 300, h + 1: 2 * 1000 * 300}; !equalMap(f.cpu(), want) {
		t.Errorf("cpu = %v, want %v", f.cpu(), want)
	}
}

// Plan decision 10: a clock that went back applies nothing; one that
// jumped forward applies only the last 10 minutes.
func TestCostCollector_ClockJumps(t *testing.T) {
	f := newCostFixture(t)
	c := f.collector()
	h := ct0.Unix() / 3600
	f.sampler.s = cores(1)
	f.tick(c, ct0.Add(10*time.Minute))
	f.tick(c, ct0.Add(15*time.Minute))
	f.tick(c, ct0.Add(5*time.Minute)) // back
	if got := f.cpu(); got[h] != 1000*300 {
		t.Fatalf("after the clock went back cpu = %v, want %d", got, 1000*300)
	}
	f.tick(c, ct0.Add(15*time.Minute)) // [10:05, 10:15) is applied up to 10:15 already
	if got := f.cpu(); got[h] != 1000*300 {
		t.Fatalf("after catching up cpu = %v, want %d", got, 1000*300)
	}
	f.tick(c, ct0.Add(45*time.Minute)) // forward 30 minutes: 10 applied
	if got := f.cpu(); got[h] != 1000*(300+600) {
		t.Errorf("after a forward jump cpu = %v, want %d", got, 1000*900)
	}
}

// Criterion 15: killed 40 minutes into the hour and restarted 10 minutes
// later, the hour keeps the 40 minutes, the 10 minutes stay uncovered
// (about 83%), and nothing is counted twice. A restart within 10 minutes
// reuses the stored sample.
func TestCostCollector_Restart(t *testing.T) {
	f := newCostFixture(t)
	h := ct0.Unix() / 3600
	f.sampler.s = cores(1)
	c := f.collector()
	for m := 0; m <= 40; m += 5 {
		f.tick(c, ct0.Add(time.Duration(m)*time.Minute))
	}
	c = f.collector() // killed at 10:40, back at 10:50
	for m := 50; m <= 60; m += 5 {
		f.tick(c, ct0.Add(time.Duration(m)*time.Minute))
	}
	if got := f.covered(); got[h] != 50*60 {
		t.Errorf("covered = %v, want %d s (40 + 10 minutes, about 83%%)", got, 50*60)
	}
	if got := f.cpu(); got[h] != 1000*50*60 {
		t.Errorf("cpu = %v, want %d", got, 1000*50*60)
	}

	// Back within 10 minutes: the stored 11:00 sample starts the interval.
	c = f.collector()
	f.tick(c, ct0.Add(65*time.Minute))
	if got := f.covered(); got[h+1] != 300 {
		t.Errorf("after a quick restart covered = %v, want hour %d = 300 s", got, h+1)
	}
	// The same mark again (a replay) adds nothing.
	c = f.collector()
	f.tick(c, ct0.Add(65*time.Minute))
	if got := f.covered(); got[h+1] != 300 {
		t.Errorf("after a replay covered = %v, want hour %d = 300 s", got, h+1)
	}
}

// Plan decision 8: a stored last sample is reused when it's newer than 10
// minutes, and not at exactly 10.
func TestCostCollector_RestartBoundary(t *testing.T) {
	for _, tc := range []struct {
		gap  time.Duration
		want int64
	}{{reconcile.CostMaxInterval - time.Second, 599}, {reconcile.CostMaxInterval, 0}} {
		f := newCostFixture(t)
		f.sampler.s = cores(1)
		f.tick(f.collector(), ct0)
		f.tick(f.collector(), ct0.Add(tc.gap))
		if got := f.covered()[ct0.Unix()/3600]; got != tc.want {
			t.Errorf("restart after %s: covered %d s, want %d", tc.gap, got, tc.want)
		}
	}
}

// failingHolders fails every lookup.
type failingHolders struct{}

func (failingHolders) CostHolders(context.Context, []string) ([]store.CostHolder, error) {
	return nil, errors.New("database is locked")
}

// A failed snapshot lookup doesn't lose the interval.
func TestCostCollector_HolderLookupFailureKeepsTheInterval(t *testing.T) {
	f := newCostFixture(t)
	f.sampler.s = cores(1)
	c := reconcile.NewCostCollector(f.sampler, f.costs, failingHolders{}, nil)
	f.tick(c, ct0)
	f.tick(c, ct0.Add(5*time.Minute))
	if got := f.cpu()[ct0.Unix()/3600]; got != 1000*300 {
		t.Errorf("cpu = %d, want %d", got, 1000*300)
	}
}

// T009 carried: a claim with no node, or on a node not sampled, is kept on
// store.CostNoNode; claims on a node go on their holder's line, beside
// the reconciled lines.
func TestCostIntervals_Claims(t *testing.T) {
	s := cores(2)
	s.Nodes[0].Allocatable.CPUMilli = 1000 // overcommitted
	s.Claims = []reconcile.ClaimSample{
		{UID: "c1", NodeUID: "uid-a", Holder: "dep-1", Bytes: 5 << 30},
		{UID: "c2", NodeUID: "uid-a", Holder: cost.HolderPlatform, Bytes: 1 << 30},
		{UID: "c3", Holder: "dep-2", Bytes: 2 << 30},
		{UID: "c4", NodeUID: "uid-gone", Holder: "dep-2", Bytes: 3 << 30},
	}
	got := reconcile.CostIntervals(s)
	if len(got) != 2 || got[1].UID != store.CostNoNode {
		t.Fatalf("intervals = %+v, want node A and no node", got)
	}
	lines := map[string]store.CostLine{}
	for _, l := range got[0].Lines {
		lines[l.Holder] = l
	}
	if l := lines["dep-1"]; l.Requests.CPUMilli != 2000 || l.Shares.CPUMilli != 1000 || l.Requests.StorageBytes != 5<<30 {
		t.Errorf("dep-1 = %+v", l)
	}
	if l := lines[cost.HolderPlatform]; l.Requests.StorageBytes != 1<<30 || l.Shares != (cost.Quantities{}) {
		t.Errorf("platform storage = %+v", l)
	}
	if got[0].Overcommitment.CPUMilli != 1000 || lines[cost.HolderIdle].Shares.CPUMilli != 0 ||
		lines[cost.HolderNonAllocatable].Shares.CPUMilli != 7000 {
		t.Errorf("node A = %+v", got[0])
	}
	if l := got[1].Lines; len(l) != 1 || l[0].Holder != "dep-2" || l[0].Requests.StorageBytes != 5<<30 {
		t.Errorf("no-node lines = %+v, want dep-2 with 5 GiB", l)
	}
}

// Snapshots resolve a Deployment's Component, Application, Environment and
// Project, with names; a gone Deployment is left out.
func TestStoreCostHolders(t *testing.T) {
	f := newCostFixture(t)
	ctx := f.ctx
	projects := sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](f.db, resource.KindProject)
	envs := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](f.db, resource.KindEnvironment)
	apps := sqlite.NewStore[resource.ApplicationSpec, resource.ApplicationStatus](f.db, resource.KindApplication)
	comps := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](f.db, resource.KindComponent)
	deps := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](f.db, resource.KindDeployment)
	owned := func(name string, kind resource.Kind, id string) resource.Metadata {
		return resource.Metadata{Name: name, OwnerRefs: []resource.OwnerRef{{Kind: kind, ID: id}}}
	}
	p := mustV(projects.Create(ctx, resource.Project{Metadata: resource.Metadata{Name: "retail"}}))
	env := mustV(envs.Create(ctx, resource.Environment{Metadata: owned("dev", resource.KindProject, p.Metadata.ID)}))
	app := mustV(apps.Create(ctx, resource.Application{Metadata: owned("shop", resource.KindProject, p.Metadata.ID)}))
	comp := mustV(comps.Create(ctx, resource.Component{Metadata: owned("web", resource.KindApplication, app.Metadata.ID),
		Spec: resource.ComponentSpec{Image: "nginx:1"}}))
	d := mustV(deps.Create(ctx, resource.Deployment{Metadata: owned("web", resource.KindEnvironment, env.Metadata.ID),
		Spec: resource.DeploymentSpec{Component: comp.Metadata.ID}}))

	h := reconcile.StoreCostHolders{Deployments: deps, Components: comps, Applications: apps, Environments: envs, Projects: projects}
	got, err := h.CostHolders(ctx, []string{d.Metadata.ID, "gone"})
	if err != nil {
		t.Fatal(err)
	}
	want := store.CostHolder{DeploymentID: d.Metadata.ID,
		ComponentID: comp.Metadata.ID, ComponentName: "web", ApplicationID: app.Metadata.ID, ApplicationName: "shop",
		EnvironmentID: env.Metadata.ID, EnvironmentName: "dev", ProjectID: p.Metadata.ID, ProjectName: "retail"}
	if len(got) != 1 || got[0] != want {
		t.Errorf("holders = %+v, want [%+v]", got, want)
	}
}

func equalMap(a, b map[int64]int64) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}
