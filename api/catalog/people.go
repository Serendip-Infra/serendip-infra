package catalog

import (
	"errors"
	"fmt"
	"strings"
)

// People and groups at the identity provider, one's own account and the
// sign-in page's links (spec 040). MCP gets the four reads and nothing else:
// who can sign in, and what they reach, is a person's to change.

func peopleOperations() []Operation {
	person, group := id("Person"), id("Group")
	member := Param{Name: "person", In: InPath, Required: true, Description: "Person ID"}
	page := []Param{
		{Name: "offset", In: InQuery, Type: Integer, Max: 1_000_000, Description: "How many to skip"},
		{Name: "limit", In: InQuery, Type: Integer, Max: 100, MCPMax: 50, Description: "How many to return, at most 100 (50 when omitted)"},
	}
	search := func(what string) []Param {
		return append([]Param{{Name: "q", In: InQuery, Description: "Only " + what + " matching this text"}}, page...)
	}
	return []Operation{
		{Name: "people_list", CLI: []string{"people", "list"}, MCP: true,
			Summary: "The people who can sign in: username, name, email, when they last used Serendip, and who is blocked or being removed, a page at a time",
			Method:  "GET", Path: "/v1/people", Params: search("people"), Hints: Hints{ReadOnly: true}},
		{Name: "people_get", CLI: []string{"people", "get"}, MCP: true,
			Summary: "One person, with the groups they're directly in and how far ending their earlier sign-ins got. Their roles are in access assignments list",
			Method:  "GET", Path: "/v1/people/{id}", Params: []Param{person}, Hints: Hints{ReadOnly: true}},
		{Name: "people_add", CLI: []string{"people", "add"},
			Summary: "Add a person, and print the link they choose their password with. It's shown only now and works once: send it to them privately",
			Method:  "POST", Path: "/v1/people",
			Params: []Param{
				{Name: "username", In: InField, Required: true, Description: "What they sign in as"},
				{Name: "name", In: InField, Description: "Their name"},
				{Name: "email", In: InField, Required: true, Description: "Their email address"},
				{Name: "group", In: InField, Repeat: true, Description: "ID of a group to put them in"},
				{Name: "role", In: InField, Repeat: true, Description: `A role to give them, as ROLE_ID or ROLE_ID@SCOPE, such as ROLE_ID@Project/0190…; the scope is "/" when omitted (access roles list has the IDs)`},
			},
			body: newPersonBody},
		{Name: "people_password_link", CLI: []string{"people", "password-link"},
			Summary: "Make a link a person chooses a new password with, and print it. It's shown only now and works once; earlier links stop working, and their password works until they use it",
			Method:  "POST", Path: "/v1/people/{id}/passwordLink", Params: []Param{person}},
		{Name: "people_block", CLI: []string{"people", "block"},
			Summary: "Block a person: their next request is refused everywhere, and their open terminals close. Their roles and groups stay",
			Method:  "POST", Path: "/v1/people/{id}/block", Params: []Param{person}, Hints: Hints{Destructive: true, Idempotent: true}},
		{Name: "people_unblock", CLI: []string{"people", "unblock"},
			Summary: "Unblock a person. They sign in again, with the roles and groups they had",
			Method:  "POST", Path: "/v1/people/{id}/unblock", Params: []Param{person}, Hints: Hints{Idempotent: true}},
		{Name: "people_sign_out", CLI: []string{"people", "sign-out"},
			Summary: "Sign a person out everywhere. They can sign in again",
			Method:  "POST", Path: "/v1/people/{id}/signOut", Params: []Param{person}, Hints: Hints{Destructive: true}},
		{Name: "people_remove", CLI: []string{"people", "remove"},
			Summary: "Remove a person, with their role assignments. Recorded as an Approval. Refused while they sponsor agents, or when no Owner would be left",
			Method:  "DELETE", Path: "/v1/people/{id}", Params: []Param{person}, Hints: Hints{Destructive: true, Idempotent: true}},

		{Name: "groups_list", CLI: []string{"groups", "list"}, MCP: true,
			Summary: "The groups people can be in, a page at a time. providerManaged ones control the identity provider itself, and can't be changed here",
			Method:  "GET", Path: "/v1/groups", Params: search("groups"), Hints: Hints{ReadOnly: true}},
		{Name: "groups_get", CLI: []string{"groups", "get"}, MCP: true,
			Summary: "One group, with a page of its members. Its roles are in access assignments list",
			Method:  "GET", Path: "/v1/groups/{id}", Params: append([]Param{group}, page...), Hints: Hints{ReadOnly: true}},
		{Name: "groups_create", CLI: []string{"groups", "create"},
			Summary: "Create a group. Its name can't be changed later",
			Method:  "POST", Path: "/v1/groups",
			Params: []Param{{Name: "name", In: InField, Required: true, Description: "The group's name"},
				{Name: "description", In: InField, Description: "What it's for"}}},
		{Name: "groups_update", CLI: []string{"groups", "update"},
			Summary: "Change a group's description",
			Method:  "PUT", Path: "/v1/groups/{id}",
			Params: []Param{group, {Name: "description", In: InField, Required: true, Description: `What it's for; "" for none`}}, Hints: Hints{Idempotent: true}},
		{Name: "groups_delete", CLI: []string{"groups", "delete"},
			Summary: "Delete a group, with its role assignments; its members stay. Recorded as an Approval. Refused when no Owner would be left",
			Method:  "DELETE", Path: "/v1/groups/{id}", Params: []Param{group}, Hints: Hints{Destructive: true, Idempotent: true}},
		{Name: "groups_members_add", CLI: []string{"groups", "members", "add"},
			Summary: "Put a person in a group. It counts from their next request. When the group brings roles, unused password links of theirs stop working (passwordLinksCancelled): make a new one",
			Method:  "PUT", Path: "/v1/groups/{id}/members/{person}", Params: []Param{group, member}, Hints: Hints{Idempotent: true}},
		{Name: "groups_members_remove", CLI: []string{"groups", "members", "remove"},
			Summary: "Take a person out of a group. It counts from their next request. Recorded as an Approval. Refused when no Owner would be left",
			Method:  "DELETE", Path: "/v1/groups/{id}/members/{person}", Params: []Param{group, member}, Hints: Hints{Destructive: true, Idempotent: true}},

		{Name: "account_get", CLI: []string{"account", "get"},
			Summary: "Your own account: your details and groups. managed is false when your identity provider manages it itself",
			Method:  "GET", Path: "/v1/account", Hints: Hints{ReadOnly: true}},
		{Name: "account_password", CLI: []string{"account", "password"}, PasswordAgain: true,
			Summary: "Change your own password. Your browser asks for the old one first. It signs you out everywhere, here too",
			Method:  "POST", Path: "/v1/account/password",
			Params: []Param{{Name: "password", In: InField, Required: true, Stdin: true, CLIOnly: passwordNotMCP,
				Description: "The new password, at least 12 characters, read from the first line of standard input (--password-stdin); never the command line"}},
			Hints: Hints{Destructive: true}},
		{Name: "account_sign_out", CLI: []string{"account", "sign-out"},
			Summary: "Sign yourself out everywhere: every browser, CLI and assistant, this one too (logout ends only this one)",
			Method:  "POST", Path: "/v1/account/signOut", Hints: Hints{Destructive: true}},

		{Name: "signin_settings_get", CLI: []string{"signin", "settings", "get"},
			Summary: "The sign-in settings: the privacy and terms pages the sign-in page links to",
			Method:  "GET", Path: "/v1/signin/settings", Hints: Hints{ReadOnly: true}},
		{Name: "signin_settings_update", CLI: []string{"signin", "settings", "set"},
			Summary: "Set the sign-in page's links (--privacy-url, --terms-url; the other stays), or both from a document, where one left out is none. Only an Owner at /",
			Method:  "PUT", Path: "/v1/signin/settings",
			Params: []Param{resourceBody,
				{Name: "privacy-url", In: InEdit, CLIOnly: peopleNotMCP, Description: `The privacy page's https:// address; "" for none`},
				{Name: "terms-url", In: InEdit, CLIOnly: peopleNotMCP, Description: `The terms page's https:// address; "" for none`}},
			Hints: Hints{Idempotent: true}, edit: signInSettingsEdit},
	}
}

// newPersonBody turns each --role into the API's role and scope. A role with a
// delegation is given afterwards, with access assignments create.
func newPersonBody(args map[string]any) (any, error) {
	body := map[string]any{}
	for _, f := range []string{"username", "name", "email"} {
		if v, ok := args[f]; ok {
			body[f] = v
		}
	}
	if groups, ok := args["group"]; ok {
		body["groups"] = groups
	}
	given, _ := args["role"].([]any)
	var roles []any
	for _, g := range given {
		role, at, scoped := strings.Cut(g.(string), "@")
		scope := map[string]any{}
		if scoped && at != "/" {
			kind, id, ok := strings.Cut(at, "/")
			if !ok || kind == "" || id == "" {
				return nil, fmt.Errorf(`role: the scope %q must be "/" or Kind/id`, at)
			}
			scope["kind"], scope["id"] = kind, id
		}
		if role == "" {
			return nil, errors.New("role: want ROLE_ID or ROLE_ID@SCOPE")
		}
		roles = append(roles, map[string]any{"roleDefinitionId": role, "scope": scope})
	}
	if roles != nil {
		body["roles"] = roles
	}
	return body, nil
}

// signInSettingsEdit sets the flagged addresses in the document's spec.
func signInSettingsEdit(doc, args map[string]any) (map[string]any, error) {
	spec, ok := doc["spec"].(map[string]any)
	if doc["spec"] != nil && !ok {
		return nil, errors.New("spec isn't an object")
	}
	if spec == nil {
		spec = map[string]any{}
		doc["spec"] = spec
	}
	for flag, field := range map[string]string{"privacy-url": "privacyUrl", "terms-url": "termsUrl"} {
		if v, ok := args[flag].(string); ok {
			spec[field] = v
		}
	}
	return doc, nil
}

const passwordNotMCP = "a password never passes through a model, and is a person's own to change (spec 040)"

const peopleNotMCP = "who can sign in, and what they reach, is a person's to change, never an assistant's (spec 040)"

func peopleExclusions(e map[string]Exclusion) {
	for _, op := range peopleOperations() {
		if !op.MCP {
			e[op.Method+" "+op.Path] = Exclusion{MCP: peopleNotMCP}
		}
	}
	e["GET /v1/account"] = Exclusion{MCP: "a person's own page; an assistant reads who it acts for with session_get"}
	e["GET /v1/signin/settings"] = Exclusion{MCP: "the sign-in page's links are a person's to set; an assistant reads people and groups only (spec 040)"}
	e["POST /v1/account/password"] = Exclusion{MCP: passwordNotMCP}
}
