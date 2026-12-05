package ai_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/ai"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

type fakeStream struct {
	deltas []ai.Delta
	err    error
	closed int
}

func (f *fakeStream) Recv() (ai.Delta, error) {
	if len(f.deltas) == 0 {
		if f.err != nil {
			return ai.Delta{}, f.err
		}
		return ai.Delta{}, io.EOF
	}
	d := f.deltas[0]
	f.deltas = f.deltas[1:]
	return d, nil
}

func (f *fakeStream) Close() error { f.closed++; return nil }

func TestCollectJoinsSplitToolCalls(t *testing.T) {
	s := &fakeStream{deltas: []ai.Delta{
		{Reasoning: "think "},
		{Content: "Look"},
		{Content: "ing.", ToolCalls: []ai.ToolCallDelta{{Index: 1, Name: "get_logs"}}},
		{ToolCalls: []ai.ToolCallDelta{{Index: 0, ID: "a", Name: "get_incident", Arguments: `{"id":`}}},
		{ToolCalls: []ai.ToolCallDelta{{Index: 0, Arguments: `"inc-1"}`}, {Index: 1, Arguments: `{}`}}},
		{FinishReason: ai.FinishToolCalls},
		{Usage: &ai.Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15}},
	}}
	var seen int
	got, err := ai.Collect(s, func(ai.Delta) { seen++ })
	if err != nil {
		t.Fatal(err)
	}
	if seen != 7 || s.closed != 1 {
		t.Errorf("seen %d deltas, closed %d times", seen, s.closed)
	}
	if got.Message.Role != ai.RoleAssistant || got.Message.Content != "Looking." || got.Reasoning != "think " {
		t.Errorf("message = %+v, reasoning %q", got.Message, got.Reasoning)
	}
	want := []ai.ToolCall{
		{ID: "a", Name: "get_incident", Arguments: `{"id":"inc-1"}`},
		{ID: "call-2", Name: "get_logs", Arguments: `{}`},
	}
	if fmt.Sprint(got.Message.ToolCalls) != fmt.Sprint(want) {
		t.Errorf("tool calls = %+v, want %+v", got.Message.ToolCalls, want)
	}
	if got.FinishReason != ai.FinishToolCalls || got.Usage.TotalTokens != 15 {
		t.Errorf("finish %q usage %+v", got.FinishReason, got.Usage)
	}
}

func TestCollectReturnsStreamError(t *testing.T) {
	want := &ai.Error{Kind: ai.ErrMalformed, Message: "bad"}
	s := &fakeStream{deltas: []ai.Delta{{Content: "x"}}, err: want}
	_, err := ai.Collect(s, nil)
	if !errors.Is(err, want) || s.closed != 1 {
		t.Fatalf("err = %v, closed %d", err, s.closed)
	}
}

func TestReasonOf(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&ai.Error{Kind: ai.ErrUnreachable}, resource.ReasonEndpointUnreachable},
		{fmt.Errorf("wrapped: %w", &ai.Error{Kind: ai.ErrTimeout}), resource.ReasonTimeout},
		{&ai.Error{Kind: ai.ErrCancelled}, resource.ReasonCancelled},
		{&ai.Error{Kind: ai.ErrMalformed}, resource.ReasonRunnerError},
		{&ai.Error{Kind: ai.ErrRejected, Status: 401}, resource.ReasonRunnerError},
		{context.Canceled, resource.ReasonRunnerError},
	} {
		if got := ai.ReasonOf(tc.err); got != tc.want {
			t.Errorf("ReasonOf(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

func TestErrorText(t *testing.T) {
	e := &ai.Error{Kind: ai.ErrRejected, Status: 401, Message: "invalid key"}
	if e.Error() != "ai: rejected (HTTP 401): invalid key" {
		t.Errorf("got %q", e.Error())
	}
	e = &ai.Error{Kind: ai.ErrTimeout, Message: "deadline passed"}
	if e.Error() != "ai: timeout: deadline passed" {
		t.Errorf("got %q", e.Error())
	}
}

func TestTierFor(t *testing.T) {
	const gib = int64(1) << 30
	for _, tc := range []struct {
		name string
		h    ai.Hardware
		want ai.Tier
	}{
		{"nothing read", ai.Hardware{}, ai.TierTooSmall},
		{"T470 16 GB, CPU only", ai.Hardware{MemoryBytes: 16 * gib, CPUMillis: 4000}, ai.TierTooSmall},
		{"L480 8 GB, CPU only", ai.Hardware{MemoryBytes: 8 * gib, CPUMillis: 8000}, ai.TierTooSmall},
		{"big CPU box, no GPU", ai.Hardware{MemoryBytes: 128 * gib, CPUMillis: 64000}, ai.TierTooSmall},
		{"GPU, memory unknown", ai.Hardware{MemoryBytes: 16 * gib, GPUs: 1}, ai.TierTooSmall},
		{"GPU 4 GiB free", ai.Hardware{GPUs: 1, GPUMemoryBytes: 4 * gib}, ai.TierTooSmall},
		{"GPU just under 6 GiB", ai.Hardware{GPUs: 1, GPUMemoryBytes: 6*gib - 1}, ai.TierTooSmall},
		{"GPU exactly 6 GiB", ai.Hardware{GPUs: 1, GPUMemoryBytes: 6 * gib}, ai.TierFitsUseful},
		{"GPU 8 GiB on a small node", ai.Hardware{MemoryBytes: 8 * gib, CPUMillis: 4000, GPUs: 1, GPUMemoryBytes: 8 * gib}, ai.TierFitsUseful},
		{"GPU memory without a GPU count", ai.Hardware{GPUMemoryBytes: 8 * gib}, ai.TierTooSmall},
	} {
		if got := ai.TierFor(tc.h); got != tc.want {
			t.Errorf("%s: TierFor = %q, want %q", tc.name, got, tc.want)
		}
	}
}
