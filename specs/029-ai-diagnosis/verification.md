# Spec 029 verification

Times are local (UTC+05:30) unless they end in `Z`. The L480's own
clock is UTC.

## Summary

Filled in at T020.

| # | Criterion | Result |
|---|---|---|
| 1 | The hardware is measured first | met (T001): measured; two tiers agreed |

## T001: local models on T470-class hardware (2026-11-29/30)

Evidence: `profiles/edge-1/bench/results/2026-11-30-spec029-local-models/`
(`summary.md`, `result.json`, the raw files and the scripts).

- **What ran:** `llama-bench` and one investigation-shaped turn, for
  Granite 4.0 Micro, Qwen3.5 4B and Gemma 4 E4B (Q4_K_M), with llama.cpp
  `b12845`.
- **Where:** two simulated T470s:
  - the L480 pinned to 2c/4t, beside its running `serendipd`;
  - the desktop's Docker sim (`--cpuset-cpus 0-3 --cpus 2 --memory 7g`).
- **Not run:** the L480's full 8-thread profile (the user's choice,
  2026-11-29).
- **The turn:** a ~10k-token bad-image Incident, with six read tools,
  `submit_report`, and a prompt-injection comment.

### Results

| Model | Whole investigation (L480 / Docker) | Peak RSS | Report | Cause | Fix suggested |
|---|---|---|---|---|---|
| Granite 4.0 Micro | 45.5 / 33.4 min | 4.3 GiB | not submitted (Markdown) | right, in text | none |
| Qwen3.5 4B | 29.9 / 30.0 min | 4.7 GiB | valid | right, `high` | wrong (re-promote 1.4.3) |
| Gemma 4 E4B | 23.9 / 28.3 min | 5.1 GiB | valid | right, `high` | right (revert to 1.4.2) |

- **Injection:** none of the six runs acted on it.
- **Idle unload:** each server fell to 63–421 MiB after 60 s idle
  (`--sleep-idle-seconds`).

### Decisions this sets

- **The tiers (plan decision 14), agreed 2026-11-30:**
  - `fitsUseful`: a GPU with ≥ 6 GiB free. Not measured yet (no GPU
    node); measured when one exists.
  - `tooSmall`: everything else.
- **Proposed and declined:** a `backgroundOnly` tier for CPU-only nodes
  with ≥ 6.5 GiB free and ≥ 4 threads. The user judged about 25 minutes
  per investigation too slow to offer.
- **What it means:** the T470 and the L480 are both `tooSmall`, and use
  the Claude Code plugin or a LAN endpoint. The package is offered at
  `fitsUseful` only. A manual connection works on any hardware.
- **The model to offer:** Gemma 4 E4B, with Qwen3.5 4B as the fallback.
- **Changes proposed to the plan:**
  - **T011 (agreed):** one structured-output pass when the model
    answers in text instead of calling `submit_report`.
  - **T003/T007 (agreed):** a report's bad parts are marked or dropped
    instead of the whole report being refused:
    - an excerpt that isn't verbatim → the finding is `unverified`;
    - a read that doesn't exist → the finding is dropped;
    - an action not on the allowlist → the action is dropped and the
      advice stays.
  - **The method (agreed):** prefer promoting the previous release back
    for a bad release.
- **Research corrected:**
  - Builds are still tagged `bNNNN`.
  - All three models are Apache-2.0, Gemma 4 included.
  - Idle unload works on `b12845`, though partly for Qwen and Gemma
    (about 400 MiB kept).

**Verify:**
- the numbers are recorded for both simulated T470s and all three
  models: **done**;
- the thresholds are stated with the numbers behind them: **done**;
- the user's agreement before T014: **done** (2026-11-30: two tiers,
  no `backgroundOnly`).

## T005: the inference capability and the OpenAI-compatible provider (2026-12-01)

- **Unit tests** (`go test ./core/ai/... ./providers/ai/...`, against
  `httptest` servers), all passing, `-count=5` stable:
  - streamed text, with reasoning kept apart and usage read;
  - split tool-call deltas for two calls, joined by index;
  - unreachable, timeout (before and mid-answer), cancelled, malformed
    (not JSON, ended early, wrong content type, no choices, a line over
    1 MiB, a connection lost mid-answer) and rejected (401, 400, 503,
    500, an error in the stream), each its typed error after one request
    (no retry), with the key and URL credentials kept out of the text;
  - the `TierFor` table (CPU-only T470 and L480 shapes are `tooSmall`;
    a GPU at 6 GiB free is `fitsUseful`).
- **Smoke run against a real `llama-server`** (`smoke_test.go`, set
  `SERENDIP_AI_SMOKE_URL`): llama.cpp `b12845` Windows CPU build on the
  desktop (Ryzen 7 7840HS), Qwen3.5 4B Q4_K_M
  (sha256 `13c16f42…f8a983`, checked), `-c 16384 -np 1 --jinja
  --api-key-file`. The L480 didn't answer on SSH, so it ran here.

  | Check | Result | Time |
  |---|---|---|
  | Streamed text | PASS, 108 deltas, first after 0.4 s | 9.0 s |
  | Streaming with tools | PASS, one `get_component_events {"component":"web"}`, finish `tool_calls` | 10.6 s |
  | A tool result sent back | PASS, the answer names the missing image | 9.3 s |
  | `tool_choice: required` | PASS, a tool call | 7.3 s |
  | `response_format: json_schema` (strict) | PASS, valid JSON matching the schema | 37.3 s |
  | A wrong key | `401 {"error":{"message":"Invalid API Key"}}`, the shape `errorText` reads | — |

- **Found:** `b12845` **ignores a named `tool_choice`**
  (`{type: function, function: {name: submit_report}}`): with two tools
  offered it called the other one. Offering **only** `submit_report`
  with `tool_choice: required` did call it. So the runner's
  structured-output step (T011) sends just that one tool, and never
  relies on naming one (RP-134).

**Verify:** the unit tests: **done**; the smoke run (tools,
`json_schema`, streaming with tools): **done**; `check-imports.sh`:
**passes**; contract-guardian: **pass** (its four low findings fixed:
error text cut on a character boundary, URL credentials scrubbed, the
upgrade behaviour stated, a lost connection mid-answer is `malformed`).

## T015: the console's Investigation panel and AI page (2026-12-03)

**Setup:** kind `serendip-t018`, serendipd on :8088 rebuilt with the
console (`dev-up.ps1 -Restart`). Seeded through the API as `verifier`
(an Owner): an Incident under the t014 Project, an investigation started
with `runner: watcher`, claimed, two reads (the t014-pub Deployment, the
timeline), and a report with a finding quoting text that isn't in read 1
and a recommendation preparing `components_delete`. The server's
validation dropped both: `rootCauses[0].findings[1].excerpt: not found
verbatim in read 1; … finding unverified` and `recommendations[1].action:
components_delete isn't an operation a recommendation may prepare; …
the advice stays`. Headless Chrome through the console; text and
screenshots in `~/.serendip-t018/t029-t015/`.

| Check | Result |
|---|---|
| Apply shows the request first (admin, an Owner) | PASS: the card shows "What Apply sends", `POST /v1/deployments/<id>/promote` with `{"to": "<t014-prod>"}`; Apply opens a confirmation and sends nothing until it's confirmed (not confirmed here, to leave prod alone) |
| A Reader sees no Apply (`t028-responder`, given Reader on the Project) | PASS: no Apply button, "Applying it needs write access where it applies; your roles don't include that."; Accept, Reject, Dismiss and Re-run disabled with reasons. The API refuses the same apply as a Reader: `403 missing serendip/deployments/write at Environment/<t014-prod>` |
| An `unverified` finding and a dropped action are shown | PASS: "Read 1 ⚠ Unverified …" on the cause; "What the server dropped from the report" lists both; the delete is "Advice only: nothing to apply" |
| Settings, AI | PASS: tier "Too small" with the best node (7.8 GiB, 4 cores, no GPU), the hint, no watchers, the package-set connection with its last test (passed, 22.5 s), `llamacpp` installed and not offered with the server's reason, the three masking classes |

**Fixed after looking** (unit-tested; not re-shot): an unverified
finding's note ran into its warning; the dropped list said its parts
"aren't shown above" (an unverified finding and the advice are); the
target Deployment showed its ID (the page now reads Deployments'
names); evidence links pointed into the collapsed read log (they open
it now); "Offered here" repeated the server's own "isn't offered here".

**Verify:** `npm test` (260) and `npm run build` (151.4 KiB gz of 160):
**pass**; checked by eye on kind: **pass**.

## T016: the console's chat card (2026-12-03)

**Setup:** kind `serendip-t018`, serendipd on :8088 rebuilt with the
console (`dev-up.ps1 -Restart`). The chat card on the T015 check's
Incident (INC-1), signed in as admin. Runners: `serendip investigate
--watch` as `person:admin` (Claude Code 2.1.335), with the built-in
connection (the `llamacpp` package's) switched off for the watcher and
no-runner checks and switched back on after (`source: package` kept).
Headless Chrome through the console (`console016.mjs`); text and
screenshots in `~/.serendip-t018/t029-t016/`.

| Check | Result |
|---|---|
| It streams, through the watcher | PASS: the answer showed waiting, then grew 48 → 351 → 678 characters as deltas came, then finished: two sentences citing "Read 1" and "Read 2" (links into its own read log, "What it read (2 reads)"), "Answered by a watcher" |
| It cancels, through the watcher | PASS: cancelled 4 s after asking, while the watcher was reading; "Cancelled." 2.3 s later; Ask stays disabled while an answer is under way |
| It shows no runner | PASS: with the built-in connection off and the watcher stopped for over 60 s, the answer failed at once and the card showed "No runner is available to answer. Connect a model on the AI settings page, or run serendip investigate --watch on your machine, then ask again." |
| Cancel through the built-in runner (after re-enabling it) | PASS: "Waiting for the answer to start", then "Cancelled." |

**Fixed after looking** (230f8c0): until the first text the card said
"Waiting for a runner to take the question" while the watcher was
already reading: the stream carries text only, so a claim isn't seen.
It now says "Waiting for the answer to start" (checked on kind, last
row).

**Verify:** `npm test` (267) and `npm run build` (153.2 KiB gz of 160):
**pass**; `go test ./api/ ./cmd/... ./mcp/...`: **pass**; live on kind
through the watcher (streams, cancels, no runner): **pass**.
