// Package analysis is the cost query (specs/030-cost-and-delivery-insights
// plan decision 12): it reads what the collector measured through a
// Source, prices it with core/cost's pure functions, and answers for one
// scope and period.
//
// It lives beside core/cost, not in it, because it reads: core/cost stays
// pure, and core/store already imports it, so the query that needs both
// can't be in either.
//
// Scope filtering is the store's, in SQL, before anything is summed
// (store.CostFilter): a Project's query never reads another Project's rows,
// nor the platform, idle or unattributed lines (spec criterion 17). Node
// checkpoints are read at every scope, as the denominators of the rates a
// scope's rows are priced at: a node's capacity, coverage and cost say
// nothing about anyone's use, and the spec lets a Project reader see the
// rates their cost was priced at ("Who sees what").
package analysis

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Source is what Analyze reads: store.CostStore's reads.
type Source interface {
	Rows(ctx context.Context, q store.CostQuery) ([]store.CostRow, error)
	NodeRows(ctx context.Context, q store.CostQuery) ([]store.CostNodeRow, error)
	Nodes(ctx context.Context) ([]store.CostNodeProgress, error)
}

// GroupBy is how a breakdown groups Deployments' rows.
type GroupBy string

const (
	ByDeployment  GroupBy = "deployment"
	ByComponent   GroupBy = "component"
	ByApplication GroupBy = "application"
	ByEnvironment GroupBy = "environment"
	ByProject     GroupBy = "project"
	// ByNode groups by the node a row was on; only at "/".
	ByNode GroupBy = "node"
)

// GroupBys are the valid groupings.
var GroupBys = []GroupBy{ByDeployment, ByComponent, ByApplication, ByEnvironment, ByProject, ByNode}

// Query is one analysis.
type Query struct {
	// Filter is the scope; empty is "/".
	Filter store.CostFilter
	// From and To are the period, From inclusive, To exclusive, on whole
	// UTC hours (they're truncated). A day rolled up into a daily row is
	// read whole: a period starting or ending inside one is widened to it.
	From, To time.Time
	GroupBy  GroupBy
	Settings cost.Settings
	// MilliWatts is each node's entered draw, by node UID.
	MilliWatts map[string]int64
	// Expenses are every expense, as priced.
	Expenses []cost.Expense
	// PartDays also gives each group, line and category its own days, so a
	// caller can show one part of the total over time.
	PartDays bool
}

// Root reports whether the query is at "/".
func (q Query) Root() bool { return q.Filter.Empty() }

// Units are integrated amounts: millicore-seconds and byte-seconds.
type Units struct {
	// Requests are what was requested; Requests.StorageBytes is the
	// claimed storage.
	Requests cost.Quantities
	// Shares are the reconciled shares, what money is allocated by. They
	// equal the requests unless a node was overcommitted.
	Shares cost.Quantities
	// Used is the measured use, over the hours it was measured, and
	// UsedRequests the requests over those same hours, so the two compare.
	// Measured is false when no hour was measured.
	Used, UsedRequests cost.Quantities
	Measured           bool
}

// row is a holder row and whether it came from a daily rollup.
type row struct {
	store.CostRow
	daily bool
}

func (u *Units) add(r row) {
	u.Requests = u.Requests.Add(r.Requests)
	u.Shares = u.Shares.Add(r.Shares)
	if r.Used == nil {
		return
	}
	u.Measured = true
	u.Used = u.Used.Add(*r.Used)
	req := cost.Quantities{CPUMilli: r.Requests.CPUMilli, MemoryBytes: r.Requests.MemoryBytes}
	if r.daily && r.UsedHours < dayHours {
		// A day's requests over the hours its use was measured in: an
		// estimate, as a daily row doesn't keep which hours those were.
		req.CPUMilli = req.CPUMilli * int64(r.UsedHours) / dayHours
		req.MemoryBytes = req.MemoryBytes * int64(r.UsedHours) / dayHours
	}
	u.UsedRequests = u.UsedRequests.Add(req)
}

// UseAboveRequest reports, per resource, whether measured use exceeded the
// requests over the measured hours (spec "Used", criterion 12). It's a
// fact shown beside the request, never charged, and not overcommitment.
func (u Units) UseAboveRequest() (cpu, memory bool) {
	if !u.Measured {
		return false, false
	}
	return u.Used.CPUMilli > u.UsedRequests.CPUMilli, u.Used.MemoryBytes > u.UsedRequests.MemoryBytes
}

// Overcommitted reports whether a reconciled share fell below its request:
// some node it ran on was overcommitted, so its shares were scaled.
func (u Units) Overcommitted() bool {
	return u.Shares.CPUMilli < u.Requests.CPUMilli || u.Shares.MemoryBytes < u.Requests.MemoryBytes
}

// Money is an allocated amount and where it came from.
type Money struct {
	// Amount is CPU + Memory, for a line priced by its shares; a line
	// that isn't (unobserved hours, shared, no running node) has only
	// Amount.
	Amount, CPU, Memory cost.Micro
	// Estimated is set when part of it came from estimated electricity.
	Estimated bool
	// Unpriced is set when part of its units were on a node-hour with no
	// compute hardware in effect: unpriced, not free.
	Unpriced bool
}

// Add adds o to m.
func (m *Money) Add(o Money) {
	m.Amount += o.Amount
	m.CPU += o.CPU
	m.Memory += o.Memory
	m.Estimated = m.Estimated || o.Estimated
	m.Unpriced = m.Unpriced || o.Unpriced
}

// Group is one breakdown entry: a Deployment, Component, Application,
// Environment, Project or node.
type Group struct {
	// Key is its ID (a node's UID); "" for Deployments with no
	// attribution snapshot.
	Key string
	// Last is the latest attribution snapshot among its rows: the names
	// it had last. Nil for a node group.
	Last *store.CostHolder
	// NodeName is a node group's name.
	NodeName string
	Units    Units
	Money    Money
	// Days are its own days, with Query.PartDays: a day it has nothing on
	// is left out.
	Days []Day
}

// Line is a reserved line at "/": platform (with non-allocatable),
// unattributed, or idle.
type Line struct {
	Units Units
	Money Money
}

// Day is one UTC day's point.
type Day struct {
	Day    time.Time
	Units  Units
	Amount cost.Micro
	// CPU and Memory are the parts of Amount priced by shares; the rest of
	// it (unobserved hours, shared, no running node) is neither.
	CPU, Memory cost.Micro
}

func (d *Day) add(r row, m Money) {
	d.Units.add(r)
	d.Amount += m.Amount
	d.CPU += m.CPU
	d.Memory += m.Memory
}

// The names of the lines at "/", in Result.LineDays.
const (
	LinePlatform        = "platform"
	LineUnattributed    = "unattributed"
	LineIdle            = "idle"
	LineUnobservedHours = "unobservedHours"
	LineShared          = "shared"
	LineNoRunningNode   = "noRunningNode"
)

// partDays collects days by part: a group's key, a line or a category. A
// nil one collects nothing.
type partDays map[string]map[int64]*Day

func (p partDays) at(part string, d int64) *Day {
	if p == nil {
		return &Day{}
	}
	days := p[part]
	if days == nil {
		days = map[int64]*Day{}
		p[part] = days
	}
	day := days[d]
	if day == nil {
		day = &Day{Day: time.Unix(d*dayHours*hourSeconds, 0).UTC()}
		days[d] = day
	}
	return day
}

// amount adds a cost that has no units; nothing for 0, so a part has no
// empty days.
func (p partDays) amount(part string, d int64, a cost.Micro) {
	if a != 0 {
		p.at(part, d).Amount += a
	}
}

func (p partDays) sorted(part string) []Day {
	var out []Day
	for _, d := range slices.Sorted(maps.Keys(p[part])) {
		out = append(out, *p[part][d])
	}
	return out
}

func (p partDays) all() map[string][]Day {
	if p == nil {
		return nil
	}
	out := map[string][]Day{}
	for part := range p {
		out[part] = p.sorted(part)
	}
	return out
}

// Coverage is the period's hours: elapsed, observed by samples, and
// observed on priced nodes. Each hour counts by the share of its running
// nodes' time that was sampled, so it's wall-clock hours whatever the
// number of nodes.
type Coverage struct {
	Elapsed, Observed, Priced time.Duration
}

// Node is one node's period at "/".
type Node struct {
	UID, Name string
	// Seen is false for a UID only an expense names: never sampled.
	Seen                bool
	FirstSeen, LastSeen time.Time
	// Capacity, Allocatable and Overcommitment are integrated over the
	// covered time.
	Capacity, Allocatable, Overcommitment cost.Quantities
	Covered                               time.Duration
	// Lines are the reconciled shares by line: each reserved holder, and
	// "deployments" for every Deployment.
	Lines map[string]cost.Quantities
	// Hardware, Other and Electricity (by source) are its cost parts over
	// the period; ComparisonEstimate is the estimate in hours a bill
	// applied, shown for comparison and never added.
	Hardware, Other    cost.Micro
	Electricity        map[cost.ElectricitySource]cost.Micro
	ComparisonEstimate cost.Micro
	// Total is its whole cost; Observed the part allocated over sampled
	// time, Unobserved the part of its running hours nobody sampled, and
	// NoRunningNode the part after its last sighting (or all of it, if
	// never seen).
	Total, Observed, Unobserved, NoRunningNode cost.Micro
	// PricedHours are the hours compute hardware was in effect.
	PricedHours int
}

// Category is one expense category's part of the period.
type Category struct {
	Category cost.Category
	// Records is how many expenses there are in it; 0 is "none
	// recorded".
	Records int
	// Amount is what its expenses add over the period: amortization for
	// assets, never the purchase price.
	Amount cost.Micro
	// Days are its own days, with Query.PartDays.
	Days []Day
}

// Result is an analysis.
type Result struct {
	From, To time.Time
	Root     bool
	GroupBy  GroupBy
	PartDays bool
	// Units and Money are the scope's totals. At "/", Money is the total
	// platform operating cost: every line below adds up to it exactly.
	Units  Units
	Money  Money
	Groups []Group
	// The lines at "/" (zero elsewhere).
	Platform, Unattributed, Idle Line
	// Unobserved is running nodes' cost in time no sample covered;
	// Shared is shared infrastructure (never spread to Projects);
	// NoRunningNode is linked hardware's cost after its node's last
	// sighting.
	Unobserved, Shared, NoRunningNode cost.Micro
	Nodes                             []Node
	Categories                        []Category
	// ElectricityEstimated is the estimated electricity counted in the
	// total (it's in no expense).
	ElectricityEstimated cost.Micro
	Days                 []Day
	// LineDays are each line's days at "/", by name, and
	// ElectricityEstimatedDays the estimate's; only with Query.PartDays.
	LineDays                 map[string][]Day
	ElectricityEstimatedDays []Day
	Coverage                 Coverage
	// HasExpenses is false with no expense at all: units only.
	HasExpenses bool
	// Priced is false when no node-hour in the period had compute
	// hardware in effect.
	Priced bool
}

const (
	hourSeconds = 3600
	dayHours    = 24
)

type unit struct {
	period int64 // an hour, or a day when daily
	daily  bool
}

func (u unit) day() int64 {
	if u.daily {
		return u.period
	}
	return floorDiv(u.period, dayHours)
}

type nodeKey struct {
	unit
	uid string
}

// nodeAcc is one node's cost in one unit.
type nodeAcc struct {
	cost, runCost, goneCost cost.Micro
	runSec, sightSec        int64
	pricedHours             int
	estimated               bool
}

// Analyze answers q from src. The caller clamps To to the hours that are
// over: an hour still being sampled would show its future part as
// unobserved.
func Analyze(ctx context.Context, src Source, q Query) (Result, error) {
	if !slices.Contains(GroupBys, q.GroupBy) {
		return Result{}, fmt.Errorf("analysis: unknown groupBy %q", q.GroupBy)
	}
	if q.GroupBy == ByNode && !q.Root() {
		return Result{}, fmt.Errorf("analysis: groupBy node is only at /")
	}
	fromH, toH := floorDiv(q.From.Unix(), hourSeconds), floorDiv(q.To.Unix(), hourSeconds)
	res := Result{Root: q.Root(), GroupBy: q.GroupBy, PartDays: q.PartDays, HasExpenses: len(q.Expenses) > 0}
	if toH <= fromH {
		res.From, res.To = hourTime(fromH), hourTime(fromH)
		finishCategories(&res, q, nil)
		return res, nil
	}
	var groupDays, lineDays, categoryDays partDays
	if q.PartDays {
		groupDays, lineDays, categoryDays = partDays{}, partDays{}, partDays{}
	}

	// Days rolled up are read whole from their daily rows.
	dayQ := store.CostQuery{From: floorDiv(fromH, dayHours), To: floorDiv(toH-1, dayHours) + 1, Daily: true}
	dayNodes, err := src.NodeRows(ctx, dayQ)
	if err != nil {
		return Result{}, err
	}
	dayQ.Filter = q.Filter
	dayRows, err := src.Rows(ctx, dayQ)
	if err != nil {
		return Result{}, err
	}
	rolled := map[int64]bool{}
	for _, n := range dayNodes {
		rolled[n.Period] = true
	}
	for _, r := range dayRows {
		rolled[r.Period] = true
	}
	if d := floorDiv(fromH, dayHours); rolled[d] {
		fromH = d * dayHours
	}
	if d := floorDiv(toH-1, dayHours); rolled[d] {
		toH = (d + 1) * dayHours
	}
	res.From, res.To = hourTime(fromH), hourTime(toH)

	hourQ := store.CostQuery{From: fromH, To: toH}
	hourNodes, err := src.NodeRows(ctx, hourQ)
	if err != nil {
		return Result{}, err
	}
	hourQ.Filter = q.Filter
	hourRows, err := src.Rows(ctx, hourQ)
	if err != nil {
		return Result{}, err
	}
	progress, err := src.Nodes(ctx)
	if err != nil {
		return Result{}, err
	}

	// Checkpoints and rows by unit and node.
	checkpoints := map[nodeKey]store.CostNodeRow{}
	for _, n := range dayNodes {
		checkpoints[nodeKey{unit{n.Period, true}, n.NodeUID}] = n
	}
	for _, n := range hourNodes {
		if !rolled[floorDiv(n.Period, dayHours)] {
			checkpoints[nodeKey{unit{n.Period, false}, n.NodeUID}] = n
		}
	}
	rows := map[nodeKey][]row{}
	for _, r := range dayRows {
		k := nodeKey{unit{r.Period, true}, r.NodeUID}
		rows[k] = append(rows[k], row{r, true})
	}
	for _, r := range hourRows {
		if rolled[floorDiv(r.Period, dayHours)] {
			continue // the day's rollup already holds it
		}
		k := nodeKey{unit{r.Period, false}, r.NodeUID}
		rows[k] = append(rows[k], row{r, false})
	}

	infos, nodes := nodeInfos(q, progress)
	running := func(n *Node, h int64) bool {
		return n.Seen && h <= floorDiv(n.LastSeen.Unix(), hourSeconds)
	}

	// Price every hour of every known node.
	accs := map[nodeKey]*nodeAcc{}
	unitHours := map[unit]int{}
	dayShared := map[int64]cost.Micro{}
	for h := fromH; h < toH; h++ {
		u := unit{h, false}
		if d := floorDiv(h, dayHours); rolled[d] {
			u = unit{d, true}
		}
		unitHours[u]++
		t := hourTime(h)
		day := floorDiv(h, dayHours)
		eh := cost.Electricity(t, infos, q.Settings, q.Expenses)
		shared := eh.Unassigned
		for _, e := range q.Expenses {
			amt := cost.HourAmount(e, t)
			categoryDays.amount(string(e.Category), day, amt)
			if e.Category == cost.CategoryElectricity {
				continue
			}
			if _, linked := cost.LinkAt(e.Links, t); !linked {
				shared += amt
			}
		}
		res.Shared += shared
		dayShared[day] += shared
		for i := range nodes {
			n := &nodes[i]
			elec := eh.Nodes[n.UID]
			c := cost.NodeCost(n.UID, t, q.Expenses, elec)
			k := nodeKey{u, n.UID}
			a := accs[k]
			if a == nil {
				a = &nodeAcc{}
				accs[k] = a
			}
			a.cost += c.Total
			if running(n, h) {
				a.runCost += c.Total
				a.runSec += hourSeconds
			} else {
				a.goneCost += c.Total
			}
			if infos[i].Sighted(t) {
				a.sightSec += hourSeconds
			}
			if c.Priced {
				a.pricedHours++
				n.PricedHours++
			}
			if elec.Source == cost.ElecEstimate && elec.Amount > 0 {
				a.estimated = true
				res.ElectricityEstimated += elec.Amount
				categoryDays.amount(estimatedPart, day, elec.Amount)
			}
			n.Hardware += c.Hardware
			n.Other += c.Other
			if elec.Amount > 0 {
				n.Electricity[elec.Source] += elec.Amount
			}
			if elec.Source != cost.ElecEstimate && elec.EstimateOK {
				n.ComparisonEstimate += elec.Estimate
			}
			n.Total += c.Total
		}
	}

	// Allocate each node's observed cost in each unit over its lines.
	groups := map[string]*Group{}
	days := map[int64]*Day{}
	dayOf := func(d int64) *Day {
		p := days[d]
		if p == nil {
			p = &Day{Day: time.Unix(d*dayHours*hourSeconds, 0).UTC()}
			days[d] = p
		}
		return p
	}
	type covAcc struct{ covered, priced, sight int64 }
	cov := map[unit]*covAcc{}
	nodeIdx := map[string]int{}
	for i, n := range nodes {
		nodeIdx[n.UID] = i
	}
	// Every node-unit with a cost, a checkpoint or rows: claims bound to
	// no node (store.CostNoNode) have rows only.
	keySet := map[nodeKey]bool{}
	for k := range accs {
		keySet[k] = true
	}
	for k := range rows {
		keySet[k] = true
	}
	keys := slices.SortedFunc(maps.Keys(keySet), func(a, b nodeKey) int {
		return cmp.Or(cmp.Compare(a.day(), b.day()), cmp.Compare(a.period, b.period), cmp.Compare(a.uid, b.uid))
	})
	noNode := Node{Lines: map[string]cost.Quantities{}, Electricity: map[cost.ElectricitySource]cost.Micro{}}
	for _, k := range keys {
		a := accs[k]
		if a == nil {
			a = &nodeAcc{}
		}
		n := &noNode
		if i, ok := nodeIdx[k.uid]; ok {
			n = &nodes[i]
		}
		cp, hasCP := checkpoints[k]
		covered := min(cp.CoveredSeconds, a.runSec)
		observed := cost.Prorate(a.runCost, covered, a.runSec)
		if covered == a.runSec && a.runSec > 0 {
			observed = a.runCost
		}
		n.Observed += observed
		n.Unobserved += a.runCost - observed
		n.NoRunningNode += a.goneCost
		res.Unobserved += a.runCost - observed
		res.NoRunningNode += a.goneCost
		if hasCP {
			n.Capacity = n.Capacity.Add(cp.Capacity)
			n.Allocatable = n.Allocatable.Add(cp.Allocatable)
			n.Overcommitment = n.Overcommitment.Add(cp.Overcommitment)
			n.Covered += time.Duration(cp.CoveredSeconds) * time.Second
		}
		c := cov[k.unit]
		if c == nil && k.uid != store.CostNoNode {
			c = &covAcc{}
			cov[k.unit] = c
		}
		if c != nil {
			sc := min(cp.CoveredSeconds, a.sightSec)
			c.covered += sc
			c.sight += a.sightSec
			if hours := int64(unitHours[k.unit]); hours > 0 {
				c.priced += sc * int64(a.pricedHours) / hours
			}
		}
		d := dayOf(k.day())
		if res.Root {
			d.Amount += a.runCost - observed + a.goneCost
			lineDays.amount(LineUnobservedHours, k.day(), a.runCost-observed)
			lineDays.amount(LineNoRunningNode, k.day(), a.goneCost)
		}

		unpriced := a.pricedHours < unitHours[k.unit]
		cpuPart := cost.Prorate(observed, int64(clampWeight(q.Settings.CPUWeightPercent)), 100)
		memPart := observed - cpuPart
		var given cost.Micro
		var idle *Line
		for _, r := range rows[k] {
			m := Money{Estimated: a.estimated && observed > 0}
			if hasCP {
				m.CPU = cost.Prorate(cpuPart, r.Shares.CPUMilli, cp.Capacity.CPUMilli)
				m.Memory = cost.Prorate(memPart, r.Shares.MemoryBytes, cp.Capacity.MemoryBytes)
			}
			m.Amount = m.CPU + m.Memory
			m.Unpriced = unpriced && (r.Shares.CPUMilli > 0 || r.Shares.MemoryBytes > 0)
			given += m.Amount
			d.add(r, m)
			res.Units.add(r)
			if res.Root {
				line := ""
				switch r.Holder {
				case cost.HolderPlatform, cost.HolderNonAllocatable:
					line = LinePlatform
					res.Platform.Units.add(r)
					res.Platform.Money.Add(m)
				case cost.HolderUnattributed:
					line = LineUnattributed
					res.Unattributed.Units.add(r)
					res.Unattributed.Money.Add(m)
				case cost.HolderIdle:
					line = LineIdle
					res.Idle.Units.add(r)
					res.Idle.Money.Add(m)
					idle = &res.Idle
				default:
					line = "deployments"
				}
				if k.uid != store.CostNoNode {
					n.Lines[line] = n.Lines[line].Add(cost.Quantities{CPUMilli: r.Shares.CPUMilli, MemoryBytes: r.Shares.MemoryBytes})
				}
				if line != "deployments" {
					lineDays.at(line, k.day()).add(r, m)
					continue
				}
			}
			g := groupFor(groups, q.GroupBy, r, n)
			g.Units.add(r)
			g.Money.Add(m)
			groupDays.at(g.Key, k.day()).add(r, m)
			if r.Snapshot != nil && (g.Last == nil || r.Snapshot.ValidFrom >= g.Last.ValidFrom) {
				g.Last = r.Snapshot
			}
		}
		// At "/", every rounding remainder goes to idle, so the node's
		// lines add up to its observed cost exactly (spec layer 3).
		if res.Root && observed > given {
			rest := observed - given
			if idle == nil {
				idle = &res.Idle
			}
			idle.Money.Amount += rest
			d.Amount += rest
			lineDays.amount(LineIdle, k.day(), rest)
		}
	}
	for _, d := range slices.Sorted(maps.Keys(dayShared)) {
		if res.Root && dayShared[d] != 0 {
			dayOf(d).Amount += dayShared[d]
			lineDays.amount(LineShared, d, dayShared[d])
		}
	}

	// Coverage, in wall-clock hours.
	for u, hours := range unitHours {
		res.Coverage.Elapsed += time.Duration(hours) * time.Hour
		c := cov[u]
		if c == nil || c.sight == 0 {
			continue
		}
		span := time.Duration(hours) * time.Hour
		res.Coverage.Observed += prorateDuration(span, c.covered, c.sight)
		res.Coverage.Priced += prorateDuration(span, c.priced, c.sight)
	}

	for _, g := range groups {
		res.Money.Add(g.Money)
		g.Days = groupDays.sorted(g.Key)
		res.Groups = append(res.Groups, *g)
	}
	// The costliest first; with nothing priced, the largest shares first.
	slices.SortFunc(res.Groups, func(a, b Group) int {
		return cmp.Or(cmp.Compare(b.Money.Amount, a.Money.Amount),
			cmp.Compare(b.Units.Shares.CPUMilli, a.Units.Shares.CPUMilli),
			cmp.Compare(b.Units.Shares.MemoryBytes, a.Units.Shares.MemoryBytes),
			cmp.Compare(a.Key, b.Key))
	})
	if res.Root {
		for _, l := range []Line{res.Platform, res.Unattributed, res.Idle} {
			res.Money.Add(l.Money)
		}
		res.Money.Amount += res.Unobserved + res.Shared + res.NoRunningNode
		if res.ElectricityEstimated > 0 {
			res.Money.Estimated = true
		}
		for _, n := range nodes {
			res.Priced = res.Priced || n.PricedHours > 0
		}
		res.Nodes = nodes
		res.LineDays = lineDays.all()
		res.ElectricityEstimatedDays = categoryDays.sorted(estimatedPart)
	} else {
		// The platform's lines (shared infrastructure, unobserved hours,
		// no running node) and estimated electricity's total are only at
		// "/": a scope's Result never carries them.
		res.Shared, res.Unobserved, res.NoRunningNode, res.ElectricityEstimated = 0, 0, 0, 0
		for _, a := range accs {
			res.Priced = res.Priced || a.pricedHours > 0
		}
	}
	for _, d := range slices.Sorted(maps.Keys(days)) {
		res.Days = append(res.Days, *days[d])
	}
	finishCategories(&res, q, categoryDays)
	return res, nil
}

// estimatedPart is estimated electricity among the categories' days: it's
// in no expense, so in no category.
const estimatedPart = "electricityEstimated"

// finishCategories lists every category at "/", with "none recorded" as 0
// records.
func finishCategories(res *Result, q Query, days partDays) {
	if !res.Root {
		return
	}
	records := map[cost.Category]int{}
	for _, e := range q.Expenses {
		records[e.Category]++
	}
	amounts := map[cost.Category]cost.Micro{}
	if res.To.After(res.From) {
		for h := res.From; h.Before(res.To); h = h.Add(time.Hour) {
			for _, e := range q.Expenses {
				amounts[e.Category] += cost.HourAmount(e, h)
			}
		}
	}
	for _, c := range cost.Categories {
		res.Categories = append(res.Categories, Category{Category: c, Records: records[c], Amount: amounts[c], Days: days.sorted(string(c))})
	}
}

// nodeInfos lists every node pricing knows: those sampled, then any UID
// only an expense's link names (hardware whose node was never seen).
func nodeInfos(q Query, progress []store.CostNodeProgress) ([]cost.NodeInfo, []Node) {
	var infos []cost.NodeInfo
	var nodes []Node
	seen := map[string]bool{}
	for _, p := range progress {
		if p.UID == store.CostNoNode || seen[p.UID] {
			continue
		}
		seen[p.UID] = true
		infos = append(infos, cost.NodeInfo{UID: p.UID, Name: p.Name, MilliWatts: q.MilliWatts[p.UID], FirstSeen: p.FirstSeen, LastSeen: p.LastSeen})
		nodes = append(nodes, Node{UID: p.UID, Name: p.Name, Seen: true, FirstSeen: p.FirstSeen, LastSeen: p.LastSeen})
	}
	for _, e := range q.Expenses {
		for _, l := range e.Links {
			if l.NodeUID == "" || seen[l.NodeUID] {
				continue
			}
			seen[l.NodeUID] = true
			infos = append(infos, cost.NodeInfo{UID: l.NodeUID, Name: l.NodeName, MilliWatts: q.MilliWatts[l.NodeUID]})
			nodes = append(nodes, Node{UID: l.NodeUID, Name: l.NodeName})
		}
	}
	for i := range nodes {
		nodes[i].Lines = map[string]cost.Quantities{}
		nodes[i].Electricity = map[cost.ElectricitySource]cost.Micro{}
	}
	return infos, nodes
}

// groupFor is the group a Deployment's row belongs to.
func groupFor(groups map[string]*Group, by GroupBy, r row, n *Node) *Group {
	key := r.Holder
	s := r.Snapshot
	switch by {
	case ByNode:
		key = r.NodeUID
	case ByComponent, ByApplication, ByEnvironment, ByProject:
		key = ""
		if s != nil {
			key = map[GroupBy]string{ByComponent: s.ComponentID, ByApplication: s.ApplicationID,
				ByEnvironment: s.EnvironmentID, ByProject: s.ProjectID}[by]
		}
	default:
		if s == nil {
			key = ""
		}
	}
	g := groups[key]
	if g == nil {
		g = &Group{Key: key}
		if by == ByNode {
			g.NodeName = n.Name
			if r.NodeUID == store.CostNoNode {
				g.NodeName = ""
			}
		}
		groups[key] = g
	}
	return g
}

func clampWeight(w int) int { return min(max(w, 0), 100) }

func hourTime(h int64) time.Time { return time.Unix(h*hourSeconds, 0).UTC() }

func floorDiv(a, b int64) int64 {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}

// prorateDuration is d × part ÷ whole, with cost.Prorate's exact integer
// arithmetic (a Duration is an int64 count of nanoseconds, as a Micro is
// of millionths).
func prorateDuration(d time.Duration, part, whole int64) time.Duration {
	return time.Duration(cost.Prorate(cost.Micro(d), part, whole))
}
