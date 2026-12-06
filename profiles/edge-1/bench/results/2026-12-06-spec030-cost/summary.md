# Spec 030 T025: cost and delivery insights on the L480 (2026-12-06)

**Hardware:** ThinkPad L480 (i5-8250U 4c/8t, 7.7 GiB, K3s with Cilium,
the observability package installed; 39 pods, CPU requests 26%, memory
requests 53%). Times are UTC. `main` is `4c40516`; spec 030 is `spec-030`
at `6af361b` (the sampler's watch-cache lists), each built with its own
console. The store and binary were backed up to
`~/old-serendip-2026-12-06/` first.

## Criterion 33: light enough

| Measure | Target | Result | |
|---|---|---|---|
| Idle memory, collection on | within noise of `main` | **+4.9 MiB** (35.5–35.8 against 30.6–30.8 MiB) | accepted, RP-166 |
| One sample, 50 Deployments: CPU | under 50 ms | **73 ms** median, 85 max | accepted, RP-165 |
| One sample: wall time | under 100 ms | **90 ms** median, 101 max | met (after the fix below) |
| Store, a simulated year | under 25 MB | **10.8 MB** (9.7 vacuumed) | met |
| A Project's 30-day costs | under 200 ms median | **151 ms** (128–189) | met |
| An Application's 90-day insights | under 200 ms median | **21 ms** (11–34) | met |

### Idle memory and CPU (`idle.sh`, `chain.sh`)

Spec 029's method. With the service stopped, each build was started by
hand on **its own copy** of the store (so spec 030's migration and
delivery backfill never touched `main`'s), idle 10 minutes, then RSS
every 15 s for 5 minutes, CPU ticks over the same 5 minutes, and
`smaps_rollup` at the end. Interleaved, twice each.

| Run | RSS min / median / max (MiB) | anonymous | file-backed | CPU |
|---|---|---|---|---|
| `main`, run 1 | 30.3 / 30.6 / 31.3 | 11.1 | 19.4 | 0.68% of a core |
| spec 030, run 1 | 35.1 / 35.5 / 36.3 | 14.6 | 20.8 | 0.72% |
| `main`, run 2 | 30.5 / 30.8 / 31.0 | 11.6 | 19.4 | 0.65% |
| spec 030, run 2 | 35.2 / 35.8 / 36.3 | 14.5 | 21.2 | 0.73% |

- **+4.9 MiB (16%), outside the noise** (each build's spread is under
  1 MiB): about 1.6 MiB the larger binary's code (33.8 against 31.9 MB),
  about 3.3 MiB heap. Collection ran: each spec-030 copy got hourly rows
  and its 6 earlier deploys rebuilt from the audit log.
- CPU is within noise. Accepted by the user, to be optimised later
  (RP-166).

### One sample with 50 Deployments (`cmd/bench-cost sample`)

50 real Deployments would be about 50 more pods on a node whose limits
were at 114%, so `bench-cost sample` runs the **real** sampler against
the L480's cluster and adds 50 synthetic Deployments (seeded into a copy
of the store, so their holder snapshots resolve) on the real node and a
synthetic second one: 57 holders on 2 nodes. Each of 12 ticks of the
real `CostCollector` is timed; the tick is the only work in the process,
so `getrusage` gives its CPU.

| Build | CPU median / max | Wall median / max | Reads (wall) | Snapshots | Write |
|---|---|---|---|---|---|
| Lists through K3s's datastore (`sample3.json`) | 124 / 137 ms | 1 056 / 2 846 ms | 864–2 809 ms | 10–31 ms | 11–19 ms |
| **Lists from the watch cache** (`sample4.json`) | **73 / 85 ms** | **90 / 101 ms** | 37–72 ms | 7–16 ms | 9–17 ms |

- **Fixed here** (`6af361b`): K3s answered a pod list through its SQLite
  datastore in 6–850 ms (`kubectl get --raw /api/v1/pods`, 8 tries).
  With `resourceVersion=0`, served from the API server's watch cache,
  it took 5 ms every time. The cache may trail the datastore by a
  moment, which a 5-minute sample doesn't notice.
- **The CPU** is about 45 ms decoding the 370 KB pod list (then each
  pod's spec and status again) and about 25 ms the store. 50 real
  Deployments would add their pods' JSON: about 100 ms by estimate, not
  measured. Accepted by the user, to be optimised later (RP-165;
  criterion 33 carries the amendment).
- `sample2.json` is the same run before the per-phase CPU split.

### Store size on a simulated year (`cmd/bench-cost year`, `year.json`)

`bench-cost year` drove the **real** collector over 13 months and 2 days
of 5-minute marks (114 446 ticks) on a fake clock, into a fresh store:
a synthetic sampler with 50 Deployments on 2 nodes (and 10 claims),
used hours filled through the real `CostUse`, the real daily pass
rolling up after 35 days and purging past 13 months, and 20 deploys a
day through the real delivery store (7 948 written, 7 908 kept).

| Table | Rows | MB (with indexes) | Plan estimate |
|---|---|---|---|
| `cost_hour` (35 days) | 46 750 | 4.60 | 5.2 |
| `cost_hour_node` | 1 700 | 0.15 | 0.2 |
| `cost_day` (13 months) | 19 800 | 2.03 | 2.4 |
| `cost_day_node` | 720 | 0.07 | — |
| `cost_holder` | 50 | 0.02 | 0.1 |
| `delivery` (13 months) | 7 908 | 3.62 | 3.6 |
| **The file** (after a checkpoint) | | **10.81** (live 10.72, vacuumed 9.67) | **~11.5** |

Holders never changed names in the simulation, so `cost_holder` has one
snapshot each (the plan allowed ~200). Took 65 minutes on the L480.

### Query times (`query.sh`, `q-costs.txt`, `q-insights.txt`)

A second simulated year was written into a copy of the L480's real
store (`query-year.json`; 18.2 MB with the store's own data). Spec 030's
`serendipd` ran on it on its own port with no cluster, and a key never
seen before (so it was made Owner at `/` on start). 1 warm-up, then 21
calls each, all 200:

- `GET /v1/costs?scope=Project/<bench-p1>` over 30 days: **151 ms**
  median (128–189). Units only: no expenses were entered, so no pricing
  step ran.
- `GET /v1/insights/delivery?application=<bench-p1-app>` over 90 days:
  **21 ms** median (11–34), 194 records, the pipeline's last
  Environment.

## The live re-runs (spec 030 installed as the service)

Installed 11:26:36Z with a systemd drop-in giving it two API keys
(`t030-verifier`, Owner at `/`; `t030-reader`, Reader on `t029` only).

- **Criterion 9 (capacity reconciles): PASS.** The 11:00Z (1 800 s
  covered, from the start), 12:00Z (3 600 s) and open 13:00Z hours:
  the node's CPU and memory capacity equals the sum of its lines
  exactly, idle ≥ 0, overcommitment 0, no duplicate rows.
- **Criterion 17 (Project isolation): PASS.** `t030-reader` got 403 at
  `/`, on `/v1/costs/nodes`, on Project `demo` and on the insights
  settings. Its t029 answer has only t029's five Deployments, no `lines`
  or `categories`, and is identical to the Owner's t029 answer; its
  usage (0.75 core-hours requested) equals t029's group at `/`.
- **Criterion 23 (outcomes): PASS** (`c23.py`, `c23.log`), with the
  deploy deadline at 1 minute, in the throwaway Project `t030l`:

  | Case | Result |
  |---|---|
  | A good image | ready 14 s after its write |
  | A missing image | failed 15 s after its write, before the 60 s deadline |
  | A slow start (a port with no name, fixed after the deadline) | deadline at write + 60 s, then lateReady, both kept |
  | Replaced while progressing | superseded 1 s after its write, no deadline or failure |
  | Failed, then replaced | keeps `failedAt`, gains `supersededAt` |

  The deadline was set back to 15 minutes, and `t030l` was deleted
  (cascade, Approval `01a24b77-a81f-74db-9009-ee49e8243d0d`).
- **Criterion 15 (crash and restart): PASS** (`c15.py`, `c15.txt`). The
  user stopped the service at 13:47:17Z, after the 13:45Z sample, and
  started it at 13:55:09Z. At the 14:00Z mark it logged "the last sample
  (2026-12-06T13:45:00Z) is 15m0s old: starting fresh". The 13:00Z hour
  closed with **2 700 s covered (75%)**, as predicted before the stop:
  the 15 minutes from 13:45Z are uncovered, not filled. No duplicate
  rows; capacity still equals the sum of the lines. Each of the six
  Deployments running throughout has exactly 100m × 2 700 s = 270 000
  millicore-s; `t030l`'s three have 60 000 (10 minutes, to their delete
  at 13:10Z). The spec's "40 minutes in, 10 minutes out" shifted by a
  few minutes, as on kind: 75% here, 83% in the spec's example.
- **Criterion 11 (time-weighted, three full hours): PASS.** Read at
  17:03Z, after the restart at 13:55Z: the 14:00Z, 15:00Z and 16:00Z
  hours each closed with 3 600 s covered, and in each all 6 running
  Deployments have exactly 100m × 3 600 s of CPU and 256 MiB × 3 600 s
  of memory requests: requests × 3 hours over the three, no duplicate
  rows. (The 12:00Z hour was exact too, 9 of 9, with `t030l`.)
