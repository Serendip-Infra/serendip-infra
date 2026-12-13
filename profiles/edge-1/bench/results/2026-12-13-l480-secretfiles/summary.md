# Spec 036 T014: the secret-files package, the audit and `serendipd` on the L480 (2026-12-13)

ThinkPad L480 (i5-8250U, 8 GB, Ubuntu 24.04.5), K3s v1.36.4+k3s1 with
Cilium 1.20.5, cert-manager 1.21.2, OpenBao 2.7.1, one node, the
observability package installed. `serendipd` upgraded from spec 037's
build (`4899e81`) to `spec-036` at `16aac6b` at 18:04:53Z. Evidence for
each criterion: `specs/036-workload-identity/testdata/t014-live.txt`.

## `serendipd`'s idle RSS (criterion 12)

`rss.sh`: RSS by `ps` every 30 s, nothing else calling the API.

| Build | Window (UTC) | Samples | Pods | RSS min / mean / max |
|---|---|---|---|---|
| spec 037, up 27 h | 17:57–18:04 | 15 | 31 | 40.2 / 40.8 / 41.6 MiB |
| spec 036, up 1–13 min | 18:06–18:17 | 24 | 31 | 37.9 / 38.4 / 39.0 MiB |
| spec 036, up 1 h, after the run | 19:05–19:14 | 20 | 30 | 39.9 / 40.3 / 40.9 MiB |

The same resources in the first two rows. After an hour of identities,
mounts, writes and the audit, spec 036 idles 0.5 MiB under spec 037's
mean. Without the package the feature adds no pods (31 and 31).

## The package (`pkgsample.sh`, every 15 s)

metrics-server's per-container working set and CPU for the package's
four containers, the node's working set (`kubectl top node`), `free`'s
used, and the containerd shims (count and summed RSS).

| Phase | Window (UTC) | Package pods | Node working set (mean) | `free` used (mean) | Shims |
|---|---|---|---|---|---|
| Before | 18:18–18:23 | – | 4770 MiB | 3139 MiB | 29, 511 MiB |
| Idle, nothing mounted, 2 m refresh | 18:25–18:35 | 21–24 MiB, 4–7m CPU | 4853 MiB | 3242 MiB | 31, 545 MiB |
| In use, two pods, 1 m refresh | 18:40–18:50 | 28–30 MiB, 4–10m CPU | 4919 MiB | 3295 MiB | 33, 581 MiB |
| After removal (and the bed's 3 pods gone) | 19:06–19:14 | – | 4892 MiB | 3228 MiB | 28, 494 MiB |

- **Each shim's own memory** is about 5 MiB: `RssAnon` in
  `/proc/<pid>/status`, 140 MiB over 28 shims. The rest of a shim's
  ~17 MiB RSS is the shim binary, shared by all of them.
- **The node's working set drifted** ±100 MiB over the hour, more than
  the package. Installing it read +83 MiB, but removing it (with three
  more pods) read no drop. The API server's and kubelet's share can't be
  separated from that drift, so it isn't counted (RP-215).
- **Stated cost** (`openbao.FilesRequirements`): idle 35 MiB and 5m CPU
  (the pods' 24 MiB at most plus two shims' 10 MiB); in use 40 MiB and
  10m CPU. metrics-server counts each container in whole millicores, so
  4m is its floor for four containers (kind's crictl read 1.6m average).
- **Install:** 51 s through the API, 41 s of it pulling 123 MiB of
  images over the L480's 100 Mb/s link. The node's CPU read +320m in the
  15 s window as the pods started. Removal took 11 s.

## The workload audit's cost per read (criterion 16, `auditcost.sh`)

500 reads of one Secret on one connection from a pod, 3 rounds each
way. OpenBao's CPU is its container cgroup's `usage_usec`. The log is
OpenBao's lines in the window.

| | Off | On | Added |
|---|---|---|---|
| Client time per read | 21.6 ms (20.7–23.0) | 23.8 ms (22.0–25.0) | +2.2 ms |
| OpenBao CPU per read | 5.29 ms (5.12–5.57) | 5.79 ms (5.33–6.07) | +0.50 ms |
| OpenBao log per read | 0 | 3.87 KB (two lines) | +3.87 KB |

The rounds spread about as much as the difference in time and CPU. The
log's 3.9 KB a read, sent to the logs store while the audit is on, is
the cost that's sure. A mounted Secret refreshed every 2 m is 30 reads an
hour, about 115 KB an hour. Serendip's own 30 s checks add more
(RP-225).

## Files

- `rss.sh`, `pkgsample.sh`, `auditcost.sh`: the samplers, run on the
  L480 as `serendip` from `~/t036`.
- `rss-*.txt`, `pkg-*.txt`, `auditcost-*.txt`: their raw output. In
  `rss-before-037.txt` the samples from 18:05:07 on are the new build's
  (the upgrade ran during the sampler), and they aren't counted.
