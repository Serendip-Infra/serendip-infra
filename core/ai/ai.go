// Package ai is the AI inference capability (spec 029, plan decision 8;
// constitution 1): a chat model that streams text and tool calls, the
// typed errors a provider returns, and the hardware tier that decides
// whether a local model is offered (decision 14).
//
// It names no product. providers/ai/* implement ChatModel; the built-in
// investigation runner consumes it.
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Message roles.
const (
	RoleSystem    = "system"
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleTool      = "tool"
)

// Tool choices. Any other non-empty ToolChoice names the one tool the
// model must call.
const (
	ToolChoiceAuto     = "auto"
	ToolChoiceNone     = "none"
	ToolChoiceRequired = "required"
)

// Finish reasons, as the model reports them.
const (
	FinishStop      = "stop"
	FinishToolCalls = "tool_calls"
	FinishLength    = "length"
)

// Message is one turn of a conversation.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content,omitempty"`
	// ToolCalls are the calls an assistant turn asked for.
	ToolCalls []ToolCall `json:"toolCalls,omitempty"`
	// ToolCallID is the call a tool turn answers.
	ToolCallID string `json:"toolCallId,omitempty"`
}

// Tool is a function the model may call. Parameters is a JSON Schema
// object.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

// ToolCall is one call the model made. Arguments is the JSON text the
// model wrote, not yet validated.
type ToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// JSONSchemaFormat asks the model to answer with one JSON value matching
// Schema (structured output). Endpoints that don't take it reject the
// request; the caller decides whether to fall back.
type JSONSchemaFormat struct {
	Name   string          `json:"name"`
	Schema json.RawMessage `json:"schema"`
	Strict bool            `json:"strict,omitempty"`
}

// ChatRequest is one completion.
type ChatRequest struct {
	Model    string
	Messages []Message
	Tools    []Tool
	// ToolChoice is "" (the endpoint's default), auto, none, required,
	// or a tool's name.
	ToolChoice     string
	ResponseFormat *JSONSchemaFormat
	// MaxTokens caps the answer; 0 leaves it to the endpoint.
	MaxTokens int
	// Temperature is nil for the endpoint's default.
	Temperature *float64
}

// Delta is one streamed piece of the answer. Any field may be empty.
type Delta struct {
	Content string
	// Reasoning is a thinking model's reasoning text, kept apart from
	// Content.
	Reasoning string
	ToolCalls []ToolCallDelta
	// FinishReason is set on the last piece of a choice.
	FinishReason string
	// Usage is set when the endpoint reports it, usually at the end.
	Usage *Usage
}

// ToolCallDelta is a fragment of one tool call. Index groups fragments;
// ID and Name usually arrive once, Arguments in pieces.
type ToolCallDelta struct {
	Index     int
	ID        string
	Name      string
	Arguments string
}

// Usage is the token count of one completion.
type Usage struct {
	PromptTokens     int `json:"promptTokens"`
	CompletionTokens int `json:"completionTokens"`
	TotalTokens      int `json:"totalTokens"`
}

// ChatStream yields an answer's pieces. Recv returns io.EOF after the
// last one, or an *Error. Close releases the connection and is safe to
// call more than once.
type ChatStream interface {
	Recv() (Delta, error)
	Close() error
}

// ChatModel is the inference capability: one streamed chat completion.
// Implementations don't retry; a failure is returned as an *Error.
type ChatModel interface {
	Chat(ctx context.Context, req ChatRequest) (ChatStream, error)
}

// Response is a whole answer, assembled from a stream.
type Response struct {
	Message      Message
	Reasoning    string
	FinishReason string
	Usage        Usage
}

// Collect reads a stream to its end and assembles the answer, joining
// tool-call fragments by index. Calls without an ID get "call-N". The
// stream is closed. onDelta, when not nil, sees every piece first (to
// relay text as it arrives).
func Collect(s ChatStream, onDelta func(Delta)) (Response, error) {
	defer s.Close()
	resp := Response{Message: Message{Role: RoleAssistant}}
	type partial struct {
		id, name string
		args     []byte
	}
	calls := map[int]*partial{}
	var content, reasoning []byte
	for {
		d, err := s.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Response{}, err
		}
		if onDelta != nil {
			onDelta(d)
		}
		content = append(content, d.Content...)
		reasoning = append(reasoning, d.Reasoning...)
		for _, tc := range d.ToolCalls {
			p := calls[tc.Index]
			if p == nil {
				p = &partial{}
				calls[tc.Index] = p
			}
			if p.id == "" {
				p.id = tc.ID
			}
			if p.name == "" {
				p.name = tc.Name
			}
			p.args = append(p.args, tc.Arguments...)
		}
		if d.FinishReason != "" {
			resp.FinishReason = d.FinishReason
		}
		if d.Usage != nil {
			resp.Usage = *d.Usage
		}
	}
	resp.Message.Content = string(content)
	resp.Reasoning = string(reasoning)
	idx := make([]int, 0, len(calls))
	for i := range calls {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	for n, i := range idx {
		p := calls[i]
		id := p.id
		if id == "" {
			id = fmt.Sprintf("call-%d", n+1)
		}
		resp.Message.ToolCalls = append(resp.Message.ToolCalls, ToolCall{ID: id, Name: p.name, Arguments: string(p.args)})
	}
	return resp, nil
}

// ErrorKind says why a completion failed.
type ErrorKind string

const (
	// ErrUnreachable: no connection to the endpoint (refused, no route,
	// DNS, TLS).
	ErrUnreachable ErrorKind = "unreachable"
	// ErrTimeout: the deadline passed before the answer ended.
	ErrTimeout ErrorKind = "timeout"
	// ErrMalformed: the endpoint answered with something that isn't a
	// chat completion stream.
	ErrMalformed ErrorKind = "malformed"
	// ErrRejected: the endpoint refused the request (an HTTP error status,
	// or an error object in the stream).
	ErrRejected ErrorKind = "rejected"
	// ErrCancelled: the caller cancelled.
	ErrCancelled ErrorKind = "cancelled"
)

// Error is a provider's failure. Message is safe to show and to store:
// providers strip credentials from it.
type Error struct {
	Kind ErrorKind
	// Status is the HTTP status for ErrRejected, when there was one.
	Status  int
	Message string
	Err     error
}

func (e *Error) Error() string {
	if e.Status != 0 {
		return fmt.Sprintf("ai: %s (HTTP %d): %s", e.Kind, e.Status, e.Message)
	}
	return fmt.Sprintf("ai: %s: %s", e.Kind, e.Message)
}

func (e *Error) Unwrap() error { return e.Err }

// Reason maps the failure to an Investigation's status reason.
func (e *Error) Reason() string {
	switch e.Kind {
	case ErrUnreachable:
		return resource.ReasonEndpointUnreachable
	case ErrTimeout:
		return resource.ReasonTimeout
	case ErrCancelled:
		return resource.ReasonCancelled
	default:
		return resource.ReasonRunnerError
	}
}

// ReasonOf is the Investigation reason for any error a ChatModel
// returned: an *Error's Reason, otherwise runnerError.
func ReasonOf(err error) string {
	if e, ok := errors.AsType[*Error](err); ok {
		return e.Reason()
	}
	return resource.ReasonRunnerError
}
