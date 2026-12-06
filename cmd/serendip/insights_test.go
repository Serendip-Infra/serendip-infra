package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 030 T020: every cost and delivery read and write works through the
// CLI, under the commands plan decision 20 names.
func TestInsightsCommands(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	if _, err := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](w.db, resource.KindRoleAssignment).Create(ctx,
		resource.RoleAssignment{Metadata: resource.Metadata{Name: "ops-owner"}, Spec: resource.RoleAssignmentSpec{
			Principal: resource.PrincipalRef{Type: resource.PrincipalAPIKey, ID: "ops"}, RoleDefinitionID: policy.OwnerRoleID, Scope: resource.RootScope,
		}}); err != nil {
		t.Fatal(err)
	}
	file := func(name, body string) string {
		p := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	run := func(args ...string) string {
		t.Helper()
		r := w.cli(ops, "", args...)
		if r.code != exitOK {
			t.Fatalf("serendip %s: %d %s %s", strings.Join(args, " "), r.code, r.stdout, r.stderr)
		}
		return r.stdout
	}
	// edit reads a resource, changes its spec's amount and writes it to a
	// file for update: an update sends the version it read.
	edit := func(name string, get []string, amount float64) string {
		t.Helper()
		var doc map[string]any
		if err := json.Unmarshal([]byte(run(append(get, "--json")...)), &doc); err != nil {
			t.Fatal(err)
		}
		delete(doc, "status")
		doc["spec"].(map[string]any)["amount"] = amount
		b, _ := json.Marshal(doc)
		return file(name, string(b))
	}
	id := func(out string) string {
		t.Helper()
		var doc struct {
			Metadata struct{ ID string } `json:"metadata"`
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil || doc.Metadata.ID == "" {
			t.Fatalf("no ID in %s (%v)", out, err)
		}
		return doc.Metadata.ID
	}

	run("cost", "settings", "set", "--file", file("s.json", `{"spec":{"currency":"EUR","kWhPrice":0.2}}`))
	if out := run("cost", "settings", "get"); !strings.Contains(out, `"EUR"`) {
		t.Errorf("settings get: %s", out)
	}

	exp := id(run("cost", "expense", "create", "--json", "--file", file("e.json",
		`{"metadata":{"name":"laptop"},"spec":{"type":"asset","category":"computeHardware","amount":600,"lifetimeMonths":36,"from":"2026-01-01"}}`)))
	if out := run("cost", "expense", "list"); !strings.Contains(out, exp) {
		t.Errorf("expense list lacks %s: %s", exp, out)
	}
	if out := run("cost", "expense", "get", exp); !strings.Contains(out, `"laptop"`) {
		t.Errorf("expense get: %s", out)
	}
	run("cost", "expense", "update", exp, "--file", edit("e2.json", []string{"cost", "expense", "get", exp}, 700))
	if out := run("cost", "expense", "get", exp); !strings.Contains(out, `700`) {
		t.Errorf("expense after update: %s", out)
	}

	bud := id(run("budget", "create", "--json", "--file", file("b.json",
		`{"metadata":{"name":"monthly"},"spec":{"amount":100,"thresholds":[{"percent":80,"type":"actual"}]}}`)))
	if out := run("budget", "list"); !strings.Contains(out, bud) {
		t.Errorf("budget list lacks %s: %s", bud, out)
	}
	run("budget", "update", bud, "--file", edit("b2.json", []string{"budget", "get", bud}, 150))
	if out := run("budget", "get", bud); !strings.Contains(out, `150`) {
		t.Errorf("budget after update: %s", out)
	}

	if out := run("cost", "show", "--from", "2026-12-01", "--to", "2026-12-02"); !strings.Contains(out, `"policy"`) {
		t.Errorf("cost show: %s", out)
	}
	if out := run("cost", "nodes", "--from", "2026-12-01", "--to", "2026-12-02"); !strings.Contains(out, "{") {
		t.Errorf("cost nodes: %s", out)
	}
	if out := run("deliveries", "--application", w.appID); !strings.Contains(out, `"limitations"`) {
		t.Errorf("deliveries: %s", out)
	}
	if out := run("insights", "delivery", "--application", w.appID); !strings.Contains(out, `"limitations"`) {
		t.Errorf("insights delivery: %s", out)
	}

	run("budget", "delete", bud)
	run("cost", "expense", "delete", exp)
	for _, group := range [][]string{{"cost", "expense"}, {"budget"}} {
		if out := run(append(group, "list")...); strings.Contains(out, exp) || strings.Contains(out, bud) {
			t.Errorf("%v list after delete: %s", group, out)
		}
	}
	// The old groups are gone.
	if r := w.cli(ops, "", "expenses", "list"); r.code == exitOK {
		t.Errorf("serendip expenses list still works: %s", r.stdout)
	}
}

// Spec 030 T020: the four reads are MCP tools, answered through the API
// as the person; expenses and budgets aren't written from MCP.
func TestInsightsMCPTools(t *testing.T) {
	w := newWorld(t)
	w.signIn(t)
	r, got := w.session(t, nil, nil,
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{`+meta+`}}`,
		call(2, "cost_analysis", `{"from":"2026-12-01","to":"2026-12-02"}`),
		call(3, "cost_nodes", `{"from":"2026-12-01","to":"2026-12-02"}`),
		call(4, "delivery_records", fmt.Sprintf(`{"application":%q}`, w.appID)),
		call(5, "delivery_insights", fmt.Sprintf(`{"application":%q}`, w.appID)),
	)
	if r.code != exitOK || len(got) != 5 {
		t.Fatalf("serendip mcp: %d %v %s", r.code, got, r.stderr)
	}
	listed := map[string]bool{}
	for _, tl := range got[1]["result"].(map[string]any)["tools"].([]any) {
		listed[tl.(map[string]any)["name"].(string)] = true
	}
	for _, name := range []string{"cost_analysis", "cost_nodes", "delivery_records", "delivery_insights", "insights_settings_get"} {
		if !listed[name] {
			t.Errorf("tool %s isn't listed", name)
		}
	}
	for _, name := range []string{"expenses_create", "budgets_create", "insights_settings_update"} {
		if listed[name] {
			t.Errorf("tool %s is listed: MCP reads cost, it doesn't write it", name)
		}
	}
	for i, want := range map[int]string{2: `"policy"`, 3: "{", 4: `"limitations"`, 5: `"limitations"`} {
		if text, isErr := toolText(t, got[i]); isErr || !strings.Contains(text, want) {
			t.Errorf("call %d: %v %q", i, isErr, text)
		}
	}
}
