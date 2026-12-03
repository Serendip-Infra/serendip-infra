package catalog

import (
	"strings"
	"testing"
)

// Every investigation tool is a read: a GET, marked read-only, and never a
// Secret's value (plan decision 11's parity test).
func TestInvestigationToolsAreReads(t *testing.T) {
	ops := InvestigationTools()
	if len(ops) != len(investigationTools) {
		t.Fatalf("got %d tools, want %d", len(ops), len(investigationTools))
	}
	for _, o := range ops {
		if o.Method != "GET" || !o.Hints.ReadOnly || o.SecretValue {
			t.Errorf("%s: %s, readOnly %t, secretValue %t; an investigation tool must be a read", o.Name, o.Method, o.Hints.ReadOnly, o.SecretValue)
		}
	}
}

// The run tools are the excluded run routes claim, renew and submit, kept
// off the CLI and plain MCP, with names no operation has; a claim always
// asks as the plugin.
func TestRunTools(t *testing.T) {
	ex := Excluded()
	want := map[string]bool{"investigation_claim": true, "investigation_renew": true, "investigation_submit": true}
	for _, o := range RunTools() {
		if !want[o.Name] {
			t.Errorf("unexpected run tool %s", o.Name)
		}
		delete(want, o.Name)
		if _, dup := Lookup(o.Name); dup {
			t.Errorf("%s is also an operation", o.Name)
		}
		e, ok := ex[o.Method+" "+o.Path]
		if !ok || e.CLI == "" || e.MCP == "" {
			t.Errorf("%s %s must be excluded from the CLI and plain MCP, got %+v", o.Method, o.Path, e)
		}
		if !o.MCP || o.CLI != nil {
			t.Errorf("%s: an MCP tool only", o.Name)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing run tools %v", want)
	}
	claim := RunTools()[0]
	r, err := claim.Request(map[string]any{"id": "i1", "iid": "v1", "name": "laptop"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Path != "/v1/incidents/i1/investigations/v1/claim" || string(r.Body) != `{"name":"laptop","runnerType":"plugin"}` {
		t.Errorf("claim request %s %s", r.Path, r.Body)
	}
	if _, err := RunTools()[2].Request(map[string]any{"id": "i1", "iid": "v1"}); err == nil {
		t.Error("submit without a report was accepted")
	}
}

// The cluster reads are in the tool set, and they're the only tools whose
// route reads a Deployment's live runtime, events or instances' logs
// (plan decision 18): every other tool reads Serendip's records or stored
// telemetry.
func TestClusterReads(t *testing.T) {
	inSet := map[string]Operation{}
	for _, o := range InvestigationTools() {
		inSet[o.Name] = o
	}
	cluster := map[string]bool{}
	for _, n := range ClusterReads() {
		if _, ok := inSet[n]; !ok {
			t.Errorf("cluster read %s isn't in the investigation tool set", n)
		}
		cluster[n] = true
	}
	live := func(path string) bool {
		return strings.HasSuffix(path, "/runtime") || strings.HasSuffix(path, "/events") || strings.HasSuffix(path, "/logs")
	}
	for n, o := range inSet {
		if live(o.Path) != cluster[n] {
			t.Errorf("%s (%s): cluster read %v, but its path says %v", n, o.Path, cluster[n], live(o.Path))
		}
	}
}
