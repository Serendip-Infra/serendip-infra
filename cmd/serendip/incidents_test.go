package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 028 T009: the Incident commands send plan decision 12's requests,
// and take, resolve, close and reopen are the status route's short forms.
func TestIncidentsCommands(t *testing.T) {
	w := newWorld(t)
	u := w.api.URL + "/v1/incidents"
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"incidents", "list", "--status", "active", "--severity", "high"}, "GET " + u + "?severity=high&status=active"},
		{[]string{"incidents", "get", "i1"}, "GET " + u + "/i1"},
		{[]string{"incidents", "delete", "i1"}, "DELETE " + u + "/i1"},
		{[]string{"incidents", "take", "i1"}, "POST " + u + "/i1/status\n{\n  \"take\": true\n}"},
		{[]string{"incidents", "resolve", "i1", "--summary", "rolled back"},
			"POST " + u + "/i1/status\n{\n  \"resolution\": {\n    \"summary\": \"rolled back\"\n  },\n  \"status\": \"resolved\"\n}"},
		{[]string{"incidents", "resolve", "i1", "--summary", "rolled back", "--overrideReason", "alert lags"},
			"POST " + u + "/i1/status\n{\n  \"resolution\": {\n    \"overrideReason\": \"alert lags\",\n    \"summary\": \"rolled back\"\n  },\n  \"status\": \"resolved\"\n}"},
		{[]string{"incidents", "close", "i1", "--classification", "falsePositive", "--comment", "test traffic"},
			"POST " + u + "/i1/status\n{\n  \"classification\": \"falsePositive\",\n  \"classificationComment\": \"test traffic\",\n  \"status\": \"closed\"\n}"},
		{[]string{"incidents", "reopen", "i1"}, "POST " + u + "/i1/status\n{\n  \"status\": \"active\"\n}"},
		{[]string{"incidents", "status", "i1", "--owner", "person:ana"}, "POST " + u + "/i1/status\n{\n  \"owner\": \"person:ana\"\n}"},
		{[]string{"incidents", "alerts", "i1", "--add", "a1", "--add", "a2", "--remove", "a3"},
			"POST " + u + "/i1/alerts\n{\n  \"add\": [\n    \"a1\",\n    \"a2\"\n  ],\n  \"remove\": [\n    \"a3\"\n  ]\n}"},
		{[]string{"incidents", "timeline", "i1"}, "GET " + u + "/i1/timeline"},
		{[]string{"incidents", "comments", "list", "i1"}, "GET " + u + "/i1/comments"},
		{[]string{"incidents", "comments", "add", "i1", "--text", "looking"}, "POST " + u + "/i1/comments\n{\n  \"text\": \"looking\"\n}"},
		{[]string{"incidents", "comments", "edit", "i1", "c1", "--text", "fixed"}, "PUT " + u + "/i1/comments/c1\n{\n  \"text\": \"fixed\"\n}"},
		{[]string{"incidents", "comments", "delete", "i1", "c1"}, "DELETE " + u + "/i1/comments/c1"},
	} {
		r := w.cli(ops, "", append([]string{"--dry-run"}, tt.args...)...)
		if r.code != exitOK || strings.TrimSpace(r.stdout) != tt.want {
			t.Errorf("%v: %d %q, want %q (%s)", tt.args, r.code, r.stdout, tt.want, r.stderr)
		}
	}
	// A required flag is a usage error before anything is sent.
	if r := w.cli(ops, "", "incidents", "resolve", "i1"); r.code == exitOK || !strings.Contains(r.stderr, "summary") {
		t.Errorf("resolve without --summary: %d %q", r.code, r.stderr)
	}
	if r := w.cli(ops, "", "incidents", "close", "i1", "--classification", "maybe"); r.code == exitOK {
		t.Errorf("close with an unknown classification: %d %q", r.code, r.stderr)
	}

	// Live: create, take, comment, resolve, close, reopen.
	ctx := context.Background()
	env, err := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](w.db, resource.KindEnvironment).Get(ctx, w.envID)
	if err != nil {
		t.Fatal(err)
	}
	doc := filepath.Join(t.TempDir(), "incident.json")
	if err := os.WriteFile(doc, []byte(`{"metadata": {"ownerRefs": [{"kind": "Project", "id": "`+env.Metadata.OwnerRefs[0].ID+`"}]},
		"spec": {"title": "Checkout slow", "severity": "medium"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	r := w.cli(ops, "", "incidents", "create", "--json", "--file", doc)
	if r.code != exitOK {
		t.Fatalf("create: %d %q %s", r.code, r.stdout, r.stderr)
	}
	var inc resource.Incident
	if err := json.Unmarshal([]byte(r.stdout), &inc); err != nil {
		t.Fatalf("create --json: %v %q", err, r.stdout)
	}
	id := inc.Metadata.ID
	if !strings.HasPrefix(inc.Metadata.Name, "INC-") || inc.Spec.Status != resource.IncidentNew {
		t.Fatalf("created: %+v", inc)
	}
	step := func(want resource.IncidentState, args ...string) resource.Incident {
		t.Helper()
		r := w.cli(ops, "", append([]string{"incidents"}, append(args, "--json")...)...)
		if r.code != exitOK {
			t.Fatalf("%v: %d %q %s", args, r.code, r.stdout, r.stderr)
		}
		var got resource.Incident
		if err := json.Unmarshal([]byte(r.stdout), &got); err != nil || got.Spec.Status != want {
			t.Fatalf("%v: %v %q, want %s", args, err, r.stdout, want)
		}
		return got
	}
	if got := step(resource.IncidentActive, "take", id); got.Spec.Owner != "ops" {
		t.Errorf("take: owner %q, want ops", got.Spec.Owner)
	}
	if r := w.cli(ops, "", "incidents", "comments", "add", id, "--text", "rolling back"); r.code != exitOK {
		t.Fatalf("comment: %d %s", r.code, r.stderr)
	}
	if r := w.cli(ops, "", "incidents", "comments", "list", id); r.code != exitOK || !strings.Contains(r.stdout, "ops: rolling back") {
		t.Errorf("comments list: %d %q %s", r.code, r.stdout, r.stderr)
	}
	if r := w.cli(ops, "", "incidents", "list"); r.code != exitOK || !strings.Contains(r.stdout, inc.Metadata.Name+" Checkout slow") ||
		!strings.Contains(r.stdout, "active (medium)") {
		t.Errorf("list: %d %q %s", r.code, r.stdout, r.stderr)
	}
	// A comment's text can't move the terminal's cursor.
	w.cli(ops, "", "incidents", "comments", "add", id, "--text", "evil\x1b[2Jtext")
	if r := w.cli(ops, "", "incidents", "comments", "list", id); strings.Contains(r.stdout, "\x1b") {
		t.Errorf("comments list printed a control character: %q", r.stdout)
	}
	if got := step(resource.IncidentResolved, "resolve", id, "--summary", "rolled back"); got.Spec.Resolution == nil || got.Spec.Resolution.Summary != "rolled back" {
		t.Errorf("resolve: %+v", got.Spec.Resolution)
	}
	if got := step(resource.IncidentClosed, "close", id, "--classification", "truePositive", "--comment", "a bad release"); got.Spec.ClassificationComment != "a bad release" {
		t.Errorf("close: %+v", got.Spec)
	}
	step(resource.IncidentActive, "reopen", id)

	// A refusal names its field, with the validation exit code.
	if r := w.cli(ops, "", "incidents", "close", id, "--classification", "truePositive"); r.code != exitError || !strings.Contains(r.stderr, "resolve it first") {
		t.Errorf("close from active: %d %q", r.code, r.stderr)
	}
	if r := w.cli(ops, "", "incidents", "timeline", id); r.code != exitOK {
		t.Errorf("timeline: %d %s", r.code, r.stderr)
	}
	if r := w.cli(ops, "", "incidents", "resolve", "--help"); r.code != exitOK ||
		!strings.Contains(r.stdout, "POST /v1/incidents/{id}/status") || !strings.Contains(r.stdout, "--overrideReason") {
		t.Errorf("help: %d %q", r.code, r.stdout)
	}
}
