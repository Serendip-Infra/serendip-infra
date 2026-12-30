package audit

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// resourceKinds are every Kind constant core/resource declares, read from its
// source, so one added later is in here by itself.
func resourceKinds(t *testing.T) []resource.Kind {
	t.Helper()
	pkgs, err := parser.ParseDir(token.NewFileSet(), "../resource", nil, 0) //nolint:staticcheck // no types needed
	if err != nil {
		t.Fatal(err)
	}
	var out []resource.Kind
	for _, f := range pkgs["resource"].Files {
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.CONST {
				continue
			}
			for _, s := range g.Specs {
				v := s.(*ast.ValueSpec)
				if id, ok := v.Type.(*ast.Ident); !ok || id.Name != "Kind" {
					continue
				}
				for _, x := range v.Values {
					name, err := strconv.Unquote(x.(*ast.BasicLit).Value)
					if err != nil {
						t.Fatal(err)
					}
					out = append(out, resource.Kind(name))
				}
			}
		}
	}
	return out
}

// A kind added without deciding what its entries show fails here.
func TestShownFields_EveryKindHasAList(t *testing.T) {
	kinds := resourceKinds(t)
	if len(kinds) < 40 {
		t.Fatalf("found only %d kinds in core/resource", len(kinds))
	}
	for _, k := range append(kinds, KindNodeCredential, KindAgentChannel, KindNetworkVisibility, KindClusterCredential, KindSignInPage, KindIdentityCredential, KindIdentitySetup) {
		if _, ok := shownFields[k]; !ok {
			t.Errorf("%s has no line in shownFields: list the fields its entries may show, or {} for none", k)
		}
	}
}

// directoryDoc is sqlite.DirectoryRecords' note.
type directoryDoc[S any] struct {
	Spec   S `json:"spec"`
	Change struct {
		What  string `json:"what"`
		State string `json:"state"`
	} `json:"change"`
}

// docs are what each kind's rows hold. The kinds with notes of their own
// (Setup, HTTPS, credentials) have those too.
var docs = map[resource.Kind][]any{
	resource.KindOrganization: {resource.Organization{}}, resource.KindTeam: {resource.Team{}}, resource.KindProject: {resource.Project{}},
	resource.KindEnvironment: {resource.Environment{}}, resource.KindSite: {resource.Site{}}, resource.KindCluster: {resource.Cluster{}},
	resource.KindApplication: {resource.Application{}}, resource.KindComponent: {resource.Component{}}, resource.KindDeployment: {resource.Deployment{}, struct {
		Terminal struct {
			Session            string `json:"session"`
			Instance           string `json:"instance"`
			Container          string `json:"container"`
			EndedBecause       string `json:"endedBecause"`
			Seconds            int64  `json:"seconds"`
			ProcessesMayRemain bool   `json:"processesMayRemain"`
		} `json:"terminal"`
	}{}},
	resource.KindBuild: {resource.Build{}}, resource.KindVolume: {resource.Volume{}}, resource.KindTemplate: {resource.Template{}},
	resource.KindTemplateVersion: {resource.TemplateVersion{}}, resource.KindSecret: {resource.Secret{}}, resource.KindSecretsSettings: {resource.SecretsSettings{}},
	resource.KindCapability: {resource.Capability{}}, resource.KindProvider: {resource.Provider{}}, resource.KindProviderInstance: {resource.ProviderInstance{}},
	resource.KindRoleDefinition: {resource.RoleDefinition{}}, resource.KindRoleAssignment: {resource.RoleAssignment{}}, resource.KindApproval: {resource.Approval{}},
	resource.KindAlertRule: {resource.AlertRule{}}, resource.KindAlert: {resource.Alert{}}, resource.KindNotificationChannel: {resource.NotificationChannel{}},
	resource.KindSMTPServer: {resource.SMTPServer{}}, resource.KindHeartbeat: {resource.Heartbeat{}}, resource.KindIncident: {resource.Incident{}},
	resource.KindIncidentComment: {resource.IncidentComment{}}, resource.KindInvestigation: {resource.Investigation{}},
	resource.KindAIConnection: {resource.AIConnection{}}, resource.KindAISettings: {resource.AISettings{}}, resource.KindInsightsSettings: {resource.InsightsSettings{}},
	resource.KindExpense: {resource.Expense{}}, resource.KindBudget: {resource.Budget{}}, resource.KindNode: {resource.Node{}},
	resource.KindJoinInvitation: {resource.JoinInvitation{}}, resource.KindTopologyPlan: {resource.TopologyPlan{}}, resource.KindNodeOperation: {resource.NodeOperation{}},
	resource.KindBackupVault: {resource.BackupVault{}, struct {
		PlatformBackupMark resource.VaultMark `json:"platformBackupMark"`
	}{}},
	resource.KindBackupPolicy: {resource.BackupPolicy{}}, resource.KindRecoveryPoint: {resource.RecoveryPoint{}},
	resource.KindPlatformBackupPolicy: {resource.PlatformBackupPolicy{}},
	resource.KindPlatformRecoveryPoint: {resource.PlatformRecoveryPoint{}, struct {
		PlatformRestore resource.PlatformRestore `json:"platformRestore"`
	}{}},
	resource.KindPersonAccess: {resource.PersonAccess{}}, resource.KindSignInSettings: {resource.SignInSettings{}},
	resource.KindPerson: {directoryDoc[resource.PersonEntry]{}}, resource.KindGroup: {directoryDoc[resource.GroupEntry]{}},
	resource.KindGroupMembership: {directoryDoc[resource.MembershipEntry]{}},
	resource.KindHTTPS: {resource.HTTPSSetting{}, struct {
		Credentials map[string]string `json:"credentials"`
	}{}},
	resource.KindSetup: {struct {
		Setup              resource.Setup `json:"setup"`
		FirstAdministrator struct {
			Username       string `json:"username"`
			PasswordSource string `json:"passwordSource"`
		} `json:"firstAdministrator"`
	}{}},
	resource.KindProtection: {struct {
		Mode      string `json:"mode"`
		InCluster string `json:"inCluster"`
	}{}},
	KindNodeCredential: {struct {
		IssuedAt  string `json:"issuedAt"`
		RevokedAt string `json:"revokedAt"`
	}{}},
	KindClusterCredential: {struct {
		Certificate string `json:"certificate"`
		ValidFrom   string `json:"validFrom"`
		ValidUntil  string `json:"validUntil"`
	}{}},
	KindSignInPage: {struct {
		Design        string `json:"design"`
		PasswordAgain string `json:"passwordAgain"`
	}{}},
	KindIdentityCredential: {struct {
		Secret string `json:"secret"`
		State  string `json:"state"`
	}{}},
	KindIdentitySetup: {struct {
		What  string `json:"what"`
		State string `json:"state"`
	}{}},
}

// A listed path that isn't in its kind (a typo, a field renamed) shows
// nothing, silently.
func TestShownFields_EveryPathExists(t *testing.T) {
	for kind, lines := range shownFields {
		for _, l := range lines {
			path, how, _ := strings.Cut(l, " ")
			if how == "name" {
				path = strings.TrimSuffix(path, ".*") // what's under it is never shown
			}
			if !slices.ContainsFunc(docs[kind], func(doc any) bool { return hasPath(reflect.TypeOf(doc), strings.Split(path, "."), how == "name") }) {
				t.Errorf("%s: no field %s", kind, path)
			}
		}
	}
}

func hasPath(at reflect.Type, steps []string, any bool) bool {
	for at.Kind() == reflect.Pointer {
		at = at.Elem()
	}
	if len(steps) == 0 && any {
		return true
	}
	if len(steps) == 0 {
		// A value, or a list of them: never a whole object, except a scope.
		for at.Kind() == reflect.Slice {
			at = at.Elem()
		}
		return at.Kind() != reflect.Map && (at.Kind() != reflect.Struct || at.Name() == "Scope" || at.Name() == "Time")
	}
	name, list := strings.CutSuffix(steps[0], "[]")
	var next reflect.Type
	switch {
	case at.Kind() == reflect.Map && name == "*":
		next = at.Elem()
	case at.Kind() == reflect.Struct:
		for i := range at.NumField() {
			f := at.Field(i)
			tag, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if tag == name {
				next = f.Type
			} else if f.Anonymous && tag == "" && hasPath(f.Type, steps, any) {
				return true
			}
		}
	}
	if next == nil {
		return false
	}
	if list {
		if next.Kind() != reflect.Slice {
			return false
		}
		next = next.Elem()
	}
	return hasPath(next, steps[1:], any)
}

func TestChanges(t *testing.T) {
	tests := []struct {
		name          string
		kind          resource.Kind
		before, after string
		want          string
	}{
		{"nothing", "Component", `{"spec":{"image":"a"}}`, `{"spec":{"image":"a"}}`, ``},
		{"what every write moves", "Component", `{"metadata":{"name":"w","resourceVersion":1,"updatedAt":"x"}}`, `{"metadata":{"name":"w","resourceVersion":2,"updatedAt":"y"}}`, ``},
		{"a value", "Component", `{"spec":{"image":"a"}}`, `{"spec":{"image":"b"}}`, `spec.image: "a" -> "b"`},
		{"a create", "Component", ``, `{"metadata":{"name":"web"},"spec":{"image":"a"}}`, `name:  -> "web"; spec.image:  -> "a"`},
		{"a delete", "Component", `{"spec":{"image":"a"}}`, ``, `spec.image: "a" -> `},
		{"a null is nothing", "Component", `{"spec":{"image":null}}`, `{"spec":{}}`, ``},
		{"a variable by name", "Component", `{"spec":{"env":{"A":"1","B":"2"}}}`, `{"spec":{"env":{"A":"9","C":"3","B":"2"}}}`, `spec.env.A: hidden; spec.env.C: hidden`},
		{"a field nobody listed", "Component", `{"spec":{"new":{"deep":"1"}}}`, `{"spec":{"new":{"deep":"2"}}}`, `spec.new: hidden`},
		{"one under a listed field", "Component", `{"spec":{"source":{"new":"1"}}}`, `{"spec":{"source":{"new":"2"}}}`, `spec.source.new: hidden`},
		{"a kind nobody listed", "Gadget", `{"spec":{"x":{"y":1}},"note":"a"}`, `{"spec":{"x":{"y":2}},"note":"b"}`, `note: hidden; spec.x: hidden`},
		{"list by name", "Component", `{"spec":{"ports":[{"name":"http","port":80},{"name":"m","port":1}]}}`, `{"spec":{"ports":[{"name":"m","port":1},{"name":"http","port":81}]}}`, `spec.ports[http].port: 80 -> 81`},
		{"list by position", "Budget", `{"spec":{"thresholds":[{"percent":50},{"percent":80}]}}`, `{"spec":{"thresholds":[{"percent":50},{"percent":90}]}}`, `spec.thresholds[2].percent: 80 -> 90`},
		{"names that repeat go by position", "Component", `{"spec":{"ports":[{"name":"a","port":1},{"name":"a","port":2}]}}`, `{"spec":{"ports":[{"name":"a","port":1},{"name":"a","port":3}]}}`, `spec.ports[2].port: 2 -> 3`},
		{"a list of values", "Capability", `{"spec":{"providers":["a"]}}`, `{"spec":{"providers":["a","b"]}}`, `spec.providers: ["a"] -> ["a","b"]`},
		{"an object where a value should be", "Component", `{"spec":{"image":"a"}}`, `{"spec":{"image":{"password":"p"}}}`, `spec.image: hidden`},
		{"objects in a list of values", "Capability", ``, `{"spec":{"providers":[{"password":"p"}]}}`, `spec.providers: hidden`},
		{"a value where an object should be", "Component", `{"spec":{"source":"p"}}`, `{"spec":{"source":{"branch":"b"}}}`, `spec.source: hidden`},
		{"references gained and lost", "AlertRule", `{"spec":{"channelIds":["1","2"]}}`, `{"spec":{"channelIds":["2","3"]}}`, `spec.channelIds: "1" (NotificationChannel/1) -> ; spec.channelIds:  -> "3" (NotificationChannel/3)`},
		{"moved", "Application", `{"metadata":{"ownerRefs":[{"kind":"Project","id":"a"}]}}`, `{"metadata":{"ownerRefs":[{"kind":"Project","id":"b"}]}}`, `owners: "Project/a" (Project/a) -> ; owners:  -> "Project/b" (Project/b)`},
		{"the root scope", "RoleAssignment", ``, `{"spec":{"scope":{}}}`, `spec.scope:  -> "/"`},
		{"a webhook's host", "NotificationChannel", `{"spec":{"webhook":{"url":"https://hooks.example.com/T0/KEY?t=KEY"}}}`, `{"spec":{"webhook":{"url":"https://u:KEY@other.example.com/KEY"}}}`, `spec.webhook.url: "hooks.example.com" -> "other.example.com"`},
		{"a repository without its sign-in", "Component", ``, `{"spec":{"source":{"repository":"https://u:KEY@github.com/o/r?t=KEY#KEY"}}}`, `spec.source.repository:  -> "https://github.com/o/r"`},
		{"an address that isn't one", "NotificationChannel", ``, `{"spec":{"webhook":{"url":"KEY"}}}`, `spec.webhook.url: hidden`},
		{"a sign-in inside another value", "Component", ``, `{"spec":{"image":"https://u:KEY@r.example.com/i"}}`, `spec.image: hidden`},
		{"a sign-in in a later address", "Component", ``, `{"spec":{"image":"https://a.example.com/?next=https://u:KEY@h"}}`, `spec.image: hidden`},
		{"labels by name", "Project", `{"metadata":{"labels":{"a":"1"}}}`, `{"metadata":{"labels":{"a":"2"}}}`, `labels.a: hidden`},
		{"unreadable", "Component", `[1]`, `"x"`, ``},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var b, a json.RawMessage
			if tt.before != "" {
				b = json.RawMessage(tt.before)
			}
			if tt.after != "" {
				a = json.RawMessage(tt.after)
			}
			var got []string
			for _, c := range Changes(string(tt.kind), b, a) {
				got = append(got, changeText(c))
			}
			if s := strings.Join(got, "; "); s != tt.want {
				t.Errorf("got  %s\nwant %s", s, tt.want)
			}
		})
	}
}

func changeText(c FieldChange) string {
	if c.Hidden {
		if c.From != nil || c.To != nil || c.FromRef != nil || c.ToRef != nil {
			return c.Field + ": hidden, yet it has values"
		}
		return c.Field + ": hidden"
	}
	ref := func(v json.RawMessage, r *resource.Scope) string {
		if r != nil {
			return string(v) + " (" + r.String() + ")"
		}
		return string(v)
	}
	return c.Field + ": " + ref(c.From, c.FromRef) + " -> " + ref(c.To, c.ToRef)
}

func TestChanges_LongTextIsCut(t *testing.T) {
	doc, _ := json.Marshal(map[string]any{"spec": map[string]any{"title": strings.Repeat("é", 5000)}})
	c := Changes("Incident", nil, doc)
	var s string
	if len(c) != 1 || json.Unmarshal(c[0].To, &s) != nil || len([]rune(s)) != maxShownValue+1 {
		t.Fatalf("%+v", c)
	}
}

func TestCursor(t *testing.T) {
	c := Cursor{At: "2026-12-27T10:00:00.000000001Z", ID: "x"}
	if got, err := ParseCursor(c.String()); err != nil || got != c {
		t.Errorf("%v %v", got, err)
	}
	for _, bad := range []string{"!", "eA", Cursor{At: c.At}.String(), Cursor{ID: "x"}.String()} {
		if _, err := ParseCursor(bad); err == nil {
			t.Errorf("%q was read", bad)
		}
	}
}
