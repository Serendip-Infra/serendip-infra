package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/api/catalog"
)

// The key is printed on a line of its own, with what to do next; an answer
// without one is printed as it is (spec 032 T008).
func TestPrintBackupKey(t *testing.T) {
	var out bytes.Buffer
	printBackupKey([]byte(`{"vault":{"metadata":{"id":"v1","name":"nas"}},"key":"ABCD-EFGH"}`), &out)
	for _, want := range []string{"vault nas", "\n  ABCD-EFGH\n", "outside this cluster", "confirm-key v1 --lastCharacters"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	// The command it suggests is one the CLI takes.
	op, ok := catalog.Lookup("backupvaults_confirm_key")
	if !ok || !slices.ContainsFunc(op.Params, func(p catalog.Param) bool { return strings.Contains(out.String(), "--"+p.Name+" ") }) {
		t.Errorf("the suggested flag isn't the command's:\n%s", out.String())
	}
	out.Reset()
	printBackupKey([]byte(`{"title":"odd"}`), &out)
	if !strings.Contains(out.String(), `"odd"`) {
		t.Errorf("output = %s", out.String())
	}
}
