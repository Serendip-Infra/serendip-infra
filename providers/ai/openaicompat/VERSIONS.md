# OpenAI-compatible chat provider: version assumptions

`ai.ChatModel` over any endpoint speaking the OpenAI chat completions API
(spec 029, plan decision 8). Standard library only; nothing installed.

| What | Assumed | Where |
|---|---|---|
| Endpoint | `POST {baseURL}/chat/completions`; `baseURL` includes `/v1` | `client.go` `New` |
| Auth | `Authorization: Bearer <key>`, only when a key is set | `client.go` `Chat` |
| Streaming | `stream: true`, `stream_options.include_usage`; SSE `data:` lines ended by `data: [DONE]`; `:` comments ignored | `client.go` `stream` |
| Tool calls | `tools[].type: function`; `tool_choice` `auto`/`none`/`required` or `{type: function, function: {name}}`; streamed `delta.tool_calls[]` joined by `index` | `encodeRequest`, `ai.Collect` |
| Structured output | `response_format: {type: json_schema, json_schema: {name, schema, strict}}` | `encodeRequest` |
| Thinking models | `delta.reasoning_content` (llama-server, vLLM) kept apart as `Delta.Reasoning` | `decodeChunk` |
| Errors | non-2xx with `{"error": {...}}` or `{"error": "..."}`, or plain text; an `error` object inside the stream | `errorText`, `decodeChunk` |
| Non-streaming fallback | an endpoint that ignores `stream: true` and answers `application/json` is read as one piece | `Chat` |

## Behaviour

- **No retry.** One request per `Chat`. A failure is an `*ai.Error`:
  `unreachable` (dial, DNS, TLS; dial capped at 10 s), `timeout` (the
  caller's deadline), `cancelled`, `malformed` (not JSON, wrong content
  type, a line over 1 MiB, or the stream ending before a finish reason),
  or `rejected` (an HTTP error status or an error in the stream, with the
  status). The API key is removed from every message.
- **Credentials** go in `APIKey`. Any in the base URL (`user:pass@`,
  query values) are still removed from error text.
- **A connection lost mid-answer** is `malformed`; `unreachable` means
  the endpoint was never reached.
- **Upgrades:** none. The client is stateless; the endpoint's version is
  its operator's.
- **An assistant turn that only calls tools** is sent with
  `content: null`, which every endpoint below accepts.
- **A stream that ends without `[DONE]`** is accepted after a
  `finish_reason`, and `malformed` before one.

## Checked against

| Endpoint | Version | Result | Where |
|---|---|---|---|
| llama.cpp `llama-server` | `b12845`, Qwen3.5 4B | streaming, tools, streamed tool calls, `tool_choice: required`, `json_schema` all work; a **named `tool_choice` is ignored** (RP-134). `specs/029-ai-diagnosis/verification.md` (T005) | `smoke_test.go` |

Ollama, vLLM and hosted endpoints aren't checked yet (hosted API
billing is deferred, spec 029).
