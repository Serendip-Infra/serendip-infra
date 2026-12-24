# Verification: Spec 033, the setup wizard and the one-command install

Every acceptance criterion (A to F, 1 to 17) is **PASS**. Criterion 13 passed
by API tests for two of its three refusals (a store with a Project, a backup
from a newer Serendip) and live for the third (a wrong kit, T021).
Criterion 15's restore by the CLI alone is the run on a Google Cloud VM in
T021 (`t021-vm-restore.*`); see that criterion.

The live runs were on:

- **kind:** throwaway clusters, each deleted after: `serendip-t033` (T001,
  T006, T007, T009, T010, T011, T013, T014), `serendip-t021s` and
  `serendip-t021t` (T021); a copy of `serendip-t018`'s store (T004, T006);
- **Google Cloud** (the trial project, every VM deleted after use, checked): Ubuntu
  24.04 and Debian 12 for Part 0 and the console walk, three VMs as one K3s
  cluster, and the restore through the wizard (T017); a fresh VM from the
  published release (T018); a fresh VM for the CLI's restore (T021);
- **the L480** (K3s 1.36.4, Cilium 1.20.5, one node), upgraded in place, not
  wiped (T019).

The S3 store was Garage in a container on the desktop (`t038-garage`),
reached by the VMs through a reverse SSH forward, removed at the close. The
evidence files are in `testdata/`, where a `.txt` is the output of the `.py`
or `.sh` beside it; the setup code is written there as `<the code>`. Each
task's "Done as" in `tasks.md` has the detail.

## Part 0: the one-command install

A. **One command: PASS.** Google Cloud (`t017-u-install.txt`,
   `t017-d-install.txt`, `t017-r-install.txt`): Ubuntu 24.04 in 82 s, Debian 12
   in 105 s, each ending with the address and the code, `serendipd` active as
   `serendip` under systemd, K3s Ready, the code's file 0600 and equal to the
   one printed. From the published release (`t018-f-install.txt`): 96 s.
B. **Checks first: PASS.** A busy port on Ubuntu and Debian
   (`t017-u-busyport.txt`, `t017-d-busyport.txt`); the OS (Fedora), memory (a
   2 GiB limit) and a changed download in containers
   (`t016-containers.txt`). Each named its check, and every file, user,
   package and unit was the same after.
C. **Again is a no-op: PASS.** (`t017-*-again.txt`, `t017-*-edited.txt`): the
   second run left Serendip's files, the unit and both services' PIDs as they
   were and ended with the same address; an env file edited by hand was left
   byte for byte. Found and fixed: the marker was rewritten with the same
   bytes (11df9c8, f008296).
D. **Dry run and uninstall: PASS.** (`t017-*-dryrun.txt`,
   `t017-*-uninstall.txt`): `--dry-run` changed nothing (2705 entries on
   Ubuntu, 1870 on Debian); `--uninstall --yes` left no unit, binary or K3s,
   and moved the store, the code and `/etc/serendip` aside.
E. **A preview release: PASS.** (`t015-release.txt`, `t018-release.txt`):
   `scripts/release-preview.sh` builds every asset and `SHA256SUMS`,
   reproducibly; `preview-20261223-61bb0ff` was published by `--publish` and is
   `releases/latest`, and the README's one-line command installed from it.
F. **From nothing to signed in: PASS.** (`t017-u-walk.txt`,
   `t017-u-after-setup.txt`): the command, then the console walk through an
   SSH tunnel, installed 136 s after confirm, about 3 minutes from the first
   page to signed in and Finish.

## The wizard

1. **Waits on a new store: PASS.** Kind (`t006-held-back.txt`): no platform
   namespace and no Helm release in 5 minutes, readiness `NotSetUp`, every
   other route 409. On each fresh VM, no platform namespace after install.sh
   (T017, T018).
2. **The setup code: PASS.** Kind (`t007-setup-code.txt`): 401 with no code
   and with a wrong one, each audited; 403 for the code on another route; 429
   after five wrong tries; the file `600`. After setup the code is refused
   and the setup calls say setup is done (`t010-confirm.txt`,
   `t017-u-after-setup.txt`). T021 added a bound on the rows a dead code can
   write (`TestSpec033_SetupCodeAfterSetupIsBounded`).
3. **Running installs are left alone: PASS.** A copy of the kind store
   (`t006-adopted.txt`), then the L480 (`t019-l480.txt`): adopted with no
   wizard, `GET /v1/setup` `done`, and every workload, pod, claim and Helm
   release's chart, values and manifest unchanged.
4. **The machine page is honest: PASS.** One node: `edge-1`, lacking high
   availability, replicated storage and VMs (`t014-02-machine-*.png`,
   `t017-u-machine-dark.png`). Three Google Cloud VMs: `small-3` and what it
   lacks, with a note when too few machines run the control plane
   (`t017-d-machine-page.png`; found and fixed in T017).
5. **Defaults and alternatives: PASS.** The console walk (`t014-live.txt`,
   `t014-04-capabilities-*.png`): one recommended option per capability with
   its reason, every alternative, five "not available in this version"; the
   API refuses a planned provider (`t009-fit.txt`, `TestSpec033_Review`).
6. **Choices come from the registry: PASS, by API tests.** A provider
   registered later appears as an option and is stored as the registry's
   default with no change to the wizard (`TestSpec033_Options`,
   `TestCatalogueMatchesWiring`); live, all 15 catalogue providers listed
   (`t004-capabilities.txt`).
7. **Optional packages: PASS.** Kind with a memory-limited node
   (`t009-fit.txt`): observability "needs 122 MiB more", replicated storage
   needs three nodes, the GPU model needs a GPU; costs from the same
   `Requirements` as `GET /v1/packages`.
8. **The first administrator: PASS.** Kind (`t010-confirm.txt`,
   `t014-live.txt`) and Google Cloud (`t017-u-walk.txt`): the chosen name and
   password sign in straight after; a generated one is shown once, and
   neither is in a log, the audit log, any page or the API.
9. **The review blocks bad setups: PASS.** Too little memory and a planned
   provider are named on the review and refused (`t009-fit.txt`). The backup
   destination's check moved to Finish, where the backup is set (plan
   decision 9): its vault is spec 032's, which reads Ready only once a write,
   read, list and delete of a test object succeed.
10. **A full fresh setup: PASS.** Kind (`t014-live.txt`, installed 196 s
    after confirm) and Google Cloud (`t017-u-walk.txt`, 136 s; after setup
    `serendipd` 43 MiB RSS, the node 3001 Mi used).
11. **A failure is shown and recovers: PASS.** Kind (`t010-confirm.txt`):
    OpenBao refused by an admission policy showed `SetupFailed` on secrets
    and the policy's refusal to the code holder; with it gone, installed 73 s
    later.
12. **Restore through the wizard: PASS.** Google Cloud (`t017-restore.txt`):
    spec 038's disaster test with the console in place of `serendipd
    restore`: the same three people with their passwords and roles, every
    Secret, the three apps and the volume's files, all 140 audit rows up to
    the backup's copy; paused, then resumed.
13. **Its refusals match the command's: PASS.** A wrong kit, live on the
    Linux VM (`t021-vm-restore.txt`): `serendipd restore`, then `serendip
    setup restore look` and `run`, each gave "the vault holds platform
    backups of this install made with another encryption key"; Serendip's
    files, the namespaces and the setup state were the same after. (The kind
    run gave the same reason; its "nothing written" check didn't print what
    differed, so the VM run replaced it.) A store with a Project and a backup from a newer Serendip: API
    tests (`TestSpec033_RestoreRoutes`, `setuprestore_test.go`), with nothing
    written and the state unchanged.
14. **A cut-short restore goes on: PASS.** Google Cloud
    (`t017-restore.txt`): `serendipd` stopped while step 6 ran; it came back
    `restoring`, `cutShort`, and the kit given again finished it.
15. **Every interface: PASS.** Fresh setup by the CLI alone: kind
    (`t013-cli.txt`, installed 190 s after confirm) and again in T021
    (`t021-cli-restore.txt`, 177 s). Restore by the CLI alone: a fresh Google Cloud VM
    (Ubuntu 24.04, `t021-vm-restore.txt`), installed by the README's one-line
    command from `preview-20261224-a3643f4` (99 s); `serendip setup restore
    look`, `run --confirm restore` and `status`, run from the desktop, did
    steps 4 to 8b in about 95 s; `serendipd` exited 75 and systemd started it
    paused. Every Secret, the 6 role assignments, all 68 audit rows up to the
    copy, three people's passwords and what each may do were as before; the
    CLI resumed it; no test secret in any log or answer. On kind the same run
    stopped at 8b (`t021-cli-restore.txt`): see "Found at the close".
    `setup_get` over MCP equals `serendip setup status` and `GET /v1/setup`
    (`t013-cli.txt`).
16. **Audited: PASS.** Kind and Google Cloud (`t011-finish.txt`,
    `t017-u-after-setup.txt`): after `serendipd`'s own start rows, the first
    rows by any caller are setup's, with their interface (`cli (declared)`
    from the CLI, `http` from the console, which isn't a declared interface).
17. **Light: PASS.** The L480 (`t019-l480.txt`,
    `profiles/edge-1/bench/results/2026-12-23-spec033-l480/`): 0.3 MiB above
    spec 038 at the median, the same as the gap between spec 038's own runs.
    The console's first load is 170.4 of 176 KiB (169.8 before); the wizard
    and Finish load on demand.

## Found at the close (T021)

The whole diff was reviewed again: `contract-guardian`, `go-reviewer` and
`/code-review` (high).

- **Fixed (`/code-review`):** a setup code sent with an ended session's cookie
  (an earlier install at the same address) was refused; calls with a dead
  code after setup wrote an audit row each, unbounded; a restore stopped
  inside the store's move made `serendipd` open, and so create, an empty
  store there. Each has a test.
- **Fixed (`go-reviewer`):** a new store whose cluster can't be read is asked
  again for about a minute before the start goes ahead (RP-288); setup
  answers and a restore's 502 no longer carry a provider's error text;
  shutdown waits for setup's store-writing goroutines; the setup view keeps
  the later version; a backup's setting with an impossible name is left out
  of the settings file; temp files start from no leftover.
- **Recorded (`contract-guardian`):** the confirm's write of the first
  administrator's password from the request is a bounded exception to
  constitution 3, as a Secret's value is (ADR 0033, Amendment 1). Keeping the
  password in the store for a reconciler would put it in SQLite and in every
  platform backup.
- **Left as is, by design:** the moved-aside store takes the rows of the
  seconds before the exit, and a SIGTERM during a restore's steps isn't waited
  for (RP-292; the journal goes on); `GET /v1/setup` reads the store while
  installing (RP-291); the gate's mutex and nil-means-open (as `Pause`); the
  lock is global (RP-289).
- **Found by the T021 run on kind:** the wizard's restore can't move the
  store on Windows, where `serendipd` holds it open (RP-292 says so; only
  Linux is supported). The kind run's last step was finished by `serendipd
  restore`, and the CLI's restore was run again on a Linux VM.
- **Found by the T021 run on the VM, by design:** a second restore of the
  same backup is refused once the first has taken the vault's mark ("another
  restore took it over", spec 038), so the VM restored a second source's
  backup, made for it. Reading a vault's platform backups runs in a pod in
  `serendip-backups`, for the command and the wizard alike; that namespace
  is where the read runs, not state a refusal writes.

## Left open

- Under a full `vitest run` here one jsdom test fails per run, a different
  one each time, and each passes alone (not from this spec's code).
- No arm64 machine ran the install: its binaries were checked under
  emulation (T015).
