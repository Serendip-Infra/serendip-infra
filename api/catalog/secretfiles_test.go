package catalog

import (
	"maps"
	"strings"
	"testing"
)

func TestSecretFileEdits(t *testing.T) {
	doc := func() map[string]any {
		return map[string]any{"metadata": map[string]any{"name": "web"},
			"spec": map[string]any{"image": "nginx", "secretFiles": map[string]any{"files": []any{
				map[string]any{"name": "a.conf", "secret": "s1", "key": "a"},
			}}}}
	}
	for _, tt := range []struct {
		name string
		args map[string]any
		want string // the request body
		err  string
	}{
		{name: "add", args: map[string]any{"secret-file": []any{"b.pem=s2:k:with:colons"}},
			want: `{"metadata":{"name":"web"},"spec":{"image":"nginx","secretFiles":{"files":[{"key":"a","name":"a.conf","secret":"s1"},{"key":"k:with:colons","name":"b.pem","secret":"s2"}]}}}`},
		{name: "replace in place", args: map[string]any{"secret-file": []any{"a.conf=s3:x"}},
			want: `{"metadata":{"name":"web"},"spec":{"image":"nginx","secretFiles":{"files":[{"key":"x","name":"a.conf","secret":"s3"}]}}}`},
		{name: "path", args: map[string]any{"secret-files-path": "/srv/secrets"},
			want: `{"metadata":{"name":"web"},"spec":{"image":"nginx","secretFiles":{"files":[{"key":"a","name":"a.conf","secret":"s1"}],"mountPath":"/srv/secrets"}}}`},
		{name: "remove the last drops the object", args: map[string]any{"remove-secret-file": []any{"a.conf"}},
			want: `{"metadata":{"name":"web"},"spec":{"image":"nginx"}}`},
		{name: "remove missing", args: map[string]any{"remove-secret-file": []any{"z"}}, err: "no such secret file"},
		{name: "set and remove one name", args: map[string]any{"secret-file": []any{"a.conf=s1:a"}, "remove-secret-file": []any{"a.conf"}}, err: "also given"},
		{name: "set twice", args: map[string]any{"secret-file": []any{"c=s1:a", "c=s1:b"}}, err: "given twice"},
		{name: "no key", args: map[string]any{"secret-file": []any{"c=s1"}}, err: "NAME=SECRET_ID:KEY"},
		{name: "with secret-env", args: map[string]any{"secret-env": []any{"A=s1:a"}, "remove-secret-file": []any{"a.conf"}},
			want: `{"metadata":{"name":"web"},"spec":{"image":"nginx","secretEnv":[{"env":"A","key":"a","secret":"s1"}]}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			args := map[string]any{"id": "c1", "resource": doc()}
			maps.Copy(args, tt.args)
			req, err := mustLookup(t, "components_update").Request(args)
			if tt.err != "" {
				if err == nil || !strings.Contains(err.Error(), tt.err) {
					t.Fatalf("err %v, want %q", err, tt.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if string(req.Body) != tt.want {
				t.Errorf("body %s\nwant %s", req.Body, tt.want)
			}
		})
	}
}

func TestDeploymentSecretFilesAndIdentity(t *testing.T) {
	op := mustLookup(t, "deployments_create")
	req, err := op.Request(map[string]any{
		"resource":    map[string]any{"spec": map[string]any{"component": "c1"}},
		"secret-file": []any{"db.conf=s1:password"},
		"identity":    "system-assigned",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"spec":{"component":"c1","identity":{"type":"SystemAssigned"},"overrides":{"secretFiles":{"files":[{"key":"password","name":"db.conf","secret":"s1"}]}}}}`
	if string(req.Body) != want {
		t.Errorf("body %s\nwant %s", req.Body, want)
	}
	req, err = mustLookup(t, "deployments_update").Request(map[string]any{"id": "d1",
		"resource": map[string]any{"spec": map[string]any{"identity": map[string]any{"type": "SystemAssigned"}}}, "identity": "none"})
	if err != nil || string(req.Body) != `{"spec":{"identity":{"type":"None"}}}` {
		t.Errorf("identity none: %s %v", req.Body, err)
	}
	if _, err := op.Request(map[string]any{"resource": map[string]any{}, "identity": "user-assigned"}); err == nil {
		t.Error("an unknown identity passed")
	}
	// A Component has no identity of its own.
	if _, ok := mustLookup(t, "components_update").InputSchema()["properties"].(map[string]any)["identity"]; ok {
		t.Error("components_update takes --identity")
	}
}

func TestSecretFileFlagsAreCLIOnly(t *testing.T) {
	for _, name := range []string{"components_create", "components_update", "deployments_create", "deployments_update"} {
		props := mustLookup(t, name).ForMCP().InputSchema()["properties"].(map[string]any)
		for _, flag := range []string{"secret-file", "remove-secret-file", "secret-files-path", "identity"} {
			if _, ok := props[flag]; ok {
				t.Errorf("%s: the MCP tool takes %s", name, flag)
			}
		}
	}
}

func TestWorkloadAuditFlag(t *testing.T) {
	req, err := mustLookup(t, "secrets_settings_update").Request(map[string]any{"resource": map[string]any{}, "workload-audit": true})
	if err != nil || string(req.Body) != `{"spec":{"workloadAudit":true}}` {
		t.Errorf("workload-audit: %s %v", req.Body, err)
	}
	if !strings.Contains(strings.Join(principalTypes, ","), "workload") {
		t.Error("the principal types leave out workload")
	}
}
