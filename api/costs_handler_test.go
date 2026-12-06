package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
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
