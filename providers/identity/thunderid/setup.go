package thunderid

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log"
	"net/http"
	"net/url"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// What Serendip sets up in ThunderID for people and sign-in, and keeps as it
// should be (spec 040 plan decision 2). The credential's own role isn't
// here: signing in for this proves it, and credential.go makes it again.
const (
	personTypeID = "01900000-0000-7000-8000-000000000010"
	// linkLifetime is how long a link to set a password works, in seconds.
	linkLifetime = 24 * 60 * 60
)

// The names EnsureSetup gives what it changed, for Activity.
const (
	SetupLinkStamp    = "the person's link stamp"
	SetupSignInStamp  = "the person's sign-in stamp"
	SetupTokenStamp   = "the sign-in stamp in tokens"
	SetupLinkFlow     = "the link flow"
	SetupLinkSettings = "the link flow's use and lifetime"
	SetupSignOutFlow  = "the sign-out flow"
	SetupSignInFlow   = "the sign-in flow"
	SetupSignInUse    = "which sign-in flow is used"
	SetupOrganization = "the organisation's name"
)

// SetupRecorder writes to the audit log that what (one of the names above)
// is about to be changed, and with done that it was.
type SetupRecorder func(ctx context.Context, what string, done bool) error

// SetupWanted is what of the setup is chosen in Serendip.
type SetupWanted struct {
	// Organization names ThunderID's organisation unit; "" leaves the name
	// it has.
	Organization string
	// Links are what the sign-in page links to.
	Links resource.SignInSettingsSpec
}

// EnsureSetup has everything Serendip needs in ThunderID be there and as
// it's written here. Nothing is written unless record noted it first.
func (h *HTTPS) EnsureSetup(ctx context.Context, issuer string, want SetupWanted, record SetupRecorder) error {
	return h.managing(ctx, []string{issuer}, func(hc *http.Client, token string) error {
		return writeSetup(ctx, h.base, hc, token, issuer, want, record)
	})
}

// EnsureSignInLinks is EnsureSetup's part about the sign-in page, for links
// that were just set. It answers false when a client of Serendip's signs
// people in through another flow, which is the operator's and is left alone.
func (h *HTTPS) EnsureSignInLinks(ctx context.Context, issuer string, links resource.SignInSettingsSpec, record SetupRecorder) (shown bool, err error) {
	err = h.managing(ctx, []string{issuer}, func(hc *http.Client, token string) error {
		var err error
		shown, err = writeSignInLinks(ctx, h.base, hc, token, links, record)
		return err
	})
	return shown && err == nil, err
}

func writeSignInLinks(ctx context.Context, base string, hc *http.Client, token string, links resource.SignInSettingsSpec, record SetupRecorder) (bool, error) {
	flow := ""
	if err := runSteps(ctx, record, signInSteps(ctx, base, hc, token, links, &flow)); err != nil {
		return false, err
	}
	for _, clientID := range []string{DelegateClientID, ClientID} {
		id, err := findApplication(ctx, base, hc, token, clientID)
		if err != nil {
			return false, err
		}
		if id == "" {
			continue // an install from before it existed
		}
		var app struct {
			Flow string `json:"authFlowId"`
		}
		if err := callJSON(ctx, hc, http.MethodGet, base+"/applications/"+url.PathEscape(id), token, nil, &app); err != nil {
			return false, fmt.Errorf("thunderid: read the %s client: %w", clientID, err)
		}
		if app.Flow != flow {
			return false, nil
		}
	}
	return true, nil
}

// setupStep puts one thing right. do calls begin before a write, and answers
// whether it wrote.
type setupStep struct {
	name string
	do   func(begin func() error) (bool, error)
}

func runSteps(ctx context.Context, record SetupRecorder, steps []setupStep) error {
	for _, step := range steps {
		if err := recordedStep(ctx, record, step.name, step.do); err != nil {
			return err
		}
	}
	return nil
}

// signInSteps are the sign-in flow, whose ID goes to flow, and its use.
func signInSteps(ctx context.Context, base string, hc *http.Client, token string, links resource.SignInSettingsSpec, flow *string) []setupStep {
	return []setupStep{
		{SetupSignInFlow, func(b func() error) (wrote bool, err error) {
			*flow, wrote, err = putFlow(ctx, base, hc, token, signInFlow(links), b)
			return wrote, err
		}},
		{SetupSignInUse, func(b func() error) (bool, error) { return useSignInFlow(ctx, base, hc, token, *flow, b) }},
	}
}

func writeSetup(ctx context.Context, base string, hc *http.Client, token, issuer string, want SetupWanted, record SetupRecorder) error {
	type begin = func() error
	flow := func(want map[string]any) func(begin) (bool, error) {
		return func(b begin) (bool, error) {
			_, wrote, err := putFlow(ctx, base, hc, token, want, b)
			return wrote, err
		}
	}
	signIn := ""
	steps := []setupStep{
		// First, so nothing else that fails keeps an address there.
		{SetupConsoleAddress, func(b begin) (bool, error) { return dropLocalConsoles(ctx, base, hc, token, issuer, b) }},
		{SetupLinkStamp, func(b begin) (bool, error) {
			return putPersonAttribute(ctx, base, hc, token, linkStamp, "Serendip: password link", b)
		}},
		{SetupSignInStamp, func(b begin) (bool, error) {
			return putPersonAttribute(ctx, base, hc, token, signInStamp, "Serendip: sign-in", b)
		}},
		// Before the sign-out flow: without that, no new stamp is given out, and
		// one that the tokens don't carry would keep its person out.
		{SetupTokenStamp, func(b begin) (bool, error) { return stampTokens(ctx, base, hc, token, b) }},
		{SetupLinkFlow, flow(linkFlow())},
		{SetupLinkSettings, func(b begin) (bool, error) { return putLinkSettings(ctx, base, hc, token, b) }},
		{SetupSignOutFlow, flow(signOutFlow())},
	}
	steps = append(steps, signInSteps(ctx, base, hc, token, want.Links, &signIn)...)
	steps = append(steps, setupStep{SetupOrganization, func(b begin) (bool, error) {
		return nameOrganization(ctx, base, hc, token, want.Organization, b)
	}})
	return runSteps(ctx, record, steps)
}

// recordedStep runs do, which calls begin before its first write and answers
// whether it wrote, with an entry in Activity before and one after. No entry,
// no write.
func recordedStep(ctx context.Context, record SetupRecorder, name string, do func(begin func() error) (bool, error)) error {
	begun := false
	wrote, err := do(func() error {
		if begun {
			return nil // one entry, however many writes
		}
		begun = true
		if err := record(ctx, name, false); err != nil {
			return fmt.Errorf("thunderid: %s: not recorded, so not changed: %w", name, err)
		}
		return nil
	})
	if err != nil || !wrote {
		return err
	}
	log.Printf("thunderid: set up %s", name)
	// It's done, whatever becomes of the caller.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer cancel()
	if err := record(rctx, name, true); err != nil {
		log.Printf("thunderid: Activity says that %s is being changed, not yet that it was: %v", name, err)
	}
	return nil
}

// putPersonAttribute has people have the optional text attribute name. One
// that's there is left alone.
func putPersonAttribute(ctx context.Context, base string, hc *http.Client, token, name, label string, begin func() error) (bool, error) {
	typeURL := base + "/user-types/" + personTypeID
	var have map[string]any
	if err := callJSON(ctx, hc, http.MethodGet, typeURL, token, nil, &have); err != nil {
		return false, fmt.Errorf("thunderid: read what's kept of a person: %w", err)
	}
	schema, ok := have["schema"].(map[string]any)
	if !ok {
		return false, errors.New("thunderid: what's kept of a person has no schema")
	}
	if a, ok := schema[name].(map[string]any); ok && a["type"] == "string" && a["required"] != true && a["unique"] != true && a["credential"] != true {
		return false, nil
	}
	if err := begin(); err != nil {
		return false, err
	}
	schema[name] = map[string]any{"displayName": label, "required": false, "type": "string"}
	delete(have, "id")
	if err := callJSON(ctx, hc, http.MethodPut, typeURL, token, have, nil); err != nil {
		return false, fmt.Errorf("thunderid: add %s to what's kept of a person: %w", name, err)
	}
	return true, nil
}

// putLinkSettings has the link flow be the one ThunderID starts for a new
// person, since 1.0.4 starts a flow of that kind in no other way, and has
// links last linkLifetime.
func putLinkSettings(ctx context.Context, base string, hc *http.Client, token string, begin func() error) (bool, error) {
	settingsURL := base + "/server-config/flow"
	var have struct {
		Writable map[string]any `json:"writable"`
		Merged   map[string]any `json:"merged"`
	}
	if err := callJSON(ctx, hc, http.MethodGet, settingsURL, token, nil, &have); err != nil {
		return false, fmt.Errorf("thunderid: read the flows' settings: %w", err)
	}
	const key = "userOnboardingFlow"
	if m, _ := have.Merged[key].(map[string]any); m["defaultHandle"] == linkHandle && m["expirySeconds"] == float64(linkLifetime) {
		return false, nil
	}
	if err := begin(); err != nil {
		return false, err
	}
	if have.Writable == nil {
		have.Writable = map[string]any{}
	}
	link, _ := have.Writable[key].(map[string]any)
	if link == nil {
		link = map[string]any{}
	}
	link["defaultHandle"], link["expirySeconds"] = linkHandle, linkLifetime
	have.Writable[key] = link
	if err := callJSON(ctx, hc, http.MethodPut, settingsURL, token, have.Writable, nil); err != nil {
		return false, fmt.Errorf("thunderid: use the link flow: %w", err)
	}
	return true, nil
}

// stampTokens has the access tokens of Serendip's clients carry the sign-in
// stamp.
func stampTokens(ctx context.Context, base string, hc *http.Client, token string, begin func() error) (wrote bool, err error) {
	for _, clientID := range []string{DelegateClientID, ClientID} {
		id, err := findApplication(ctx, base, hc, token, clientID)
		if err != nil {
			return wrote, err
		}
		if id == "" {
			continue // an install from before it existed
		}
		appURL := base + "/applications/" + url.PathEscape(id)
		var app map[string]any
		if err := callJSON(ctx, hc, http.MethodGet, appURL, token, nil, &app); err != nil {
			return wrote, fmt.Errorf("thunderid: read the %s client: %w", clientID, err)
		}
		cfg, err := oauthConfig(app)
		if err != nil {
			return wrote, err
		}
		added, err := addTokenAttributes(cfg, []string{signInStamp})
		if err != nil {
			return wrote, err
		}
		if !added {
			continue
		}
		if err := begin(); err != nil {
			return wrote, err
		}
		if err := callJSON(ctx, hc, http.MethodPut, appURL, token, app, nil); err != nil {
			return wrote, fmt.Errorf("thunderid: update the %s client: %w", clientID, err)
		}
		wrote = true
	}
	return wrote, nil
}

// useSignInFlow has Serendip's clients sign people in through flow, where
// they use ThunderID's default one. Another flow is the operator's own, and
// so is a default one they edited: it may ask for more than ours does, so
// neither is replaced.
func useSignInFlow(ctx context.Context, base string, hc *http.Client, token, flow string, begin func() error) (wrote bool, err error) {
	for _, clientID := range []string{DelegateClientID, ClientID} {
		id, err := findApplication(ctx, base, hc, token, clientID)
		if err != nil {
			return wrote, err
		}
		if id == "" {
			continue // an install from before it existed
		}
		appURL := base + "/applications/" + url.PathEscape(id)
		var app map[string]any
		if err := callJSON(ctx, hc, http.MethodGet, appURL, token, nil, &app); err != nil {
			return wrote, fmt.Errorf("thunderid: read the %s client: %w", clientID, err)
		}
		if app["authFlowId"] != defaultAuthFlowID {
			continue
		}
		var shipped struct {
			Version int `json:"activeVersion"`
		}
		if err := callJSON(ctx, hc, http.MethodGet, base+"/flows/"+defaultAuthFlowID, token, nil, &shipped); err != nil {
			return wrote, fmt.Errorf("thunderid: read the default sign-in flow: %w", err)
		}
		if shipped.Version != 1 {
			log.Printf("thunderid: the %s client keeps ThunderID's default sign-in flow, which was edited", clientID)
			continue
		}
		if err := begin(); err != nil {
			return wrote, err
		}
		app["authFlowId"] = flow
		if err := callJSON(ctx, hc, http.MethodPut, appURL, token, app, nil); err != nil {
			return wrote, fmt.Errorf("thunderid: update the %s client: %w", clientID, err)
		}
		wrote = true
	}
	return wrote, nil
}

// nameOrganization gives ThunderID's organisation unit the name, "" for none
// to give.
func nameOrganization(ctx context.Context, base string, hc *http.Client, token, name string, begin func() error) (bool, error) {
	if name == "" {
		return false, nil
	}
	unitURL := base + "/organization-units/" + defaultOUID
	var unit map[string]any
	if err := callJSON(ctx, hc, http.MethodGet, unitURL, token, nil, &unit); err != nil {
		return false, fmt.Errorf("thunderid: read the organisation: %w", err)
	}
	// 1.0.4 answers these two escaped for HTML, and escapes what it's sent.
	for _, key := range []string{"name", "description"} {
		if s, ok := unit[key].(string); ok {
			unit[key] = html.UnescapeString(s)
		}
	}
	if unit["name"] == name {
		return false, nil
	}
	if err := begin(); err != nil {
		return false, err
	}
	unit["name"] = name
	for _, key := range []string{"id", "createdAt", "updatedAt"} {
		delete(unit, key)
	}
	if err := callJSON(ctx, hc, http.MethodPut, unitURL, token, unit, nil); err != nil {
		return false, fmt.Errorf("thunderid: name the organisation: %w", err)
	}
	return true, nil
}
