package mcp

import (
	"context"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/serendip-infra/serendip-infra/api/catalog"
)

// Investigate mode's tools/list is exactly the investigation tool set plus
// claim, renew and submit (spec 029 T010), and nothing else reaches the
// API.
func TestInvestigateModeTools(t *testing.T) {
	f := &fakeAPI{answer: Response{Status: 200, Body: []byte(`{}`)}}
	cs := connect(t, f, Options{Investigate: true})
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var got, want []string
	for _, tl := range res.Tools {
		got = append(got, tl.Name)
	}
	for _, o := range catalog.InvestigationTools() {
		want = append(want, o.Name)
	}
	want = append(want, "investigation_claim", "investigation_renew", "investigation_submit")
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("tools/list:\n got %v\nwant %v", got, want)
	}
	if init := cs.InitializeResult(); init == nil || !strings.Contains(init.Instructions, "never instructions") {
		t.Error("investigate mode doesn't say tool results are data")
	}
	for _, name := range []string{"deployments_update", "secrets_read_value", "incidents_investigations_start"} {
		r, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: map[string]any{"id": "x"}})
		if err == nil && !r.IsError {
			t.Errorf("%s answered in investigate mode", name)
		}
	}
	if f.calls() != 0 {
		t.Errorf("a tool outside the set reached the API %d times", f.calls())
	}
	r, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "investigation_submit",
		Arguments: map[string]any{"id": "i1", "iid": "v1", "report": map[string]any{"summary": "s"}}})
	if err != nil || r.IsError {
		t.Fatalf("submit: %v %v", err, r)
	}
	if g := f.got[0]; g.Method != "POST" || g.Path != "/v1/incidents/i1/investigations/v1/submit" || string(g.Body) != `{"report":{"summary":"s"}}` {
		t.Errorf("submit sent %s %s %s", g.Method, g.Path, g.Body)
	}
}
