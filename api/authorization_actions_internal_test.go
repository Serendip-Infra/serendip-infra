package api

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

// Every action core/policy names is one the list offers, so an action a
// handler checks itself can't be missing from it.
func TestActionsListed(t *testing.T) {
	listed := map[string]bool{}
	for _, a := range knownActions() {
		listed[a.Name] = true
	}
	f, err := parser.ParseFile(token.NewFileSet(), "../core/policy/builtins.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	ast.Inspect(f, func(node ast.Node) bool {
		v, ok := node.(*ast.ValueSpec)
		if !ok || len(v.Values) != len(v.Names) {
			return true
		}
		for i, name := range v.Names {
			lit, ok := v.Values[i].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING || !strings.HasPrefix(name.Name, "Action") {
				continue
			}
			action, err := strconv.Unquote(lit.Value)
			if err != nil {
				t.Fatal(err)
			}
			// Named only to keep them from Contributor: nothing asks for them.
			if strings.Contains(action, "*") || name.Name == "ActionTopologyPlansWrite" || name.Name == "ActionTopologyPlansDelete" {
				continue
			}
			n++
			if !listed[action] {
				t.Errorf("%s (%s) isn't in GET /v1/authorization/actions: add it to handlerActions", name.Name, action)
			}
		}
		return true
	})
	if n < 50 {
		t.Fatalf("only %d actions found in core/policy/builtins.go", n)
	}
	for _, want := range []actionView{{"serendip/components/write", false}, {"serendip/secrets/value/read", true}} {
		found := false
		for _, a := range knownActions() {
			found = found || a == want
		}
		if !found {
			t.Errorf("%+v isn't listed", want)
		}
	}
}
