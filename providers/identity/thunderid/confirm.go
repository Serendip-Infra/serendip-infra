package thunderid

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

// Proving again that it's you (spec 035 plan decision 35). ThunderID 1.0.4
// ignores prompt=login and max_age, and says a sign-in it reused happened
// just now, so only a flow that can't reuse one is proof. The
// serendip-confirm client has such a flow of its own, whatever becomes of
// the one people sign in with.
const (
	confirmHandle = "serendip-confirm"
	confirmNote   = "A person proving again that it's them, before Serendip shows a secret or opens a terminal. Keep it asking for the password each time."
)

// confirmFlow asks for the password each time, and nothing else gets through
// it.
func confirmFlow() map[string]any {
	return passwordFlow(confirmHandle, "Serendip: password again", "Enter your password again", "Continue")
}

// confirmClientDocument is the serendip-confirm client. It gets no refresh
// token, and what it does get lasts a minute: only the ID token of the
// moment is looked at.
func confirmClientDocument(flowID, redirectURI string) map[string]any {
	return map[string]any{
		"name":                      "Serendip: password again",
		"description":               confirmNote,
		"logoUrl":                   LogoURL,
		"type":                      "browser",
		"ouId":                      defaultOUID,
		"authFlowId":                flowID,
		"signOutFlowId":             defaultSignOutFlowID,
		"isRegistrationFlowEnabled": false,
		"allowedUserTypes":          []string{"Person"},
		"inboundAuthConfig": []any{map[string]any{"type": "oauth2", "config": map[string]any{
			"clientId":                ConfirmClientID,
			"redirectUris":            []string{redirectURI, LoopbackRedirectURI},
			"grantTypes":              []string{"authorization_code"},
			"responseTypes":           []string{"code"},
			"pkceRequired":            true,
			"tokenEndpointAuthMethod": "none",
			"publicClient":            true,
			"token": map[string]any{
				"accessToken": map[string]any{"userConfig": map[string]any{"validityPeriod": 60, "attributes": []string{}}},
				"idToken":     map[string]any{"validityPeriod": 60, "userAttributes": []string{}},
			},
		}}},
	}
}

// EnsureConfirm makes sure the serendip-confirm client exists, sends people
// back to redirectURI, or to the CLI (LoopbackRedirectURI, spec 040 plan
// decision 9), and has its own flow as it's written here. It signs in
// to the management API under issuer to look each time: a client moved to
// another flow, or a step added to this one, would let an earlier sign-in
// pass for a password, and can't be seen from outside. It answers whether it
// wrote.
func (h *HTTPS) EnsureConfirm(ctx context.Context, issuer, redirectURI string) (wrote bool, err error) {
	err = h.managing(ctx, []string{issuer}, func(hc *http.Client, token string) error {
		var err error
		wrote, err = writeConfirm(ctx, h.base, hc, token, redirectURI)
		return err
	})
	return wrote, err
}

func writeConfirm(ctx context.Context, base string, hc *http.Client, token, redirectURI string) (bool, error) {
	flow, wrote, err := putFlow(ctx, base, hc, token, confirmFlow(), func() error { return nil })
	if err != nil {
		return false, err
	}
	id, err := findApplication(ctx, base, hc, token, ConfirmClientID)
	if err != nil {
		return false, err
	}
	if id == "" {
		doc := confirmClientDocument(flow, redirectURI)
		// Its page looks like the serendip client's (design.go).
		if err := copyDesign(ctx, base, hc, token, doc); err != nil {
			return false, err
		}
		if err := callJSON(ctx, hc, http.MethodPost, base+"/applications", token, doc, nil); err != nil {
			return false, fmt.Errorf("thunderid: create the %s client: %w", ConfirmClientID, err)
		}
		return true, nil
	}
	appURL := base + "/applications/" + url.PathEscape(id)
	var app map[string]any
	if err := callJSON(ctx, hc, http.MethodGet, appURL, token, nil, &app); err != nil {
		return false, fmt.Errorf("thunderid: read the %s client: %w", ConfirmClientID, err)
	}
	cfg, err := oauthConfig(app)
	if err != nil {
		return false, err
	}
	changed := addURI(cfg, "redirectUris", redirectURI)
	changed = addURI(cfg, "redirectUris", LoopbackRedirectURI) || changed
	if app["authFlowId"] != flow {
		app["authFlowId"], changed = flow, true
	}
	if !changed {
		return wrote, nil
	}
	if err := callJSON(ctx, hc, http.MethodPut, appURL, token, app, nil); err != nil {
		return false, fmt.Errorf("thunderid: update the %s client: %w", ConfirmClientID, err)
	}
	return true, nil
}

func sameJSON(a, b any) bool {
	x, errA := json.Marshal(a)
	y, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(x, y)
}

// copyDesign has doc, a client to be created, use the serendip client's
// sign-in page.
func copyDesign(ctx context.Context, base string, hc *http.Client, token string, doc map[string]any) error {
	var app map[string]any
	if err := callJSON(ctx, hc, http.MethodGet, base+"/applications/"+clientAppID, token, nil, &app); err != nil {
		return fmt.Errorf("thunderid: read the %s client: %w", ClientID, err)
	}
	for _, key := range []string{"themeId", "layoutId"} {
		if id, _ := app[key].(string); id != "" {
			doc[key] = id
		}
	}
	return nil
}
