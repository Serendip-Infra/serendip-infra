package main

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/api/catalog"
)

// The kit alone goes to stdout, as the server wrote it, so a redirect saves
// exactly what a restore reads; what to do next goes to stderr, without the
// check code (spec 038 T010).
func TestPrintRecoveryKit(t *testing.T) {
	kit := "# Serendip recovery kit\nvault: nas\nsecret-key: s3cr\x1bet\r\ncheck: ABCD-EFGH\n"
	var out, errOut bytes.Buffer
	printSuccess(mustOp(t, "platformbackup_create_kit"), response{Status: 201, Header: map[string][]string{},
		Body: []byte(`{"policy":{"metadata":{"id":"p1"}},"kit":` + quoteJSON(kit) + `}`)}, globals{}, &out, &errOut)
	if want := "# Serendip recovery kit\nvault: nas\nsecret-key: s3cret\ncheck: ABCD-EFGH\n"; out.String() != want {
		t.Errorf("stdout = %q, want %q", out.String(), want)
	}
	if strings.Contains(errOut.String(), "ABCD-EFGH") {
		t.Errorf("stderr repeats the check code:\n%s", errOut.String())
	}
	for _, want := range []string{"shown only now", "offline", "kit confirm --lastCharacters "} {
		if !strings.Contains(errOut.String(), want) {
			t.Errorf("stderr lacks %q:\n%s", want, errOut.String())
		}
	}
	// The command it suggests is one the CLI takes.
	op := mustOp(t, "platformbackup_confirm_kit")
	if !slices.ContainsFunc(op.Params, func(p catalog.Param) bool { return strings.Contains(errOut.String(), "--"+p.Name+" ") }) {
		t.Errorf("the suggested flag isn't the command's:\n%s", errOut.String())
	}
	// --json prints the answer as it is.
	out.Reset()
	printSuccess(mustOp(t, "platformbackup_create_kit"), response{Status: 201, Header: map[string][]string{},
		Body: []byte(`{"kit":"x"}`)}, globals{json: true}, &out, &errOut)
	if !strings.Contains(out.String(), `"kit": "x"`) {
		t.Errorf("--json output = %s", out.String())
	}
	// An answer without a kit is printed as it is.
	out.Reset()
	printRecoveryKit([]byte(`{"title":"odd"}`), &out, &errOut)
	if !strings.Contains(out.String(), `"odd"`) {
		t.Errorf("output = %s", out.String())
	}
}

func quoteJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestPlatformBackupStatus(t *testing.T) {
	for _, c := range []struct {
		name, item, want string
	}{
		{"good and scheduled", `{"spec":{"scheduled":true},"status":{"phase":"Succeeded",
			"parts":[{"part":"secrets","sizeBytes":1048576},{"part":"host","sizeBytes":1048576}],
			"stop":{"since":"2026-12-21T03:00:00Z","startedAgainAt":"2026-12-21T03:00:14.6Z"}}}`,
			"Succeeded, 2.0 MiB, stopped 15s, scheduled"},
		{"failed", `{"status":{"phase":"Failed","conditions":[{"type":"Ready","status":"False","message":"the vault\nrefused"}]}}`,
			"Failed, the vault refused"},
		{"copying", `{"status":{"phase":"Copying","stop":{"since":"2026-12-21T03:00:00Z"}}}`, "Copying, services stopped"},
		{"new", `{}`, "Queued"},
	} {
		var item map[string]any
		if err := json.Unmarshal([]byte(c.item), &item); err != nil {
			t.Fatal(err)
		}
		if got := platformBackupStatus(item); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
