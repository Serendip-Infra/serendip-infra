package thunderid

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// The flows Serendip has in ThunderID, beside the password-again one
// (confirm.go). Each was tried on 1.0.4 first
// (specs/040-people-and-sign-in/testdata/trials).
const (
	signInHandle  = "serendip-sign-in"
	linkHandle    = "serendip-link"
	signOutHandle = "serendip-sign-out"

	// linkStamp is the attribute of a person that says which link to set a
	// password is theirs: a new link changes it, so an earlier one is
	// refused (spec 040 plan decision 3).
	linkStamp = "serendip_link"
	// signInStamp is the attribute that tells a person's sign-ins apart:
	// tokens carry the one from their sign-in, renewed or exchanged ones too.
	signInStamp = "serendip_signin"
	// linkMakeAction has the link flow make a link for the person and stamp
	// it's given.
	linkMakeAction = "make"

	// removeFlowID is ThunderID's own flow that removes a person: out of
	// their groups, with their sign-ins.
	removeFlowID = "01900000-0000-7000-8000-000000000077"

	// userScope is the permission that managing people takes in ThunderID.
	userScope = "system:user"
)

type node = map[string]any

const (
	flowPath     = "/flow/execute"
	flowsPath    = "/flows?limit=100"
	flowComplete = "COMPLETE"
)

// flowStep is what ThunderID answers to a step of a flow.
type flowStep struct {
	ExecutionID    string `json:"executionId"`
	ChallengeToken string `json:"challengeToken"`
	Status         string `json:"flowStatus"`
	Assertion      string `json:"assertion"`
	Data           struct {
		Inputs []struct {
			Name string `json:"identifier"`
		} `json:"inputs"`
		Actions []struct {
			Ref string `json:"ref"`
		} `json:"actions"`
		Additional struct {
			InviteLink string `json:"inviteLink"`
		} `json:"additionalData"`
	} `json:"data"`
	Error struct {
		Code    string `json:"code"`
		Message struct {
			Key string `json:"key"`
		} `json:"message"`
	} `json:"error"`
}

func startNode(next string) node { return node{"id": "start", "type": "START", "onSuccess": next} }
func endNode() node              { return node{"id": "end", "type": "END"} }

func taskNode(id, executor, next string) node {
	return node{"id": id, "type": "TASK_EXECUTION", "executor": node{"name": executor}, "onSuccess": next}
}

// taskNodeWith is a step with a mode ("" for none) and inputs of its own.
func taskNodeWith(id, executor, mode, next string, inputs ...any) node {
	n := taskNode(id, executor, next)
	e := n["executor"].(node)
	if mode != "" {
		e["mode"] = mode
	}
	if len(inputs) > 0 {
		e["inputs"] = inputs
	}
	return n
}

// permissionNode ends the flow for a caller without ThunderID's permission
// to manage people.
func permissionNode(next string) node {
	n := taskNode("permission", "PermissionValidator", next)
	n["properties"] = node{"requiredScopes": []any{userScope}}
	return n
}

func flowInput(ref, name, kind string) node {
	return node{"ref": ref, "identifier": name, "type": kind, "required": true}
}

func pageText(id, variant, label string) node {
	return node{"id": id, "type": "TEXT", "variant": variant, "align": "center", "label": label}
}

// signInName is what the page's one field is sent as. ThunderID 1.0.4 looks a
// person up by one attribute (its #2105), but a lookup step can be told which
// attribute a value of this name stands for. A username can't hold "@"
// (core/identity), so nobody's username is somebody else's email.
const signInName = "login_hint"

// passwordFlow asks for an email or a username and the password, checks them
// and is done: no way to use an earlier sign-in, to register or to reset a
// password. What's typed is looked up as an email, then as a username; the
// password is checked for the person found. Each try looks them up anew.
func passwordFlow(handle, name, title, button string) map[string]any {
	const prompt = "prompt_credentials"
	lookup := func(id, mode, attribute, next string) node {
		n := taskNodeWith(id, "IdentifyingExecutor", mode, next)
		n["properties"] = node{"loginHintAttribute": attribute}
		return n
	}
	// A lookup that finds nobody can only go back to the page, so the email is
	// first asked about, which always goes on and says what it found.
	isEmail := lookup("is_email", "check_state", "email", "by_email")
	byEmail := lookup("by_email", "identify", "email", "credentials_auth")
	byEmail["onFailure"] = prompt
	byEmail["condition"] = node{"key": "{{ctx(entityState)}}", "value": "exists", "onSkip": "by_username"}
	byUsername := lookup("by_username", "identify", "username", "credentials_auth")
	byUsername["onFailure"] = prompt
	verify := taskNodeWith("credentials_auth", "CredentialsAuthExecutor", "", "authorization_check", flowInput("input_002", "password", "PASSWORD_INPUT"))
	verify["onIncomplete"] = prompt
	return map[string]any{"handle": handle, "name": name, "flowType": "AUTHENTICATION", "nodes": []any{
		startNode(prompt),
		node{
			"id": prompt, "type": "PROMPT",
			"meta": node{"components": []any{
				node{"id": "image_001", "type": "IMAGE", "category": "DISPLAY", "resourceType": "ELEMENT", "height": "60", "width": "",
					"src": "{{ meta(application.logoUrl) }}", "alt": "{{ t(signin:images.app_logo.alt) }}"},
				pageText("text_001", "HEADING_1", title),
				node{"id": "block_001", "type": "BLOCK", "components": []any{
					node{"id": "input_001", "ref": signInName, "type": "TEXT_INPUT", "required": true,
						"label": "Email or username", "placeholder": "Enter your email or username"},
					node{"id": "input_002", "ref": "password", "type": "PASSWORD_INPUT", "required": true,
						"label":       "{{ t(signin:forms.credentials.fields.password.label) }}",
						"placeholder": "{{ t(signin:forms.credentials.fields.password.placeholder) }}"},
					node{"id": credentialsAction, "type": "ACTION", "variant": "PRIMARY", "eventType": "SUBMIT", "label": button},
				}},
			}},
			"prompts": []any{node{
				"action": node{"ref": credentialsAction, "nextNode": "is_email"},
				"inputs": []any{flowInput("input_001", signInName, "TEXT_INPUT"), flowInput("input_002", "password", "PASSWORD_INPUT")},
			}},
		},
		isEmail, byEmail, byUsername, verify,
		taskNode("authorization_check", "AuthorizationExecutor", "auth_assert"),
		taskNode("auth_assert", "AuthAssertExecutor", "end"),
		endNode(),
	}}
}

// signInFlow is the sign-in of the console and the CLI: like ThunderID's
// default one, by email too, without the links to register and to reset a password
// that Serendip's clients never had on. Under the form are the privacy and
// terms links that are set (spec 040 plan decision 10).
func signInFlow(links resource.SignInSettingsSpec) map[string]any {
	f := passwordFlow(signInHandle, "Serendip: sign in",
		"{{ t(signin:forms.credentials.title) }}", "{{ t(signin:forms.credentials.actions.submit.label) }}")
	if label := linksHTML(links); label != "" {
		for _, n := range f["nodes"].([]any) {
			page, ok := n.(node)
			if !ok || page["type"] != "PROMPT" {
				continue
			}
			meta := page["meta"].(node)
			meta["components"] = append(meta["components"].([]any),
				node{"id": page["id"].(string) + "_links", "type": "RICH_TEXT", "category": "DISPLAY", "resourceType": "ELEMENT", "label": label})
		}
	}
	return f
}

// linksHTML is the links as the page's rich text, "" for none. They open
// beside the page, so nobody loses their place in the sign-in; ThunderID adds
// rel="noopener noreferrer" and leaves out what isn't a web address.
func linksHTML(links resource.SignInSettingsSpec) string {
	var out []string
	for _, l := range []struct{ text, address string }{{"Privacy", links.PrivacyURL}, {"Terms", links.TermsURL}} {
		if l.address != "" {
			out = append(out, `<a href="`+html.EscapeString(l.address)+`" target="_blank" class="rich-text-link">`+l.text+`</a>`)
		}
	}
	if len(out) == 0 {
		return ""
	}
	return `<p class="rich-text-paragraph rich-text-align-center">` + strings.Join(out, " · ") + `</p>`
}

// linkFlow makes a link with which a person who exists sets their password,
// and is what the link opens. Only a caller who may manage people gets past
// its first step. The person's stamp is checked when the link is opened and
// again when the password is saved.
func linkFlow() map[string]any {
	person := func() []any {
		return []any{flowInput("input_username", "username", "TEXT_INPUT"), flowInput("input_stamp", linkStamp, "TEXT_INPUT")}
	}
	find := func(id, next string) node { return taskNodeWith(id, "IdentifyingExecutor", "", next, person()...) }
	return map[string]any{
		"handle": linkHandle, "name": "Serendip: link to set a password", "flowType": "USER_ONBOARDING",
		"nodes": []any{
			startNode("permission"),
			permissionNode("who"),
			node{"id": "who", "type": "PROMPT", "prompts": []any{
				node{"inputs": person(), "action": node{"ref": linkMakeAction, "nextNode": "find"}},
				// ThunderID insists that a flow of this kind can create a
				// person. Serendip never goes this way (RP-371).
				node{"action": node{"ref": "unused", "nextNode": "unused_type"}},
			}},
			taskNode("unused_type", "UserTypeResolver", "unused_create"),
			taskNode("unused_create", "ProvisioningExecutor", "end"),
			find("find", "generate"),
			taskNodeWith("generate", "InviteExecutor", "generate", "made"),
			// Whoever made the link sees this. What follows it starts from
			// here each time, so the link can be opened again until it's
			// used, and after ThunderID restarts (T001).
			node{"id": "made", "type": "PROMPT", "next": "verify",
				"meta": node{"components": []any{pageText("made_text", "HEADING_6", "The link is ready")}}},
			taskNodeWith("verify", "InviteExecutor", "verify", "still_theirs", flowInput("input_token", "inviteToken", "HIDDEN")),
			find("still_theirs", "prompt_password"),
			node{"id": "prompt_password", "type": "PROMPT",
				"meta": node{"components": []any{
					pageText("title", "HEADING_1", "Choose your password"),
					node{"id": "block", "type": "BLOCK", "components": []any{
						node{"id": "input_password", "ref": "password", "type": "PASSWORD_INPUT", "required": true,
							"label":       "{{ t(signin:forms.credentials.fields.password.label) }}",
							"placeholder": "{{ t(signin:forms.credentials.fields.password.placeholder) }}"},
						node{"id": "set", "type": "ACTION", "variant": "PRIMARY", "eventType": "SUBMIT", "label": "Set password"},
					}},
				}},
				"prompts": []any{node{"inputs": []any{flowInput("input_password", "password", "PASSWORD_INPUT")},
					"action": node{"ref": "set", "nextNode": "latest"}}}},
			find("latest", "save"),
			taskNode("save", "CredentialSetter", "saved"),
			// Without a page that says so, ThunderID's leaves the form as it
			// was, as if nothing had happened (T016). Only the end follows it,
			// and a used link doesn't open it again.
			node{"id": "saved", "type": "PROMPT", "next": "end",
				"meta": node{"components": []any{
					pageText("saved_title", "HEADING_1", "Your password is set"),
					pageText("saved_text", "BODY_1", "You can close this page and sign in."),
				}}},
			endNode(),
		},
	}
}

// signOutFlow ends the browser sign-ins of the person it's given. Only a
// caller who may manage people gets past its first step.
func signOutFlow() map[string]any {
	plan := taskNodeWith("plan", "PreDeleteExecutor", "revoke_all", "sessions")
	plan["onFailure"] = "failed"
	return map[string]any{
		"handle": signOutHandle, "name": "Serendip: end a person's sign-ins", "flowType": "ADMINISTRATION",
		"nodes": []any{
			startNode("permission"),
			permissionNode("plan"),
			plan,
			taskNode("sessions", "SessionRevocationExecutor", "end"),
			// ThunderID insists on the step that revokes tokens, which would
			// refuse later sign-ins' too. It's behind a question nobody
			// answers, asked when the first step failed.
			node{"id": "failed", "type": "PROMPT", "prompts": []any{node{"action": node{"ref": "unused", "nextNode": "unused_tokens"}}}},
			taskNode("unused_tokens", "CriteriaRevocationExecutor", "end"),
			endNode(),
		},
	}
}

type flowList struct {
	Flows []struct {
		ID     string `json:"id"`
		Handle string `json:"handle"`
		Type   string `json:"flowType"`
	} `json:"flows"`
}

// find answers the ID of the flow with want's handle and type, "" for none.
func (l flowList) find(want map[string]any) string {
	for _, f := range l.Flows {
		if f.Handle == want["handle"] && f.Type == want["flowType"] {
			return f.ID
		}
	}
	return ""
}

// putFlow has want be the flow of its handle and type, and answers its ID
// and whether it wrote. It calls begin before it writes, and doesn't if that
// fails.
func putFlow(ctx context.Context, base string, hc *http.Client, token string, want map[string]any, begin func() error) (string, bool, error) {
	handle := want["handle"]
	var list flowList
	if err := callJSON(ctx, hc, http.MethodGet, base+flowsPath, token, nil, &list); err != nil {
		return "", false, fmt.Errorf("thunderid: list the flows: %w", err)
	}
	if id := list.find(want); id != "" {
		flowURL := base + "/flows/" + url.PathEscape(id)
		var have map[string]any
		if err := callJSON(ctx, hc, http.MethodGet, flowURL, token, nil, &have); err != nil {
			return "", false, fmt.Errorf("thunderid: read the %s flow: %w", handle, err)
		}
		// 1.0.4 answers the nodes just as they were sent.
		if sameJSON(have["nodes"], want["nodes"]) {
			return id, false, nil
		}
		if err := begin(); err != nil {
			return "", false, err
		}
		if err := callJSON(ctx, hc, http.MethodPut, flowURL, token, want, nil); err != nil {
			return "", false, fmt.Errorf("thunderid: update the %s flow: %w", handle, err)
		}
		return id, true, nil
	}
	if err := begin(); err != nil {
		return "", false, err
	}
	var made struct {
		ID string `json:"id"`
	}
	if err := callJSON(ctx, hc, http.MethodPost, base+"/flows", token, want, &made); err != nil {
		return "", false, fmt.Errorf("thunderid: create the %s flow: %w", handle, err)
	}
	if made.ID == "" {
		return "", false, errors.New("thunderid: create a flow: no ID answered")
	}
	return made.ID, true, nil
}
