package cost_test

import (
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
)

const gib = int64(1) << 30

func node(uid string, watts float64, first, last time.Time) cost.NodeInfo {
	return cost.NodeInfo{UID: uid, Name: uid, MilliWatts: int64(watts * 1000), FirstSeen: first, LastSeen: last}
}

func linked(e cost.Expense, uid string, from time.Time) cost.Expense {
	e.Links = []cost.NodeLink{{NodeName: uid, NodeUID: uid, From: from}}
	return e
}

func elecMonth(nodes []cost.NodeInfo, s cost.Settings, ex []cost.Expense, y int, m time.Month) (map[string]cost.Micro, cost.Micro) {
	tot := map[string]cost.Micro{}
	var unassigned cost.Micro
	for h := day(y, m, 1); h.Before(day(y, m, 1).AddDate(0, 1, 0)); h = h.Add(time.Hour) {
		r := cost.Electricity(h, nodes, s, ex)
		for uid, n := range r.Nodes {
			tot[uid] += n.Amount
		}
		unassigned += r.Unassigned
	}
	return tot, unassigned
}

func cents(m cost.Micro) int64 { return (int64(m) + 5_000) / 10_000 }

// Criterion 3.
func TestElectricity(t *testing.T) {
	always := func(uid string, watts float64) cost.NodeInfo {
		return node(uid, watts, day(2020, 1, 1), day(2030, 1, 1))
	}
	s := cost.Settings{CPUWeightPercent: 50, KWhPrice: units(0.20)}
	h := day(2026, 3, 10).Add(5 * time.Hour)

	t.Run("estimate", func(t *testing.T) {
		r := cost.Electricity(h, []cost.NodeInfo{always("a", 15)}, s, nil).Nodes["a"]
		if r.Source != cost.ElecEstimate || r.Amount != units(0.003) || !r.EstimateOK {
			t.Fatalf("got %+v, want estimate 0.003", r)
		}
	})
	t.Run("no watts or no price is unavailable, not zero", func(t *testing.T) {
		for _, tc := range []struct {
			n cost.NodeInfo
			s cost.Settings
		}{{always("a", 0), s}, {always("a", 15), cost.Settings{CPUWeightPercent: 50}}} {
			r := cost.Electricity(h, []cost.NodeInfo{tc.n}, tc.s, nil).Nodes["a"]
			if r.Source != cost.ElecUnavailable || r.EstimateOK {
				t.Errorf("got %+v, want unavailable", r)
			}
		}
	})
	t.Run("own bill replaces the estimate for the month", func(t *testing.T) {
		bill := linked(cost.Expense{Kind: cost.KindBill, Category: cost.CategoryElectricity,
			Amount: units(5), From: day(2026, 3, 10), Until: day(2026, 3, 31)}, "a", day(2026, 1, 1))
		nodes := []cost.NodeInfo{always("a", 15)}
		// Before the bill's days but in its month: neither bill nor estimate.
		early := cost.Electricity(day(2026, 3, 2), nodes, s, []cost.Expense{bill}).Nodes["a"]
		if early.Source != cost.ElecOwnBill || early.Amount != 0 || early.Estimate != units(0.003) {
			t.Errorf("early March %+v, want own bill 0 with the estimate for comparison", early)
		}
		tot, _ := elecMonth(nodes, s, []cost.Expense{bill}, 2026, 3)
		if tot["a"] != units(5) {
			t.Errorf("March total %d, want the bill only (5)", tot["a"])
		}
		// April has no bill: the estimate applies again.
		if r := cost.Electricity(day(2026, 4, 2), nodes, s, []cost.Expense{bill}).Nodes["a"]; r.Source != cost.ElecEstimate {
			t.Errorf("April %+v, want estimate", r)
		}
	})
	t.Run("unlinked bill split by watts; own bill takes no share", func(t *testing.T) {
		shared := cost.Expense{Kind: cost.KindBill, Category: cost.CategoryElectricity,
			Amount: units(10), From: day(2026, 3, 1), Until: day(2026, 3, 31)}
		own := linked(cost.Expense{Kind: cost.KindRecurring, Category: cost.CategoryElectricity,
			Amount: units(4), From: day(2026, 1, 1)}, "c", day(2026, 1, 1))
		nodes := []cost.NodeInfo{always("a", 15), always("b", 45), always("c", 30)}
		tot, unassigned := elecMonth(nodes, s, []cost.Expense{shared, own}, 2026, 3)
		if cents(tot["a"]) != 250 || cents(tot["b"]) != 750 || tot["a"]+tot["b"] != units(10) {
			t.Errorf("shares a=%d b=%d, want 2.50 and 7.50 adding to 10 exactly", tot["a"], tot["b"])
		}
		if tot["c"] != units(4) || unassigned != 0 {
			t.Errorf("c=%d unassigned=%d, want c's own 4 only", tot["c"], unassigned)
		}
		r := cost.Electricity(h, nodes, s, []cost.Expense{shared, own}).Nodes["a"]
		if r.Source != cost.ElecSharedBill || !r.EstimateOK {
			t.Errorf("a %+v, want shared bill with the estimate for comparison", r)
		}
	})
	t.Run("a part-month unlinked bill shuts out the estimate for the whole month", func(t *testing.T) {
		shared := cost.Expense{Kind: cost.KindBill, Category: cost.CategoryElectricity,
			Amount: units(6), From: day(2026, 3, 1), Until: day(2026, 3, 15)}
		nodes := []cost.NodeInfo{always("a", 15), always("b", 45)}
		late := cost.Electricity(day(2026, 3, 20), nodes, s, []cost.Expense{shared}).Nodes["a"]
		if late.Source != cost.ElecSharedBill || late.Amount != 0 || !late.EstimateOK {
			t.Errorf("20 March %+v, want shared bill 0 with the estimate for comparison", late)
		}
		tot, _ := elecMonth(nodes, s, []cost.Expense{shared}, 2026, 3)
		if tot["a"]+tot["b"] != units(6) {
			t.Errorf("March a=%d b=%d, want the bill only (6)", tot["a"], tot["b"])
		}
		if r := cost.Electricity(day(2026, 4, 2), nodes, s, []cost.Expense{shared}).Nodes["a"]; r.Source != cost.ElecEstimate {
			t.Errorf("April %+v, want estimate", r)
		}
	})
	t.Run("equal split with no watts; no node leaves it unassigned", func(t *testing.T) {
		shared := cost.Expense{Kind: cost.KindOneOff, Category: cost.CategoryElectricity,
			Amount: units(9), From: day(2026, 3, 1)}
		tot, _ := elecMonth([]cost.NodeInfo{always("a", 0), always("b", 0), always("c", 0)}, s, []cost.Expense{shared}, 2026, 3)
		if cents(tot["a"]) != 300 || cents(tot["b"]) != 300 || cents(tot["c"]) != 300 || tot["a"]+tot["b"]+tot["c"] != units(9) {
			t.Errorf("equal split %v", tot)
		}
		_, unassigned := elecMonth(nil, s, []cost.Expense{shared}, 2026, 3)
		if unassigned != units(9) {
			t.Errorf("unassigned %d, want 9", unassigned)
		}
	})
}

// Criterion 36.
func TestElectricityAfterNodeDisappears(t *testing.T) {
	s := cost.Settings{CPUWeightPercent: 50, KWhPrice: units(0.20)}
	last := day(2026, 3, 10).Add(12*time.Hour + 7*time.Minute)
	n := node("a", 15, day(2026, 3, 1).Add(9*time.Hour), last)
	nodes := []cost.NodeInfo{n}

	at := func(h time.Time) cost.NodeElectricity { return cost.Electricity(h, nodes, s, nil).Nodes["a"] }
	if r := at(day(2026, 3, 10).Add(12 * time.Hour)); r.Source != cost.ElecEstimate {
		t.Errorf("last sighted hour %+v, want estimate", r)
	}
	if r := at(day(2026, 3, 10).Add(13 * time.Hour)); r.Source != cost.ElecUnavailable || r.Amount != 0 {
		t.Errorf("after last sighting %+v, want unavailable", r)
	}
	// A 3-hour gap on 5 March, seen before and after, is inside the window.
	for i := range 3 {
		if r := at(day(2026, 3, 5).Add(time.Duration(10+i) * time.Hour)); r.Source != cost.ElecEstimate {
			t.Errorf("gap hour %d %+v, want estimate", i, r)
		}
	}
	if r := at(day(2026, 3, 1).Add(8 * time.Hour)); r.Source != cost.ElecUnavailable {
		t.Errorf("before first sighting %+v", r)
	}

	// Amortization and a linked bill continue after the last sighting.
	asset := linked(cost.Expense{Kind: cost.KindAsset, Category: cost.CategoryComputeHardware,
		Amount: units(600), LifetimeMonths: 24, From: day(2026, 1, 1)}, "a", day(2026, 1, 1))
	bill := linked(cost.Expense{Kind: cost.KindBill, Category: cost.CategoryElectricity,
		Amount: units(31), From: day(2026, 3, 1), Until: day(2026, 3, 31)}, "a", day(2026, 1, 1))
	ex := []cost.Expense{asset, bill}
	later := day(2026, 3, 20)
	c := cost.NodeCost("a", later, ex, cost.Electricity(later, nodes, s, ex).Nodes["a"])
	if !c.Priced || c.Hardware == 0 || c.Electricity.Source != cost.ElecOwnBill || c.Electricity.Amount == 0 {
		t.Errorf("after last sighting %+v, want amortization and the bill to continue", c)
	}
}

func TestNodeCostFollowsLinks(t *testing.T) {
	asset := cost.Expense{Kind: cost.KindAsset, Category: cost.CategoryComputeHardware,
		Amount: units(744), LifetimeMonths: 1, From: day(2026, 3, 1),
		Links: []cost.NodeLink{
			{NodeName: "a", NodeUID: "uid-a", From: day(2026, 3, 1), Until: day(2026, 3, 15)},
			{NodeName: "b", NodeUID: "uid-b", From: day(2026, 3, 15)},
		}}
	repair := linked(cost.Expense{Kind: cost.KindOneOff, Category: cost.CategoryMaintenance,
		Amount: units(74.4), From: day(2026, 3, 3)}, "uid-a", day(2026, 3, 1))
	ex := []cost.Expense{asset, repair}
	elec := cost.NodeElectricity{Source: cost.ElecEstimate, Amount: units(0.003)}
	a := cost.NodeCost("uid-a", day(2026, 3, 14), ex, elec)
	if !a.Priced || a.Hardware != units(1) || a.Other != units(0.1) || a.Total != units(1.103) {
		t.Errorf("A on 14 March %+v", a)
	}
	if b := cost.NodeCost("uid-b", day(2026, 3, 14), ex, cost.NodeElectricity{}); b.Priced || b.Total != 0 {
		t.Errorf("B on 14 March %+v, want unpriced", b)
	}
	if b := cost.NodeCost("uid-b", day(2026, 3, 15), ex, cost.NodeElectricity{}); !b.Priced || b.Hardware != units(1) {
		t.Errorf("B on 15 March %+v", b)
	}
}

// Criterion 10, and the reconciliation identity.
func TestReconcileInterval(t *testing.T) {
	r := cost.ReconcileInterval(cost.IntervalSample{
		Capacity:    cost.Quantities{CPUMilli: 4500, MemoryBytes: 8 * gib},
		Allocatable: cost.Quantities{CPUMilli: 4000, MemoryBytes: 7 * gib},
		Holders: []cost.HolderRequest{
			{Holder: "dep-1", Requests: cost.Quantities{CPUMilli: 3000, MemoryBytes: 2 * gib}},
			{Holder: "dep-2", Requests: cost.Quantities{CPUMilli: 2000, MemoryBytes: 1 * gib}},
		},
	})
	if got := r.Holders[0].Shares.CPUMilli; got != 2400 {
		t.Errorf("dep-1 CPU share %d, want 2400", got)
	}
	if got := r.Holders[1].Shares.CPUMilli; got != 1600 {
		t.Errorf("dep-2 CPU share %d, want 1600", got)
	}
	if r.Overcommitment.CPUMilli != 1000 || r.Idle.CPUMilli != 0 {
		t.Errorf("CPU overcommitment %d idle %d, want 1000 and 0", r.Overcommitment.CPUMilli, r.Idle.CPUMilli)
	}
	// Memory isn't overcommitted: shares equal requests, idle is the rest.
	if r.Holders[0].Shares.MemoryBytes != 2*gib || r.Idle.MemoryBytes != 4*gib || r.Overcommitment.MemoryBytes != 0 {
		t.Errorf("memory %+v idle %d", r.Holders[0], r.Idle.MemoryBytes)
	}
	if r.NonAllocatable.CPUMilli != 500 || r.NonAllocatable.MemoryBytes != gib {
		t.Errorf("non-allocatable %+v", r.NonAllocatable)
	}
	checkIdentity(t, cost.Quantities{CPUMilli: 4500, MemoryBytes: 8 * gib}, r)
}

func checkIdentity(t *testing.T, capacity cost.Quantities, r cost.Reconciled) {
	t.Helper()
	sum := r.NonAllocatable.Add(r.Idle)
	for _, h := range r.Holders {
		sum = sum.Add(h.Shares)
	}
	if sum.CPUMilli != capacity.CPUMilli || sum.MemoryBytes != capacity.MemoryBytes {
		t.Errorf("non-allocatable + shares + idle = %+v, want capacity %+v", sum, capacity)
	}
}

func TestReconcileAllocatableAboveCapacity(t *testing.T) {
	capacity := cost.Quantities{CPUMilli: 2000, MemoryBytes: gib}
	r := cost.ReconcileInterval(cost.IntervalSample{
		Capacity:    capacity,
		Allocatable: cost.Quantities{CPUMilli: 2500, MemoryBytes: 2 * gib},
		Holders:     []cost.HolderRequest{{Holder: "a", Requests: cost.Quantities{CPUMilli: -5, MemoryBytes: gib / 2}}},
	})
	checkIdentity(t, capacity, r)
	if r.Holders[0].Requests.CPUMilli != 0 {
		t.Errorf("a negative request should count as 0, got %d", r.Holders[0].Requests.CPUMilli)
	}
}

func TestReconcileRoundingAddsUp(t *testing.T) {
	capacity := cost.Quantities{CPUMilli: 1000, MemoryBytes: 1000}
	r := cost.ReconcileInterval(cost.IntervalSample{
		Capacity: capacity, Allocatable: capacity,
		Holders: []cost.HolderRequest{
			{Holder: "a", Requests: cost.Quantities{CPUMilli: 1000, MemoryBytes: 1}},
			{Holder: "b", Requests: cost.Quantities{CPUMilli: 1000, MemoryBytes: 1}},
			{Holder: "c", Requests: cost.Quantities{CPUMilli: 1000, MemoryBytes: 1}},
		},
	})
	checkIdentity(t, capacity, r)
	if r.Overcommitment.CPUMilli != 2000 {
		t.Errorf("overcommitment %d", r.Overcommitment.CPUMilli)
	}
}

// Shares are reconciled per interval: an hour with one overcommitted
// interval scales each holder for that interval only.
func TestTwoIntervalHour(t *testing.T) {
	alloc := cost.Quantities{CPUMilli: 4000, MemoryBytes: 4 * gib}
	first := cost.ReconcileInterval(cost.IntervalSample{Capacity: alloc, Allocatable: alloc,
		Holders: []cost.HolderRequest{
			{Holder: "a", Requests: cost.Quantities{CPUMilli: 3000}},
			{Holder: "b", Requests: cost.Quantities{CPUMilli: 1000}},
		}})
	second := cost.ReconcileInterval(cost.IntervalSample{Capacity: alloc, Allocatable: alloc,
		Holders: []cost.HolderRequest{
			{Holder: "a", Requests: cost.Quantities{CPUMilli: 3000}},
			{Holder: "b", Requests: cost.Quantities{CPUMilli: 2000}},
		}})
	const half = 1800
	a := first.Holders[0].Shares.CPUMilli*half + second.Holders[0].Shares.CPUMilli*half
	b := first.Holders[1].Shares.CPUMilli*half + second.Holders[1].Shares.CPUMilli*half
	if a != (3000+2400)*half || b != (1000+1600)*half {
		t.Errorf("a=%d b=%d, want 3000 then 2400, and 1000 then 1600, for half an hour each", a, b)
	}
	if first.Overcommitment.CPUMilli != 0 || second.Overcommitment.CPUMilli != 1000 {
		t.Errorf("overcommitment %d then %d", first.Overcommitment.CPUMilli, second.Overcommitment.CPUMilli)
	}
	// Scaling the hour's totals instead would have given a 4000·3600 cap
	// split 6:3, i.e. a = 9.6M, not 9.72M: the per-interval rule differs.
	if a == 4000*3600*6/9 {
		t.Error("shares were scaled from the hour's totals")
	}
}

// Criteria 5 and 10: the lines add up to the node's cost exactly, and the
// weight moves money between lines without changing the total.
func TestAllocate(t *testing.T) {
	const s = 3600
	lines := []cost.LineUnits{
		{Holder: "dep-1", CPU: 2400 * s, Memory: 2 * gib * s},
		{Holder: "dep-2", CPU: 1600 * s, Memory: 1 * gib * s},
		{Holder: cost.HolderPlatform, CPU: 0, Memory: gib / 2 * s},
		{Holder: cost.HolderIdle, CPU: 0, Memory: 3 * gib * s},
		{Holder: cost.HolderNonAllocatable, CPU: 500 * s, Memory: gib / 2 * s},
	}
	nodeCost := units(0.0333337) // not a round number, to force remainders
	totals := map[int]map[string]cost.Micro{}
	for _, w := range []int{50, 0, 100, 33, 77} {
		out := cost.Allocate(nodeCost, w, lines)
		var sum cost.Micro
		got := map[string]cost.Micro{}
		for _, l := range out {
			sum += l.Amount
			got[l.Holder] = l.Amount
			if l.Amount < 0 {
				t.Errorf("w=%d %s negative %d", w, l.Holder, l.Amount)
			}
		}
		if sum != nodeCost {
			t.Errorf("w=%d lines sum to %d, want %d exactly", w, sum, nodeCost)
		}
		if _, ok := got[cost.HolderNonAllocatable]; ok {
			t.Errorf("w=%d non-allocatable should merge into platform", w)
		}
		totals[w] = got
	}
	if totals[100]["dep-1"] <= totals[0]["dep-1"] {
		t.Errorf("all-CPU weight should favour the CPU-heavy line: %v vs %v", totals[100], totals[0])
	}
	// At 100% CPU, dep-1 gets 2400/4500 of the cost.
	if got, want := totals[100]["dep-1"], nodeCost*2400/4500; got != want {
		t.Errorf("w=100 dep-1 %d, want %d", got, want)
	}

	// Criterion 10's money: overcommitted, the allocated money equals the
	// node's cost, never more.
	r := cost.ReconcileInterval(cost.IntervalSample{
		Capacity:    cost.Quantities{CPUMilli: 4000, MemoryBytes: 4 * gib},
		Allocatable: cost.Quantities{CPUMilli: 4000, MemoryBytes: 4 * gib},
		Holders: []cost.HolderRequest{
			{Holder: "dep-1", Requests: cost.Quantities{CPUMilli: 3000, MemoryBytes: 3 * gib}},
			{Holder: "dep-2", Requests: cost.Quantities{CPUMilli: 2000, MemoryBytes: 3 * gib}},
		},
	})
	var ls []cost.LineUnits
	for _, h := range r.Holders {
		ls = append(ls, cost.LineUnits{Holder: h.Holder, CPU: h.Shares.CPUMilli * s, Memory: h.Shares.MemoryBytes * s})
	}
	ls = append(ls, cost.LineUnits{Holder: cost.HolderIdle, CPU: r.Idle.CPUMilli * s, Memory: r.Idle.MemoryBytes * s})
	var sum cost.Micro
	for _, l := range cost.Allocate(units(1), 50, ls) {
		sum += l.Amount
	}
	if sum != units(1) {
		t.Errorf("overcommitted node allocates %d, want exactly its cost", sum)
	}
}

func TestAllocateNoUnitsGoesToIdle(t *testing.T) {
	out := cost.Allocate(units(2), 50, nil)
	if len(out) != 1 || out[0].Holder != cost.HolderIdle || out[0].Amount != units(2) {
		t.Errorf("got %+v, want everything on idle", out)
	}
}
