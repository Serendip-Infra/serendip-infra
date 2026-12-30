package catalog

import (
	"strings"
	"testing"
)

func TestNewPersonBody(t *testing.T) {
	op := mustLookup(t, "people_add")
	base := map[string]any{"username": "ann", "email": "ann@example.com"}
	for _, tt := range []struct {
		name string
		more map[string]any
		want string // the body, or what the error says after "!"
	}{
		{"alone", nil, `{"email":"ann@example.com","username":"ann"}`},
		{"a role at the root, twice said", map[string]any{"role": []any{"r1", "r2@/"}},
			`{"email":"ann@example.com","roles":[{"roleDefinitionId":"r1","scope":{}},{"roleDefinitionId":"r2","scope":{}}],"username":"ann"}`},
		{"a role lower down, and groups", map[string]any{"role": []any{"r1@Project/p1"}, "group": []any{"g1", "g2"}},
			`{"email":"ann@example.com","groups":["g1","g2"],"roles":[{"roleDefinitionId":"r1","scope":{"id":"p1","kind":"Project"}}],"username":"ann"}`},
		{"an empty scope isn't the root", map[string]any{"role": []any{"r1@"}}, "!scope"},
		{"half a scope", map[string]any{"role": []any{"r1@Project"}}, "!scope"},
		{"no ID in the scope", map[string]any{"role": []any{"r1@Project/"}}, "!scope"},
		{"no role", map[string]any{"role": []any{"@/"}}, "!ROLE_ID"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			args := map[string]any{}
			for _, m := range []map[string]any{base, tt.more} {
				for k, v := range m {
					args[k] = v
				}
			}
			r, err := op.Request(args)
			if why, bad := strings.CutPrefix(tt.want, "!"); bad {
				if err == nil || !strings.Contains(err.Error(), why) {
					t.Errorf("err = %v, want one about %s", err, why)
				}
				return
			}
			if err != nil || string(r.Body) != tt.want {
				t.Errorf("body = %s, %v\nwant   %s", r.Body, err, tt.want)
			}
		})
	}
}

func TestSignInSettingsEdit(t *testing.T) {
	op := mustLookup(t, "signin_settings_update")
	doc := map[string]any{"spec": map[string]any{"privacyUrl": "https://a.example/p", "termsUrl": "https://a.example/t"}}
	r, err := op.Request(map[string]any{"resource": doc, "terms-url": ""})
	if want := `{"spec":{"privacyUrl":"https://a.example/p","termsUrl":""}}`; err != nil || string(r.Body) != want {
		t.Errorf("body = %s, %v, want %s", r.Body, err, want)
	}
}

// An assistant reads people and groups, and changes nothing (spec 040, scope
// item 12).
func TestPeopleToolsAreReads(t *testing.T) {
	var tools []string
	for _, op := range Operations() {
		for _, p := range []string{"/v1/people", "/v1/groups", "/v1/account", "/v1/signin"} {
			if op.MCP && strings.HasPrefix(op.Path, p) {
				tools = append(tools, op.Name)
				if !op.Hints.ReadOnly || op.Method != "GET" {
					t.Errorf("%s lets an assistant change something", op.Name)
				}
			}
		}
	}
	if got := strings.Join(tools, " "); got != "groups_get groups_list people_get people_list" {
		t.Errorf("tools = %s", got)
	}
}
