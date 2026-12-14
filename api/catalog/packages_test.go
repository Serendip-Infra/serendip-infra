package catalog

import "testing"

// The --rotation flags edit the settings in effect (what packages get
// read), and only the settings are sent.
func TestPackageSettingsEdit(t *testing.T) {
	view := func() map[string]any {
		return map[string]any{"provider": "secretfiles", "capability": "secretfiles", "users": []any{},
			"settings": map[string]any{"rotation": map[string]any{"enabled": true, "pollInterval": "2m"}}}
	}
	op := mustLookup(t, "packages_update")
	for _, tt := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"the interval", map[string]any{"rotation-poll-interval": "5m"}, `{"settings":{"rotation":{"enabled":true,"pollInterval":"5m"}}}`},
		{"off", map[string]any{"rotation": false}, `{"settings":{"rotation":{"enabled":false,"pollInterval":"2m"}}}`},
		// Without flags a --file document is sent as given; the server
		// refuses what isn't settings.
		{"no flags", map[string]any{}, `{"capability":"secretfiles","provider":"secretfiles","settings":{"rotation":{"enabled":true,"pollInterval":"2m"}},"users":[]}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			args := map[string]any{"name": "secretfiles", "resource": view()}
			for k, v := range tt.args {
				args[k] = v
			}
			req, err := op.Request(args)
			if err != nil || string(req.Body) != tt.want || req.Path != "/v1/packages/secretfiles" || req.Method != "PUT" {
				t.Errorf("%s %s %s, %v; want body %s", req.Method, req.Path, req.Body, err, tt.want)
			}
		})
	}
	// A document with no settings yet gets them.
	req, err := op.Request(map[string]any{"name": "secretfiles", "resource": map[string]any{}, "rotation": true})
	if err != nil || string(req.Body) != `{"settings":{"rotation":{"enabled":true}}}` {
		t.Errorf("from an empty document: %s %v", req.Body, err)
	}
	// It isn't an assistant's tool.
	if _, ok := Lookup("packages_update"); !ok || op.MCP {
		t.Error("packages_update is on MCP")
	}
}
