package resource

import (
	"fmt"
	"slices"
	"time"
)

// The Incident chat card (spec 029, plan decision 16): a person's private
// conversation about one Incident, answered by a runner under a run
// session, so with the same reads, masking and refusal of writes as an
// investigation. Azure's analogue is Copilot in Azure's chat pane.
const (
	KindIncidentConversation Kind = "IncidentConversation"
	KindIncidentMessage      Kind = "IncidentMessage"
)

// Message roles.
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
)

// MessageState is an answer's lifecycle; a question is done when stored.
type MessageState string

// Finished says whether the answer is over: done, failed or cancelled.
func (s MessageState) Finished() bool {
	return s == MessageDone || s == MessageFailed || s == MessageCancelled
}

const (
	MessagePending   MessageState = "pending"
	MessageStreaming MessageState = "streaming"
	MessageDone      MessageState = "done"
	MessageFailed    MessageState = "failed"
	MessageCancelled MessageState = "cancelled"
)

// Limits (plan decision 16).
const (
	MaxConversationTitleLen   = 200
	MaxQuestionLen            = 4000
	MaxAnswerLen              = 16000
	MaxConversationMessages   = 50
	MaxConversationsPerPerson = 20
	MaxMessageCitations       = 50
	MaxMessageActions         = 10
)

// IncidentConversationSpec is what the person sets.
type IncidentConversationSpec struct {
	Title string `json:"title"`
	// Access is stored (the default, "") or cluster: what its answers may
	// read (plan decision 18). Only its owner raises it.
	Access string `json:"access,omitempty"`
}

// IncidentConversationStatus is the server's. Only the owner ever sees
// the conversation; anyone else gets 404.
type IncidentConversationStatus struct {
	Status
	Owner string `json:"owner"`
}

type IncidentConversation = Resource[IncidentConversationSpec, IncidentConversationStatus]

// IncidentMessageSpec is one turn: a person's question or a runner's
// answer.
type IncidentMessageSpec struct {
	Role string `json:"role"`
	Text string `json:"text"`
	// Citations are read numbers from the answer's run session, resolved
	// to links.
	Citations []int `json:"citations,omitempty"`
	// Actions are prepared actions, applied by a person as in plan
	// decision 10.
	Actions []PreparedAction `json:"actions,omitempty"`
}

// IncidentMessageStatus is the server's.
type IncidentMessageStatus struct {
	Status
	State   MessageState `json:"state"`
	Reason  string       `json:"reason,omitempty"`
	Message string       `json:"message,omitempty"`
	// Runner is who answers: builtIn or watcher (an answer only).
	Runner string `json:"runner,omitempty"`
	// FinishedAt is when an answer reached done, failed or cancelled.
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	// Path is the answer's read log.
	Path []InvestigationRead `json:"path,omitempty"`
}

type IncidentMessage = Resource[IncidentMessageSpec, IncidentMessageStatus]

// ValidateIncidentConversation checks a conversation: owned by one
// Incident, with a title.
func ValidateIncidentConversation(m Metadata, s IncidentConversationSpec) error {
	var errs FieldErrors
	if len(m.OwnerRefs) != 1 || m.OwnerRefs[0].Kind != KindIncident || !validRefID(m.OwnerRefs[0].ID) {
		errs = append(errs, FieldError{"metadata.ownerRefs", "a conversation is owned by one Incident"})
	}
	incidentText("title", s.Title, MaxConversationTitleLen, true, &errs)
	validAccess(s.Access, &errs)
	return orNil(errs)
}

// ValidateIncidentMessage checks a message: owned by one conversation, a
// question up to 4 000 characters or an answer up to 16 000. A question
// carries no citations or actions; an answer may be empty while pending.
func ValidateIncidentMessage(m Metadata, s IncidentMessageSpec) error {
	var errs FieldErrors
	if len(m.OwnerRefs) != 1 || m.OwnerRefs[0].Kind != KindIncidentConversation || !validRefID(m.OwnerRefs[0].ID) {
		errs = append(errs, FieldError{"metadata.ownerRefs", "a message is owned by one conversation"})
	}
	switch s.Role {
	case RoleUser:
		incidentText("text", s.Text, MaxQuestionLen, true, &errs)
		if len(s.Citations) > 0 || len(s.Actions) > 0 {
			errs = append(errs, FieldError{"role", "a question has no citations or actions"})
		}
	case RoleAssistant:
		incidentText("text", s.Text, MaxAnswerLen, false, &errs)
		if len(s.Citations) > MaxMessageCitations {
			errs = append(errs, FieldError{"citations", fmt.Sprintf("at most %d", MaxMessageCitations)})
		}
		if slices.ContainsFunc(s.Citations, func(n int) bool { return n < 1 }) {
			errs = append(errs, FieldError{"citations", "read numbers start at 1"})
		}
		if len(s.Actions) > MaxMessageActions {
			errs = append(errs, FieldError{"actions", fmt.Sprintf("at most %d", MaxMessageActions)})
		}
		for i, a := range s.Actions {
			if a.Operation == "" || len(a.Operation) > maxReportOperationLen || (len(a.Args) > 0 && !jsonObject(a.Args)) {
				errs = append(errs, FieldError{fmt.Sprintf("actions[%d]", i), "an operation and an args object"})
			}
		}
	default:
		errs = append(errs, FieldError{"role", "user or assistant"})
	}
	return orNil(errs)
}

// CheckNewConversation refuses a person's conversation past the limit:
// existing is how many they already have on the Incident.
func CheckNewConversation(existing int) error {
	if existing >= MaxConversationsPerPerson {
		return FieldErrors{{"conversations", fmt.Sprintf("at most %d per person per Incident; carry on in one of them", MaxConversationsPerPerson)}}
	}
	return nil
}

// CheckNewTurn refuses a question when the conversation can't hold it and
// its answer: existing is its message count.
func CheckNewTurn(existing int) error {
	if existing+2 > MaxConversationMessages {
		return FieldErrors{{"messages", fmt.Sprintf("at most %d per conversation; start a new one", MaxConversationMessages)}}
	}
	return nil
}
