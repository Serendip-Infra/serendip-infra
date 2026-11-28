package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/core/template"
)

// Spec 027 T008: the template commands send the routes' requests, list
// the built-ins, preview and create from one, and print every problem with
// a request one per line.
func TestTemplatesCommands(t *testing.T) {
	w := newWorld(t)
	ws := template.WebServerID
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"templates", "list"}, "GET " + w.api.URL + "/v1/templates"},
		{[]string{"templates", "get", ws}, "GET " + w.api.URL + "/v1/templates/" + ws},
		{[]string{"template-versions", "list", ws}, "GET " + w.api.URL + "/v1/templates/" + ws + "/versions"},
		{[]string{"template-versions", "get", ws, "1.0"}, "GET " + w.api.URL + "/v1/templates/" + ws + "/versions/1.0"},
		{[]string{"templates", "preview", ws, "--project", "p1", "--applicationName", "site", "--parameters", "image=nginx"},
			"POST " + w.api.URL + "/v1/templates/" + ws + "/preview\n{\n  \"applicationName\": \"site\",\n  \"parameters\": {\n    \"image\": \"nginx\"\n  },\n  \"project\": \"p1\"\n}"},
		{[]string{"templates", "create-from", ws, "--application", "a1", "--version", "1.0", "--prefix", "shop-", "--environment", "e1"},
			"POST " + w.api.URL + "/v1/templates/" + ws + "/create\n{\n  \"application\": \"a1\",\n  \"environment\": \"e1\",\n  \"prefix\": \"shop-\",\n  \"version\": \"1.0\"\n}"},
	} {
		r := w.cli(ops, "", append([]string{"--dry-run"}, tt.args...)...)
		if r.code != exitOK || strings.TrimSpace(r.stdout) != tt.want {
			t.Errorf("%v: %d %q, want %q (%s)", tt.args, r.code, r.stdout, tt.want, r.stderr)
		}
	}

	// The built-ins are listed to anyone signed in, first.
	r := w.cli(ops, "", "templates", "list")
	if r.code != exitOK {
		t.Fatalf("list: %d %s", r.code, r.stderr)
	}
	for _, name := range []string{"web-server", "service-from-source", "web-and-api"} {
		if !strings.Contains(r.stdout, name) {
			t.Errorf("list is missing %s: %q", name, r.stdout)
		}
	}

	ctx := context.Background()
	env, err := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](w.db, resource.KindEnvironment).Get(ctx, w.envID)
	if err != nil {
		t.Fatal(err)
	}
	projID := env.Metadata.OwnerRefs[0].ID
	params := filepath.Join(t.TempDir(), "params.json")
	if err := os.WriteFile(params, []byte(`{"image": "nginx:1.27", "port": 8080}`), 0o600); err != nil {
		t.Fatal(err)
	}
	use := []string{ws, "--project", projID, "--applicationName", "site", "--parameters", "@" + params}

	// A preview writes nothing.
	r = w.cli(ops, "", append([]string{"templates", "preview"}, use...)...)
	if r.code != exitOK || !strings.Contains(r.stdout, "new:Component/web") || !strings.Contains(r.stdout, "nginx:1.27") {
		t.Fatalf("preview: %d %q %s", r.code, r.stdout, r.stderr)
	}
	apps := sqlite.NewStore[resource.ApplicationSpec, resource.ApplicationStatus](w.db, resource.KindApplication)
	if list, _ := apps.List(ctx, store.ListOptions{}); len(list) != 1 {
		t.Errorf("a preview wrote: %d Applications", len(list))
	}

	// Every problem at once, one per line, with the validation exit code.
	r = w.cli(ops, "", "templates", "create-from", ws, "--project", projID, "--parameters", `{"port": "eighty", "imag": "x"}`)
	if r.code != exitError {
		t.Errorf("bad request: %d %q", r.code, r.stderr)
	}
	if lines := strings.Split(strings.TrimSpace(r.stderr), "\n"); len(lines) < 3 || !strings.HasPrefix(lines[1], "  ") {
		t.Errorf("problems not listed one per line: %q", r.stderr)
	}

	// Create, then the Component carries where it came from.
	r = w.cli(ops, "", append([]string{"templates", "create-from", "--json"}, use...)...)
	if r.code != exitOK {
		t.Fatalf("create-from: %d %q %s", r.code, r.stdout, r.stderr)
	}
	var made map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &made); err != nil {
		t.Fatalf("create-from --json: %v %q", err, r.stdout)
	}
	comps, err := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](w.db, resource.KindComponent).List(ctx, store.ListOptions{})
	if err != nil || len(comps) != 1 {
		t.Fatalf("components: %v %v", comps, err)
	}
	c := comps[0]
	if c.Metadata.Name != "web" || c.Spec.Image != "nginx:1.27" || c.Spec.CreatedFrom == nil || c.Spec.CreatedFrom.Template != ws {
		t.Errorf("component: %+v", c)
	}
	for _, s := range w.sent() {
		if !strings.HasSuffix(s, " cli") {
			t.Errorf("request %q didn't declare the CLI", s)
		}
	}
	if r := w.cli(ops, "", "templates", "create-from", "--help"); r.code != exitOK ||
		!strings.Contains(r.stdout, "POST /v1/templates/{id}/create") || !strings.Contains(r.stdout, "--applicationName") || !strings.Contains(r.stdout, "--parameters JSON|@file|-") {
		t.Errorf("help: %d %q", r.code, r.stdout)
	}
}
