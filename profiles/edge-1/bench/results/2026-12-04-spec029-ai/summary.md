# Spec 029 T018: AI diagnosis on the L480 (2026-12-04/05)

**Hardware:** ThinkPad L480 (i5-8250U 4c/8t, 7.7 GiB, K3s with Cilium,
the observability package installed for the runs). The model endpoint is
the desktop's RTX 4060 Laptop GPU (8 GiB), llama.cpp b12845 CUDA,
Gemma 4 E4B Q4_K_M (the package's model, sha256 as T001's), `-c 16384
-np 1 --sleep-idle-seconds 600`, reached over an SSH reverse tunnel; a
logging proxy (`proxy.py`) sat between them. The local-model package was
not installed on the L480 (the user's choice: it needs a GPU; T014's
kind figures stand, labelled kind).

## `serendipd` idle with no runner (criterion 2's last line)

Each build started by hand on the same store, idle 10 min, then 20
samples 15 s apart (`idle-and-rss-scripts.sh`). RSS in MiB:

| Build | min | median | max | file-backed | anonymous |
|---|---|---|---|---|---|
| `main` 318151c, run 1 | 27.3 | 27.5 | 27.9 | — | — |
| `main` 318151c, run 2 | 27.6 | 27.7 | 27.8 | 18.2 | 9.4 |
| spec 029, run 1 | 29.1 | 29.3 | 29.4 | 19.2 | 10.0 |
| spec 029, run 2 | 28.7 | 28.9 | 29.1 | 19.2 | 10.0 |

**+1.4 MiB (5%), outside the noise** (each build's spread is ≤ 0.6 MiB):
~1.0 MiB is the larger binary's code pages (31.9 vs 29.6 MB), ~0.5 MiB
heap. RP-148.

## `serendipd` while the built-in runner works

`rss-run.txt` (every 2 s): 32.1–33.3 MiB while INC-4's two runs went
(median 32.7), peak 34.7 MiB over all runs and chat; ~2.4% of a core
during runs, ~0.9% idle afterwards. The model's work is on the
endpoint, so `serendipd` holds a conversation (≤ ~64 KiB of text) and
the run's read log.

## The endpoint (desktop RTX 4060, not the L480)

3.4 GiB VRAM with the model loaded; the process's host working set 5.4 GB
(the memory-mapped model file); ~54 tokens/s generation, ~1,300 tokens/s
prompt.

## Time to a result and tokens, per runner

| Runner | Where | Time (claim to report) | Tokens |
|---|---|---|---|
| Built-in, Gemma 4 E4B on the 4060 | the L480 | 56–121 s per run (median ~94 s) | 30k–62k prompt, 2.8k–6.1k completion per run |
| Claude Code plugin | kind (T017) | median 30 s (24–34, 6 runs) | not reported by the runner; $0.37–0.54 a run |
| Watcher (`claude -p`) | kind (T017) | median 30 s (11 runs) | not reported; same plan |

The built-in runner's prompt tokens are the sum over its requests (each
resends the conversation).

## The four seeded faults with the built-in runner (final build)

| Fault | Incident | Access | Result | Time | Tokens (prompt/completion) |
|---|---|---|---|---|---|
| Bad image (web) | INC-1, by hand | stored → cluster | stored: none, asks for cluster; cluster: **named, high** (events) | 99 s + 121 s | 51.0k/5.0k + 53.2k/6.1k |
| Missing variable (cart-api) | INC-2 | stored | **named, high** (stored log line) | 72 s | 40.5k/3.7k |
| Config change (orders-api) | INC-3 | stored | **named, high** (`LISTEN_PORT` "eighty", log) | 94 s | 45.0k/4.8k |
| Out of memory (catalog-api) | INC-4 | stored → cluster | stored: none; cluster: **named, high** (runtime "last exit: OOMKilled") | 117 s + 71 s | 61.3k/5.9k + 49.5k/3.5k |

Before the fixes found here (RP-147, `faults-run1.txt`, and INC-1's
earlier runs): INC-2 failed (`runnerError`, over the 16k window), INC-3
only partly, INC-4 not named, and INC-1's cluster runs read nothing live
or ended `malformedReport`.

## Criterion 10's failures (`fail-*.txt`)

| Case | How | Result | Requests | Time |
|---|---|---|---|---|
| Malformed answer | `stub.py text` (text, never a tool call) | `failed: malformedReport` "didn't call submit_report when asked to" | 2 (the second only `submit_report`, required) | 27 ms |
| Timeout | `stub.py hang`, `timeoutMinutes: 1` | `failed: timeout` "passed its deadline" | 1 | 60.0 s |
| Unreachable | nothing on the port | `failed: endpointUnreachable` | 0 answered | 26 ms; a second run in the down minute too (25 ms) |

## Chat (criterion 13's first line)

INC-3, "What changed before it began?": streamed by the built-in runner
in ~20 s, one read (the timeline), cites [read 1], names the `env`
update to orders-api at 17:06:57 as the change just before the alert
(`chat-builtin.txt`).
