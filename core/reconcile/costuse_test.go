package reconcile_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// The use fill (spec 030 T011): after an hour closes, one read for its
// Deployments, written beside the requests.

var (
	useKey   = reconcile.WorkloadKey{ComponentID: "comp-1", EnvironmentID: "env-1"}
	otherKey = reconcile.WorkloadKey{ComponentID: "comp-3", EnvironmentID: "env-1"}
)

// useHolders snapshots dep-1 and dep-2 (one Deployment made again) as
// useKey, and dep-3 as otherKey.
type useHolders struct{}

func (useHolders) CostHolders(_ context.Context, ids []string) ([]store.CostHolder, error) {
	keys := map[string]reconcile.WorkloadKey{"dep-1": useKey, "dep-2": useKey, "dep-3": otherKey}
	var out []store.CostHolder
	for _, id := range ids {
		if k, ok := keys[id]; ok {
			out = append(out, store.CostHolder{DeploymentID: id, ComponentID: k.ComponentID, EnvironmentID: k.EnvironmentID})
		}
	}
	return out, nil
}

// fakeUsage answers the keys asked for that use holds, or err; it records
// each read's window start and keys.
type fakeUsage struct {
	use   map[reconcile.WorkloadKey]cost.Quantities
	err   error
	reads []time.Time
	keys  [][]reconcile.WorkloadKey
}

func (f *fakeUsage) UsageByWorkload(_ context.Context, keys []reconcile.WorkloadKey, from, to time.Time) (map[reconcile.WorkloadKey]cost.Quantities, error) {
	f.reads = append(f.reads, from)
	f.keys = append(f.keys, keys)
	if to.Sub(from) != time.Hour {
		return nil, errors.New("not an hour")
	}
	if f.err != nil {
		return nil, f.err
	}
	out := map[reconcile.WorkloadKey]cost.Quantities{}
	for _, k := range keys {
		if q, ok := f.use[k]; ok {
			out[k] = q
		}
	}
	return out, nil
}

// twoNodes has dep-1 on node-a at 1 core and node-b at 3, 1 GiB each.
func twoNodes() reconcile.ClusterSample {
	node := func(name string, milli int64) reconcile.NodeSample {
		return reconcile.NodeSample{
			Name: name, UID: "uid-" + name,
			Capacity:    cost.Quantities{CPUMilli: 8000, MemoryBytes: 16 << 30},
			Allocatable: cost.Quantities{CPUMilli: 8000, MemoryBytes: 16 << 30},
			Holders:     []reconcile.HolderSample{{Holder: "dep-1", Requests: cost.Quantities{CPUMilli: milli, MemoryBytes: 1 << 30}}},
		}
	}
	return reconcile.ClusterSample{Nodes: []reconcile.NodeSample{node("node-a", 1000), node("node-b", 3000)}}
}

// useRun is a collector with the use fill, on a clock that's each tick's
// time.
type useRun struct {
	f     *costFixture
	c     *reconcile.CostCollector
	clock time.Time
}

func (f *costFixture) useRun(u *fakeUsage) *useRun {
	r := &useRun{f: f}
	r.c = reconcile.NewCostCollector(f.sampler, f.costs, useHolders{}, nil).
		OnApplied(reconcile.NewCostUse(u, f.costs, func() time.Time { return r.clock }).OnApplied)
	return r
}

// to ticks every 5 minutes from from to until, inclusive.
func (r *useRun) to(from, until time.Time) {
	r.f.t.Helper()
	for at := from; !at.After(until); at = at.Add(reconcile.CostSampleEvery) {
		r.clock = at.Add(3 * time.Second)
		r.f.tick(r.c, at)
	}
}

// usedRows reads dep-1's rows in hour h by node.
func (f *costFixture) usedRows(h time.Time) map[string]*cost.Quantities {
	f.t.Helper()
	return f.usedBy(h, "dep-1")
}

// usedBy reads a holder's rows in hour h by node.
func (f *costFixture) usedBy(h time.Time, holder string) map[string]*cost.Quantities {
	f.t.Helper()
	hour := h.Unix() / 3600
	rows, err := f.costs.Rows(f.ctx, store.CostQuery{From: hour, To: hour + 1})
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[string]*cost.Quantities{}
	for _, r := range rows {
		if r.Holder == holder {
			out[r.NodeUID] = r.Used
		}
	}
	return out
}

func TestCostUse_FillsAClosedHourSplitByRequests(t *testing.T) {
	f := newCostFixture(t)
	f.sampler.s = twoNodes()
	u := &fakeUsage{use: map[reconcile.WorkloadKey]cost.Quantities{useKey: {CPUMilli: 1_000_000, MemoryBytes: 401}}}
	r := f.useRun(u)

	// The sample at the hour's end closes it; the read waits for the
	// next, so the metrics store has the hour's last scrapes.
	r.to(ct0, ct0.Add(time.Hour))
	if len(u.reads) != 0 {
		t.Fatalf("read %v at the close", u.reads)
	}
	r.to(ct0.Add(65*time.Minute), ct0.Add(65*time.Minute))
	if len(u.reads) != 1 || !u.reads[0].Equal(ct0) {
		t.Fatalf("reads = %v, want one for %s", u.reads, ct0)
	}
	got := f.usedRows(ct0)
	a, b := got["uid-node-a"], got["uid-node-b"]
	if a == nil || b == nil {
		t.Fatalf("used = %v, want both rows measured", got)
	}
	// CPU by the requests (1:3); memory evenly (equal requests), the
	// remainder to the first row: the parts add up exactly.
	if a.CPUMilli != 250_000 || b.CPUMilli != 750_000 || a.MemoryBytes != 201 || b.MemoryBytes != 200 {
		t.Errorf("used a=%+v b=%+v", *a, *b)
	}
	// The next hour is open: nothing measured yet; h1 isn't read again.
	r.to(ct0.Add(70*time.Minute), ct0.Add(115*time.Minute))
	if got := f.usedRows(ct0.Add(time.Hour)); got["uid-node-a"] != nil {
		t.Errorf("open hour measured: %+v", *got["uid-node-a"])
	}
	if len(u.reads) != 1 {
		t.Errorf("reads = %v, want one", u.reads)
	}
}

func TestCostUse_RetriesOnceAnHourLater(t *testing.T) {
	f := newCostFixture(t)
	f.sampler.s = cores(1)
	u := &fakeUsage{err: errors.New("store down")}
	r := f.useRun(u)
	h1, h2, h3 := ct0, ct0.Add(time.Hour), ct0.Add(2*time.Hour)
	five := 5 * time.Minute

	r.to(h1, h2.Add(five)) // h1's read fails
	if len(u.reads) != 1 {
		t.Fatalf("reads = %v, want 1", u.reads)
	}
	r.to(h2.Add(2*five), h3) // no retry storm before the hour's up
	if len(u.reads) != 1 {
		t.Fatalf("reads = %v, want no retry within the hour", u.reads)
	}
	r.to(h3.Add(five), h3.Add(five)) // h1 retried (fails, given up), h2 read (fails)
	if len(u.reads) != 3 || !u.reads[1].Equal(h1) || !u.reads[2].Equal(h2) {
		t.Fatalf("reads = %v, want h1, h1, h2", u.reads)
	}
	if got := f.usedRows(h1); got["uid-a"] != nil {
		t.Errorf("h1 measured after failures: %+v", *got["uid-a"])
	}

	// h2's retry succeeds an hour on, with h3's first read; h1 isn't read
	// again.
	u.err, u.use = nil, map[reconcile.WorkloadKey]cost.Quantities{useKey: {CPUMilli: 7, MemoryBytes: 8}}
	r.to(h3.Add(2*five), h3.Add(time.Hour+five))
	if len(u.reads) != 5 || !u.reads[3].Equal(h2) || !u.reads[4].Equal(h3) {
		t.Fatalf("reads = %v, want h2's retry and h3 after h1, h1, h2", u.reads)
	}
	for _, h := range []time.Time{h2, h3} {
		if got := f.usedRows(h)["uid-a"]; got == nil || *got != (cost.Quantities{CPUMilli: 7, MemoryBytes: 8}) {
			t.Errorf("%s used = %v", h.Format(time.TimeOnly), got)
		}
	}
	if got := f.usedRows(h1); got["uid-a"] != nil {
		t.Errorf("h1 measured: %+v", *got["uid-a"])
	}
}

// A package that doesn't store use leaves the hour unmeasured with no
// retry.
func TestCostUse_NotCollectedMeansUnmeasuredWithNoRetry(t *testing.T) {
	f := newCostFixture(t)
	f.sampler.s = cores(1)
	u := &fakeUsage{err: reconcile.ErrNotCollected}
	f.useRun(u).to(ct0, ct0.Add(3*time.Hour))
	// One read per hour (h1 at 11:05, h2 at 12:05), never a retry.
	if len(u.reads) != 2 || !u.reads[0].Equal(ct0) || !u.reads[1].Equal(ct0.Add(time.Hour)) {
		t.Errorf("reads = %v, want one per hour", u.reads)
	}
	if got := f.usedRows(ct0); got["uid-a"] != nil {
		t.Errorf("measured: %+v", *got["uid-a"])
	}
}

// A package not Ready yet (installing, restarting) is tried once more an
// hour later, so an hour isn't lost to a restart at the wrong time.
func TestCostUse_NotReadyIsTriedOnceMore(t *testing.T) {
	f := newCostFixture(t)
	f.sampler.s = cores(1)
	u := &fakeUsage{err: reconcile.ErrProviderNotReady}
	r := f.useRun(u)
	h1, h2 := ct0, ct0.Add(time.Hour)
	r.to(h1, h2.Add(5*time.Minute)) // h1's read: not Ready
	if len(u.reads) != 1 {
		t.Fatalf("reads = %v, want 1", u.reads)
	}
	u.err, u.use = nil, map[reconcile.WorkloadKey]cost.Quantities{useKey: {CPUMilli: 3, MemoryBytes: 4}}
	r.to(h2.Add(10*time.Minute), h2.Add(time.Hour+5*time.Minute)) // Ready: h1's retry, h2's first read
	if len(u.reads) != 3 || !u.reads[1].Equal(h1) || !u.reads[2].Equal(h2) {
		t.Fatalf("reads = %v, want h1, h1, h2", u.reads)
	}
	if got := f.usedRows(h1)["uid-a"]; got == nil || *got != (cost.Quantities{CPUMilli: 3, MemoryBytes: 4}) {
		t.Errorf("h1 used = %v, want the retry's", got)
	}
}

// An answer missing some Deployments writes what it has, and the hour is
// read once more an hour later; one with no pods running stays
// unmeasured after that.
func TestCostUse_PartialAnswerIsReadOnceMore(t *testing.T) {
	f := newCostFixture(t)
	s := cores(1)
	s.Nodes[0].Holders = append(s.Nodes[0].Holders, reconcile.HolderSample{Holder: "dep-3", Requests: cost.Quantities{CPUMilli: 500, MemoryBytes: 1 << 20}})
	f.sampler.s = s
	u := &fakeUsage{use: map[reconcile.WorkloadKey]cost.Quantities{useKey: {CPUMilli: 5, MemoryBytes: 6}}}
	r := f.useRun(u)
	h1, h2, h3 := ct0, ct0.Add(time.Hour), ct0.Add(2*time.Hour)

	r.to(h1, h2.Add(5*time.Minute)) // h1: dep-3 missing
	if len(u.reads) != 1 || len(u.keys[0]) != 2 {
		t.Fatalf("reads = %v keys = %v, want one read of 2 keys", u.reads, u.keys)
	}
	if got := f.usedBy(h1, "dep-1")["uid-a"]; got == nil || *got != (cost.Quantities{CPUMilli: 5, MemoryBytes: 6}) {
		t.Errorf("dep-1 used = %v, want written at the first read", got)
	}
	r.to(h2.Add(10*time.Minute), h3) // no re-read within the hour
	if len(u.reads) != 1 {
		t.Fatalf("reads = %v, want 1 within the hour", u.reads)
	}
	r.to(h3.Add(5*time.Minute), h3.Add(time.Hour+10*time.Minute)) // h1 again (still partial: given up), h2, h2 again, h3
	want := []time.Time{h1, h1, h2}
	if len(u.reads) < len(want) {
		t.Fatalf("reads = %v, want %v first", u.reads, want)
	}
	for i, w := range want {
		if !u.reads[i].Equal(w) {
			t.Fatalf("reads = %v, want %v first", u.reads, want)
		}
	}
	n := 0
	for _, at := range u.reads {
		if at.Equal(h1) {
			n++
		}
	}
	if n != 2 {
		t.Errorf("h1 read %d times, want 2", n)
	}
	if got := f.usedBy(h1, "dep-3")["uid-a"]; got != nil {
		t.Errorf("dep-3 measured: %+v", *got)
	}
}

// A Deployment deleted and made again for the same Component and
// Environment within the hour: two holders share the key, and its use is
// split between them by their requests, adding up exactly.
func TestCostUse_SharedKeySplitsByRequests(t *testing.T) {
	f := newCostFixture(t)
	s := cores(1)
	s.Nodes[0].Holders = append(s.Nodes[0].Holders, reconcile.HolderSample{Holder: "dep-2", Requests: cost.Quantities{CPUMilli: 3000, MemoryBytes: 1 << 30}})
	f.sampler.s = s
	u := &fakeUsage{use: map[reconcile.WorkloadKey]cost.Quantities{useKey: {CPUMilli: 1001, MemoryBytes: 11}}}
	r := f.useRun(u)
	r.to(ct0, ct0.Add(65*time.Minute))
	if len(u.reads) != 1 || len(u.keys[0]) != 1 {
		t.Fatalf("reads = %v keys = %v, want one read of one key", u.reads, u.keys)
	}
	d1, d2 := f.usedBy(ct0, "dep-1")["uid-a"], f.usedBy(ct0, "dep-2")["uid-a"]
	if d1 == nil || d2 == nil {
		t.Fatalf("dep-1 = %v, dep-2 = %v, want both measured", d1, d2)
	}
	// CPU 1:3 (1001 → 250 + 751, the remainder to the larger fraction);
	// memory evenly (11 → 6 + 5).
	if d1.CPUMilli+d2.CPUMilli != 1001 || d1.CPUMilli != 250 || d1.MemoryBytes+d2.MemoryBytes != 11 || d1.MemoryBytes != 6 {
		t.Errorf("dep-1 = %+v, dep-2 = %+v", *d1, *d2)
	}
}

// A cancelled read (shutdown, or the budget spent) isn't an attempt: the
// hour is read in full at the next sample.
func TestCostUse_CancelledReadStaysPending(t *testing.T) {
	f := newCostFixture(t)
	f.sampler.s = cores(1)
	u := &fakeUsage{use: map[reconcile.WorkloadKey]cost.Quantities{useKey: {CPUMilli: 1, MemoryBytes: 2}}}
	use := reconcile.NewCostUse(u, f.costs, func() time.Time { return ct0.Add(65 * time.Minute) })
	r := f.useRun(&fakeUsage{err: reconcile.ErrProviderNotReady})
	r.to(ct0, ct0.Add(time.Hour)) // h1 closed; this run's filler isn't due yet

	closed := store.CostApplied{Closed: []store.CostHourKey{{Hour: ct0.Unix() / 3600, NodeUID: "uid-a"}}}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	u.err = context.Canceled
	use.OnApplied(cancelled, ct0.Add(time.Hour), closed)
	if f.usedRows(ct0)["uid-a"] != nil {
		t.Fatal("measured by a cancelled read")
	}
	u.err = nil
	use.OnApplied(context.Background(), ct0.Add(time.Hour), store.CostApplied{})
	if got := f.usedRows(ct0)["uid-a"]; got == nil || *got != (cost.Quantities{CPUMilli: 1, MemoryBytes: 2}) {
		t.Errorf("used = %v, want the second call to read it", got)
	}
}
