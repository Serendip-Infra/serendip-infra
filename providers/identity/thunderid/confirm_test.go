package thunderid

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// fakeConfirm is ThunderID's flow and application API, as seen on 1.0.4.
type fakeConfirm struct {
	apps    map[string]map[string]any // by ID
	flows   map[string]map[string]any
	writes  []string
	failOn  string
	noToken bool
}

func (f *fakeConfirm) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.noToken = f.noToken || r.Header.Get("Authorization") != "Bearer tok"
	var body map[string]any
	if r.Method != http.MethodGet {
		f.writes = append(f.writes, r.Method+" "+r.URL.Path)
		if f.failOn != "" && strings.HasPrefix(r.URL.Path, f.failOn) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		json.NewDecoder(r.Body).Decode(&body)
	}
	kind, id, _ := strings.Cut(strings.Trim(r.URL.Path, "/"), "/")
	all := map[string]map[string]map[string]any{"applications": f.apps, "flows": f.flows}[kind]
	switch {
	case r.Method == http.MethodPost:
		id = kind + "-new"
		body["id"] = id
		all[id] = body
		json.NewEncoder(w).Encode(body)
	case r.Method == http.MethodPut:
		body["id"] = id
		all[id] = body
	case id != "":
		json.NewEncoder(w).Encode(all[id])
	default:
		list := []any{}
		for id, doc := range all {
			e := map[string]any{"id": id, "handle": doc["handle"], "flowType": doc["flowType"]}
			if kind == "applications" {
				cfg, _ := oauthConfig(doc)
				e["clientId"] = cfg["clientId"]
			}
			list = append(list, e)
		}
		json.NewEncoder(w).Encode(map[string]any{kind: list})
	}
}

func TestWriteConfirm(t *testing.T) {
	serendip := map[string]any{"themeId": "theme", "layoutId": "layout",
		"inboundAuthConfig": []any{map[string]any{"type": "oauth2", "config": map[string]any{"clientId": ClientID, "redirectUris": []any{testCallback}}}}}
	f := &fakeConfirm{apps: map[string]map[string]any{clientAppID: serendip}, flows: map[string]map[string]any{
		// Its handle, but not a sign-in flow.
		"recovery": {"handle": confirmHandle, "flowType": "RECOVERY"},
	}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	write := func(uri string) error {
		t.Helper()
		before := len(f.writes)
		wrote, err := writeConfirm(t.Context(), srv.URL, http.DefaultClient, "tok", uri)
		if err == nil && wrote != (len(f.writes) > before) {
			t.Errorf("said it wrote: %v, writes: %v", wrote, f.writes[before:])
		}
		return err
	}

	// Cut short after the flow: the next try goes on from it.
	f.failOn = "/applications"
	if err := write(testCallback); err == nil {
		t.Fatal("a client that couldn't be created was taken for made")
	}
	f.failOn, f.writes = "", nil
	if err := write(testCallback); err != nil {
		t.Fatal(err)
	}
	if want := []string{"POST /applications"}; !slices.Equal(f.writes, want) {
		t.Errorf("writes = %v, want %v", f.writes, want)
	}
	app := f.apps["applications-new"]
	cfg, err := oauthConfig(app)
	if err != nil {
		t.Fatal(err)
	}
	if app["authFlowId"] != "flows-new" || app["themeId"] != "theme" || cfg["clientId"] != ConfirmClientID || cfg["pkceRequired"] != true ||
		!slices.Equal(cfg["grantTypes"].([]any), []any{"authorization_code"}) {
		t.Errorf("client = %v", app)
	}

	// One from before the CLI could ask (spec 040) learns its address.
	cfg["redirectUris"] = []any{testCallback}
	f.writes = nil
	for range 2 {
		if err := write(testCallback); err != nil {
			t.Fatal(err)
		}
	}
	cfg, _ = oauthConfig(f.apps["applications-new"])
	if len(f.writes) != 1 || !slices.Equal(cfg["redirectUris"].([]any), []any{testCallback, LoopbackRedirectURI}) {
		t.Errorf("writes = %v, redirects = %v", f.writes, cfg["redirectUris"])
	}

	// Another callback is added, the same one changes nothing.
	f.writes = nil
	for range 2 {
		if err := write("https://plat.example/auth/callback"); err != nil {
			t.Fatal(err)
		}
	}
	cfg, _ = oauthConfig(f.apps["applications-new"])
	if len(f.writes) != 1 || len(cfg["redirectUris"].([]any)) != 3 {
		t.Errorf("writes = %v, redirects = %v", f.writes, cfg["redirectUris"])
	}

	// The proof is worth what the flow asks: a client moved to another flow,
	// or a flow someone changed, is put back.
	f.apps["applications-new"]["authFlowId"] = "default"
	nodes := f.flows["flows-new"]["nodes"].([]any)
	f.flows["flows-new"]["nodes"] = append(nodes[:1:1], map[string]any{"id": "sso", "type": "TASK_EXECUTION"})
	f.writes = nil
	for range 2 {
		if err := write(testCallback); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"PUT /flows/flows-new", "PUT /applications/applications-new"}; !slices.Equal(f.writes, want) || f.apps["applications-new"]["authFlowId"] != "flows-new" ||
		len(f.flows["flows-new"]["nodes"].([]any)) != len(confirmFlow()["nodes"].([]any)) {
		t.Errorf("writes = %v, flow = %v", f.writes, f.flows["flows-new"]["nodes"])
	}

	// A domain given up is taken off both clients.
	if err := updateRedirects(t.Context(), srv.URL, http.DefaultClient, "tok", Redirects{}, Redirects{Callback: []string{"https://plat.example/auth/callback"}}); err != nil {
		t.Fatal(err)
	}
	cfg, _ = oauthConfig(f.apps["applications-new"])
	if !slices.Equal(cfg["redirectUris"].([]any), []any{testCallback, LoopbackRedirectURI}) || f.noToken {
		t.Errorf("redirects = %v, a call without the token = %v", cfg["redirectUris"], f.noToken)
	}
}

// The proof is worth what the flow asks: a step that can use an earlier
// sign-in, or another way in, mustn't get into it unseen.
func TestConfirmFlow_OnlyAsksForThePassword(t *testing.T) {
	var executors []string
	for _, n := range confirmFlow()["nodes"].([]any) {
		n := n.(map[string]any)
		if e, ok := n["executor"].(map[string]any); ok {
			executors = append(executors, e["name"].(string))
		}
		if n["type"] == "CALL" {
			t.Errorf("node %v leads to another flow", n["id"])
		}
		if n["type"] == "PROMPT" && len(n["prompts"].([]any)) != 1 {
			t.Errorf("node %v has more than one way on", n["id"])
		}
	}
	if want := []string{"CredentialsAuthExecutor", "AuthorizationExecutor", "AuthAssertExecutor"}; !slices.Equal(executors, want) {
		t.Errorf("executors = %v, want %v", executors, want)
	}
}

// TestEnsureConfirm_Live makes the client on a real ThunderID, as serendipd
// does at its start; see TestEnsureDesign_Live.
func TestEnsureConfirm_Live(t *testing.T) {
	issuer, callback := os.Getenv("SERENDIP_IDENTITY_LIVE"), os.Getenv("SERENDIP_CALLBACK_LIVE")
	if issuer == "" || callback == "" {
		t.Skip("SERENDIP_IDENTITY_LIVE or SERENDIP_CALLBACK_LIVE isn't set")
	}
	kubeconfig := os.Getenv("SERENDIP_KUBECONFIG")
	cfg, err := kubernetes.LoadConfig(kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	client, err := kubernetes.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	deployer, err := NewDeployer(client, kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHTTPS(deployer, HTTPSOptions{})
	wrote, err := h.EnsureConfirm(t.Context(), issuer, callback)
	if err != nil {
		t.Fatal(err)
	}
	again, err := h.EnsureConfirm(t.Context(), issuer, callback)
	if err != nil || again {
		t.Fatalf("again: wrote = %v, %v; want it there", again, err)
	}
	t.Logf("wrote: %v", wrote)
}
