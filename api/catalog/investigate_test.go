package catalog

import "testing"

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
