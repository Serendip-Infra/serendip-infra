package thunderid

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	confirmNote   = "A person proving again that it's them, before Serendip shows a secret. Keep it asking for the password each time."
)

// confirmFlow asks for the password, checks it and is done: no way to use
// an earlier sign-in, to register or to reset a password.
func confirmFlow() map[string]any {
	field := func(id, name, kind string) map[string]any {
		return map[string]any{"id": id, "ref": name, "type": kind, "required": true,
			"label":       "{{ t(signin:forms.credentials.fields." + name + ".label) }}",
			"placeholder": "{{ t(signin:forms.credentials.fields." + name + ".placeholder) }}"}
	}
	input := func(ref, name, kind string) map[string]any {
		return map[string]any{"ref": ref, "identifier": name, "type": kind, "required": true}
	}
	run := func(id, executor, next string) map[string]any {
		return map[string]any{"id": id, "type": "TASK_EXECUTION", "executor": map[string]any{"name": executor}, "onSuccess": next}
	}
	check := run("credentials_auth", "CredentialsAuthExecutor", "authorization_check")
	check["onIncomplete"] = "prompt_credentials"
	return map[string]any{
		"handle": confirmHandle, "name": "Serendip: password again", "flowType": "AUTHENTICATION",
		"nodes": []any{
			map[string]any{"id": "start", "type": "START", "onSuccess": "prompt_credentials"},
			map[string]any{
				"id": "prompt_credentials", "type": "PROMPT",
				"meta": map[string]any{"components": []any{
					map[string]any{"id": "image", "type": "IMAGE", "category": "DISPLAY", "resourceType": "ELEMENT", "height": "60", "width": "",
						"src": "{{ meta(application.logoUrl) }}", "alt": "{{ t(signin:images.app_logo.alt) }}"},
					map[string]any{"id": "text_001", "type": "TEXT", "variant": "HEADING_1", "align": "center", "label": "Enter your password again"},
					map[string]any{"id": "block_001", "type": "BLOCK", "components": []any{
						field("input_001", "username", "TEXT_INPUT"),
						field("input_002", "password", "PASSWORD_INPUT"),
						map[string]any{"id": credentialsAction, "type": "ACTION", "variant": "PRIMARY", "eventType": "SUBMIT", "label": "Continue"},
					}},
				}},
				"prompts": []any{map[string]any{
					"action": map[string]any{"ref": credentialsAction, "nextNode": "credentials_auth"},
					"inputs": []any{input("input_001", "username", "TEXT_INPUT"), input("input_002", "password", "PASSWORD_INPUT")},
				}},
			},
			check,
			run("authorization_check", "AuthorizationExecutor", "auth_assert"),
			run("auth_assert", "AuthAssertExecutor", "end"),
			map[string]any{"id": "end", "type": "END"},
		},
	}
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
			"redirectUris":            []string{redirectURI},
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
// back to redirectURI and has its own flow as it's written here. It signs in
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
	flow, wrote, err := putConfirmFlow(ctx, base, hc, token)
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

// putConfirmFlow has the flow be as it's written here, and answers its ID
// and whether it wrote.
func putConfirmFlow(ctx context.Context, base string, hc *http.Client, token string) (string, bool, error) {
	type flow struct {
		ID     string `json:"id"`
		Handle string `json:"handle"`
		Type   string `json:"flowType"`
	}
	var list struct {
		Flows []flow `json:"flows"`
	}
	if err := callJSON(ctx, hc, http.MethodGet, base+"/flows?limit=100", token, nil, &list); err != nil {
		return "", false, fmt.Errorf("thunderid: list the sign-in flows: %w", err)
	}
	want := confirmFlow()
	for _, f := range list.Flows {
		if f.Handle != confirmHandle || f.Type != want["flowType"] {
			continue
		}
		flowURL := base + "/flows/" + url.PathEscape(f.ID)
		var have map[string]any
		if err := callJSON(ctx, hc, http.MethodGet, flowURL, token, nil, &have); err != nil {
			return "", false, fmt.Errorf("thunderid: read the password-again flow: %w", err)
		}
		// 1.0.4 answers the nodes just as they were sent.
		if sameJSON(have["nodes"], want["nodes"]) {
			return f.ID, false, nil
		}
		if err := callJSON(ctx, hc, http.MethodPut, flowURL, token, want, nil); err != nil {
			return "", false, fmt.Errorf("thunderid: update the password-again flow: %w", err)
		}
		return f.ID, true, nil
	}
	var made flow
	if err := callJSON(ctx, hc, http.MethodPost, base+"/flows", token, want, &made); err != nil {
		return "", false, fmt.Errorf("thunderid: create the password-again flow: %w", err)
	}
	if made.ID == "" {
		return "", false, errors.New("thunderid: create the password-again flow: no ID answered")
	}
	return made.ID, true, nil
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
