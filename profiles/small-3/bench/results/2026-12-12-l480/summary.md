# Spec 031 T027: idle costs on the L480 (2026-12-12)

ThinkPad L480 (i5-8250U, 7.5 GiB usable, Ubuntu 24.04.5), K3s
v1.36.4+k3s1 with Cilium 1.20.5. `serendipd` and `serendip-agent` built
from `spec-037` with `spec-031` merged (`4899e81`). Other machines:
`serendip-vm1-amd` (VirtualBox, 4 vCPU, 8 GB) and `serendip-vm2-intel`
(VirtualBox, 8 vCPU, 6 GB), one home LAN. Criteria 27 and 28.

## Files

- `stage2-l480-memory.txt`: 12:04Z, SQLite, the L480 plus vm1 as a
  worker (vm1's agent is the last line).
- `stage3-l480-memory.txt`: 14:09Z, embedded etcd, three members; CPU
  over 60 s; vm1's and vm2's K3s and agent.
- `etcd-1-member-l480.txt`: 15:52Z, embedded etcd, the L480 alone again
  (one member, both VMs removed); CPU over 120 s. The node booted at
  14:49 after a power loss, so K3s had run 62 min.
- The SQLite baseline with one machine is spec 037's T009
  (`profiles/edge-1/bench/results/2026-12-12-spec037-l480/`): 2 to 12
  min after a K3s restart.

RSS from `/proc/<pid>/status`; CPU from `/proc/<pid>/stat` (user +
system) over the interval.

## Results

| On the L480 | SQLite, 1 machine | SQLite, 2 machines | etcd, 3 members | etcd, 1 member |
|---|---|---|---|---|
| `k3s-server` RSS | 1084–1174 MiB | 1476 MiB | 1887 MiB | 1365 MiB |
| `k3s-server` CPU | — | — | 30% of a core | 26% of a core |
| `serendipd` RSS | 41–43 MiB | 41.2 MiB | 43.4 MiB | 38.7 MiB |
| `serendipd` CPU | — | — | 1.0% of a core | 0.6% of a core |
| `serendip-agent` RSS | — | 12.5 MiB | 13.1 MiB | 13.0 MiB |
| `serendip-agent` CPU | — | — | 0.07% of a core | 0.07% of a core |
| `free` used | 3021–3314 MiB | 3355 MiB | 3087 MiB | 2915 MiB |

Other machines (etcd, 3 members): vm1's `k3s-server` 975 MiB and its
agent 13.6 MiB; vm2's 766 MiB and 10.7 MiB. vm1's agent as a worker
(stage 2): 14.0 MiB.

## What it says

- **Criterion 27 PASS:** the agent idles at 11–14 MiB RSS on all three
  machines (the L480 13 MiB), under 50 MB, and ~0.1% of a core.
- **`serendipd` with three nodes against one:** +2 to +5 MiB RSS and
  about +0.4% of a core (heartbeats every 30 s, the Node reconciler's
  reads); inside the samples' noise for memory. RP-176.
- **K3s with etcd against SQLite:** the L480's `k3s-server` held about
  1.1–1.2 GiB on SQLite alone shortly after a restart and 1.33 GiB on a
  one-member etcd an hour after boot; with three members 1.84 GiB, the
  biggest step (etcd's peers, three nodes' objects and leases). The
  readings weren't taken at equal uptimes (K3s's RSS grows with uptime:
  spec 037 saw 1.7 GiB after 12 days on SQLite), so the etcd cost on
  one machine is "a few hundred MiB at most", and at three members
  about +0.4–0.7 GiB on the primary. A member that isn't the primary
  ran K3s in 0.75–0.95 GiB. RP-173.
- The L480's memory in use stayed near 3 GiB of 7.5 in every stage: the
  page cache and K3s's own trimming move it more than the datastore
  does.
