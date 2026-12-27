package api_test

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 030 T018: the cost analysis through the API (plan decisions 12, 18
// and 19).

// seedCosts applies one hour, 2026-03-01 00:00–01:00, on node A: a
// Deployment of projA, one of projB, the platform and idle.
func seedCosts(t *testing.T, w *authzWorld) {
	t.Helper()
	at := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	q := func(cpu, memGiB int64) cost.Quantities {
		return cost.Quantities{CPUMilli: cpu, MemoryBytes: memGiB << 30}
	}
	holder := func(dep, proj, projName string) store.CostHolder {
		return store.CostHolder{DeploymentID: dep, ComponentID: "c-" + dep, ComponentName: "web",
			ApplicationID: "a-" + dep, ApplicationName: "shop", EnvironmentID: w.id["prod"], EnvironmentName: "prod",
			ProjectID: proj, ProjectName: projName}
	}
	projB := holder("dep-b", w.id["projB"], "projB")
	projB.EnvironmentID = "env-b"
	s := store.CostSample{
		At: at.Add(time.Hour), From: at,
		Nodes: []store.CostNodeInterval{{
			CostNodeRef: store.CostNodeRef{UID: nodeA, Name: "n1"},
			Capacity:    q(4000, 8), Allocatable: q(3000, 7),
			Lines: []store.CostLine{
				{Holder: cost.HolderNonAllocatable, Shares: q(1000, 1)},
				{Holder: "dep-a", Requests: q(1000, 2), Shares: q(1000, 2)},
				{Holder: "dep-b", Requests: q(1000, 2), Shares: q(1000, 2)},
				{Holder: cost.HolderPlatform, Requests: q(500, 1), Shares: q(500, 1)},
				{Holder: cost.HolderIdle, Shares: q(500, 2)},
			},
		}},
		Seen:    []store.CostNodeRef{{UID: nodeA, Name: "n1"}},
		Holders: []store.CostHolder{holder("dep-a", w.id["projA"], "projA"), projB},
	}
	if _, err := sqlite.NewCosts(w.db).ApplySample(context.Background(), s); err != nil {
		t.Fatal(err)
	}
}

const costMarch = "from=2026-03-01&to=2026-03-01"

func costAnswer(t *testing.T, w *authzWorld, token, path string) map[string]any {
	t.Helper()
	got := w.do(token, http.MethodGet, path, nil)
	if got.Code != http.StatusOK {
		t.Fatalf("GET %s as %s: %d %s", path, token, got.Code, got.Body)
	}
	var m map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// Criterion 6: with no expenses, units only, saying why; storage's note
// and the allocation policy are on every answer; categories read "none
// recorded".
func TestCosts_UnitsOnlyWithoutExpenses(t *testing.T) {
	w := insightsWorld(t)
	seedCosts(t, w)
	m := costAnswer(t, w, "tok-reader", "/v1/costs?"+costMarch)
	if m["cost"] != nil || m["moneyNote"] == nil || m["labels"].(map[string]any)["cost"] != "unavailable" {
		t.Fatalf("no expenses: cost %v, note %v, labels %v", m["cost"], m["moneyNote"], m["labels"])
	}
	if m["storageNote"] == "" || m["policy"].(map[string]any)["cpuWeightPercent"].(float64) != 50 {
		t.Fatalf("notes: %v %v", m["storageNote"], m["policy"])
	}
	for _, c := range m["categories"].([]any) {
		if c.(map[string]any)["noneRecorded"] != true {
			t.Fatalf("category %v not 'none recorded'", c)
		}
	}
	groups := m["groups"].([]any)
	if len(groups) != 2 {
		t.Fatalf("groups = %v", groups)
	}
	// At "/", every line: non-allocatable, the Deployments, platform and
	// idle add up to the node's capacity (criterion 9).
	// Idle and non-allocatable request nothing: their reconciled shares
	// make up the rest.
	u := m["usage"].(map[string]any)
	if got := u["reconciled"].(map[string]any)["cpuCoreHours"]; got != 4.0 {
		t.Fatalf("reconciled core-hours = %v, want the node's 4", got)
	}
	if got := u["requested"].(map[string]any)["cpuCoreHours"]; got != 2.5 {
		t.Fatalf("requested core-hours = %v, want 2.5", got)
	}
	if u["overcommitted"] == true {
		t.Fatal("idle's shares read as overcommitment")
	}
}

// Criteria 5 and 17: at "/", the lines add up to the total; a Project
// reader gets their own Deployments' units, money and rates, and nothing
// of another Project's or of "/" (a 403, or absent).
func TestCosts_ProjectIsolation(t *testing.T) {
	w := insightsWorld(t)
	seedCosts(t, w)
	w.mkAs("tok-owner", "/v1/expenses", expense("laptop", resource.ExpenseSpec{
		Type: cost.KindAsset, Category: cost.CategoryComputeHardware, Amount: 744, LifetimeMonths: 1, From: "2026-03-01",
		NodeLinks: []resource.NodeLink{{NodeName: "n1", NodeUID: nodeA, From: "2026-03-01"}},
	}))
	w.mkAs("tok-owner", "/v1/expenses", expense("internet", resource.ExpenseSpec{
		Type: cost.KindRecurring, Category: cost.CategoryInternet, Amount: 744, From: "2026-03-01",
	}))

	root := costAnswer(t, w, "tok-reader", "/v1/costs?"+costMarch)
	if _, ok := root["electricityEstimated"]; ok {
		t.Errorf("electricityEstimated = %v with no watts or kWh price: want it left out", root["electricityEstimated"])
	}
	total := root["cost"].(map[string]any)["amount"].(float64)
	sum := 0.0
	for _, l := range root["lines"].(map[string]any) {
		if c, ok := l.(map[string]any)["cost"].(map[string]any); ok {
			sum += c["amount"].(float64)
		}
	}
	for _, g := range root["groups"].([]any) {
		sum += g.(map[string]any)["cost"].(map[string]any)["amount"].(float64)
	}
	// The day: 24 of hardware (1 observed, the rest unobserved or with no
	// running node) and 24 of internet on the shared line.
	if total != 48 || sum != total {
		t.Fatalf("total %v, lines and groups %v", total, sum)
	}

	// The Project reader: "/", the other Project, the nodes are refused.
	w.expect("tok-member", http.MethodGet, "/v1/costs?"+costMarch, nil, http.StatusForbidden)
	w.expect("tok-member", http.MethodGet, "/v1/costs?scope=Project/"+w.id["projB"]+"&"+costMarch, nil, http.StatusForbidden)
	w.expect("tok-member", http.MethodGet, "/v1/costs/nodes?"+costMarch, nil, http.StatusForbidden)
	w.expect("tok-member", http.MethodGet, "/v1/costs?scope=nonsense", nil, http.StatusForbidden)

	own := costAnswer(t, w, "tok-member", "/v1/costs?scope=Project/"+w.id["projA"]+"&"+costMarch)
	for _, k := range []string{"lines", "categories", "electricityEstimated"} {
		if _, ok := own[k]; ok {
			t.Errorf("a Project's answer has %q", k)
		}
	}
	groups := own["groups"].([]any)
	if len(groups) != 1 || groups[0].(map[string]any)["id"] != "dep-a" {
		t.Fatalf("groups = %v", groups)
	}
	g := groups[0].(map[string]any)
	// dep-a holds 1/4 of the node's CPU and of its memory: 0.25 of 1.
	if g["cost"].(map[string]any)["amount"] != 0.25 || own["cost"].(map[string]any)["amount"] != 0.25 {
		t.Fatalf("dep-a = %v, total %v", g["cost"], own["cost"])
	}
	if g["deleted"] != true {
		t.Errorf("a Deployment no longer stored isn't marked deleted: %v", g)
	}
	rates := own["rates"].(map[string]any)
	if rates["cpuCoreHour"] != 0.125 || rates["memoryGiBHour"] != 0.0625 {
		t.Fatalf("rates = %v", rates)
	}
	// An Environment of the Project is readable too.
	costAnswer(t, w, "tok-member", "/v1/costs?scope=Environment/"+w.id["prod"]+"&"+costMarch)
}

func TestCosts_BadQueries(t *testing.T) {
	w := insightsWorld(t)
	for _, q := range []string{
		"scope=Component/x", "scope=Project/", "groupBy=nodes", "from=March", "from=2026-03-02&to=2026-03-01",
		"from=2024-01-01&to=2026-01-01",
	} {
		w.expect("tok-owner", http.MethodGet, "/v1/costs?"+q, nil, http.StatusBadRequest)
	}
	w.expect("tok-member", http.MethodGet, "/v1/costs?scope=Project/"+w.id["projA"]+"&groupBy=node", nil, http.StatusBadRequest)
}

// The nodes route: capacity, the lines and the cost parts.
func TestCosts_Nodes(t *testing.T) {
	w := insightsWorld(t)
	seedCosts(t, w)
	w.mkAs("tok-owner", "/v1/expenses", expense("laptop", resource.ExpenseSpec{
		Type: cost.KindAsset, Category: cost.CategoryComputeHardware, Amount: 744, LifetimeMonths: 1, From: "2026-03-01",
		NodeLinks: []resource.NodeLink{{NodeName: "n1", NodeUID: nodeA, From: "2026-03-01"}},
	}))
	m := costAnswer(t, w, "tok-reader", "/v1/costs/nodes?"+costMarch)
	nodes := m["nodes"].([]any)
	if len(nodes) != 1 {
		t.Fatalf("nodes = %v", nodes)
	}
	n := nodes[0].(map[string]any)
	if n["capacity"].(map[string]any)["cpuCoreHours"] != 4.0 || n["coveredHours"] != 1.0 {
		t.Fatalf("node = %v", n)
	}
	c := n["cost"].(map[string]any)
	// The node was last seen at 01:00: that hour is unobserved, and the
	// rest of the day is hardware with no running node.
	if c["hardware"] != 24.0 || c["observed"] != 1.0 || c["unobserved"] != 1.0 || c["noRunningNode"] != 22.0 {
		t.Fatalf("cost = %v", c)
	}
}

// T021: below a Project, a group names only what the caller may read. An
// Application's reader sees its own Deployment's costs, but not the
// Project's name or the Environment it runs in; the Project's reader sees
// both.
func TestCosts_ApplicationReaderSeesOnlyReadableNames(t *testing.T) {
	w := insightsWorld(t)
	w.grant("tok-mixed", policy.ReaderRoleID, "app")
	w.grant("tok-nobody", policy.ReaderRoleID, "dev")
	at := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	q := cost.Quantities{CPUMilli: 1000, MemoryBytes: 1 << 30}
	s := store.CostSample{
		At: at.Add(time.Hour), From: at,
		Nodes: []store.CostNodeInterval{{
			CostNodeRef: store.CostNodeRef{UID: nodeA, Name: "n1"}, Capacity: q, Allocatable: q,
			Lines: []store.CostLine{{Holder: "dep-x", Requests: q, Shares: q}},
		}},
		Seen: []store.CostNodeRef{{UID: nodeA, Name: "n1"}},
		Holders: []store.CostHolder{{DeploymentID: "dep-x", ComponentID: w.id["web"], ComponentName: "web",
			ApplicationID: w.id["app"], ApplicationName: "app", EnvironmentID: w.id["dev"], EnvironmentName: "dev",
			ProjectID: w.id["projA"], ProjectName: "projA"}},
	}
	if _, err := sqlite.NewCosts(w.db).ApplySample(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	path := "/v1/costs?scope=Application/" + w.id["app"] + "&groupBy=deployment&" + costMarch
	group := func(token string) map[string]any {
		groups := costAnswer(t, w, token, path)["groups"].([]any)
		if len(groups) != 1 {
			t.Fatalf("%s: groups = %v", token, groups)
		}
		return groups[0].(map[string]any)
	}
	g := group("tok-mixed")
	if g["project"] != nil || g["environment"] != nil || g["application"] == nil || g["name"] != "web in a hidden Environment" {
		t.Errorf("the Application's reader: %v", g)
	}
	g = group("tok-member")
	if g["project"] == nil || g["environment"] == nil || g["name"] != "web in dev" {
		t.Errorf("the Project's reader: %v", g)
	}
	// Grouped by Project or Environment, the Application's reader gets
	// the costs under a stand-in ID, with no name.
	for _, by := range []string{"project", "environment"} {
		groups := costAnswer(t, w, "tok-mixed", "/v1/costs?scope=Application/"+w.id["app"]+"&groupBy="+by+"&"+costMarch)["groups"].([]any)
		if len(groups) != 1 {
			t.Fatalf("by %s: %v", by, groups)
		}
		g := groups[0].(map[string]any)
		if g["id"] != "hidden-1" || g["name"] != "(hidden)" || g["usage"] == nil {
			t.Errorf("by %s: %v", by, g)
		}
	}
	// An Environment's reader: the Deployment's Component and its
	// Application are hidden, the Environment isn't.
	g = costAnswer(t, w, "tok-nobody", "/v1/costs?scope=Environment/"+w.id["dev"]+"&groupBy=deployment&"+costMarch)["groups"].([]any)[0].(map[string]any)
	if g["application"] != nil || g["project"] != nil || g["environment"] == nil || g["name"] != "(hidden) in dev" {
		t.Errorf("the Environment's reader: %v", g)
	}
}

// T021: a Project's reader can't read another Project's Environment, and
// a period runs no further than today.
func TestCosts_ScopeAndPeriodEdges(t *testing.T) {
	w := insightsWorld(t)
	envB, err := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](w.db, resource.KindEnvironment).Create(context.Background(),
		resource.Environment{Metadata: resource.Metadata{Name: "envB", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: w.id["projB"]}}}})
	if err != nil {
		t.Fatal(err)
	}
	w.expect("tok-member", http.MethodGet, "/v1/costs?scope=Environment/"+envB.Metadata.ID+"&"+costMarch, nil, http.StatusForbidden)
	w.expect("tok-member", http.MethodGet, "/v1/costs?scope=Application/"+w.id["appB"]+"&"+costMarch, nil, http.StatusForbidden)
	w.expect("tok-owner", http.MethodGet, "/v1/costs?from=2999-01-01&to=2999-01-02", nil, http.StatusBadRequest)

	// Today alone: a period from midnight to the current hour, empty in
	// the first hour, never one that ends before it starts.
	today := time.Now().UTC().Format(resource.DateLayout)
	m := costAnswer(t, w, "tok-owner", "/v1/costs?from="+today+"&to="+today)
	from, err := time.Parse(time.RFC3339, m["from"].(string))
	if err != nil {
		t.Fatal(err)
	}
	to, err := time.Parse(time.RFC3339, m["to"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if to.Before(from) || from.Format(resource.DateLayout) != today {
		t.Errorf("today: from %v, to %v", m["from"], m["to"])
	}
	if len(m["groups"].([]any)) != 0 {
		t.Errorf("an unsampled today has groups: %v", m["groups"])
	}
}

// Spec 035 T013: one Component's costs in a scope, each part's days, and
// this month's expected end.
func TestCosts_ComponentPartDaysForecast(t *testing.T) {
	w := insightsWorld(t)
	w.grant("tok-nobody", policy.ReaderRoleID, "dev")
	seedCosts(t, w)
	w.mkAs("tok-owner", "/v1/expenses", expense("laptop", resource.ExpenseSpec{
		Type: cost.KindAsset, Category: cost.CategoryComputeHardware, Amount: 744, LifetimeMonths: 1, From: "2026-03-01",
		NodeLinks: []resource.NodeLink{{NodeName: "n1", NodeUID: nodeA, From: "2026-03-01"}},
	}))
	root := costAnswer(t, w, "tok-reader", "/v1/costs?partDays=true&"+costMarch)
	total := root["days"].([]any)[0].(map[string]any)["amount"].(float64)
	sum := 0.0
	add := func(parts []any) {
		for _, d := range parts {
			sum += d.(map[string]any)["amount"].(float64)
		}
	}
	for _, g := range root["groups"].([]any) {
		add(g.(map[string]any)["days"].([]any))
	}
	for _, l := range root["lines"].(map[string]any) {
		if d, ok := l.(map[string]any)["days"].([]any); ok {
			add(d)
		}
	}
	if total != 24 || sum != total {
		t.Errorf("the day is %v, its parts %v", total, sum)
	}
	if g := costAnswer(t, w, "tok-reader", "/v1/costs?"+costMarch)["groups"].([]any)[0].(map[string]any); g["days"] != nil || root["forecast"] != nil {
		t.Error("days or a forecast nobody asked for")
	}

	// Narrowed to a Component, even at "/": no lines, and only its groups.
	one := costAnswer(t, w, "tok-reader", "/v1/costs?component=c-dep-a&"+costMarch)
	if gs := one["groups"].([]any); one["lines"] != nil || one["groupBy"] != "deployment" || len(gs) != 1 || gs[0].(map[string]any)["id"] != "dep-a" {
		t.Errorf("one Component: %v", one)
	}
	// Another Project's Component is nothing here, not its costs.
	other := costAnswer(t, w, "tok-member", "/v1/costs?scope=Project/"+w.id["projA"]+"&component=c-dep-b&"+costMarch)
	if len(other["groups"].([]any)) != 0 || other["cost"].(map[string]any)["amount"] != 0.0 {
		t.Errorf("another Project's Component: %v", other)
	}
	// An Environment's reader may not ask about a Component they can't
	// read, whether or not it exists.
	for _, id := range []string{w.id["web"], "no-such"} {
		got := w.do("tok-nobody", http.MethodGet, "/v1/costs?scope=Environment/"+w.id["dev"]+"&component="+id+"&"+costMarch, nil)
		if got.Code != http.StatusBadRequest || !strings.Contains(got.Body.String(), "no Component with this ID here that you may read") {
			t.Errorf("component %s: %d %s", id, got.Code, got.Body)
		}
	}
	w.expect("tok-reader", http.MethodGet, "/v1/costs?component=c-dep-a&groupBy=node", nil, http.StatusBadRequest)
	w.expect("tok-reader", http.MethodGet, "/v1/costs?forecast=true&"+costMarch, nil, http.StatusBadRequest)

	// Nothing sampled this month: too little to say, never a guess. Its
	// first hour has no period yet, so no cost to forecast.
	now := time.Now().UTC()
	if cost.Hour(now).Equal(cost.MonthStart(now)) {
		t.Skip("the month's first hour")
	}
	w.mkAs("tok-owner", "/v1/expenses", expense("internet", resource.ExpenseSpec{
		Type: cost.KindRecurring, Category: cost.CategoryInternet, Amount: 30, From: "2026-03-01"}))
	fc, ok := costAnswer(t, w, "tok-reader", "/v1/costs?forecast=true")["forecast"].(map[string]any)
	until := cost.MonthStart(now).AddDate(0, 1, -1).Format(resource.DateLayout)
	if _, total := fc["total"]; !ok || total || fc["quality"] != "insufficient" || fc["until"] != until || fc["label"] != "unavailable" {
		t.Errorf("forecast with no samples = %v, want insufficient until %s", fc, until)
	}

	// Sampled for the last 30 hours: the parts add up to the total.
	hour := cost.Hour(now)
	at := hour.Add(-30 * time.Hour)
	q := cost.Quantities{CPUMilli: 1000, MemoryBytes: 1 << 30}
	for ; at.Before(hour); at = at.Add(time.Hour) {
		s := store.CostSample{At: at.Add(time.Hour), From: at,
			Nodes: []store.CostNodeInterval{{CostNodeRef: store.CostNodeRef{UID: "node-now", Name: "n2"}, Capacity: q, Allocatable: q,
				Lines: []store.CostLine{{Holder: cost.HolderPlatform, Requests: q, Shares: q}}}},
			Seen: []store.CostNodeRef{{UID: "node-now", Name: "n2"}}}
		if _, err := sqlite.NewCosts(w.db).ApplySample(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	w.mkAs("tok-owner", "/v1/expenses", expense("second", resource.ExpenseSpec{
		Type: cost.KindAsset, Category: cost.CategoryComputeHardware, Amount: 744, LifetimeMonths: 12, From: at.AddDate(0, 0, -3).Format(resource.DateLayout),
		NodeLinks: []resource.NodeLink{{NodeName: "n2", NodeUID: "node-now", From: at.AddDate(0, 0, -3).Format(resource.DateLayout)}}}))
	fc = costAnswer(t, w, "tok-reader", "/v1/costs?forecast=true")["forecast"].(map[string]any)
	total, _ = fc["total"].(float64)
	parts := 0.0
	for _, k := range []string{"observed", "estimatedGaps", "projected"} {
		v, _ := fc[k].(float64)
		parts += v
	}
	if total <= 0 || math.Abs(total-parts) > 1e-6 || fc["label"] != "estimated" {
		t.Errorf("forecast = %v, its parts %v", fc, parts)
	}
}
