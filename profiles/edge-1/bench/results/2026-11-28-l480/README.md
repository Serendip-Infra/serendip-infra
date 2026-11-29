# The L480, 2026-11-28: first real hardware

Not a simulation, but not a T470 either: a ThinkPad L480 (i5-8250U, 4
cores / 8 threads, 8 GB, NVMe), Ubuntu 24.04.5, K3s v1.36.4+k3s1 with
Cilium 1.20.5 from `serendip-agent bootstrap --cni cilium`. `serendipd`
was `main` `ae70292`.

- **`run1/`** and **`run2/`**: `bench-edge1` with no `--sim-*` flags and
  no packages, each on a fresh cluster (K3s uninstalled, Cilium's
  leftovers removed and the node rebooted between them; see
  `docs/architecture/operations.md`, "Networking").
- **Run 2 against run 1:** PASS, every group within tolerance.
- **Write-up:** `../../002-edge1-footprint.md`, "The L480: first real
  hardware".

**Ignore the volume tables** in both `summary.md` files. The harness kept
the kubelet's statfs figure for local-path volumes, which on K3s is the
whole root filesystem (RP-114, fixed since). Memory, CPU and timings are
unaffected.
