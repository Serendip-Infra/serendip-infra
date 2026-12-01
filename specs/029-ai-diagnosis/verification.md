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
