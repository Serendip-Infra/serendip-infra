package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The storage lists say what a person looks for first: whether an app's
// volume is in use and backed up, and whether a backup's files agree (spec
// 032 T012).
func TestDescribeStorage(t *testing.T) {
	const bound = `"conditions":[{"type":"BackedUp","status":"False","reason":"BackupOverdue"},{"type":"Bound","status":"True","reason":"Bound"}]`
	for _, tc := range []struct{ name, item, want string }{
		{"in use, never backed up", `{"metadata":{"kind":"Volume"},"spec":{"component":"c"},"status":{"attachedTo":"d",` + bound + `}}`, "Bound=True, in use, never backed up"},
		{"unattached, backed up", `{"metadata":{"kind":"Volume"},"spec":{"component":"c"},"status":{"lastBackup":"2026-12-19T01:00:00.1234567Z",` + bound + `}}`, "Bound=True, unattached, last backup 2026-12-19T01:00:00Z"},
		{"not bound", `{"metadata":{"kind":"Volume"},"spec":{"component":"c"},"status":{"attachedTo":"d","conditions":[{"type":"Bound","status":"False","reason":"WaitingForFirstUse"}]}}`, "Bound=False (WaitingForFirstUse), in use, never backed up"},
		{"not an app's", `{"metadata":{"kind":"Volume"},"spec":{"sizeBytes":1},"status":{` + bound + `}}`, "Bound=True"},
		{"no status yet", `{"metadata":{"kind":"Volume"}}`, ""},
		{"consistent", `{"metadata":{"kind":"RecoveryPoint"},"status":{"phase":"Succeeded","sizeBytes":1572864,"consistent":true}}`, "Succeeded, 1.5 MiB, consistent"},
		{"live", `{"metadata":{"kind":"RecoveryPoint"},"status":{"phase":"Succeeded","sizeBytes":1048576,"consistent":false}}`, "Succeeded, 1.0 MiB, may be inconsistent"},
		{"small", `{"metadata":{"kind":"RecoveryPoint"},"status":{"phase":"Succeeded","sizeBytes":29,"consistent":true}}`, "Succeeded, 29 bytes, consistent"},
		{"a policy that's off", `{"metadata":{"kind":"BackupPolicy"},"status":{"conditions":[{"type":"Ready","status":"False","reason":"Off"}]}}`, "Ready=False (Off)"},
		{"failed", `{"metadata":{"kind":"RecoveryPoint"},"status":{"phase":"Failed","consistent":false}}`, "Failed"},
	} {
		var out bytes.Buffer
		printHuman([]byte("["+tc.item+"]"), &out)
		row := strings.TrimSpace(strings.SplitN(out.String(), "\n", 2)[1])
		if row != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, row, tc.want)
		}
	}
}

// A backup's delete that waits for a person is asked for with --reason,
// and without it the CLI says how (it isn't one of the generic kinds).
func TestBackupDeleteFilesTheRequest(t *testing.T) {
	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "DELETE" {
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"type":"`+needsApproval+`","title":"approval required"}`)
			return
		}
		b, _ := io.ReadAll(r.Body)
		asked = r.Method + " " + r.URL.Path + " " + string(b)
		w.WriteHeader(http.StatusCreated)
		io.WriteString(w, `{"metadata":{"id":"a1"},"status":{"phase":"Pending"}}`)
	}))
	defer srv.Close()
	env := map[string]string{"SERENDIP_SERVER": srv.URL, "SERENDIP_API_KEY": "k", "SERENDIP_CONFIG_DIR": t.TempDir()}
	cli := func(args ...string) (int, string) {
		var out, errOut bytes.Buffer
		code := run(context.Background(), args, func(k string) string { return env[k] }, strings.NewReader(""), &out, &errOut)
		return code, errOut.String()
	}
	if code, said := cli("backup", "delete", "r1"); code != exitNeedsApproval || asked != "" || !strings.Contains(said, "approvals request --kind RecoveryPoint --id r1") {
		t.Errorf("without a reason: %d %q, asked %q", code, said, asked)
	}
	if code, said := cli("backup", "delete", "r1", "--reason", "not needed"); code != exitNeedsApproval || !strings.Contains(said, "filed (Pending)") ||
		!strings.HasPrefix(asked, "POST /v1/approvals ") || !strings.Contains(asked, `"RecoveryPoint"`) {
		t.Errorf("with a reason: %d %q, asked %q", code, said, asked)
	}
}
