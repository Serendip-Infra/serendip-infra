# The Longhorn trial (spec 032 T002)

Longhorn 1.13.1 on three throwaway Google Cloud VMs (`e2-standard-2`: 2
vCPUs, 8 GB, balanced disks), K3s v1.36.4 with Cilium, made highly
available through Serendip, on 2026-12-19. The settings are `values.yaml`:
2 copies, one of each CSI sidecar, no UI. Cloud disks and networks aren't
laptop ones, so no speed here predicts the L480's.

**Outcome: it doesn't pass.** One node was over both idle marks, and the
marks don't move (plan decision 13). Everything else passed, two of them
with a fix Serendip would need. The user kept Longhorn all the same, as an
optional package that's off by default (RP-241).

| Question | Mark | Result | Evidence |
|---|---|---|---|
| Idle memory per node | 400 MiB | **Fail on one node of three:** +294, **+506**, +362 MiB | `before-*`, `after-*` |
| Idle CPU per node | 3% of 4 threads | **Fail on the same node:** +2.9, **+4.5**, +2.8% | the same |
| A node dies | app back in 10 minutes | Pass: 10 of 10, 427 to 561 s | `node-loss.jsonl` |
| Data the app was told is saved | none lost in 10 | Pass: none | `node-loss.jsonl` |
| Rebuild of 10 GB | etcd keeps its leader, the API answers | Pass: 97 s, no change of leader, slowest answer 23 ms | `rebuild.txt` |
| Drain and remove | complete, or stop with a reason | Pass, after fixing a bug in Serendip's drain | `drain.txt`, `remove.txt`, `drain-last-copy.txt` |
| Uninstall | refused in use, leaves documented files | Refused in use, nothing lost. Out of use it **hung until a step by hand** | `uninstall*.txt`, `leftovers.txt` |
| Secure Boot | no visit to the boot screen | Pass | `secure-boot.txt` |

## What the numbers don't settle

- **The idle excess may be smaller than it looks.** The failing node ran
  both idle apps and all four CSI sidecars. Sampled again after the
  uninstall (`again-*`), it still used 412 MiB more than at the start, so
  most of its +506 MiB may be the cluster's own growth. Its CPU stayed
  over the mark either way (+3.3%). But one node had left by then and its
  pods had moved, so that comparison isn't like for like.
- The 10 GB rebuild and the node losses ran with Serendip at 63341a2, the
  drains with the fix in d6b9630.

## What it found

- **Serendip's bug:** a drain that couldn't finish never ended (d6b9630).
- **The uninstall hangs after a node was removed.** Longhorn keeps its
  record of that node, and its own webhook refuses the delete until
  scheduling is turned off on it (`uninstall-stuck.txt`).
- A drain stopped by a volume's only copy names a Longhorn pod to "move or
  delete", not the data at risk. A removed node keeps its copies on disk.
  These are in T017's notes.

## Void runs

- `node-loss-void.jsonl`: the ledger hung on a dead node's connection.
- `uninstall-void.log`: its "LOSS" was the test's. It deleted the app's
  pod, so two copies wrote to the volume for 4 s (RP-240). The file had
  every record.

Scripts, in order: `idle-cost.sh`, `rebuild.sh`, `node-loss.sh`,
`drain.sh`, `uninstall.sh`, `idle-again.sh`, `secure-boot.sh`.
