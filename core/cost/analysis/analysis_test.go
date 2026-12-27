package analysis

import (
	"context"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// fakeSource filters rows the way the store does: every set filter field
// must match the row's snapshot, and a set filter drops reserved lines.
type fakeSource struct {
	rows, dayRows   []store.CostRow
	nodes, dayNodes []store.CostNodeRow
	progress        []store.CostNodeProgress
	nodeReads       []store.CostFilter
}

func (f *fakeSource) Rows(_ context.Context, q store.CostQuery) ([]store.CostRow, error) {
	src := f.rows
	if q.Daily {
		src = f.dayRows
	}
	var out []store.CostRow
	for _, r := range src {
		if r.Period < q.From || r.Period >= q.To {
			continue
		}
		if !q.Filter.Empty() {
			s := r.Snapshot
			if s == nil ||
				(q.Filter.ProjectID != "" && s.ProjectID != q.Filter.ProjectID) ||
				(q.Filter.ApplicationID != "" && s.ApplicationID != q.Filter.ApplicationID) ||
				(q.Filter.ComponentID != "" && s.ComponentID != q.Filter.ComponentID) ||
				(q.Filter.EnvironmentID != "" && s.EnvironmentID != q.Filter.EnvironmentID) {
				continue
			}
		}
		out = append(out, r)
	}
	return out, nil
}

func (f *fakeSource) NodeRows(_ context.Context, q store.CostQuery) ([]store.CostNodeRow, error) {
	f.nodeReads = append(f.nodeReads, q.Filter)
	src := f.nodes
	if q.Daily {
		src = f.dayNodes
	}
	var out []store.CostNodeRow
	for _, n := range src {
		if n.Period >= q.From && n.Period < q.To {
			out = append(out, n)
		}
	}
	return out, nil
}

func (f *fakeSource) Nodes(context.Context) ([]store.CostNodeProgress, error) { return f.progress, nil }

var (
	march     = time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	marchH    = march.Unix() / 3600
	gib       = int64(1 << 30)
	projA     = &store.CostHolder{DeploymentID: "dep-a", ComponentID: "c-a", ComponentName: "api", ApplicationID: "app-a", ApplicationName: "shop", EnvironmentID: "env-a", EnvironmentName: "dev", ProjectID: "p-a", ProjectName: "alpha"}
	projB     = &store.CostHolder{DeploymentID: "dep-b", ComponentID: "c-b", ComponentName: "web", ApplicationID: "app-b", ApplicationName: "blog", EnvironmentID: "env-b", EnvironmentName: "dev", ProjectID: "p-b", ProjectName: "beta"}
	hwExpense = cost.Expense{Kind: cost.KindAsset, Category: cost.CategoryComputeHardware, Amount: 744 * cost.MicroPerUnit,
		LifetimeMonths: 1, From: march, Links: []cost.NodeLink{{NodeName: "n1", NodeUID: "uid-1", From: march}}}
)

// hour fills one node-hour, fully covered unless covered says otherwise:
// 4 cores and 8 GiB of capacity, 1 core / 1 GiB non-allocatable, dep-a 1
// core / 2 GiB, dep-b 1 core / 2 GiB, platform 0.5 core / 1 GiB, and the
// rest idle.
func hour(f *fakeSource, h int64, uid string, covered int64) {
	s := covered
	q := func(cpu, memGiB int64) cost.Quantities {
		return cost.Quantities{CPUMilli: cpu * s, MemoryBytes: memGiB * gib * s}
	}
	f.nodes = append(f.nodes, store.CostNodeRow{Period: h, NodeUID: uid, NodeName: uid,
		Capacity: q(4000, 8), Allocatable: q(3000, 7), CoveredSeconds: covered, Closed: true})
	add := func(holder string, cpu, mem int64, snap *store.CostHolder) {
		f.rows = append(f.rows, store.CostRow{Period: h, NodeUID: uid, Holder: holder, Requests: q(cpu, mem), Shares: q(cpu, mem), Snapshot: snap})
	}
	add(cost.HolderNonAllocatable, 1000, 1, nil)
	add("dep-a", 1000, 2, projA)
	add("dep-b", 1000, 2, projB)
	add(cost.HolderPlatform, 500, 1, nil)
	add(cost.HolderIdle, 500, 2, nil)
}

func analyze(t *testing.T, f *fakeSource, q Query) Result {
	t.Helper()
	if q.GroupBy == "" {
		q.GroupBy = ByProject
	}
	if q.Settings.CPUWeightPercent == 0 {
		q.Settings.CPUWeightPercent = 50
	}
	r, err := Analyze(context.Background(), f, q)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func rootSum(r Result) cost.Micro {
	s := r.Platform.Money.Amount + r.Unattributed.Money.Amount + r.Idle.Money.Amount + r.Unobserved + r.Shared + r.NoRunningNode
	for _, g := range r.Groups {
		s += g.Money.Amount
	}
	return s
}

func progress(uid string, first, last time.Time) store.CostNodeProgress {
	return store.CostNodeProgress{UID: uid, Name: uid, FirstSeen: first, LastSeen: last}
}

// Criterion 6: with no expenses, units only.
func TestNoExpensesUnitsOnly(t *testing.T) {
	f := &fakeSource{progress: []store.CostNodeProgress{progress("uid-1", march, march.Add(3*time.Hour))}}
	for h := range int64(3) {
		hour(f, marchH+h, "uid-1", 3600)
	}
	r := analyze(t, f, Query{From: march, To: march.Add(3 * time.Hour)})
	if r.HasExpenses || r.Priced || r.Money.Amount != 0 {
		t.Fatalf("no expenses: HasExpenses %v Priced %v amount %d", r.HasExpenses, r.Priced, r.Money.Amount)
	}
	if want := int64(1000 * 3600 * 3); r.Groups[0].Units.Shares.CPUMilli != want {
		t.Fatalf("units = %d, want %d", r.Groups[0].Units.Shares.CPUMilli, want)
	}
	if r.Coverage.Observed != 3*time.Hour || r.Coverage.Priced != 0 {
		t.Fatalf("coverage = %+v", r.Coverage)
	}
	for _, c := range r.Categories {
		if c.Records != 0 {
			t.Fatalf("category %s has records", c.Category)
		}
	}
	if len(r.Categories) != len(cost.Categories) {
		t.Fatalf("categories: %d, want every one (none recorded)", len(r.Categories))
	}
}

// Criterion 6: one of two nodes priced gives money for its hours, units
// for the other's, and half the hours priced.
func TestOneOfTwoNodesPriced(t *testing.T) {
	f := &fakeSource{progress: []store.CostNodeProgress{
		progress("uid-1", march, march.Add(4*time.Hour)), progress("uid-2", march, march.Add(4*time.Hour))}}
	for h := range int64(4) {
		hour(f, marchH+h, "uid-1", 3600)
		hour(f, marchH+h, "uid-2", 3600)
	}
	r := analyze(t, f, Query{From: march, To: march.Add(4 * time.Hour), Expenses: []cost.Expense{hwExpense}})
	if !r.Priced {
		t.Fatal("not priced")
	}
	if r.Coverage.Observed != 4*time.Hour || r.Coverage.Priced != 2*time.Hour {
		t.Fatalf("coverage = %+v, want 4h observed, 2h priced", r.Coverage)
	}
	// 1 a month-hour × 4 hours, all on uid-1.
	if want := 4 * cost.MicroPerUnit; r.Money.Amount != want || rootSum(r) != want {
		t.Fatalf("total %d, lines %d, want %d", r.Money.Amount, rootSum(r), want)
	}
	for _, n := range r.Nodes {
		if n.UID == "uid-2" && (n.Total != 0 || n.PricedHours != 0) {
			t.Fatalf("uid-2 priced: %+v", n)
		}
	}
	for _, g := range r.Groups {
		if !g.Money.Unpriced {
			t.Fatalf("group %s ran on the unpriced node, not marked", g.Key)
		}
	}
}

// Criterion 8: 10 hours with serendipd stopped keep their cost on the
// unobserved line, and the month's total is the expenses' total.
func TestUnobservedHoursKeepCost(t *testing.T) {
	end := march.AddDate(0, 1, 0)
	f := &fakeSource{progress: []store.CostNodeProgress{progress("uid-1", march, end.Add(-time.Hour))}}
	hours := (end.Unix() - march.Unix()) / 3600
	for h := range hours {
		if h >= 100 && h < 110 {
			continue // stopped
		}
		hour(f, marchH+h, "uid-1", 3600)
	}
	shared := cost.Expense{Kind: cost.KindRecurring, Category: cost.CategoryInternet, Amount: 30 * cost.MicroPerUnit, From: march}
	r := analyze(t, f, Query{From: march, To: end, Expenses: []cost.Expense{hwExpense, shared}})
	want := 744*cost.MicroPerUnit + 30*cost.MicroPerUnit
	if r.Money.Amount != want || rootSum(r) != want {
		t.Fatalf("total %d, lines %d, want %d", r.Money.Amount, rootSum(r), want)
	}
	if r.Unobserved != 10*cost.MicroPerUnit {
		t.Fatalf("unobserved = %d, want 10 units", r.Unobserved)
	}
	if r.Shared != 30*cost.MicroPerUnit {
		t.Fatalf("shared = %d", r.Shared)
	}
	if r.Coverage.Elapsed != 744*time.Hour || r.Coverage.Observed != 734*time.Hour {
		t.Fatalf("coverage = %+v", r.Coverage)
	}
	var cat cost.Micro
	for _, c := range r.Categories {
		cat += c.Amount
	}
	if cat != want {
		t.Fatalf("categories add up to %d, want %d", cat, want)
	}
	var days cost.Micro
	for _, d := range r.Days {
		days += d.Amount
	}
	if days != want {
		t.Fatalf("days add up to %d, want %d", days, want)
	}
}

// A partly covered hour (criterion 15's 40 of 50 minutes) splits its cost
// between allocation and unobserved.
func TestPartlyCoveredHour(t *testing.T) {
	f := &fakeSource{progress: []store.CostNodeProgress{progress("uid-1", march, march.Add(time.Hour))}}
	hour(f, marchH, "uid-1", 3000)
	r := analyze(t, f, Query{From: march, To: march.Add(time.Hour), Expenses: []cost.Expense{hwExpense}})
	if r.Unobserved != cost.MicroPerUnit-cost.Prorate(cost.MicroPerUnit, 3000, 3600) || rootSum(r) != cost.MicroPerUnit {
		t.Fatalf("unobserved %d, lines %d", r.Unobserved, rootSum(r))
	}
	if r.Coverage.Observed != 50*time.Minute {
		t.Fatalf("observed = %v", r.Coverage.Observed)
	}
}

// Hardware whose node was last seen goes on the no-running-node line.
func TestNoRunningNode(t *testing.T) {
	f := &fakeSource{progress: []store.CostNodeProgress{progress("uid-1", march, march.Add(time.Hour))}}
	hour(f, marchH, "uid-1", 3600)
	hour(f, marchH+1, "uid-1", 3600)
	r := analyze(t, f, Query{From: march, To: march.Add(5 * time.Hour), Expenses: []cost.Expense{hwExpense}})
	if r.NoRunningNode != 3*cost.MicroPerUnit || r.Unobserved != 0 || rootSum(r) != 5*cost.MicroPerUnit {
		t.Fatalf("no running node %d, unobserved %d, lines %d", r.NoRunningNode, r.Unobserved, rootSum(r))
	}
}

// Criterion 5: the weight moves money between lines, never the total, and
// the CPU and memory parts follow it.
func TestWeightKeepsTotal(t *testing.T) {
	f := &fakeSource{progress: []store.CostNodeProgress{progress("uid-1", march, march.Add(time.Hour))}}
	hour(f, marchH, "uid-1", 3600)
	for _, w := range []int{10, 50, 90} {
		r := analyze(t, f, Query{From: march, To: march.Add(time.Hour), Expenses: []cost.Expense{hwExpense}, Settings: cost.Settings{CPUWeightPercent: w}})
		if r.Money.Amount != cost.MicroPerUnit || rootSum(r) != cost.MicroPerUnit {
			t.Fatalf("w=%d: total %d, lines %d", w, r.Money.Amount, rootSum(r))
		}
		// dep-a has 1/4 of the CPU and 2/8 of the memory: 1/4 either way.
		g := r.Groups[0]
		if g.Money.Amount != cost.MicroPerUnit/4 {
			t.Fatalf("w=%d: %s = %d", w, g.Key, g.Money.Amount)
		}
		if g.Money.CPU != cost.Prorate(cost.MicroPerUnit, int64(w), 100)/4 {
			t.Fatalf("w=%d: cpu part %d", w, g.Money.CPU)
		}
	}
}

// Criterion 17: a Project's query reads only its own rows, gets no lines
// of "/", and its amounts equal the same rows' at "/".
func TestProjectIsolation(t *testing.T) {
	f := &fakeSource{progress: []store.CostNodeProgress{progress("uid-1", march, march.Add(2*time.Hour))}}
	hour(f, marchH, "uid-1", 3600)
	hour(f, marchH+1, "uid-1", 3600)
	shared := cost.Expense{Kind: cost.KindRecurring, Category: cost.CategoryInternet, Amount: 30 * cost.MicroPerUnit, From: march}
	q := Query{From: march, To: march.Add(2 * time.Hour), Expenses: []cost.Expense{hwExpense, shared}, GroupBy: ByDeployment}
	root := analyze(t, f, q)
	q.Filter = store.CostFilter{ProjectID: "p-a"}
	r := analyze(t, f, q)
	// Unobserved and no-running-node lines exist at "/" here (an
	// unsampled hour at the last sighting, then one after it); a scope
	// gets neither.
	q.To = march.Add(4 * time.Hour)
	if root4 := analyze(t, f, Query{From: q.From, To: q.To, Expenses: q.Expenses, GroupBy: ByDeployment}); root4.NoRunningNode == 0 || root4.Unobserved == 0 {
		t.Fatalf("setup: lines at / %d, %d", root4.NoRunningNode, root4.Unobserved)
	}
	if r3 := analyze(t, f, q); r3.NoRunningNode != 0 || r3.Unobserved != 0 || r3.Shared != 0 || r3.ElectricityEstimated != 0 {
		t.Fatalf("a scope carries platform lines: %+v", r3)
	}
	q.To = march.Add(2 * time.Hour)
	if r.Root || len(r.Groups) != 1 || r.Groups[0].Key != "dep-a" {
		t.Fatalf("groups = %+v", r.Groups)
	}
	if r.Platform != (Line{}) || r.Idle != (Line{}) || r.Unattributed != (Line{}) ||
		r.Shared != 0 || r.Unobserved != 0 || r.NoRunningNode != 0 || r.Nodes != nil || r.Categories != nil {
		t.Fatalf("a Project's answer has lines of /: %+v", r)
	}
	var rootA cost.Micro
	for _, g := range root.Groups {
		if g.Key == "dep-a" {
			rootA = g.Money.Amount
		}
	}
	if r.Money.Amount != rootA || rootA != cost.MicroPerUnit/2 {
		t.Fatalf("project total %d, root's dep-a %d", r.Money.Amount, rootA)
	}
	var days cost.Micro
	for _, d := range r.Days {
		days += d.Amount
	}
	if days != r.Money.Amount {
		t.Fatalf("days %d != total %d", days, r.Money.Amount)
	}
	if _, err := Analyze(context.Background(), f, Query{Filter: q.Filter, GroupBy: ByNode, From: march, To: march.Add(time.Hour)}); err == nil {
		t.Fatal("groupBy node below / accepted")
	}
}

// Criterion 12: use above the request is marked, charged by request.
func TestUseAboveRequest(t *testing.T) {
	f := &fakeSource{progress: []store.CostNodeProgress{progress("uid-1", march, march.Add(time.Hour))}}
	hour(f, marchH, "uid-1", 3600)
	for i := range f.rows {
		if f.rows[i].Holder == "dep-a" {
			f.rows[i].Used = &cost.Quantities{CPUMilli: 1500 * 3600, MemoryBytes: gib * 3600}
			f.rows[i].UsedHours = 1
		}
	}
	r := analyze(t, f, Query{From: march, To: march.Add(time.Hour), GroupBy: ByDeployment, Filter: store.CostFilter{ProjectID: "p-a"}})
	cpu, mem := r.Groups[0].Units.UseAboveRequest()
	if !cpu || mem {
		t.Fatalf("use above request: cpu %v mem %v", cpu, mem)
	}
	if r.Groups[0].Units.Overcommitted() {
		t.Fatal("use above request read as overcommitment")
	}
}

// Rolled-up days price like their hours, and a period starting inside one
// is widened to it.
func TestDailyRowsPriceLikeHours(t *testing.T) {
	hourly := &fakeSource{progress: []store.CostNodeProgress{progress("uid-1", march, march.Add(48*time.Hour))}}
	for h := range int64(48) {
		hour(hourly, marchH+h, "uid-1", 3600)
	}
	daily := &fakeSource{progress: hourly.progress}
	sumDay := map[[2]any]store.CostRow{}
	for _, r := range hourly.rows {
		k := [2]any{r.Period / 24, r.Holder}
		d := sumDay[k]
		d.Period, d.NodeUID, d.Holder, d.Snapshot = r.Period/24, r.NodeUID, r.Holder, r.Snapshot
		d.Requests, d.Shares = d.Requests.Add(r.Requests), d.Shares.Add(r.Shares)
		sumDay[k] = d
	}
	for _, d := range sumDay {
		daily.dayRows = append(daily.dayRows, d)
	}
	nodeDay := map[int64]store.CostNodeRow{}
	for _, n := range hourly.nodes {
		d := nodeDay[n.Period/24]
		d.Period, d.NodeUID, d.NodeName, d.Closed = n.Period/24, n.NodeUID, n.NodeName, true
		d.Capacity, d.Allocatable = d.Capacity.Add(n.Capacity), d.Allocatable.Add(n.Allocatable)
		d.CoveredSeconds += n.CoveredSeconds
		nodeDay[n.Period/24] = d
	}
	for _, d := range nodeDay {
		daily.dayNodes = append(daily.dayNodes, d)
	}
	q := Query{From: march, To: march.Add(48 * time.Hour), Expenses: []cost.Expense{hwExpense}, GroupBy: ByDeployment}
	a, b := analyze(t, hourly, q), analyze(t, daily, q)
	if a.Money.Amount != b.Money.Amount || len(a.Groups) != len(b.Groups) {
		t.Fatalf("hourly %d, daily %d", a.Money.Amount, b.Money.Amount)
	}
	for i := range a.Groups {
		if a.Groups[i].Money.Amount != b.Groups[i].Money.Amount || a.Groups[i].Units != b.Groups[i].Units {
			t.Fatalf("group %s: hourly %+v, daily %+v", a.Groups[i].Key, a.Groups[i], b.Groups[i])
		}
	}
	if a.Coverage != b.Coverage {
		t.Fatalf("coverage hourly %+v, daily %+v", a.Coverage, b.Coverage)
	}
	q.From = march.Add(5 * time.Hour)
	if w := analyze(t, daily, q); !w.From.Equal(march) {
		t.Fatalf("from = %v, want widened to the day", w.From)
	}
}

// Storage on a claim bound to no node is counted, with no money.
func TestNoNodeStorage(t *testing.T) {
	f := &fakeSource{progress: []store.CostNodeProgress{progress("uid-1", march, march.Add(time.Hour))}}
	hour(f, marchH, "uid-1", 3600)
	f.rows = append(f.rows, store.CostRow{Period: marchH, NodeUID: store.CostNoNode, Holder: "dep-a",
		Requests: cost.Quantities{StorageBytes: 5 * gib * 3600}, Snapshot: projA})
	r := analyze(t, f, Query{From: march, To: march.Add(time.Hour), Expenses: []cost.Expense{hwExpense}, Filter: store.CostFilter{ProjectID: "p-a"}})
	if got := r.Units.Requests.StorageBytes; got != 5*gib*3600 {
		t.Fatalf("storage = %d", got)
	}
	if r.Money.Amount != cost.MicroPerUnit/4 {
		t.Fatalf("money = %d", r.Money.Amount)
	}
}

// T021: with nothing priced, the groups with the largest shares come
// first, not the lowest key.
func TestUnitsOnlyOrderByShares(t *testing.T) {
	f := &fakeSource{progress: []store.CostNodeProgress{progress("uid-1", march, march.Add(time.Hour))}}
	hour(f, marchH, "uid-1", 3600)
	for i := range f.rows {
		if f.rows[i].Holder == "dep-b" {
			f.rows[i].Shares.CPUMilli *= 2
		}
	}
	r := analyze(t, f, Query{From: march, To: march.Add(time.Hour)})
	if len(r.Groups) != 2 || r.Groups[0].Key != "p-b" {
		t.Fatalf("groups = %+v, want p-b (the larger) first", r.Groups)
	}
}

// Spec 035 T013: with PartDays, on every day the groups and lines add up to
// that day's total, as do the categories with the estimated electricity,
// and each part's days add up to the part. Three days: one sampled, one
// half sampled, one after the node was last seen.
func TestPartDaysAddUp(t *testing.T) {
	f := &fakeSource{progress: []store.CostNodeProgress{progress("uid-1", march, march.Add(35*time.Hour))}}
	for h := range int64(36) {
		if h != 5 { // an hour nobody sampled
			hour(f, marchH+h, "uid-1", 3600-h)
		}
	}
	q := Query{From: march, To: march.Add(72 * time.Hour), GroupBy: ByDeployment, PartDays: true,
		Settings: cost.Settings{CPUWeightPercent: 33, KWhPrice: 317_001}, MilliWatts: map[string]int64{"uid-1": 14_300},
		Expenses: []cost.Expense{hwExpense,
			{Kind: cost.KindRecurring, Category: cost.CategoryInternet, Amount: 37_123_457, From: march}}}
	r := analyze(t, f, q)
	if r.Unobserved == 0 || r.NoRunningNode == 0 || r.Shared == 0 || r.ElectricityEstimated == 0 || len(r.Days) != 3 {
		t.Fatalf("setup: unobserved %d, no running node %d, shared %d, estimated %d, %d days", r.Unobserved, r.NoRunningNode, r.Shared, r.ElectricityEstimated, len(r.Days))
	}
	byDay := func(parts ...[]Day) map[time.Time]Day {
		out := map[time.Time]Day{}
		for _, p := range parts {
			for _, d := range p {
				x := out[d.Day]
				x.Amount, x.CPU, x.Memory = x.Amount+d.Amount, x.CPU+d.CPU, x.Memory+d.Memory
				x.Units.Shares = x.Units.Shares.Add(d.Units.Shares)
				out[d.Day] = x
			}
		}
		return out
	}
	sum := func(days []Day) (a cost.Micro) {
		for _, d := range days {
			a += d.Amount
		}
		return a
	}
	var parts, kinds [][]Day
	for _, g := range r.Groups {
		if sum(g.Days) != g.Money.Amount {
			t.Errorf("group %s: days %d, total %d", g.Key, sum(g.Days), g.Money.Amount)
		}
		parts = append(parts, g.Days)
	}
	for name, want := range map[string]cost.Micro{LinePlatform: r.Platform.Money.Amount, LineIdle: r.Idle.Money.Amount,
		LineUnobservedHours: r.Unobserved, LineShared: r.Shared, LineNoRunningNode: r.NoRunningNode} {
		if got := sum(r.LineDays[name]); got != want {
			t.Errorf("line %s: days %d, total %d", name, got, want)
		}
	}
	for _, days := range r.LineDays {
		parts = append(parts, days)
	}
	for _, c := range r.Categories {
		if sum(c.Days) != c.Amount {
			t.Errorf("category %s: days %d, total %d", c.Category, sum(c.Days), c.Amount)
		}
		kinds = append(kinds, c.Days)
	}
	kinds = append(kinds, r.ElectricityEstimatedDays)
	p, k := byDay(parts...), byDay(kinds...)
	for _, d := range r.Days {
		got := p[d.Day]
		if got.Amount != d.Amount || got.CPU != d.CPU || got.Memory != d.Memory || got.Units.Shares != d.Units.Shares {
			t.Errorf("%s: parts %+v, the day %+v", d.Day, got, d)
		}
		if k[d.Day].Amount != d.Amount {
			t.Errorf("%s: kinds of cost %d, the day %d", d.Day, k[d.Day].Amount, d.Amount)
		}
	}
	if sum(r.Days) != r.Money.Amount {
		t.Errorf("days %d, total %d", sum(r.Days), r.Money.Amount)
	}

	// One Component, below "/": its groups are the day, and no line's or
	// category's days come with them.
	q.Filter = store.CostFilter{ComponentID: "c-a"}
	own := analyze(t, f, q)
	if len(own.Groups) != 1 || own.LineDays != nil || own.ElectricityEstimatedDays != nil || own.Categories != nil {
		t.Fatalf("a Component's answer: %+v", own)
	}
	if got := sum(own.Groups[0].Days); got != own.Money.Amount || got != sum(own.Days) || got == 0 {
		t.Errorf("a Component's days %d, total %d", got, own.Money.Amount)
	}
	q.PartDays = false
	if plain := analyze(t, f, q); plain.Groups[0].Days != nil {
		t.Error("days nobody asked for")
	}
}
