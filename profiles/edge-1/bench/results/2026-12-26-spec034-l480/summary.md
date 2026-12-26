# Spec 034 T019: the L480's upgrade to HTTPS's build, and HTTPS turned on (2026-12-26)

ThinkPad L480 (i5-8250U 4c/8t, 7.7 GiB, Ubuntu 24.04.5), K3s v1.36.4+k3s1
with Cilium 1.20.5, one node, the observability package installed. Times are
UTC. Before T019 the L480 ran spec 033's preview release
(`preview-20261223-39296bb`, kept as `serendipd.release`). Spec 034 is
`spec-034`, built stripped like the release (`-trimpath -s -w`, CGO off):
first `4c0c91d` (part A), then the fixes T019 found, `4c4a1ff` (the gateway
on the records' addresses), `0dabcd3` (a reissue on an ACME directory
change) and `2e8fff9` (the suggested records).

## `serendipd` at idle with HTTPS off (criterion 18, "before")

The same method as spec 033 T019 (`idle.sh`, run by `root.sh` as the
systemd unit `t034`). With the service stopped, each build ran alone on its
own copy of the store, with the agent channel on: 10 minutes idle, then RSS
every 15 s and CPU over 5 minutes. The runs were interleaved, 02:46 to 03:46.

| Run | RSS min / median / max (MiB) | anonymous (MiB) | file-backed (MiB) | CPU over 5 min |
|---|---|---|---|---|
| release, run 1 | 41.9 / 42.3 / 42.6 | 14.7 | 28.1 | 1.76 s |
| spec 034, run 1 | 43.1 / 43.4 / 43.8 | 14.9 | 28.5 | 1.66 s |
| release, run 2 | 41.9 / 42.3 / 42.9 | 14.5 | 27.9 | 1.57 s |
| spec 034, run 2 | 42.6 / 43.1 / 43.5 | 15.0 | 28.3 | 1.94 s |

- **+0.95 MiB** at the median (43.25 against 42.3), about 0.4 MiB of it file-
  backed (spec 034's code) and 0.35 MiB heap. Well under 10 MiB.
- **CPU:** 0.55 to 0.65% of a core for every run; spec 034's mean is
  0.05% of a core above the release's.
- **Nothing new runs:** 30 pods and 2 listeners on every run
  (`idle.log`). With HTTPS off, no copy of the store gained a setting
  (`https-off-*.txt`: `localhost`, no agent channel record).

## The upgrade (criterion 10)

`root.sh` then installed spec 034's `serendipd` and agent and restarted the
agent: it moved to the agent channel's TLS by itself, with the same node ID
and credential (`specs/034-https/testdata/t019-agent.txt`). `snap-before.txt`
and `snap-after.txt` hold the same workloads, pods, claims and Helm
releases.

## The cluster and `serendipd` with HTTPS on (criterion 18, "after")

`foot.sh` sampled the running service and the cluster once a minute for 10
minutes: `foot-off.txt` with spec 034's build and HTTPS off (03:53, after
the upgrade), `foot-on.txt` with HTTPS on, `lab.serendipinfra.com` on Let's
Encrypt production (04:53, 11 minutes after `serendipd`'s last restart and
5 minutes after the last test). Means of the 10 samples:

| | HTTPS off | HTTPS on | change |
|---|---|---|---|
| `serendipd` RSS | 43.5 MiB | 46.1 MiB | +2.6 MiB |
| `serendipd` CPU | 0.60% of a core | 0.81% | +0.21% |
| cert-manager (controller, cainjector, webhook) | 72 Mi, 6.6m | 80 Mi, 7.6m | +8 Mi, +1.0m |
| kgateway's controller | 39 Mi, 3.4m | 44 Mi, 4.6m | +5 Mi, +1.2m |
| the gateway's Envoy (`serendip-external`) | 34 Mi, 9.2m | 26.1 Mi, 9.5m | −7.9 Mi, +0.3m |
| ServiceLB's pod (new: the gateway is a LoadBalancer) | none | 2 Mi, 0m | +2 Mi |
| ThunderID (sign-in) | 13.9 Mi, 1.0m | 16 Mi, 1.2m | +2.1 Mi, +0.2m |
| the agent's RSS | 13.9 MiB | 13.6 MiB | −0.3 MiB |

- **Memory: about +11.6 MiB** for what HTTPS adds or changes (`serendipd`
  and the pods above), over criterion 18's 10 MiB: risk register RP-335.
  Most is cert-manager's controller (+8 Mi), which now watches the ACME
  Issuer, Orders and Challenges.
- **CPU: about +0.5% of a core** (`serendipd` +0.21%, the pods +2.9m),
  under 1%.
- **The node** used 67 MiB more by `free` (3298 against 3365 MiB) and 220
  MiB more by `kubectl top node` (which counts page cache). The samples are
  an hour apart and the observability package's Prometheus and OpenObserve
  grow as they ingest, so that difference isn't HTTPS's alone.
- The Envoy pod and ThunderID were new pods (HTTPS rolls both), so part of
  their change is a fresh process against an hour-old one.

## Files

`root.sh`, `idle.sh`, `snap.sh`, `foot.sh` and `swap.sh` are the scripts;
`root.log`, `idle.log` and `swap.log` their logs (`root-try1.log` is the
first try, which stopped before changing anything: two backups had one
name). None of these files holds the L480's network addresses (checked).
