package audit_test

import (
	"encoding/json"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

func TestTypeOfActor(t *testing.T) {
	tests := []struct {
		actor string
		want  audit.ActorType
	}{
		{identity.Actor(identity.Principal{Name: "ada"}), audit.ActorPerson},
		{identity.Actor(identity.Principal{Kind: identity.KindAgent, Issuer: "ci", Subject: "x"}), audit.ActorAgent},
		{identity.Actor(identity.Principal{Name: "ada", Subject: "s", Via: "mcp"}), audit.ActorAgent},
		{"serendipd", audit.ActorSerendip},
		{"system:reconciler", audit.ActorSerendip},
		{"node:worker-1", audit.ActorSerendip},
		{"ci-key", audit.ActorOther},
		{"serendipd-ci", audit.ActorOther},
		{"join:10.0.0.4", audit.ActorOther},
		{"break-glass:root", audit.ActorOther},
		{"unknown", audit.ActorOther},
	}
	for _, tt := range tests {
		if got := audit.TypeOfActor(tt.actor); got != tt.want {
			t.Errorf("TypeOfActor(%q) = %q, want %q", tt.actor, got, tt.want)
		}
		if got, want := audit.ReservedActor(tt.actor), tt.want != audit.ActorOther; got != want {
			t.Errorf("ReservedActor(%q) = %v, want %v", tt.actor, got, want)
		}
	}
}

func TestClassify(t *testing.T) {
	doc := func(version, spec, status string) json.RawMessage {
		return json.RawMessage(`{"metadata":{"id":"c1","name":"web","updatedAt":"` + version + `","resourceVersion":` + version + `},"spec":` + spec + `,"status":` + status + `}`)
	}
	scope := resource.Scope{Kind: "Component", ID: "c1"}
	deny := func(name string) string {
		return policy.Decision{Effect: policy.Deny}.Describe(policy.Action{Name: name}, scope)
	}
	needs := func(name string) string {
		return policy.Decision{Effect: policy.NeedsApproval, Evidence: &policy.Evidence{RoleName: "Owner"}, Reason: "r"}.Describe(policy.Action{Name: name}, scope)
	}
	tests := []struct {
		name       string
		kind, id   string
		before     json.RawMessage
		after      json.RawMessage
		decision   string
		verb       audit.Verb
		result     audit.Result
		statusOnly bool
	}{
		{name: "create", id: "c1", after: doc("1", `{}`, `{}`), decision: "allow: Owner (a) at /", verb: audit.VerbCreate, result: audit.ResultDone},
		{name: "update", id: "c1", before: doc("1", `{"a":1}`, `{}`), after: doc("2", `{"a":2}`, `{}`), verb: audit.VerbUpdate, result: audit.ResultDone},
		{name: "spec and status", id: "c1", before: doc("1", `{"a":1}`, `{}`), after: doc("2", `{"a":2}`, `{"x":1}`), verb: audit.VerbUpdate, result: audit.ResultDone},
		{name: "status only", id: "c1", before: doc("1", `{}`, `{}`), after: doc("2", `{}`, `{"x":1}`), verb: audit.VerbUpdate, result: audit.ResultDone, statusOnly: true},
		{name: "nothing changed", id: "c1", before: doc("1", `{}`, `{}`), after: doc("2", `{}`, `{}`), verb: audit.VerbUpdate, result: audit.ResultDone},
		{name: "a setting's status", id: "https", before: json.RawMessage(`{"status":{}}`), after: json.RawMessage(`{"status":{"x":1}}`), verb: audit.VerbUpdate, result: audit.ResultDone, statusOnly: true},
		{name: "delete", id: "c1", before: doc("1", `{}`, `{}`), decision: "approved: a1", verb: audit.VerbDelete, result: audit.ResultDone},
		{name: "retention", id: "c1", decision: "approved: a1 by policy (old)", verb: audit.VerbDelete, result: audit.ResultDone},
		{name: "a note", id: "c1", after: json.RawMessage(`{"plainHTTP":"closed"}`), verb: audit.VerbAction, result: audit.ResultDone},
		{name: "unreadable", id: "c1", after: json.RawMessage(`{`), verb: audit.VerbAction, result: audit.ResultDone},
		{name: "refused create", decision: deny("serendip/components/write"), verb: audit.VerbCreate, result: audit.ResultRefused},
		{name: "refused for a read it needs", decision: deny("serendip/secrets/value/read"), verb: audit.VerbCreate, result: audit.ResultRefused},
		{name: "refused update", id: "c1", decision: deny("serendip/components/write"), verb: audit.VerbUpdate, result: audit.ResultRefused},
		{name: "refused delete", id: "c1", decision: deny("serendip/components/delete"), verb: audit.VerbDelete, result: audit.ResultRefused},
		{name: "refused action", id: "c1", decision: deny("serendip/nodes/drain/action"), verb: audit.VerbAction, result: audit.ResultRefused},
		{name: "refused in other words", id: "setup", decision: "deny: wrong setup code", verb: audit.VerbAction, result: audit.ResultRefused},
		{name: "an agent's delete", id: "c1", decision: needs("serendip/components/delete"), verb: audit.VerbDelete, result: audit.ResultNeedsApproval},
		{name: "sent for approval", kind: "Approval", id: "a1", after: doc("1", `{}`, `{"phase":"Pending"}`), verb: audit.VerbCreate, result: audit.ResultNeedsApproval},
		{name: "approved at once", kind: "Approval", id: "a1", after: doc("1", `{}`, `{"phase":"Executed"}`), verb: audit.VerbCreate, result: audit.ResultDone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := audit.Record{Actor: "person:ada", Kind: tt.kind, ResourceID: tt.id, Before: tt.before, After: tt.after}
			if r.Kind == "" {
				r.Kind = "Component"
			}
			if tt.decision != "" {
				r.PolicyDecision = &tt.decision
			}
			r.Classify()
			if r.Verb != tt.verb || r.Result != tt.result || r.StatusOnly != tt.statusOnly || r.ActorType != audit.ActorPerson {
				t.Errorf("Classify() = %s, %s, status only %v, %s; want %s, %s, %v, person", r.Verb, r.Result, r.StatusOnly, r.ActorType, tt.verb, tt.result, tt.statusOnly)
			}
		})
	}
	t.Run("what the writer said stays", func(t *testing.T) {
		r := audit.Record{Actor: "person:ada", Verb: audit.VerbRead, Result: audit.ResultDone}
		if r.Classify(); r.Verb != audit.VerbRead || r.Result != audit.ResultDone {
			t.Errorf("Classify() = %s, %s; want what was set", r.Verb, r.Result)
		}
	})
}

func TestRefusedAt(t *testing.T) {
	at := func(target resource.Scope, reason string) string {
		return policy.Decision{Effect: policy.Deny, Reason: reason}.Describe(policy.Action{Name: "serendip/builds/write"}, target)
	}
	project := resource.Scope{Kind: "Project", ID: "p-1"}
	for _, reason := range []string{"", "only a person may"} {
		if got, ok := audit.RefusedAt(at(project, reason)); !ok || got != project {
			t.Errorf("RefusedAt(reason %q) = %v, %v; want %v", reason, got, ok, project)
		}
	}
	for _, d := range []string{at(resource.RootScope, ""), "allow: Owner (a) at Project/p-1", "deny: wrong setup code", ""} {
		if got, ok := audit.RefusedAt(d); ok {
			t.Errorf("RefusedAt(%q) = %v, want none", d, got)
		}
	}
}
