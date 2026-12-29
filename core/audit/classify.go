package audit

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Verb is what an entry did, or tried to do.
type Verb string

const (
	VerbCreate Verb = "create"
	VerbUpdate Verb = "update"
	VerbDelete Verb = "delete"
	// VerbAction is anything else that was done: a credential issued, a
	// change made outside the store.
	VerbAction Verb = "action"
	// VerbRead is a recorded read (a Secret's value). Other reads leave no
	// entry.
	VerbRead Verb = "read"
	// VerbSession is a terminal session's start or end.
	VerbSession Verb = "session"
)

// Result is how it ended.
type Result string

const (
	ResultDone          Result = "done"
	ResultRefused       Result = "refused"
	ResultNeedsApproval Result = "needsApproval"
)

// ActorType is what kind of actor made an entry.
type ActorType string

const (
	ActorPerson   ActorType = "person"
	ActorAgent    ActorType = "agent"
	ActorSerendip ActorType = "serendip"
	// ActorOther is everyone else: an API key, a setup code, someone
	// working on the machine itself.
	ActorOther ActorType = "other"
)

// Actors that are Serendip itself: the server, its loops, and the agents it
// runs on nodes. Callers may not take these names (ReservedActor).
const (
	serverActor       = "serendipd"
	systemActorPrefix = "system:"
	nodeActorPrefix   = "node:"
	personPrefix      = "person:"
	agentPrefix       = "agent:"
)

// TypeOfActor reads an actor's type from its name, which says it by prefix
// (identity.Actor).
func TypeOfActor(actor string) ActorType {
	switch {
	case strings.HasPrefix(actor, personPrefix):
		return ActorPerson
	case strings.HasPrefix(actor, agentPrefix):
		return ActorAgent
	case actor == serverActor, strings.HasPrefix(actor, systemActorPrefix), strings.HasPrefix(actor, nodeActorPrefix):
		return ActorSerendip
	}
	return ActorOther
}

// ReservedActor says whether actor is a name only Serendip may give: an API
// key called "system:x" would pass as Serendip's own, which activity hides
// by default.
func ReservedActor(actor string) bool { return TypeOfActor(actor) != ActorOther }

// Classify fills in what r leaves open of Verb, Result, ActorType and
// StatusOnly, from the rest of it. It works on rows from before these were
// recorded too, and always gives a verb.
func (r *Record) Classify() {
	if r.ActorType == "" {
		r.ActorType = TypeOfActor(r.Actor)
	}
	decision := ""
	if r.PolicyDecision != nil {
		decision = *r.PolicyDecision
	}
	nothing := r.Before == nil && r.After == nil
	if r.Result == "" {
		r.Result = resultOf(r, decision, nothing)
	}
	if r.Verb == "" {
		switch {
		case nothing:
			r.Verb = verbWithoutSnapshot(r, decision)
		case r.Before != nil && r.After != nil:
			r.Verb = VerbUpdate
		case !IsSnapshot(r.Before) && !IsSnapshot(r.After):
			r.Verb = VerbAction // a note of what was done, not a resource
		case r.Before == nil:
			r.Verb = VerbCreate
		default:
			r.Verb = VerbDelete
		}
	}
	r.StatusOnly = statusOnly(r.Before, r.After)
}

func resultOf(r *Record, decision string, nothing bool) Result {
	switch {
	case nothing && strings.HasPrefix(decision, needsApprovalPrefix):
		return ResultNeedsApproval
	case nothing && decision != "" && !strings.HasPrefix(decision, "approved:") && !strings.HasPrefix(decision, "allow:"):
		return ResultRefused
	case r.Kind == string(resource.KindApproval) && r.Before == nil && awaitsDecision(r.After):
		return ResultNeedsApproval
	}
	return ResultDone
}

// awaitsDecision says whether an Approval's snapshot waits for a person: its
// create is then a change sent for approval.
func awaitsDecision(after json.RawMessage) bool {
	var a struct {
		Status struct {
			Phase resource.ApprovalPhase `json:"phase"`
		} `json:"status"`
	}
	return json.Unmarshal(after, &a) == nil && a.Status.Phase == resource.ApprovalPending
}

const needsApprovalPrefix = "needsApproval:"

// refusal matches how a decision that let nothing happen names its action
// and where it was asked (policy.Decision.Describe).
var refusal = regexp.MustCompile(`^(?:deny: missing|deny:|needsApproval:) (\S+) at (?:/|([A-Za-z]+)/([^\s,:;]+))(?:[\s,:;]|$)`)

// RefusedAt is the scope a refusal's decision names. ok is false for "/",
// and for a decision that isn't one.
func RefusedAt(decision string) (at resource.Scope, ok bool) {
	m := refusal.FindStringSubmatch(decision)
	if m == nil || m[2] == "" {
		return resource.Scope{}, false
	}
	return resource.Scope{Kind: resource.Kind(m[2]), ID: m[3]}, true
}

// verbWithoutSnapshot is the verb of a row with no before or after: a
// retention's delete, or something that was refused.
func verbWithoutSnapshot(r *Record, decision string) Verb {
	if r.Result == ResultDone {
		if strings.HasPrefix(decision, "approved:") {
			return VerbDelete
		}
		return VerbAction
	}
	action := ""
	if m := refusal.FindStringSubmatch(decision); m != nil {
		action = m[1]
	}
	switch {
	case strings.HasSuffix(action, "/delete"):
		return VerbDelete
	case !strings.HasSuffix(action, "/write") && !strings.HasSuffix(action, "/read"):
		return VerbAction
	case r.ResourceID == "":
		// A refused write, also one that lacked a read it needs (a Secret
		// it names): refused reads themselves leave no row.
		return VerbCreate
	}
	return VerbUpdate
}

// IsSnapshot says whether a before or after holds a resource as it was, rather
// than a note of what was done.
func IsSnapshot(doc json.RawMessage) bool {
	var d struct {
		Metadata json.RawMessage `json:"metadata"`
	}
	return doc != nil && json.Unmarshal(doc, &d) == nil && len(d.Metadata) > 0
}

// statusOnly says whether before and after differ in status, and in nothing
// else but the version and time every write moves.
func statusOnly(before, after json.RawMessage) bool {
	if before == nil || after == nil {
		return false
	}
	var b, a map[string]json.RawMessage
	if json.Unmarshal(before, &b) != nil || json.Unmarshal(after, &a) != nil {
		return false
	}
	if bytes.Equal(b["status"], a["status"]) {
		return false
	}
	delete(b, "status")
	delete(a, "status")
	bm, am := b["metadata"], a["metadata"]
	delete(b, "metadata")
	delete(a, "metadata")
	return sameFields(b, a) && sameMetadata(bm, am)
}

func sameMetadata(before, after json.RawMessage) bool {
	if bytes.Equal(before, after) {
		return true
	}
	var b, a map[string]json.RawMessage
	if json.Unmarshal(before, &b) != nil || json.Unmarshal(after, &a) != nil {
		return false
	}
	for _, m := range []map[string]json.RawMessage{b, a} {
		delete(m, "resourceVersion")
		delete(m, "updatedAt")
	}
	return sameFields(b, a)
}

func sameFields(b, a map[string]json.RawMessage) bool {
	if len(b) != len(a) {
		return false
	}
	for k, v := range b {
		if w, ok := a[k]; !ok || !bytes.Equal(v, w) {
			return false
		}
	}
	return true
}

// Own says whether a classified entry is Serendip's own business, which
// activity hides by default. What someone asked for or approved isn't, though
// Serendip carried it out; nor is anything refused or waiting for a person.
func (r *Record) Own() bool {
	if r.ActorType != ActorSerendip || r.Result != ResultDone {
		return false
	}
	return r.PolicyDecision == nil || !carriedOut.MatchString(*r.PolicyDecision)
}

// carriedOut matches the decision of an approved request (the approval
// reconciler's), not of a retention, which is by policy alone.
var carriedOut = regexp.MustCompile(`^approved: \S+ by .*; requested by `)

// Listed says whether entries about kind are part of the activity log.
// Conversations with AI and their messages never are (plan decision 8):
// their rows are kept, and belong to no scope.
func Listed(kind string) bool {
	switch resource.Kind(kind) {
	case resource.KindIncidentConversation, resource.KindIncidentMessage:
		return false
	}
	return true
}
