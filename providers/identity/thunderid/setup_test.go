package thunderid

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// fakeSetup answers the rest of what setup.go reads and writes, over
// fakeConfirm's flows and applications.
type fakeSetup struct {
	*fakeConfirm
	docs map[string]map[string]any // by path
}

func (f *fakeSetup) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	doc, ok := f.docs[r.URL.Path]
	if !ok {
		f.fakeConfirm.ServeHTTP(w, r)
		return
	}
	if r.Method == http.MethodPut {
		f.writes = append(f.writes, "PUT "+r.URL.Path)
		doc = map[string]any{}
		json.NewDecoder(r.Body).Decode(&doc)
		if strings.HasPrefix(r.URL.Path, "/server-config/") {
			doc = map[string]any{"writable": doc, "merged": doc}
		}
		if strings.HasPrefix(r.URL.Path, "/organization-units/") {
			doc["name"] = strings.ReplaceAll(doc["name"].(string), "&", "&amp;")
		}
		f.docs[r.URL.Path] = doc
	}
	json.NewEncoder(w).Encode(doc)
}

func TestWriteSetup(t *testing.T) {
	const settings, unit, person = "/server-config/flow", "/organization-units/" + defaultOUID, "/user-types/" + personTypeID
	client := func(id, flow string) map[string]any {
		return map[string]any{"authFlowId": flow, "inboundAuthConfig": []any{map[string]any{"type": "oauth2", "config": map[string]any{"clientId": id,
			"token": map[string]any{"accessToken": map[string]any{"userConfig": map[string]any{"attributes": []any{"username"}}}}}}}}
	}
	start := func() *fakeSetup {
		flows := map[string]any{"userOnboardingFlow": map[string]any{"defaultHandle": "default-flow", "expirySeconds": 86400}, "authFlow": map[string]any{"expirySeconds": 3600}}
		f := &fakeSetup{
			fakeConfirm: &fakeConfirm{
				apps:  map[string]map[string]any{"a": client(ClientID, defaultAuthFlowID), "b": client(DelegateClientID, defaultAuthFlowID)},
				flows: map[string]map[string]any{defaultAuthFlowID: {"handle": "default-flow", "flowType": "AUTHENTICATION", "activeVersion": 1}},
			},
			docs: map[string]map[string]any{
				settings: {"writable": flows, "merged": flows},
				unit:     {"id": defaultOUID, "handle": "default", "name": "Default"},
				person:   {"id": personTypeID, "name": "Person", "schema": map[string]any{"username": map[string]any{"type": "string"}}},
			},
		}
		// Each flow it makes needs an ID of its own.
		for id, want := range map[string]map[string]any{"link": linkFlow(), "out": signOutFlow(), "in": signInFlow(resource.SignInSettingsSpec{})} {
			f.flows[id] = map[string]any{"handle": want["handle"], "flowType": want["flowType"], "nodes": []any{}}
		}
		return f
	}
	run := func(t *testing.T, f *fakeSetup, want ...string) {
		t.Helper()
		srv := httptest.NewServer(f)
		defer srv.Close()
		f.writes = nil
		changed, record := recorded(nil)
		err := writeSetup(t.Context(), srv.URL, http.DefaultClient, "tok", installIssuer, SetupWanted{Organization: "R & D"}, record)
		if err != nil || !slices.Equal(changed(), want) || (len(changed()) == 0) != (len(f.writes) == 0) {
			t.Errorf("changed %q, %v, want %q; writes %q", changed(), err, want, f.writes)
		}
	}
	all := []string{SetupLinkStamp, SetupSignInStamp, SetupTokenStamp, SetupLinkFlow, SetupLinkSettings, SetupSignOutFlow, SetupSignInFlow, SetupSignInUse, SetupOrganization}

	t.Run("sets up, then writes nothing, then puts back", func(t *testing.T) {
		f := start()
		run(t, f, all...)
		run(t, f)
		if f.apps["a"]["authFlowId"] != "in" || f.apps["b"]["authFlowId"] != "in" || f.noToken {
			t.Errorf("clients = %v, a call without the token = %v", f.apps, f.noToken)
		}
		if s := f.docs[settings]["writable"].(map[string]any); s["authFlow"] == nil || f.docs[person]["schema"].(map[string]any)["username"] == nil {
			t.Errorf("lost what was there: %v, %v", s, f.docs[person])
		}
		f.flows["out"]["nodes"] = []any{}
		f.docs[settings]["merged"].(map[string]any)["userOnboardingFlow"].(map[string]any)["expirySeconds"] = 9
		f.docs[unit]["name"] = "Mine"
		f.apps["a"]["authFlowId"] = defaultAuthFlowID
		cfg, err := oauthConfig(f.apps["b"])
		if err != nil {
			t.Fatal(err)
		}
		sent := cfg["token"].(map[string]any)["accessToken"].(map[string]any)["userConfig"].(map[string]any)
		if !slices.Equal(sent["attributes"].([]any), []any{"username", signInStamp}) {
			t.Errorf("an assistant's tokens carry %v", sent["attributes"])
		}
		sent["attributes"] = []any{"username"}
		run(t, f, SetupTokenStamp, SetupLinkSettings, SetupSignOutFlow, SetupSignInUse, SetupOrganization)
		run(t, f)
	})
	t.Run("a stamp that isn't a plain text is put back", func(t *testing.T) {
		f := start()
		run(t, f, all...)
		f.docs[person]["schema"].(map[string]any)[linkStamp].(map[string]any)["unique"] = true
		run(t, f, SetupLinkStamp)
	})
	t.Run("an operator's own sign-in stays", func(t *testing.T) {
		f := start()
		f.apps["a"]["authFlowId"] = "theirs"
		f.flows[defaultAuthFlowID]["activeVersion"] = 2
		run(t, f, slices.DeleteFunc(slices.Clone(all), func(s string) bool { return s == SetupSignInUse })...)
		if f.apps["a"]["authFlowId"] != "theirs" || f.apps["b"]["authFlowId"] != defaultAuthFlowID {
			t.Errorf("clients = %v", f.apps)
		}
	})
	t.Run("a write that failed is in Activity as begun, and one not recorded isn't made", func(t *testing.T) {
		f := start()
		srv := httptest.NewServer(f)
		defer srv.Close()
		f.failOn = "/flows/out"
		var begun []string
		changed, record := recorded(&begun)
		err := writeSetup(t.Context(), srv.URL, http.DefaultClient, "tok", installIssuer, SetupWanted{}, record)
		if err == nil || !slices.Equal(changed(), all[:5]) || !slices.Equal(begun, all[:6]) {
			t.Errorf("changed %q, begun %q, %v", changed(), begun, err)
		}
		f.failOn, f.writes = "", nil
		err = writeSetup(t.Context(), srv.URL, http.DefaultClient, "tok", installIssuer, SetupWanted{}, func(context.Context, string, bool) error { return errors.New("busy") })
		if err == nil || len(f.writes) != 0 {
			t.Errorf("%v, writes %q", err, f.writes)
		}
	})
}

// recorded is a SetupRecorder and what it was told was changed; begun, if
// given, is what was about to be.
func recorded(begun *[]string) (changed func() []string, record SetupRecorder) {
	var done []string
	return func() []string { return done }, func(_ context.Context, what string, is bool) error {
		if is {
			done = append(done, what)
		} else if begun != nil {
			*begun = append(*begun, what)
		}
		return nil
	}
}

// The first step of both flows refuses whoever may not manage people, and a
// refusal leads nowhere.
func TestFlows_AskForPermissionFirst(t *testing.T) {
	for _, f := range []map[string]any{linkFlow(), signOutFlow()} {
		nodes := f["nodes"].([]any)
		first, second := nodes[0].(node), nodes[1].(node)
		if first["onSuccess"] != second["id"] || second["executor"].(node)["name"] != "PermissionValidator" ||
			second["onFailure"] != nil || second["onIncomplete"] != nil || !slices.Equal(second["properties"].(node)["requiredScopes"].([]any), []any{userScope}) {
			t.Errorf("%s starts with %v, %v", f["handle"], first, second)
		}
		for _, n := range nodes[2:] {
			for _, to := range []string{"onSuccess", "onFailure", "onIncomplete", "next"} {
				if n.(node)[to] == "start" || n.(node)[to] == "permission" {
					t.Errorf("%s goes back to its start from %v", f["handle"], n)
				}
			}
		}
	}
}

func TestSignInFlow_Links(t *testing.T) {
	const privacy, terms = "https://example.com/p?a=1&b='2'", "https://example.com/t"
	for _, c := range []struct {
		links resource.SignInSettingsSpec
		want  []string
	}{
		{resource.SignInSettingsSpec{}, nil},
		{resource.SignInSettingsSpec{PrivacyURL: privacy}, []string{`href="https://example.com/p?a=1&amp;b=&#39;2&#39;"`, ">Privacy<"}},
		{resource.SignInSettingsSpec{PrivacyURL: privacy, TermsURL: terms}, []string{">Privacy<", ` · `, `href="` + terms + `"`, ">Terms<"}},
		{resource.SignInSettingsSpec{TermsURL: `x"><script>`}, []string{`href="x&#34;&gt;&lt;script&gt;"`}},
	} {
		pages := 0
		for _, n := range signInFlow(c.links)["nodes"].([]any) {
			page := n.(node)
			if page["type"] != "PROMPT" {
				continue
			}
			pages++
			shown := page["meta"].(node)["components"].([]any)
			last := shown[len(shown)-1].(node)
			if (last["type"] == "RICH_TEXT") != (c.want != nil) {
				t.Errorf("%+v: %v ends with %v", c.links, page["id"], last)
			}
			for _, w := range c.want {
				if !strings.Contains(last["label"].(string), w) {
					t.Errorf("%+v: %v doesn't have %s", c.links, last["label"], w)
				}
			}
		}
		if pages != 2 {
			t.Errorf("%d pages, want the email's and the username's", pages)
		}
	}
}

// Links that were just set, and what's said when the operator's own flow is
// in use.
func TestWriteSignInLinks(t *testing.T) {
	client := func(id, flow string) map[string]any {
		return map[string]any{"authFlowId": flow, "inboundAuthConfig": []any{map[string]any{"type": "oauth2", "config": map[string]any{"clientId": id}}}}
	}
	f := &fakeSetup{fakeConfirm: &fakeConfirm{
		apps: map[string]map[string]any{"a": client(ClientID, defaultAuthFlowID), "b": client(DelegateClientID, defaultAuthFlowID)},
		flows: map[string]map[string]any{defaultAuthFlowID: {"handle": "default-flow", "flowType": "AUTHENTICATION", "activeVersion": 1},
			"in": {"handle": signInHandle, "flowType": "AUTHENTICATION", "nodes": []any{}}},
	}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	run := func(what string, links resource.SignInSettingsSpec, want bool, names ...string) {
		t.Helper()
		changed, record := recorded(nil)
		shown, err := writeSignInLinks(t.Context(), srv.URL, http.DefaultClient, "tok", links, record)
		if err != nil || shown != want || !slices.Equal(changed(), names) {
			t.Errorf("%s: %v, %v, changed %q", what, shown, err, changed())
		}
	}
	links := resource.SignInSettingsSpec{TermsURL: "https://example.com/t"}
	run("set", links, true, SetupSignInFlow, SetupSignInUse)
	run("again", links, true)
	run("cleared", resource.SignInSettingsSpec{}, true, SetupSignInFlow)
	f.apps["a"]["authFlowId"] = "theirs"
	run("their own flow", links, false, SetupSignInFlow)
	if f.apps["a"]["authFlowId"] != "theirs" {
		t.Error("their flow was replaced")
	}
}
