package api

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
	"github.com/serendip-infra/serendip-infra/core/cost/analysis"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// The cost analysis (spec 030 plan decisions 12, 18 and 19): decode the
// scope and period, run core/cost/analysis, encode. GET /v1/costs is
// decided at its scope (targetCostScope); below "/" the analysis reads
// only the scope's own rows, so the answer carries none of the platform's
// lines, nodes or expenses. GET /v1/costs/nodes is decided at "/".

// maxCostDays bounds a period: the 13 months of daily rows kept, and a
// little more.
const maxCostDays = 400

// Notes every answer carries (spec layer 3; criteria 5 and 6).
const (
	costPolicyNote  = "An allocation policy, not what the CPU or the memory cost to buy: each node's cost is split between CPU and memory by this weight, then over the reconciled shares of each."
	costStorageNote = "Storage is shown in units only: it has no cost of its own in v1. The disk's price is part of the node's hardware cost, split over CPU and memory. That doesn't mean storage is free."
	noExpensesNote  = "No expenses are recorded, so this is units only. An Owner at / enters expenses (serendip cost expense create)."
	unpricedNote    = "No node had compute hardware linked in this period, so this is units only: unpriced, not free."
)

type costsHandler struct {
	costs    analysis.Source
	settings store.Store[resource.InsightsSettingsSpec, resource.InsightsSettingsStatus]
	expenses store.Store[resource.ExpenseSpec, resource.ExpenseStatus]
	// existing reports which of ids are still stored, for the "deleted"
	// mark on a group: one lookup an answer.
	existing func(ctx context.Context, kind resource.Kind, ids []string) (map[string]bool, error)
	now      func() time.Time
}

func registerCosts(mux Mux, db *sql.DB) {
	(&costsHandler{
		costs:    sqlite.NewCosts(db),
		settings: sqlite.NewStore[resource.InsightsSettingsSpec, resource.InsightsSettingsStatus](db, resource.KindInsightsSettings),
		expenses: sqlite.NewStore[resource.ExpenseSpec, resource.ExpenseStatus](db, resource.KindExpense),
		existing: func(ctx context.Context, kind resource.Kind, ids []string) (map[string]bool, error) {
			return sqlite.ResourcesExisting(ctx, db, kind, ids)
		},
		now: time.Now,
	}).Register(mux)
}

func (h *costsHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/costs", h.analyze)
	mux.HandleFunc("GET /v1/costs/nodes", h.nodes)
}

// costScope parses the scope parameter: "/" (or ""), or Kind/id for a
// Project, Application or Environment.
func costScope(s string) (resource.Scope, bool) {
	if s == "" || s == "/" {
		return resource.RootScope, true
	}
	kind, id, ok := strings.Cut(s, "/")
	if !ok || id == "" || strings.Contains(id, "/") {
		return resource.Scope{}, false
	}
	switch resource.Kind(kind) {
	case resource.KindProject, resource.KindApplication, resource.KindEnvironment:
		return resource.Scope{Kind: resource.Kind(kind), ID: id}, true
	}
	return resource.Scope{}, false
}

func costFilter(s resource.Scope) store.CostFilter {
	switch s.Kind {
	case resource.KindProject:
		return store.CostFilter{ProjectID: s.ID}
	case resource.KindApplication:
		return store.CostFilter{ApplicationID: s.ID}
	case resource.KindEnvironment:
		return store.CostFilter{EnvironmentID: s.ID}
	}
	return store.CostFilter{}
}

// period reads from and to, UTC days (to inclusive), defaulting to this
// month so far. The end is clamped to the start of the current hour: an
// hour still being sampled isn't over. A period of today only, read in
// its first hour, is empty (from == to).
func (h *costsHandler) period(r *http.Request) (from, to time.Time, err error) {
	now := h.now().UTC()
	from, to, err = dayPeriod(r, cost.Day(now), cost.MonthStart(now), maxCostDays)
	if err != nil {
		return from, to, err
	}
	if hour := cost.Hour(now); to.After(hour) {
		to = hour
	}
	return from, to, nil
}

// query builds the analysis' query: the period, and the expenses and
// settings as priced.
func (h *costsHandler) query(r *http.Request, filter store.CostFilter, by analysis.GroupBy) (analysis.Query, resource.InsightsSettingsSpec, error) {
	from, to, err := h.period(r)
	if err != nil {
		return analysis.Query{}, resource.InsightsSettingsSpec{}, err
	}
	ctx := r.Context()
	s, _, err := insightsSettings(ctx, h.settings)
	if err != nil {
		return analysis.Query{}, s.Spec, err
	}
	list, err := h.expenses.List(ctx, store.ListOptions{})
	if err != nil {
		return analysis.Query{}, s.Spec, err
	}
	q := analysis.Query{Filter: filter, From: from, To: to, GroupBy: by,
		Settings: s.Spec.Pricing(), MilliWatts: map[string]int64{}}
	for uid := range s.Spec.NodeWatts {
		q.MilliWatts[uid] = s.Spec.MilliWatts(uid)
	}
	for _, e := range list {
		q.Expenses = append(q.Expenses, e.Spec.Pricing())
	}
	return q, s.Spec, nil
}

func (h *costsHandler) fail(w http.ResponseWriter, r *http.Request, err error) {
	failQuery(w, r, err)
}

func (h *costsHandler) analyze(w http.ResponseWriter, r *http.Request) {
	scope, ok := costScope(r.URL.Query().Get("scope"))
	if !ok {
		h.fail(w, r, badQueryf("scope: / or Project/{id}, Application/{id}, Environment/{id}"))
		return
	}
	by := analysis.GroupBy(r.URL.Query().Get("groupBy"))
	narrowed := r.URL.Query().Get("component") != ""
	switch {
	case by == "" && scope.IsRoot() && !narrowed:
		by = analysis.ByProject
	case by == "":
		by = analysis.ByDeployment
	case by == analysis.ByNode && (!scope.IsRoot() || narrowed):
		h.fail(w, r, badQueryf("groupBy: node is only at scope /, for everything there"))
		return
	}
	valid := false
	for _, g := range analysis.GroupBys {
		valid = valid || g == by
	}
	if !valid {
		h.fail(w, r, badQueryf("groupBy: one of deployment, component, application, environment, project, node"))
		return
	}
	params := r.URL.Query()
	vis := &costVisibility{scope: scope, readable: map[resource.Scope]bool{}}
	filter := costFilter(scope)
	if id := params.Get("component"); id != "" {
		// One the caller may not read answers like one that isn't there.
		ok, err := vis.shown(r.Context(), resource.KindComponent, id)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		if !ok {
			h.fail(w, r, badQueryf("component: no Component with this ID here that you may read"))
			return
		}
		filter.ComponentID = id
	}
	forecast := params.Get("forecast") == "true"
	if forecast && (params.Get("from") != "" || params.Get("to") != "") {
		h.fail(w, r, badQueryf("forecast: only for this month so far, so leave out from and to"))
		return
	}
	q, spec, err := h.query(r, filter, by)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	q.PartDays = params.Get("partDays") == "true"
	res, err := analysis.Analyze(r.Context(), h.costs, q)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out, err := h.render(r.Context(), vis, spec, res)
	if err == nil && forecast && out.Cost != nil {
		out.Forecast, err = h.forecast(r.Context(), q, res, spec)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// forecast is this month's data quality and what it comes to by its end,
// worked out as a budget's is.
func (h *costsHandler) forecast(ctx context.Context, q analysis.Query, month analysis.Result, spec resource.InsightsSettingsSpec) (*costForecastView, error) {
	end, err := analysis.ForecastMonth(ctx, h.costs, q, month, spec.Quality())
	if err != nil {
		return nil, err
	}
	last := cost.MonthStart(q.From).AddDate(0, 1, -1)
	v := &costForecastView{Quality: end.Quality, Until: last.Format(resource.DateLayout), Label: cost.LabelUnavailable}
	if p := end.Forecast; p != nil {
		v.Label = cost.LabelEstimated
		v.BudgetForecast = &resource.BudgetForecast{
			Observed: units(p.Observed), EstimatedGaps: units(p.EstimatedGaps), Projected: units(p.Projected),
			Total: units(p.Forecast), ProjectionOnly: units(p.FutureOnly),
		}
	}
	return v, nil
}

func (h *costsHandler) nodes(w http.ResponseWriter, r *http.Request) {
	q, spec, err := h.query(r, store.CostFilter{}, analysis.ByNode)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	res, err := analysis.Analyze(r.Context(), h.costs, q)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	money := moneyShown(res)
	out := costNodesAnswer{From: res.From, To: res.To, Currency: spec.Currency, Nodes: []costNodeView{},
		Labels: map[string]cost.Label{"units": cost.LabelMeasured, "hardware": cost.LabelEntered, "other": cost.LabelEntered,
			"electricity.ownBill": cost.LabelEntered, "electricity.sharedBill": cost.LabelEntered,
			"electricity.estimate": cost.LabelEstimated, "comparisonEstimate": cost.LabelEstimated},
		StorageNote: costStorageNote}
	if !money {
		out.MoneyNote = moneyNote(res)
	}
	now := h.now()
	for _, n := range res.Nodes {
		v := costNodeView{UID: n.UID, Name: n.Name, Seen: n.Seen,
			Capacity: unitsOf(n.Capacity), Allocatable: unitsOf(n.Allocatable), Overcommitment: unitsOf(n.Overcommitment),
			CoveredHours: round6(n.Covered.Hours()), PricedHours: n.PricedHours, Lines: map[string]unitView{}}
		if n.Seen {
			first, last := n.FirstSeen.UTC(), n.LastSeen.UTC()
			v.FirstSeen, v.LastSeen = &first, &last
			// A sample every 5 minutes: three missed is no longer running.
			v.Running = now.Sub(n.LastSeen) < 15*time.Minute
		}
		for line, q := range n.Lines {
			v.Lines[line] = unitsOf(q)
		}
		if money {
			elec := map[string]float64{}
			for src, a := range n.Electricity {
				elec[string(src)] = units(a)
			}
			v.Cost = &costNodeMoney{Hardware: units(n.Hardware), Other: units(n.Other), Electricity: elec,
				ComparisonEstimate: units(n.ComparisonEstimate), Total: units(n.Total), Observed: units(n.Observed),
				Unobserved: units(n.Unobserved), NoRunningNode: units(n.NoRunningNode)}
		}
		out.Nodes = append(out.Nodes, v)
	}
	writeJSON(w, http.StatusOK, out)
}

// moneyShown is whether an answer has any money: some expense priced
// something. Otherwise it's units only and says why (criterion 6).
func moneyShown(res analysis.Result) bool {
	return res.HasExpenses && (res.Priced || res.Money.Amount > 0)
}

func moneyNote(res analysis.Result) string {
	if !res.HasExpenses {
		return noExpensesNote
	}
	return unpricedNote
}

// The answer's shapes. Amounts are numbers in the currency, rounded to
// millionths; units are core-hours and GiB-hours.

type unitView struct {
	CPUCoreHours    float64 `json:"cpuCoreHours"`
	MemoryGiBHours  float64 `json:"memoryGiBHours"`
	StorageGiBHours float64 `json:"storageGiBHours,omitempty"`
}

type usageView struct {
	Requested unitView `json:"requested"`
	// Reconciled is what money is allocated by; it's only present when it
	// differs from the request: idle and non-allocatable request nothing
	// and hold reconciled shares only, and an overcommitted node scales its
	// holders' shares (Overcommitted). At "/", it adds up to the nodes'
	// capacity (criterion 9).
	Reconciled    *unitView `json:"reconciled,omitempty"`
	Overcommitted bool      `json:"overcommitted,omitempty"`
	// Used is the measured use over the hours it was measured, beside the
	// requests over those hours; never charged.
	Used            *unitView `json:"used,omitempty"`
	RequestedInUse  *unitView `json:"requestedWhileMeasured,omitempty"`
	UseAboveRequest []string  `json:"useAboveRequest,omitempty"`
}

type moneyView struct {
	Amount float64    `json:"amount"`
	CPU    float64    `json:"cpu,omitempty"`
	Memory float64    `json:"memory,omitempty"`
	Label  cost.Label `json:"label"`
	// Partial marks an amount part of whose units ran on unpriced
	// node-hours.
	Partial bool `json:"partial,omitempty"`
}

type costRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type costGroupView struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind"`
	Name        string     `json:"name"`
	Deleted     bool       `json:"deleted,omitempty"`
	Project     *costRef   `json:"project,omitempty"`
	Application *costRef   `json:"application,omitempty"`
	Environment *costRef   `json:"environment,omitempty"`
	Usage       usageView  `json:"usage"`
	Cost        *moneyView `json:"cost,omitempty"`
	// Days are its own days, asked for with partDays, in the answer's
	// days' shape; a day it has nothing on is left out.
	Days []costDayView `json:"days,omitempty"`
}

type costLineView struct {
	Usage *usageView    `json:"usage,omitempty"`
	Cost  *moneyView    `json:"cost,omitempty"`
	Days  []costDayView `json:"days,omitempty"`
}

type costCategoryView struct {
	Category     cost.Category `json:"category"`
	Records      int           `json:"records"`
	NoneRecorded bool          `json:"noneRecorded,omitempty"`
	Amount       float64       `json:"amount"`
	Days         []costDayView `json:"days,omitempty"`
}

type costDayView struct {
	Day    string   `json:"day"`
	Usage  unitView `json:"usage"`
	Amount *float64 `json:"amount,omitempty"`
	// CPU and Memory are Amount's parts priced by shares, with partDays.
	CPU    float64 `json:"cpu,omitempty"`
	Memory float64 `json:"memory,omitempty"`
}

// costForecastView is this month's end: the parts are left out when there's
// too little data (Quality "insufficient").
type costForecastView struct {
	Quality cost.Quality `json:"quality"`
	// Until is the month's last day.
	Until string     `json:"until"`
	Label cost.Label `json:"label"`
	*resource.BudgetForecast
}

type coverageView struct {
	Hours         float64 `json:"hours"`
	ObservedHours float64 `json:"observedHours"`
	PricedHours   float64 `json:"pricedHours"`
	// PricedShare is the share of the period's hours with prices.
	PricedShare float64 `json:"pricedShare"`
}

type policyView struct {
	Name                string `json:"name"`
	CPUWeightPercent    int    `json:"cpuWeightPercent"`
	MemoryWeightPercent int    `json:"memoryWeightPercent"`
	Note                string `json:"note"`
}

type ratesView struct {
	// The average price of one reconciled core-hour and GiB-hour in this
	// answer: what its Deployments' units were priced at.
	CPUCoreHour   float64 `json:"cpuCoreHour"`
	MemoryGiBHour float64 `json:"memoryGiBHour"`
}

type costAnswer struct {
	Scope     string    `json:"scope"`
	From      time.Time `json:"from"`
	To        time.Time `json:"to"`
	GroupBy   string    `json:"groupBy"`
	Currency  string    `json:"currency,omitempty"`
	MoneyNote string    `json:"moneyNote,omitempty"`
	// Usage at "/" is every line, so it adds up to the nodes' capacity;
	// below "/", the scope's Deployments.
	Usage usageView `json:"usage"`
	// Cost is the scope's total: at "/", the total platform operating
	// cost, which the groups and lines add up to exactly.
	Cost   *moneyView      `json:"cost,omitempty"`
	Rates  *ratesView      `json:"rates,omitempty"`
	Groups []costGroupView `json:"groups"`
	// Lines, Categories and ElectricityEstimated are only at "/", and
	// ElectricityEstimated only when something was estimated.
	Lines                map[string]costLineView `json:"lines,omitempty"`
	Categories           []costCategoryView      `json:"categories,omitempty"`
	ElectricityEstimated *float64                `json:"electricityEstimated,omitempty"`
	// ElectricityEstimatedDays are the estimate's days, with partDays.
	ElectricityEstimatedDays []costDayView `json:"electricityEstimatedDays,omitempty"`
	// Forecast is only for this month so far, when asked for and priced.
	Forecast    *costForecastView     `json:"forecast,omitempty"`
	Days        []costDayView         `json:"days"`
	Coverage    coverageView          `json:"coverage"`
	Policy      policyView            `json:"policy"`
	StorageNote string                `json:"storageNote"`
	Labels      map[string]cost.Label `json:"labels"`
}

type costNodeMoney struct {
	Hardware           float64            `json:"hardware"`
	Other              float64            `json:"other"`
	Electricity        map[string]float64 `json:"electricity"`
	ComparisonEstimate float64            `json:"comparisonEstimate,omitempty"`
	Total              float64            `json:"total"`
	Observed           float64            `json:"observed"`
	Unobserved         float64            `json:"unobserved"`
	NoRunningNode      float64            `json:"noRunningNode,omitempty"`
}

type costNodeView struct {
	UID            string              `json:"uid"`
	Name           string              `json:"name"`
	Seen           bool                `json:"seen"`
	Running        bool                `json:"running"`
	FirstSeen      *time.Time          `json:"firstSeen,omitempty"`
	LastSeen       *time.Time          `json:"lastSeen,omitempty"`
	Capacity       unitView            `json:"capacity"`
	Allocatable    unitView            `json:"allocatable"`
	Overcommitment unitView            `json:"overcommitment"`
	CoveredHours   float64             `json:"coveredHours"`
	PricedHours    int                 `json:"pricedHours"`
	Lines          map[string]unitView `json:"lines"`
	Cost           *costNodeMoney      `json:"cost,omitempty"`
}

type costNodesAnswer struct {
	From        time.Time             `json:"from"`
	To          time.Time             `json:"to"`
	Currency    string                `json:"currency,omitempty"`
	MoneyNote   string                `json:"moneyNote,omitempty"`
	Nodes       []costNodeView        `json:"nodes"`
	StorageNote string                `json:"storageNote"`
	Labels      map[string]cost.Label `json:"labels"`
}

const (
	milliSecondsPerCoreHour = 1000 * 3600
	byteSecondsPerGiBHour   = float64(1<<30) * 3600
)

// units renders an amount in millionths as a number in the currency.
func units(m cost.Micro) float64 { return float64(m) / float64(cost.MicroPerUnit) }

// round6 keeps six decimals, so units render as plainly as amounts.
func round6(v float64) float64 { return math.Round(v*1e6) / 1e6 }

func unitsOf(q cost.Quantities) unitView {
	return unitView{
		CPUCoreHours:    round6(float64(q.CPUMilli) / milliSecondsPerCoreHour),
		MemoryGiBHours:  round6(float64(q.MemoryBytes) / byteSecondsPerGiBHour),
		StorageGiBHours: round6(float64(q.StorageBytes) / byteSecondsPerGiBHour),
	}
}

func usageOf(u analysis.Units) usageView {
	v := usageView{Requested: unitsOf(u.Requests)}
	if u.Shares.CPUMilli != u.Requests.CPUMilli || u.Shares.MemoryBytes != u.Requests.MemoryBytes {
		rec := unitsOf(cost.Quantities{CPUMilli: u.Shares.CPUMilli, MemoryBytes: u.Shares.MemoryBytes})
		v.Reconciled = &rec
	}
	v.Overcommitted = u.Overcommitted()
	if u.Measured {
		used, req := unitsOf(u.Used), unitsOf(u.UsedRequests)
		v.Used, v.RequestedInUse = &used, &req
		cpu, mem := u.UseAboveRequest()
		if cpu {
			v.UseAboveRequest = append(v.UseAboveRequest, "cpu")
		}
		if mem {
			v.UseAboveRequest = append(v.UseAboveRequest, "memory")
		}
	}
	return v
}

func moneyOf(m analysis.Money) *moneyView {
	v := &moneyView{Amount: units(m.Amount), CPU: units(m.CPU), Memory: units(m.Memory), Label: cost.LabelEntered, Partial: m.Unpriced}
	if m.Estimated {
		v.Label = cost.LabelEstimated
	}
	return v
}

var groupKinds = map[analysis.GroupBy]resource.Kind{
	analysis.ByDeployment: resource.KindDeployment, analysis.ByComponent: resource.KindComponent,
	analysis.ByApplication: resource.KindApplication, analysis.ByEnvironment: resource.KindEnvironment,
	analysis.ByProject: resource.KindProject,
}

func (h *costsHandler) render(ctx context.Context, vis *costVisibility, spec resource.InsightsSettingsSpec, res analysis.Result) (costAnswer, error) {
	money := moneyShown(res)
	w := spec.CPUWeight()
	out := costAnswer{
		Scope: vis.scope.String(), From: res.From, To: res.To, GroupBy: string(res.GroupBy), Currency: spec.Currency,
		Usage: usageOf(res.Units), Groups: []costGroupView{}, Days: []costDayView{},
		Policy:      policyView{Name: "cpuMemoryWeight", CPUWeightPercent: w, MemoryWeightPercent: 100 - w, Note: costPolicyNote},
		StorageNote: costStorageNote,
		Labels:      map[string]cost.Label{"usage": cost.LabelMeasured},
	}
	el := res.Coverage.Elapsed.Hours()
	out.Coverage = coverageView{Hours: round6(el), ObservedHours: round6(res.Coverage.Observed.Hours()), PricedHours: round6(res.Coverage.Priced.Hours())}
	if el > 0 {
		out.Coverage.PricedShare = round6(res.Coverage.Priced.Hours() / el)
	}
	if money {
		out.Cost = moneyOf(res.Money)
		out.Labels["cost"] = out.Cost.Label
		var dep analysis.Money
		var shares cost.Quantities
		for _, g := range res.Groups {
			dep.Add(g.Money)
			shares = shares.Add(g.Units.Shares)
		}
		if shares.CPUMilli > 0 || shares.MemoryBytes > 0 {
			r := &ratesView{}
			if shares.CPUMilli > 0 {
				r.CPUCoreHour = round6(units(dep.CPU) / (float64(shares.CPUMilli) / milliSecondsPerCoreHour))
			}
			if shares.MemoryBytes > 0 {
				r.MemoryGiBHour = round6(units(dep.Memory) / (float64(shares.MemoryBytes) / byteSecondsPerGiBHour))
			}
			out.Rates = r
		}
	} else {
		out.MoneyNote = moneyNote(res)
		out.Labels["cost"] = cost.LabelUnavailable
	}
	var keys []string
	for _, g := range res.Groups {
		if g.Key != "" && res.GroupBy != analysis.ByNode {
			keys = append(keys, g.Key)
		}
	}
	stored := map[string]bool{}
	if len(keys) > 0 {
		var err error
		if stored, err = h.existing(ctx, groupKinds[res.GroupBy], keys); err != nil {
			return out, err
		}
	}
	for _, g := range res.Groups {
		v, err := h.group(ctx, vis, res.GroupBy, g, stored)
		if err != nil {
			return out, err
		}
		if money {
			v.Cost = moneyOf(g.Money)
		}
		v.Days = daysOf(g.Days, money, true)
		out.Groups = append(out.Groups, v)
	}
	out.Days = append(out.Days, daysOf(res.Days, money, res.PartDays)...)
	if !res.Root {
		return out, nil
	}
	line := func(l analysis.Line, name string) costLineView {
		u := usageOf(l.Units)
		v := costLineView{Usage: &u, Days: daysOf(res.LineDays[name], money, true)}
		if money {
			v.Cost = moneyOf(l.Money)
		}
		return v
	}
	amount := func(m cost.Micro, name string) costLineView {
		if !money {
			return costLineView{}
		}
		return costLineView{Cost: &moneyView{Amount: units(m), Label: cost.LabelEntered}, Days: daysOf(res.LineDays[name], money, true)}
	}
	out.Lines = map[string]costLineView{
		analysis.LinePlatform:        line(res.Platform, analysis.LinePlatform),
		analysis.LineUnattributed:    line(res.Unattributed, analysis.LineUnattributed),
		analysis.LineIdle:            line(res.Idle, analysis.LineIdle),
		analysis.LineUnobservedHours: amount(res.Unobserved, analysis.LineUnobservedHours),
		analysis.LineShared:          amount(res.Shared, analysis.LineShared),
		analysis.LineNoRunningNode:   amount(res.NoRunningNode, analysis.LineNoRunningNode),
	}
	for _, c := range res.Categories {
		out.Categories = append(out.Categories, costCategoryView{Category: c.Category, Records: c.Records, NoneRecorded: c.Records == 0, Amount: units(c.Amount), Days: daysOf(c.Days, money, true)})
	}
	// Only an estimate that exists: with no watts or kWh price there is
	// nothing estimated, and a 0 would read as a real figure.
	if money && res.ElectricityEstimated > 0 {
		e := units(res.ElectricityEstimated)
		out.ElectricityEstimated = &e
		out.ElectricityEstimatedDays = daysOf(res.ElectricityEstimatedDays, money, true)
	}
	return out, nil
}

// daysOf renders days, with their CPU and memory parts when split is set.
func daysOf(days []analysis.Day, money, split bool) []costDayView {
	var out []costDayView
	for _, d := range days {
		v := costDayView{Day: d.Day.Format(resource.DateLayout), Usage: unitsOf(d.Units.Shares.Add(cost.Quantities{StorageBytes: d.Units.Requests.StorageBytes}))}
		if money {
			a := units(d.Amount)
			v.Amount = &a
			if split {
				v.CPU, v.Memory = units(d.CPU), units(d.Memory)
			}
		}
		out = append(out, v)
	}
	return out
}

// costVisibility decides which names and references a scoped reader is
// shown (criterion 29). A group's rows are the scope's own, but the
// resources it's placed under need not be: an Application's reader may
// not read its Project, or every Environment its Components run in.
type costVisibility struct {
	scope    resource.Scope
	readable map[resource.Scope]bool
	// hidden counts the groups whose own resource is hidden, for their
	// stand-in IDs.
	hidden int
}

// shown reports whether a resource of kind may be named. At "/" and at a
// Project every resource in the answer is beneath the scope. Below that,
// what is beneath the scope is shown, and anything else only where the
// caller may read it.
func (c *costVisibility) shown(ctx context.Context, kind resource.Kind, id string) (bool, error) {
	switch c.scope.Kind {
	case "", resource.KindProject:
		return true, nil
	case resource.KindApplication:
		// A Deployment is owned by its Environment, not its Component's
		// Application: it isn't beneath an Application.
		if kind == resource.KindComponent || (kind == resource.KindApplication && id == c.scope.ID) {
			return true, nil
		}
	case resource.KindEnvironment:
		if kind == resource.KindDeployment || (kind == resource.KindEnvironment && id == c.scope.ID) {
			return true, nil
		}
	}
	at := resource.Scope{Kind: kind, ID: id}
	if ok, hit := c.readable[at]; hit {
		return ok, nil
	}
	ok, err := mayRead(ctx, kind, id)
	if err != nil {
		return false, err
	}
	c.readable[at] = ok
	return ok, nil
}

// hiddenName stands in for a name the caller may not read.
const hiddenName = "(hidden)"

// group renders one group with its last names, marked deleted when its
// resource is gone (spec In 2). Names and references the caller may not
// read are left out.
func (h *costsHandler) group(ctx context.Context, vis *costVisibility, by analysis.GroupBy, g analysis.Group, stored map[string]bool) (costGroupView, error) {
	v := costGroupView{ID: g.Key, Kind: string(groupKinds[by]), Usage: usageOf(g.Units)}
	if by == analysis.ByNode {
		v.Kind, v.Name = "Node", g.NodeName
		if g.Key == store.CostNoNode {
			v.Name = "claims bound to no node"
		}
		return v, nil
	}
	// A group of a resource the caller may not read (an Application's
	// Project or Environments) keeps its costs but not its ID or name. A
	// Deployment's ID is shown, as on its delivery records: it places the
	// caller's own Component.
	if by != analysis.ByDeployment && g.Key != "" {
		ok, err := vis.shown(ctx, groupKinds[by], g.Key)
		if err != nil {
			return v, err
		}
		if !ok {
			vis.hidden++
			v.ID, v.Name = fmt.Sprintf("hidden-%d", vis.hidden), hiddenName
			return v, nil
		}
	}
	if g.Key != "" {
		v.Deleted = !stored[g.Key]
	}
	s := g.Last
	if s == nil {
		v.Name = "unknown (no attribution recorded)"
		return v, nil
	}
	ref := func(kind resource.Kind, id, name string) (*costRef, error) {
		ok, err := vis.shown(ctx, kind, id)
		if err != nil || !ok {
			return nil, err
		}
		return &costRef{id, name}, nil
	}
	var err error
	if by != analysis.ByProject {
		if v.Project, err = ref(resource.KindProject, s.ProjectID, s.ProjectName); err != nil {
			return v, err
		}
	}
	if by == analysis.ByDeployment || by == analysis.ByComponent {
		if v.Application, err = ref(resource.KindApplication, s.ApplicationID, s.ApplicationName); err != nil {
			return v, err
		}
	}
	if by == analysis.ByDeployment {
		if v.Environment, err = ref(resource.KindEnvironment, s.EnvironmentID, s.EnvironmentName); err != nil {
			return v, err
		}
	}
	name := func(kind resource.Kind, id, name string) (string, error) {
		ok, err := vis.shown(ctx, kind, id)
		if err != nil || !ok {
			return hiddenName, err
		}
		return name, nil
	}
	switch by {
	case analysis.ByDeployment:
		comp, err := name(resource.KindComponent, s.ComponentID, s.ComponentName)
		if err != nil {
			return v, err
		}
		env := "a hidden Environment"
		if v.Environment != nil {
			env = s.EnvironmentName
		}
		v.Name = comp + " in " + env
	case analysis.ByComponent:
		v.Name, err = name(resource.KindComponent, s.ComponentID, s.ComponentName)
	case analysis.ByApplication:
		v.Name, err = name(resource.KindApplication, s.ApplicationID, s.ApplicationName)
	case analysis.ByEnvironment:
		v.Name, err = name(resource.KindEnvironment, s.EnvironmentID, s.EnvironmentName)
	case analysis.ByProject:
		v.Name, err = name(resource.KindProject, s.ProjectID, s.ProjectName)
	}
	return v, err
}
