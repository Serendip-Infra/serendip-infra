# llamacpp: versions and upstream assumptions

The local-model package (specs/029-ai-diagnosis plan decision 14, T014).
Checked 2026-12-03 (the oss-researcher subagent against llama.cpp's
server README and Dockerfiles on master, NVIDIA's and AMD's docs; the
image tags and digests against ghcr.io).

## Images: llama.cpp v1.1.0 (2026-11-26), pinned by digest

| Build | Tag | Index digest | When |
|---|---|---|---|
| CPU | `server-v1.1.0` (build `b12774`) | `sha256:ce3817b5…5b20` | only with the tier check overridden for a test (`SERENDIP_TEST_AI_TIER_FITS=1`) |
| CUDA 12 | `server-cuda-v1.1.0` (= `server-cuda12-v1.1.0`) | `sha256:207146b5…09a2` | a node with `nvidia.com/gpu` |
| ROCm | `server-rocm-v1.1.0` | `sha256:b862538f…678e` | a node with `amd.com/gpu` |

- T001 measured build `b12845` from the release binaries. llama.cpp now
  tags releases `vX.Y.Z`; the images have no `server-bNNNN` tag for that
  build, so the package pins the v1.1.0 images instead.
- The image's entrypoint is `/app/llama-server`. It runs as root, and
  sets `LLAMA_ARG_HOST=0.0.0.0` and `LLAMA_ARG_PORT=8080` (the CUDA
  Dockerfile; the package passes `--host` and `--port` anyway).

## The pod

- Runs as root (the images set no user; RP-142), with every capability
  dropped, no privilege escalation, `RuntimeDefault` seccomp, and no
  service-account token.
- **NVIDIA:** `runtimeClassName: nvidia` is set only when that
  RuntimeClass exists (K3s and some GPU Operator set-ups don't make the
  NVIDIA runtime containerd's default; naming a missing one would refuse
  the pod). Unverified on hardware.
- Not pinned to a node: the GPU limit keeps it on a node of the GPU's
  vendor.

## Flags

`-hf bartowski/google_gemma-4-E4B-it-GGUF:Q4_K_M --no-mmproj --alias
gemma-4-e4b -c 16384 -np 1 --sleep-idle-seconds 600 --api-key-file
/etc/llama/api-key --host 0.0.0.0 --port 8080`, with
`LLAMA_CACHE=/models` (the PVC) so the download survives a restart.

- `--jinja` is on by default (tool calls need it). `-ngl` defaults to
  `auto`, so a GPU build offloads what fits.
- `--no-mmproj`: Gemma's repo has a vision projector, which `-hf` would
  otherwise download too.
- `--api-key-file`: one key per line. `/health` needs no key.
- `/health`: 503 while loading, 200 when ready. It neither wakes a
  sleeping server nor resets its idle timer. What it answers while
  asleep isn't documented; T014's live check saw 200, the pod staying
  Ready, so the readiness probe is safe with sleep.

## GPU node labels (the tier)

- **NVIDIA:** the device plugin's `nvidia.com/gpu` (allocatable count)
  and GPU Feature Discovery's `nvidia.com/gpu.memory` (MiB, per GPU;
  with MIG, the MIG device's). Without GFD the memory is unknown, and
  the node is `tooSmall`.
- **AMD:** `amd.com/gpu`, and the node labeller's `amd.com/gpu.vram`
  (`16G`, read as GiB) or the legacy key `beta.amd.com/gpu.vram.16G`.
  Which form each labeller version writes wasn't confirmed; both are
  read.
- Neither GPU path is tested on hardware here (no GPU node). The CPU
  build is checked live on the desktop's kind.

## Upgrades

Change the three digests together, from one release, and re-run
`TestLiveInstall` (`LLM_LIVE_KUBECONFIG`). The Deployment uses
`Recreate` (one volume), so an upgrade has a short gap; the model cache
is kept.
