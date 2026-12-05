package openaicompat_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/ai"
	"github.com/serendip-infra/serendip-infra/providers/ai/openaicompat"
)

// TestSmokeRealEndpoint runs against a real endpoint (spec 029 T005's
// smoke run): SERENDIP_AI_SMOKE_URL=http://127.0.0.1:8080/v1, plus
// SERENDIP_AI_SMOKE_KEY and SERENDIP_AI_SMOKE_MODEL when needed. Skipped
// otherwise.
func TestSmokeRealEndpoint(t *testing.T) {
	base := os.Getenv("SERENDIP_AI_SMOKE_URL")
	if base == "" {
		t.Skip("SERENDIP_AI_SMOKE_URL not set")
	}
	c := openaicompat.New(openaicompat.Options{BaseURL: base, APIKey: os.Getenv("SERENDIP_AI_SMOKE_KEY")})
	model := os.Getenv("SERENDIP_AI_SMOKE_MODEL")
	run := func(t *testing.T, req ai.ChatRequest) ai.Response {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		req.Model = model
		start := time.Now()
		st, err := c.Chat(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		var deltas, first int
		resp, err := ai.Collect(st, func(d ai.Delta) {
			deltas++
			if first == 0 && (d.Content != "" || d.Reasoning != "" || len(d.ToolCalls) > 0) {
				first = deltas
				t.Logf("first piece after %s", time.Since(start).Round(time.Millisecond))
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%d deltas in %s, finish %q, usage %+v", deltas, time.Since(start).Round(time.Millisecond), resp.FinishReason, resp.Usage)
		t.Logf("content %q, tool calls %+v, reasoning %d chars", resp.Message.Content, resp.Message.ToolCalls, len(resp.Reasoning))
		if deltas < 2 {
			t.Errorf("only %d deltas: not streamed", deltas)
		}
		return resp
	}
	tool := ai.Tool{
		Name:        "get_component_events",
		Description: "Returns the recent Kubernetes events of one Component.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"component":{"type":"string","description":"the Component's name"}},"required":["component"]}`),
	}
	system := ai.Message{Role: ai.RoleSystem, Content: "You diagnose incidents. Use the tools to read facts. Be brief."}
	user := ai.Message{Role: ai.RoleUser, Content: "The Component named web is down. Read its events."}

	t.Run("streamed text", func(t *testing.T) {
		resp := run(t, ai.ChatRequest{MaxTokens: 2048, Messages: []ai.Message{{Role: ai.RoleUser, Content: "Say the word ready, nothing else."}}})
		if !strings.Contains(strings.ToLower(resp.Message.Content), "ready") {
			t.Errorf("content %q", resp.Message.Content)
		}
	})

	var call ai.ToolCall
	t.Run("streaming with tools", func(t *testing.T) {
		resp := run(t, ai.ChatRequest{MaxTokens: 2048, Messages: []ai.Message{system, user}, Tools: []ai.Tool{tool}, ToolChoice: ai.ToolChoiceAuto})
		if len(resp.Message.ToolCalls) == 0 {
			t.Fatalf("no tool call; content %q", resp.Message.Content)
		}
		call = resp.Message.ToolCalls[0]
		var args struct{ Component string }
		if call.Name != tool.Name || json.Unmarshal([]byte(call.Arguments), &args) != nil || args.Component != "web" {
			t.Errorf("call %+v", call)
		}
	})

	t.Run("a tool result back", func(t *testing.T) {
		if call.ID == "" {
			t.Skip("no tool call to answer")
		}
		resp := run(t, ai.ChatRequest{MaxTokens: 2048, Tools: []ai.Tool{tool}, Messages: []ai.Message{
			system, user,
			{Role: ai.RoleAssistant, ToolCalls: []ai.ToolCall{call}},
			{Role: ai.RoleTool, ToolCallID: call.ID, Content: `[{"reason":"Failed","message":"Failed to pull image \"web:1.4.3\": not found"}]`},
		}})
		if !strings.Contains(strings.ToLower(resp.Message.Content), "image") {
			t.Errorf("answer doesn't mention the image: %q", resp.Message.Content)
		}
	})

	t.Run("required tool choice", func(t *testing.T) {
		resp := run(t, ai.ChatRequest{MaxTokens: 2048, Messages: []ai.Message{system, user}, Tools: []ai.Tool{tool}, ToolChoice: ai.ToolChoiceRequired})
		if len(resp.Message.ToolCalls) == 0 {
			t.Errorf("no tool call with tool_choice required; content %q", resp.Message.Content)
		}
	})

	t.Run("json_schema", func(t *testing.T) {
		resp := run(t, ai.ChatRequest{MaxTokens: 2048, Messages: []ai.Message{
			{Role: ai.RoleUser, Content: "The image web:1.4.3 doesn't exist. Give the root cause and your confidence."},
		}, ResponseFormat: &ai.JSONSchemaFormat{Name: "report", Strict: true, Schema: json.RawMessage(
			`{"type":"object","properties":{"cause":{"type":"string"},"confidence":{"type":"string","enum":["high","medium","low"]}},"required":["cause","confidence"],"additionalProperties":false}`,
		)}})
		var out struct{ Cause, Confidence string }
		if err := json.Unmarshal([]byte(resp.Message.Content), &out); err != nil || out.Cause == "" {
			t.Fatalf("content isn't the schema's JSON: %q (%v)", resp.Message.Content, err)
		}
		if out.Confidence != "high" && out.Confidence != "medium" && out.Confidence != "low" {
			t.Errorf("confidence %q", out.Confidence)
		}
	})
}
