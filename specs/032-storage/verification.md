# Verification: Spec 032, storage for apps

Every acceptance criterion (1 to 21) is **PASS**. Criterion 15 asks for the
Longhorn trial's results, not for a pass: Longhorn missed its idle marks, and
the user kept it as an optional package that's off by default (RP-241). So
criteria 16 to 18 applied.

The live runs were on:

- **kind** (`serendip-t018`, one node, `hostPath` volumes): T001, T005 to
  T013. T014 used a throwaway kind cluster, deleted and made again;
- **the L480** (K3s 1.36.4, Cilium 1.20.5, one node, `local` volumes): T018;
- **Google Cloud VMs**, all deleted: three each for T002, T015 and T017, and
  one for T016.

The evidence files are in `testdata/`, where a `.log` is the output of the
`.py` or `.mjs` beside it. Each task's "Done as" in `tasks.md` has the detail.

## The criteria

1. **Files survive: PASS.** Kind (`t006-live.log`): a pod restart and a new
   release. The L480 (`t018-live.log`): both again, and a reboot, with all
   2,011 files whole.
2. **Environments are separate: PASS.** Kind (`t006-live.log`): two
   Environments gave two Volumes, and a file in one wasn't in the other.
3. **One replica: PASS.** Kind (`t006-live.log`): two replicas were refused
   (422, with the reason), and an update never had more than one pod.
   Deleting an app's pod by hand can briefly run two (RP-240).
4. **Undeploy keeps data: PASS.** Kind (`t006-live.log`): the Volume was
   listed as unattached, and the same Volume with its file was back after
   deploying again.
5. **Deletes are deliberate: PASS.**
   - **A Project** (`t007-live.log`): the Approval named the Volume, an AI
     assistant's request waited for a person, and the data was gone from the
     node's disk. `serendipd` was stopped between the delete and the clean-up,
     and finished it afterwards.
   - **A Volume by itself:** `t005-live.log` (the directory is gone) and
     `t012-live.log` (its Approval).
6. **Honest status: PASS.** The Volume says one copy, its node, and no last
   backup (`t005-live.log`, `t012-live.log`). The console shows the protection
   and the backups as two separate facts (`t013-09-volumes-list.png`).
7. **Node previews: PASS.**
   - **Drain**, the L480 (`t018-live.log`): the preview named the Component,
     both Environments and the last backup while the request waited. It was
     rejected, and the node was never cordoned.
   - **Remove** (`t017-live.log`): a refused removal named the volume, its
     app, the Environment and that it was never backed up. The L480 itself is the primary, so its removal is refused.
8. **A destination is proved: PASS.** Kind against Garage (`t008-live.log`):
   a wrong key, a missing bucket and an unreachable address each gave their
   own reason, as did a wrong region and an address of the cluster itself. No
   credential or key was in the log, the store with its audit rows, or the
   CLI's output. The same search passed in T009, T011, T012 and T014.
9. **Backup and restore: PASS.** The L480 (`t018-live.log`): 1,020 MB in 2,011
   files backed up in 156 s and restored into a new volume in 149 s, every
   checksum matching. The Job's own memory was at most 210 MiB
   (`profiles/edge-1/bench/results/2026-12-20-spec032-l480/`).
10. **Consistency choice: PASS.** Kind (`t009-live.log`): with "stop",
    `serendipd` was killed while the app was stopping, during the copy, after
    it, and while a backup failed. The app ran again each time, and each good
    copy had its last write. A "live" backup is marked as maybe inconsistent.
    The app stays down while `serendipd` does (RP-245).
11. **Restore over a live volume: PASS, better than asked.** Kind
    (`t011-live.log`): each restore had its Approval. The criterion expects a
    killed restore to leave the app stopped. It leaves the app running on its
    old, whole data, and says why the restore failed. The app never ran on
    part of the files.
12. **Disaster test: PASS.** Kind (`t014-live.log`): the cluster and Serendip's
    state were deleted. A new install with the store, its credentials and the
    saved key got all 211 files back, with the same checksums, owners and
    modes. With another key it read nothing.
13. **Retention: PASS.** Kind (`t010-live.log`): "keep 3" removed the oldest
    scheduled backup, under an Approval decided by the policy, and from the
    vault too. Backups of a deleted Volume stayed.
14. **Failures show: PASS.** Kind (`t010-live.log`): a stopped store, and a
    backup overdue after a real hour, each marked the Volume and fired the
    alert. Both recovered. Someone has to add the alert rule first.
15. **Trial evidence: PASS** (every mark has a result;
    `profiles/small-3/bench/longhorn/README.md`). One node of three missed
    both idle marks (+506 MiB, +4.5% CPU). The others passed, the uninstall
    only after a step by hand, which T017 removed the need for.
16. **Replicated storage on three nodes: PASS.** `t015-live.log`: refused with
    two nodes. With three, the app was back 447 s after its machine was powered
    off, with every record it was told was saved. That's one loss through the
    package. The trial had ten, 427 to 561 s.
17. **Space is honest: PASS.** `t015-live.log`: 49.8 GiB usable of 142 GiB raw,
    before the install and after it.
18. **Safe node removal: PASS.** `t017-live.log`: a drain and a removal moved
    the copies first, and nothing was lost. A last copy stopped both, until the
    removal acknowledged that volume by name.
19. **Lightweight: PASS.** The L480: `serendipd` idles 1.2 MiB above `main`
    (39.9 against 38.7 MiB), and no new pod runs without a schedule. The backup
    tool has no idle cost, as it runs only in a backup's or restore's own Job.
    The replicated package's cost is shown before install (`t015-live.log`).
20. **Upgrades are quiet: PASS.** The L480: every workload's generation, pods
    and claims were the same after the upgrade. Kind: 34 Deployments kept their
    generation (`t006-generations.txt`). No app had a volume before the
    upgrade, so "existing volumes" here are the platform's own 7 claims.
21. **Parity: PASS.**
    - **API and CLI:** every live run. All 23 storage commands ran
      (`t012-live.log`), and the parity test covers each route.
    - **Console:** every flow on kind (`t013-walk.log`, 28 screenshots) and the
      vault search (`t014-walk.mjs`, `t014-*.png`).
    - **MCP** (`t012-live.log`): reads, declaring a volume, and asking for a
      restore or a delete, which wait for a person.
    - **By design,** an assistant can't change a vault or policy, start a
      backup, or restore into a new volume. A vault's key is never on MCP.

## Not live (unit tests only)

- Cost insights counting an app's volume under its Deployment (T019, RP-152).
- The console's drain and remove pages with apps' volumes (the L480's preview
  was read through the CLI), its fields for replicated volumes, and the
  package's card.
- Restoring a replicated volume.
- Removing a control-plane member that holds copies, and a plan's promotion or
  demotion of one.
- A vault search at its limits (500 volumes, 9 MiB).

Large replicated volumes and slow links weren't tried at all (RP-264).

## Found, and open

- **Bug #573** (RP-269): after a reboot, a running app can read `DeployFailed`
  for 17 minutes. It's OpenChoreo's retry delay, not storage.
- **Bug #572:** a base chart's install cut short by a restart never recovers.
  It was there before this spec.

## Changes to the plan

- **T001:** the provider switches a running app to `Recreate` itself
  (decision 5), and backups use restic in our own Jobs (decision 7, ADR 0031).
- **T002:** Longhorn missed its marks and stays, by the user's decision. The
  trial's L480 part was skipped, as the user agreed.
- **T010:** each removed backup has its own Approval, not one for all.
- **T011:** a restore doesn't stop the app for the copy.
- **T014:** finding a vault's existing backups was built there, as no task had
  it.

Accepted risks: RP-237 to RP-268 and RP-270.

## The suite (T020, 2026-12-20)

- `gofmt`, `go vet ./...` and `go build ./...` are clean, and `go test ./...`
  passes (55 packages).
- `check-imports.sh` is clean.
- The console's typecheck, 435 tests (27 files) and build pass. The first load
  is 167.8 of 176 KiB.
