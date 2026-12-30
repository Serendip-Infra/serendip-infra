package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/cost"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Spec 030 T008: the insights settings, expenses and budgets through the
// API (plan decisions 11a and 18).

const (
	nodeA = "0190d1c0-aaaa-7000-8000-00000000000a"
	nodeB = "0190d1c0-bbbb-7000-8000-00000000000b"
)

func insightsWorld(t *testing.T) *authzWorld {
	t.Helper()
	return newAuthzWorld(t, func(w *authzWorld) {
		w.grant("tok-owner", policy.OwnerRoleID, "/")
		w.grant("tok-admin", policy.ContributorRoleID, "/")
		w.grant("tok-reader", policy.ReaderRoleID, "/")
		w.grant("tok-contrib", policy.ContributorRoleID, "projA")
		w.grant("tok-member", policy.ReaderRoleID, "projA")
	})
}

func expense(name string, spec resource.ExpenseSpec) map[string]any {
	return map[string]any{"metadata": map[string]any{"name": name}, "spec": spec}
}

func bill(cat cost.Category, from, until string, links ...resource.NodeLink) resource.ExpenseSpec {
	return resource.ExpenseSpec{Type: cost.KindBill, Category: cat, Amount: 40, From: from, Until: until, NodeLinks: links}
}

func budget(name, project string, channels ...string) map[string]any {
	meta := map[string]any{"name": name}
	if project != "" {
		meta["ownerRefs"] = []resource.OwnerRef{{Kind: resource.KindProject, ID: project}}
	}
	return map[string]any{"metadata": meta, "spec": resource.BudgetSpec{
		Amount: 100, Thresholds: []resource.BudgetThreshold{{Percent: 80, Type: resource.ThresholdActual}}, ChannelIDs: channels,
	}}
}

func settingsBody(currency string) map[string]any {
	return map[string]any{"spec": map[string]any{"currency": currency, "kWhPrice": 0.2}}
}

// Criterion 34: the currency changes freely with nothing entered in it,
// and is refused (409, saying why) while any Expense or Budget exists.
func TestInsights_CurrencyIsFixedOnceUsed(t *testing.T) {
	w := insightsWorld(t)

	var s resource.InsightsSettings
	got := w.do("tok-reader", http.MethodGet, "/v1/insights/settings", nil)
	if got.Code != http.StatusOK {
		t.Fatalf("GET settings: %d %s", got.Code, got.Body)
	}
	_ = json.Unmarshal(got.Body.Bytes(), &s)
	if s.Metadata.ID != "" || !reflect.DeepEqual(s.Spec, resource.DefaultInsightsSettingsSpec()) {
		t.Fatalf("default settings: %+v", s)
	}
	w.expect("tok-owner", http.MethodPut, "/v1/insights/settings", settingsBody("EUR"), http.StatusCreated)
	w.expect("tok-owner", http.MethodPut, "/v1/insights/settings", settingsBody("USD"), http.StatusOK)

	ex := w.mkAs("tok-owner", "/v1/expenses", expense("laptop", resource.ExpenseSpec{
		Type: cost.KindAsset, Category: cost.CategoryComputeHardware, Amount: 600, LifetimeMonths: 36, From: "2026-03-01",
	}))
	refused := w.do("tok-owner", http.MethodPut, "/v1/insights/settings", settingsBody("LKR"))
	if refused.Code != http.StatusConflict || !strings.Contains(refused.Body.String(), "doesn't convert") ||
		!strings.Contains(refused.Body.String(), "1 expense(s)") {
		t.Fatalf("change with an Expense: %d %s, want 409 saying why", refused.Code, refused.Body)
	}
	// The same currency, with other fields changed, is no change of it.
	w.expect("tok-owner", http.MethodPut, "/v1/insights/settings", map[string]any{"spec": map[string]any{"currency": "USD", "kWhPrice": 0.3}}, http.StatusOK)
	// Clearing it is a change too.
	w.expect("tok-owner", http.MethodPut, "/v1/insights/settings", map[string]any{"spec": map[string]any{}}, http.StatusConflict)

	w.expect("tok-owner", http.MethodDelete, "/v1/expenses/"+ex, nil, http.StatusNoContent)
	w.expect("tok-owner", http.MethodPut, "/v1/insights/settings", settingsBody("LKR"), http.StatusOK)

	// A Project's budget fixes it as well.
	w.mkAs("tok-contrib", "/v1/budgets", budget("team", w.id["projA"]))
	w.expect("tok-owner", http.MethodPut, "/v1/insights/settings", settingsBody("EUR"), http.StatusConflict)

	_ = json.Unmarshal(w.do("tok-reader", http.MethodGet, "/v1/insights/settings", nil).Body.Bytes(), &s)
	if s.Spec.Currency != "LKR" {
		t.Errorf("currency = %q, want LKR kept", s.Spec.Currency)
	}
}

// Setting a currency for the first time only names the one the amounts
// were entered in, so it's allowed with expenses already there.
func TestInsights_FirstCurrencyWithExpenses(t *testing.T) {
	w := insightsWorld(t)
	w.mkAs("tok-owner", "/v1/expenses", expense("isp", resource.ExpenseSpec{
		Type: cost.KindRecurring, Category: cost.CategoryInternet, Amount: 20, From: "2026-03-01",
	}))
	w.expect("tok-owner", http.MethodPut, "/v1/insights/settings", settingsBody("EUR"), http.StatusCreated)
	w.expect("tok-owner", http.MethodPut, "/v1/insights/settings", settingsBody("USD"), http.StatusConflict)
}

// Criterion 18: only an Owner at "/" writes the settings and expenses; a
// Contributor, even at "/", gets 403; an expense delete goes through an
// Approval. Reads need read at "/".
func TestInsights_ExpenseWritesAreOwnerOnly(t *testing.T) {
	w := insightsWorld(t)
	isp := expense("isp", resource.ExpenseSpec{Type: cost.KindRecurring, Category: cost.CategoryInternet, Amount: 20, From: "2026-03-01"})

	for _, tok := range []string{"tok-admin", "tok-contrib", "tok-reader", "tok-nobody"} {
		w.expect(tok, http.MethodPut, "/v1/insights/settings", settingsBody("EUR"), http.StatusForbidden)
		w.expect(tok, http.MethodPost, "/v1/expenses", isp, http.StatusForbidden)
	}
	id := w.mkAs("tok-owner", "/v1/expenses", isp)
	path := "/v1/expenses/" + id
	var cur map[string]any
	_ = json.Unmarshal(w.do("tok-owner", http.MethodGet, path, nil).Body.Bytes(), &cur)
	for _, tok := range []string{"tok-admin", "tok-contrib"} {
		w.expect(tok, http.MethodPut, path, cur, http.StatusForbidden)
		w.expect(tok, http.MethodDelete, path, nil, http.StatusForbidden)
	}
	// An owner in the body doesn't move the decision off "/" (and is
	// refused: an expense is owned by nothing).
	owned := expense("owned", resource.ExpenseSpec{Type: cost.KindOneOff, Category: cost.CategoryMaintenance, Amount: 90, From: "2026-03-10"})
	owned["metadata"].(map[string]any)["ownerRefs"] = []resource.OwnerRef{{Kind: resource.KindProject, ID: w.id["projA"]}}
	w.expect("tok-contrib", http.MethodPost, "/v1/expenses", owned, http.StatusForbidden)
	w.expect("tok-owner", http.MethodPost, "/v1/expenses", owned, http.StatusBadRequest)

	// Reads: read at "/" only. A Project's people don't see expenses.
	w.expect("tok-reader", http.MethodGet, path, nil, http.StatusOK)
	w.expect("tok-reader", http.MethodGet, "/v1/insights/settings", nil, http.StatusOK)
	w.expect("tok-contrib", http.MethodGet, path, nil, http.StatusForbidden)
	w.expect("tok-member", http.MethodGet, "/v1/insights/settings", nil, http.StatusForbidden)
	if got := w.names("tok-contrib", "/v1/expenses"); len(got) != 0 {
		t.Errorf("a Project Contributor lists expenses %v, want none", got)
	}
	if got := w.names("tok-reader", "/v1/expenses"); len(got) != 1 {
		t.Errorf("a Reader at / lists %v, want the one expense", got)
	}

	got := w.do("tok-owner", http.MethodDelete, path, nil)
	if got.Code != http.StatusNoContent {
		t.Fatalf("DELETE %s: %d %s", path, got.Code, got.Body)
	}
	list := approvalsOf(t, w, resource.Scope{Kind: resource.KindExpense, ID: id})
	if len(list) != 1 || list[0].Status.Phase != resource.ApprovalExecuted || got.Header().Get("Serendip-Approval-Id") != list[0].Metadata.ID {
		t.Errorf("expense delete: approvals %+v, want one Executed, named in the answer", list)
	}
}

// Budgets: a Project's Contributor writes its Project's budgets, not the
// platform's, and names only channels it may read.
func TestInsights_BudgetWrites(t *testing.T) {
	w := insightsWorld(t)
	chA := w.mkAs("key-ci", "/v1/notificationchannels", webhookChannel("a", w.id["projA"], false, nil))
	chB := w.mkAs("key-ci", "/v1/notificationchannels", webhookChannel("b", w.id["projB"], false, nil))

	w.expect("tok-member", http.MethodPost, "/v1/budgets", budget("r", w.id["projA"]), http.StatusForbidden)
	w.expect("tok-contrib", http.MethodPost, "/v1/budgets", budget("p", ""), http.StatusForbidden)
	w.expect("tok-contrib", http.MethodPost, "/v1/budgets", budget("b", w.id["projB"]), http.StatusForbidden)
	w.expect("tok-contrib", http.MethodPost, "/v1/budgets", budget("x", w.id["projA"], chB), http.StatusForbidden)
	id := w.mkAs("tok-contrib", "/v1/budgets", budget("a", w.id["projA"], chA))
	w.mkAs("tok-owner", "/v1/budgets", budget("platform", ""))

	// The status is the server's.
	var b map[string]any
	_ = json.Unmarshal(w.do("tok-contrib", http.MethodGet, "/v1/budgets/"+id, nil).Body.Bytes(), &b)
	b["status"] = map[string]any{"month": "2026-03", "spend": 99, "notified": []any{map[string]any{"month": "2026-03", "threshold": map[string]any{"percent": 80, "type": "actual"}}}}
	got := w.do("tok-contrib", http.MethodPut, "/v1/budgets/"+id, b)
	if got.Code != http.StatusOK || strings.Contains(got.Body.String(), "2026-03") {
		t.Errorf("PUT with a status: %d %s, want 200 with the server's status", got.Code, got.Body)
	}
	// A channel in use by a budget can't be deleted.
	w.expect("key-ci", http.MethodDelete, "/v1/notificationchannels/"+chA, nil, http.StatusConflict)
	if got := w.names("tok-member", "/v1/budgets"); len(got) != 1 || got[0] != "a" {
		t.Errorf("a Project Reader lists budgets %v, want only its Project's", got)
	}
}

// Criterion 2: a bill overlapping another bill of the same category on
// the same node (or both shared) is 409; other categories, other nodes,
// adjacent periods and the bill itself on update aren't.
func TestInsights_OverlappingBills(t *testing.T) {
	w := insightsWorld(t)
	link := func(node, from, until string) resource.NodeLink {
		name := "node-a"
		if node == nodeB {
			name = "node-b"
		}
		return resource.NodeLink{NodeName: name, NodeUID: node, From: from, Until: until}
	}
	march := w.mkAs("tok-owner", "/v1/expenses", expense("march", bill(cost.CategoryElectricity, "2026-03-01", "2026-03-31")))
	w.mkAs("tok-owner", "/v1/expenses", expense("a-march", bill(cost.CategoryElectricity, "2026-03-01", "2026-03-31", link(nodeA, "2026-03-01", "2026-03-15"), link(nodeB, "2026-03-15", ""))))

	tests := []struct {
		name string
		spec resource.ExpenseSpec
		want int
	}{
		{"shared, overlapping", bill(cost.CategoryElectricity, "2026-03-15", "2026-04-14"), http.StatusConflict},
		{"shared, the last day only", bill(cost.CategoryElectricity, "2026-03-31", "2026-04-30"), http.StatusConflict},
		{"shared, adjacent", bill(cost.CategoryElectricity, "2026-04-01", "2026-04-30"), http.StatusCreated},
		{"another category", bill(cost.CategoryInternet, "2026-03-01", "2026-03-31"), http.StatusCreated},
		{"node B while the other bill was A's", bill(cost.CategoryElectricity, "2026-03-01", "2026-03-10", link(nodeB, "2026-03-01", "")), http.StatusCreated},
		{"node B after the relink", bill(cost.CategoryElectricity, "2026-03-20", "2026-03-25", link(nodeB, "2026-03-20", "")), http.StatusConflict},
		{"node A before the relink", bill(cost.CategoryElectricity, "2026-03-14", "2026-03-14", link(nodeA, "2026-03-01", "")), http.StatusConflict},
		{"node A after the relink", bill(cost.CategoryElectricity, "2026-03-15", "2026-03-31", link(nodeA, "2026-03-15", "")), http.StatusCreated},
		{"a recurring expense isn't a bill", resource.ExpenseSpec{Type: cost.KindRecurring, Category: cost.CategoryElectricity, Amount: 5, From: "2026-03-01"}, http.StatusCreated},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w.t = t
			got := w.do("tok-owner", http.MethodPost, "/v1/expenses", expense("e"+string(rune('a'+i)), tt.spec))
			if got.Code != tt.want {
				t.Fatalf("%d %s, want %d", got.Code, got.Body, tt.want)
			}
			if tt.want == http.StatusConflict && !strings.Contains(got.Body.String(), "overlap") {
				t.Errorf("409 without the reason: %s", got.Body)
			}
		})
	}
	w.t = t

	// The bill itself on update isn't an overlap; moving it onto
	// another's period is.
	var cur map[string]any
	_ = json.Unmarshal(w.do("tok-owner", http.MethodGet, "/v1/expenses/"+march, nil).Body.Bytes(), &cur)
	spec := cur["spec"].(map[string]any)
	spec["description"] = "March, corrected"
	w.expect("tok-owner", http.MethodPut, "/v1/expenses/"+march, cur, http.StatusOK)
	_ = json.Unmarshal(w.do("tok-owner", http.MethodGet, "/v1/expenses/"+march, nil).Body.Bytes(), &cur)
	cur["spec"].(map[string]any)["until"] = "2026-04-02"
	w.expect("tok-owner", http.MethodPut, "/v1/expenses/"+march, cur, http.StatusConflict)
}

// Criterion 35, through the API: a period already in effect keeps its
// node; changing it is a validation error.
func TestInsights_LinkHistoryKept(t *testing.T) {
	w := insightsWorld(t)
	id := w.mkAs("tok-owner", "/v1/expenses", expense("laptop", resource.ExpenseSpec{
		Type: cost.KindAsset, Category: cost.CategoryComputeHardware, Amount: 600, LifetimeMonths: 36, From: "2026-03-01",
		NodeLinks: []resource.NodeLink{{NodeName: "node-a", NodeUID: nodeA, From: "2026-03-01"}},
	}))
	var cur map[string]any
	_ = json.Unmarshal(w.do("tok-owner", http.MethodGet, "/v1/expenses/"+id, nil).Body.Bytes(), &cur)
	cur["spec"].(map[string]any)["nodeLinks"] = []resource.NodeLink{{NodeName: "node-b", NodeUID: nodeB, From: "2026-03-01"}}
	got := w.do("tok-owner", http.MethodPut, "/v1/expenses/"+id, cur)
	if got.Code != http.StatusBadRequest || !strings.Contains(got.Body.String(), "nodeLinks") {
		t.Errorf("rewriting a past link: %d %s, want 400 on nodeLinks", got.Code, got.Body)
	}
	// A stale version is 409 before the links are judged.
	cur["metadata"].(map[string]any)["resourceVersion"] = 99
	w.expect("tok-owner", http.MethodPut, "/v1/expenses/"+id, cur, http.StatusConflict)
}

// Criterion 32: each write's audit row names who, what and the interface.
func TestInsights_WritesAreAudited(t *testing.T) {
	w := insightsWorld(t)
	w.expect("tok-owner", http.MethodPut, "/v1/insights/settings", settingsBody("EUR"), http.StatusCreated)
	ex := w.mkAs("tok-owner", "/v1/expenses", expense("isp", resource.ExpenseSpec{Type: cost.KindRecurring, Category: cost.CategoryInternet, Amount: 20, From: "2026-03-01"}))
	bu := w.mkAs("tok-contrib", "/v1/budgets", budget("team", w.id["projA"]))
	w.expect("tok-owner", http.MethodDelete, "/v1/expenses/"+ex, nil, http.StatusNoContent)
	// Through the CLI, declared.
	b, _ := json.Marshal(settingsBody("EUR"))
	req := httptest.NewRequest(http.MethodPut, "/v1/insights/settings", bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer tok-owner")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Serendip-Client", "cli")
	cli := httptest.NewRecorder()
	w.h.ServeHTTP(cli, req)
	if cli.Code != http.StatusOK {
		t.Fatalf("PUT as the CLI: %d %s", cli.Code, cli.Body)
	}

	type row struct{ actor, iface, kind, id, after string }
	rows, err := w.db.QueryContext(context.Background(),
		`SELECT actor, interface, kind, resource_id, COALESCE(after, '') FROM audit_log WHERE kind IN (?, ?, ?) ORDER BY rowid`,
		string(resource.KindInsightsSettings), string(resource.KindExpense), string(resource.KindBudget))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.actor, &r.iface, &r.kind, &r.id, &r.after); err != nil {
			t.Fatal(err)
		}
		got = append(got, r)
	}
	want := []struct {
		kind  resource.Kind
		id    string
		actor string
		iface string
		after bool
	}{
		{resource.KindInsightsSettings, "", "owner", api.InterfaceName, true},
		{resource.KindExpense, ex, "owner", api.InterfaceName, true},
		{resource.KindBudget, bu, "contrib", api.InterfaceName, true},
		{resource.KindExpense, ex, "owner", api.InterfaceName, false},
		{resource.KindInsightsSettings, "", "owner", "cli (declared)", true},
	}
	if len(got) != len(want) {
		t.Fatalf("audit rows %+v, want %d", got, len(want))
	}
	for i, wt := range want {
		g := got[i]
		if g.kind != string(wt.kind) || (wt.id != "" && g.id != wt.id) || !strings.Contains(g.actor, wt.actor) ||
			g.iface != wt.iface || (g.after != "") != wt.after {
			t.Errorf("audit row %d = %+v, want %+v", i, g, wt)
		}
	}
}

// The currency check and the write hold one lock with every Expense
// create (plan decision 11a): a currency change racing an Expense create
// either lands first (200, the create after it) or is refused (409),
// never committed after the Expense.
func TestInsights_CurrencyRacesAnExpense(t *testing.T) {
	for round := range 8 {
		w := insightsWorld(t)
		w.expect("tok-owner", http.MethodPut, "/v1/insights/settings", settingsBody("EUR"), http.StatusCreated)
		var put, post int
		done := make(chan struct{})
		go func() {
			defer close(done)
			put = w.do("tok-owner", http.MethodPut, "/v1/insights/settings", settingsBody("USD")).Code
		}()
		post = w.do("tok-owner", http.MethodPost, "/v1/expenses", expense("isp", resource.ExpenseSpec{
			Type: cost.KindRecurring, Category: cost.CategoryInternet, Amount: 20, From: "2026-03-01"})).Code
		<-done
		if post != http.StatusCreated || (put != http.StatusOK && put != http.StatusConflict) {
			t.Fatalf("round %d: PUT %d, POST %d", round, put, post)
		}
		// The order the writes committed in, from the audit log.
		rows, err := w.db.QueryContext(context.Background(),
			`SELECT kind FROM audit_log WHERE kind IN (?, ?) ORDER BY rowid`, string(resource.KindInsightsSettings), string(resource.KindExpense))
		if err != nil {
			t.Fatal(err)
		}
		var order []string
		for rows.Next() {
			var k string
			_ = rows.Scan(&k)
			order = append(order, k)
		}
		rows.Close()
		want := []string{string(resource.KindInsightsSettings), string(resource.KindExpense)}
		if put == http.StatusOK {
			want = []string{string(resource.KindInsightsSettings), string(resource.KindInsightsSettings), string(resource.KindExpense)}
		}
		if !slices.Equal(order, want) {
			t.Fatalf("round %d: PUT %d, writes committed in order %v, want %v", round, put, order, want)
		}
	}
}
