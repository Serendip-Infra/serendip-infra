package thunderid

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
)

// fakeDesigns is ThunderID's design, text and application API, as seen on
// 1.0.4.
type fakeDesigns struct {
	t       *testing.T
	stored  map[string]map[string]any // "themes" and "layouts" by handle
	app     map[string]any
	mcp     map[string]any // the serendip-mcp client
	writes  []string
	failOn  string // a path part whose write fails
	noToken bool   // a write came without the token
}

func (f *fakeDesigns) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	answer := func(v any) { json.NewEncoder(w).Encode(v) }
	var body map[string]any
	if r.Method != http.MethodGet {
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &body); err != nil {
			f.t.Errorf("%s %s: %v", r.Method, r.URL.Path, err)
		}
		f.noToken = f.noToken || r.Header.Get("Authorization") != "Bearer tok"
		f.writes = append(f.writes, r.Method+" "+r.URL.Path)
		if f.failOn != "" && strings.Contains(r.URL.Path, f.failOn) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}
	part := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case r.URL.Path == "/design/resolve":
		id, _ := f.app["layoutId"].(string)
		for _, l := range f.stored["layouts"] {
			if l := l.(map[string]any); l["id"] == id {
				answer(map[string]any{"layout": l["layout"]})
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	case part[0] == "design" && r.Method == http.MethodGet:
		list := []any{}
		for _, v := range f.stored[part[1]] {
			list = append(list, v)
		}
		answer(map[string]any{part[1]: list})
	case part[0] == "design":
		body["id"] = part[1] + "-1"
		f.stored[part[1]][body["handle"].(string)] = body
		answer(body)
	case part[0] == "i18n":
	case r.URL.Path == "/applications":
		answer(map[string]any{"applications": []any{
			map[string]any{"id": clientAppID, "clientId": ClientID}, map[string]any{"id": "mcp-1", "clientId": DelegateClientID},
			map[string]any{"id": "other", "clientId": "CONSOLE"}, // any call for it fails the test
		}})
	case part[0] == "applications":
		app := map[string]*map[string]any{clientAppID: &f.app, "mcp-1": &f.mcp}[part[1]]
		if app == nil {
			f.t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if r.Method == http.MethodGet {
			answer(*app)
			return
		}
		*app = body
	default:
		f.t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
	}
}

func newFakeDesigns(t *testing.T, app map[string]any) (*fakeDesigns, string) {
	f := &fakeDesigns{t: t, app: app, mcp: map[string]any{}, stored: map[string]map[string]any{"themes": {}, "layouts": {}}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv.URL
}

func TestWriteDesign(t *testing.T) {
	f, base := newFakeDesigns(t, map[string]any{"name": "Serendip", "logoUrl": "kept"})
	current := func() bool {
		t.Helper()
		ok, err := hasDesign(t.Context(), base, http.DefaultClient)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if current() {
		t.Fatal("current before anything was written")
	}
	// Cut short before the layout: it isn't taken for done.
	f.failOn = "/design/layouts"
	if _, err := writeDesign(t.Context(), base, http.DefaultClient, "tok"); err == nil || current() {
		t.Fatalf("err = %v, current = %v; want a failure and not current", err, current())
	}
	f.failOn = ""
	if _, err := writeDesign(t.Context(), base, http.DefaultClient, "tok"); err != nil {
		t.Fatal(err)
	}
	if !current() || f.app["themeId"] != "themes-1" || f.app["layoutId"] != "layouts-1" || f.app["logoUrl"] != "kept" || f.noToken {
		t.Errorf("application = %v, current = %v, a write without the token = %v", f.app, current(), f.noToken)
	}
	if f.mcp["themeId"] != "themes-1" || f.mcp["layoutId"] != "layouts-1" {
		t.Errorf("serendip-mcp = %v, want the same page", f.mcp)
	}
	// An older design is written over in place, and the client left alone.
	f.stored["layouts"]["serendip"].(map[string]any)["layout"].(map[string]any)[designMark] = "old"
	f.writes = nil
	if current() {
		t.Error("an older design counts as current")
	}
	if _, err := writeDesign(t.Context(), base, http.DefaultClient, "tok"); err != nil || !current() {
		t.Errorf("update: %v, current = %v", err, current())
	}
	if !slices.Contains(f.writes, "PUT /design/themes/themes-1") || slices.Contains(f.writes, "PUT /applications/"+clientAppID) {
		t.Errorf("writes = %v", f.writes)
	}
}

func TestWriteDesign_KeepsAnOperatorsOwn(t *testing.T) {
	f, base := newFakeDesigns(t, map[string]any{"themeId": "theirs", "layoutId": "theirs-too"})
	if _, err := writeDesign(t.Context(), base, http.DefaultClient, "tok"); err != nil {
		t.Fatal(err)
	}
	if f.app["themeId"] != "theirs" || f.app["layoutId"] != "theirs-too" {
		t.Errorf("application = %v, want the operator's design kept", f.app)
	}
	// A copy of Serendip's own keeps the mark, an old one after an upgrade:
	// still theirs, texts included.
	f.stored["layouts"]["serendip"] = map[string]any{"id": "layouts-1", "handle": "serendip", "layout": map[string]any{designMark: "old"}}
	f.stored["layouts"]["copy"] = map[string]any{"id": "theirs-too", "handle": "copy", "layout": map[string]any{designMark: "old"}}
	f.writes = nil
	if wrote, err := writeDesign(t.Context(), base, http.DefaultClient, "tok"); err != nil || wrote || len(f.writes) != 0 {
		t.Errorf("wrote %v (%v): %v; want an operator's copy left alone", wrote, err, f.writes)
	}
	// Seen at the next start, their layout means nothing is written at all.
	f.stored["layouts"]["copy"] = map[string]any{"id": "theirs-too", "layout": map[string]any{}}
	if ok, err := hasDesign(t.Context(), base, http.DefaultClient); err != nil || !ok {
		t.Errorf("hasDesign = %v, %v; want the operator's own left alone", ok, err)
	}
}

// The sign-in page's colours are the console's.
func TestSignInDesign_UsesTheConsolesColours(t *testing.T) {
	b, err := os.ReadFile("../../../ui/src/styles/tokens.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(b)
	light, rest, _ := strings.Cut(css, "@media")
	_, dark, ok := strings.Cut(rest, `:root[data-theme="dark"]`)
	if !ok {
		t.Fatal("tokens.css has no dark block")
	}
	theme, _ := json.Marshal(signInTheme()["colorSchemes"])
	var schemes map[string]struct{ Palette map[string]any }
	if err := json.Unmarshal(theme, &schemes); err != nil {
		t.Fatal(err)
	}
	for name, block := range map[string]string{"light": light, "dark": dark} {
		p := schemes[name].Palette
		get := func(k, sub string) string { s, _ := p[k].(map[string]any)[sub].(string); return s }
		for token, got := range map[string]string{
			"surface-sunken": get("background", "default"), "surface-raised": get("background", "paper"),
			"text": get("text", "primary"), "text-muted": get("text", "secondary"), "border": p["divider"].(string),
			"accent": get("primary", "main"), "accent-text": get("primary", "contrastText"), "danger": get("error", "main"),
		} {
			if got == "" || !strings.Contains(block, "--"+token+": "+got+";") {
				t.Errorf("%s: %q isn't tokens.css's --%s", name, got, token)
			}
		}
		edge := map[string]string{"light": "#848f9e", "dark": "#6b7786"}[name]
		if !strings.Contains(block, "--border-strong: "+edge+";") || !strings.Contains(signInCSS, "--edge: "+edge+";") ||
			!strings.Contains(signInCSS, "--page: "+get("background", "default")+";") || !strings.Contains(signInCSS, "--link: "+get("primary", "main")+";") {
			t.Errorf("%s: signInCSS's page, link or edge isn't tokens.css's", name)
		}
	}
}
