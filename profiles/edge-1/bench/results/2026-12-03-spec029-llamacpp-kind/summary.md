# Spec 029 T014: the local-model package on the desktop's kind (2026-12-03)

The question: what the local-model package (`providers/ai/llamacpp`)
costs on a node, idle (model unloaded) and at its peak, so its
`Requirements` can be stated. No GPU node exists here, so this is the
**CPU build** on the desktop's kind (`serendip-t018`, one node, Docker's
VM at 7.76 GiB, Ryzen 7 7840HS), installed with the real installer
(`TestLiveInstall`, `LLM_LIVE_KUBECONFIG`).

## Set-up

- llama.cpp `server-v1.1.0` (build `b12774`, commit `171527522`), pinned
  by digest; Gemma 4 E4B Q4_K_M (`bartowski/google_gemma-4-E4B-it-GGUF`),
  `-c 16384 -np 1 --sleep-idle-seconds 600 --no-mmproj`.
- The node already ran the platform and the observability package. The
  figures are the node's use (`docker stats` on the node container)
  beyond the same node without the package, as for the other packages
  (RP-046).

## Results

| Phase | Node memory | Beyond the baseline | CPU |
|---|---|---|---|
| Baseline, no package (`baseline.txt`) | 2.35 GiB | | 25–44% |
| Loaded, idle (`loaded.txt`) | 5.20 GiB | +2.86 GiB | ~29% |
| Peak: a 10 128-token prompt, 298 tokens out (`peak.txt`) | 5.23 GiB | **+2.88 GiB** | up to 282% (2.8 cores) |
| Unloaded, 10 idle minutes later (`idle.txt`) | 3.39 GiB | **+1.04 GiB** | ~23% (no more than the baseline) |

- **Install to Ready:** 8 min 21 s, nearly all of it the model's
  download (5.4 GB) into the PVC. The first completion through the
  port-forward took 1.4 s; a wrong key was refused (`install.log`).
- **The peak prompt:** 5 min 23 s end to end on CPU, prompt at 41
  tokens/s (`peak-answer.json`). Its answer named the refused database
  connection correctly.
- **Waking** from sleep: 12 s to answer a short request.
- **`/health` while asleep:** 200, and the pod stayed Ready, so the
  readiness probe is safe with `--sleep-idle-seconds`.
- **Unloaded memory** (+1.04 GiB) is above T001's 375–421 MiB for Gemma
  after sleep. That was the process's RSS; this is the node's, which
  also counts the model file's pages the kernel keeps for the container.

## What it sets

`llamacpp.Requirements`: idle 1070 MiB / 10 mcores, peak 2960 MiB / 2850
mcores, measured here. On a GPU node the weights go to GPU memory, so the
host's peak should be lower and the time per investigation far shorter;
both are measured when a GPU node exists (T014's Verify, RP-142).

## Through serendipd (the install path, 2026-12-03 13:41)

serendipd restarted with `SERENDIP_TEST_AI_TIER_FITS=1` (it logged the
RP-142 warning at start):

- `serendip packages list`: `llamacpp` available and installable, with
  the cost above.
- `serendip provider-instances create` (providerId `llamacpp`,
  capabilityId `inference`): Ready about 30 s later. The installer
  adopted the server the live test left, rolled it once for the new pod
  settings, and the model loaded from the cache in 11.6 s.
- The connection was created by the package: enabled, base URL
  `http://llama-server.serendip-llm.svc:8080/v1`, model `gemma-4-e4b`,
  `source: package`.
- `serendip ai test`: passed, tool calls working, 22.5 s (CPU build).
- `GET /v1/ai` still says tier `tooSmall` (no GPU): the override
  changes only what the catalogue offers.

## Without the override (14:04)

serendipd restarted without the variable (no warning in its log):

- `serendip packages list`: `llamacpp` not installable: "package
  llamacpp isn't offered here: no node has a GPU with 6 GiB free; use
  the Claude Code plugin or connect an endpoint on the AI page".
- The instance already installed stays `Ready=True` (the check applies
  only to a new install), and `GET /v1/ai` says `tooSmall`.
- The same check on the L480 (real hardware) is still to do.
