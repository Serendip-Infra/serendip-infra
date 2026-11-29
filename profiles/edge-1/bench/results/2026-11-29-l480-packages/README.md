# The L480 with packages, 2026-11-29

The L480 (ThinkPad L480, i5-8250U, 8 GB, NVMe), Ubuntu 24.04.5, K3s
v1.36.4+k3s1 with Cilium 1.20.5 from `serendip-agent bootstrap --cni
cilium`, on a fresh cluster. `bench-edge1 --package` with no `--sim-*`
flags; `serendipd` and the harness at `659bfb7`, which has the disk fix
(RP-114), so the volume tables are right.

- **`run1/`:** the platform, the observability package idle and under
  the log load, HTTP traffic untraced and traced, and a 60-minute disk
  phase with both packages and the load.
- **Write-up:** `../../002-edge1-footprint.md`, "The L480 with the
  observability and tracing packages".
- **The summary's "Stated cost" peak** (1960 MiB) includes tracing,
  because the disk phase ran with it installed. The 10-minute load
  phase alone peaked at +1184 MiB; the stated peak takes the disk
  phase's as an upper bound.
