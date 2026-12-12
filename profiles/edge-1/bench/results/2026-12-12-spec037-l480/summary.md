# Spec 037 T009: the bundled Traefik removed on the L480 (2026-12-12)

ThinkPad L480 (i5 8th gen, 8 GB, Ubuntu 24.04.5), K3s v1.36.4 with
Cilium 1.20.5, edge-1, one machine. `serendipd`, the CLI and the agent
built from `spec-037` at `7da8f83`. Before this run: spec 030's
`serendipd`, K3s up 12 days with Traefik (installed first, 2026-11-28).

## What ran (UTC)

- 06:32 the store backed up (`~/old-serendip-2026-12-12/`, SHA-256 equal
  to the live store), `serendipd` stopped.
- 06:39:44 `serendipd` (spec 037) started with the agent channel on
  `192.168.1.22:8089`.
- 06:40:28 the agent installed from an invitation; 06:40:50 the adopt
  approved: the Node `Joined`, primary.
- 06:41:17 the planner proposed `removeBundledIngress` and filed its
  apply Approval (Pending, `system:reconciler`).
- 06:50:49 approved by `person:admin` in the console; the plan Succeeded
  06:51:29 (40 s; step 3, K3s's restart, 20 s).

## The footprint

`foot.sh` samples (`kubectl top node`, `free -m`, process RSS). Before:
06:36 (`serendipd` stopped), 06:42, 06:43. After: every minute
06:53–07:03 (`foot-after.txt`).

| | Before | After (10 samples) |
|---|---|---|
| Node working set (`kubectl top node`) | 4314 (no `serendipd`), 4038, 4130 MiB | 3458–3748 MiB |
| `free` used | 3790, 3838 MiB | 3021–3314 MiB |
| `k3s-server` RSS | 1707, 1731 MiB | 1084–1174 MiB |
| Traefik's pod | 36 MiB (ServiceLB's 0) | gone |
| `traefik.io` CRDs | 25 | 0 |
| `serendipd` RSS | 46 MiB | 41–43 MiB |

**What can be attributed to the removal:** Traefik's pod, 36 MiB, and
whatever the API server held for 25 `traefik.io` CRDs (RP-046 measured
CRDs' cost on the API server before). The rest of the ~400–650 MiB drop
in working set is mostly `k3s-server` itself (−560 to −650 MiB RSS),
which a K3s restart after 12 days' uptime resets anyway: this run can't
separate the two. A later sample at a similar uptime (spec 031's T028
runs on this machine next) gives the settled number. Google Cloud (T008)
measured the same pod at 19–24 MiB and its machine 153 MiB lower.

## Availability during the restart

`poll.sh` every 2 s (5 s with timeouts), 06:42:39–07:03:03, 237 samples:
the API (`/readyz`) down in 1 (06:51:07); ThunderID's route through the
external gateway (`/.well-known/openid-configuration`) 200 in all 237.
The app route (`cmp-be13c5a065`) gave no answer within 3 s in all 237,
before and after alike: an existing fault, not this change (its nginx
answers on its Service; `verification.md` T009, F1).
