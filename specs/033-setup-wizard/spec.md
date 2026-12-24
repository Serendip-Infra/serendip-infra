# Spec 033: The setup wizard

Status: Approved, 2026-12-22, with Part 0 (the one-command install and
preview downloads) added at the user's request, and the recommendation taken
on each open question (question 4 reversed by Part 0).

Epic: #74 (opened 2026-11-14 as a placeholder; its body is rewritten when the
tasks are approved).

Azure analogue: the portal's create flow (tabs, each field with a default,
then **Review + create**, which validates before it deploys) and Azure Local's
deployment wizard (validate the machines, then deploy). Restore follows Azure
Backup's restore flow: pick a recovery point, review, then restore.

## Problem

A new install today takes these steps, all by hand and all in a terminal:

1. `serendip-agent bootstrap` installs K3s (`bootstrap-agent.md`).
2. Someone copies `serendipd` onto the machine and writes its service and
   environment.
3. `serendipd` starts and installs every platform service at once, with
   fixed providers. Nobody is shown what is being installed, what it costs,
   or what the alternatives are.
4. To sign in, someone reads the administrator's password out of a
   Kubernetes Secret with `kubectl`.
5. Optional packages, the cost currency and Serendip's own backup are each
   found later on their own pages, if anyone looks.

The PRD ("Setup wizard philosophy") requires each required capability to be
shown with its recommended default, labelled as a recommendation, and the
alternatives beside it. Nothing does that today. Spec 038 also left two
things for this spec: restoring from a platform backup is possible only with
`serendipd restore` on the machine (ADR 0032, the constitution 7 exception),
and the restored settings come back as a file someone has to place by hand
(RP-287).

## Scope

### In

**Part 0: the one-command install**

The steps above, up to the wizard, become one command on a fresh Ubuntu or
Debian machine:

```
curl -fsSL https://github.com/Serendip-Infra/serendip-infra/releases/download/<release>/install.sh | sudo sh
```

1. **Downloads to install from.** Each preview release on the org repo's
   GitHub Releases holds `serendip-agent`, `serendipd` and the `serendip`
   CLI for Linux amd64 and arm64, the CLI for Windows and macOS too,
   `install.sh`, and a `SHA256SUMS` file. Previews are not versioned
   releases: tags with semver, a changelog and signed downloads still start
   after v1 GA.
2. **The script checks before it changes anything:** the OS (Ubuntu 22.04
   or newer, Debian 12 or newer, with systemd), the CPU architecture, root,
   memory and disk against `edge-1`'s minimums, the ports it needs, and the
   download's checksums. A failed check stops it and names the check, with
   nothing changed.
3. **It installs everything up to the wizard:** the binaries, the `helm`
   that `serendipd` needs (a pinned version, checked), K3s through
   `serendip-agent bootstrap` (Cilium by default, `--cni` passed through), a
   `serendip` system user, `serendipd`'s folder, kubeconfig, environment
   file and systemd service. Then it starts `serendipd`.
4. **It ends with what to do next:** the setup address and the setup code
   (Part A, 2), and the SSH tunnel command for a machine without a screen.
5. **Running it again is safe.** A step already done is skipped. It never
   overwrites a changed environment file, and never runs while a different
   Serendip is installed in the same places.
6. **`--dry-run`** prints every step and file and changes nothing.
   **`--uninstall`** removes `serendipd`'s service, the binaries and K3s
   (K3s's own uninstall), after asking. The store and the setup code's file
   are moved aside, not deleted.
7. **The environment file is Serendip's own:** `/etc/serendip/serendipd.env`.
   The wizard's restore (Part C, 13) writes the backup's settings into it,
   with this machine's own lines kept, and says to restart.

**Part A: first start**

1. **A new `serendipd` waits to be set up.** If its store has never been set
   up, it installs nothing. It serves the setup wizard and the setup API on
   its usual address, and reports itself as not set up (readiness and
   `GET /v1/setup`).
2. **A one-time setup code protects it.** It is printed in `serendipd`'s log
   and written to a file beside the store that only `serendipd`'s user can
   read. Every setup call needs the code. Once setup is finished, the code
   stops working and the setup calls answer that setup is done.
3. **Installs that are already running are not affected.** A store that
   already holds platform services or Projects (the L480, kind) counts as set
   up after the upgrade. The wizard never appears there, and nothing is
   reinstalled.

**Part B: the wizard (start fresh)**

4. **The machine.** The wizard shows what Serendip found: the cluster's
   nodes, CPU, memory, disk and the CNI in use. It shows the profile it
   recommends (`edge-1` for one node) and what that profile doesn't have,
   in plain words: no high availability, no replicated storage, no VMs
   (constitution 6).
5. **Start fresh, or restore.** The first choice is a new install or a
   restore from a platform backup (Part C).
6. **Each required capability, with its default and alternatives.** For
   every required capability in `capability-model.md` the wizard shows the
   recommended provider, labelled "recommended" with a one-line reason, and
   every alternative from the catalogue:
   - an alternative that is built can be chosen;
   - an alternative that isn't built yet is shown as "not available in this
     version", with what it would be for, and can't be chosen;
   - a choice made before Serendip started (the CNI, chosen at bootstrap) is
     shown as found, with how to change it (a reinstall).
   The choices are stored as provider registry data, so a provider added
   later only adds an option; the wizard has no list of its own.
7. **Optional packages.** Each optional package in the catalogue shows its
   measured cost, whether it fits this machine's free memory, and what it
   adds. Packages that fit and are recommended for this hardware start
   ticked. A package that doesn't fit, isn't measured, or needs more nodes
   (replicated storage below three) can't be ticked, and says why.
8. **The first administrator.** The person chooses the administrator's
   username and password, or lets Serendip generate a password that is shown
   once. Nobody needs `kubectl` to sign in for the first time.
9. **Platform settings kept in the store:** the cost currency, and
   Serendip's own backup (destination, schedule, and the recovery kit to
   download). The backup is recommended and starts selected. Skipping it
   needs a second click and says what is lost without it. These come after
   the install, as the administrator just made (a backup's credentials are
   kept as a Secret, so the Secrets service has to run first): the wizard
   signs the person in and goes on to them, and **Finish** ends setup.
10. **Review, then set up.** A summary of every choice, the estimated memory
    in total against what the machine has, and any check that fails (a
    package that no longer fits, an unreachable backup destination). Setup
    starts only on confirmation.
11. **Progress, then sign-in.** Each capability's progress is shown as it
    installs, from the readiness Serendip already reports. A failure says
    which capability and why, and retries as today. When every required
    capability is ready, the setup code stops working and the wizard goes
    on to sign-in and item 9.

**Part C: the wizard (restore from a platform backup)**

12. **The restore from spec 038, through the wizard.** The person gives the
    recovery kit. The wizard lists the platform backups, shows the one
    chosen (its time, versions and parts), and applies the same checks and
    refusals as `serendipd restore`. It asks for the word `restore`, then
    shows the six steps as they run. It ends in the paused state spec 038
    defines, with its review and resume.
13. **Settings from the backup.** The wizard shows the backup's settings
    beside this machine's. On an install made by Part 0 it writes them into
    `/etc/serendip/serendipd.env` (this machine's addresses and paths kept)
    and says to restart. On any other install it shows what to set by hand,
    as `serendipd restore` does. Settings kept in the store come back on
    their own.
14. **`serendipd restore` stays** for a machine without a browser. ADR 0032's
    constitution 7 exception is closed (the restore has API, console, CLI and
    MCP forms); its constitution 3 exception stays.

**Part D: every interface, and the record**

15. **The setup API** drives every step. The console, the CLI
    (`serendip setup …`, with the setup code) and MCP (open question 1) all
    use it (constitution 7).
16. **Audited.** Every setup call is audited: the actor is the setup code's
    holder, plus the interface. The first entries in a new install's audit
    log are its setup.
17. **What was chosen stays readable.** After setup, `GET /v1/setup` shows
    when it ran and what was chosen, for Readers at `/`.

### Out

- **Installing the OS.** The zero-touch installer (an install USB that sets
  up a wiped machine) is proposed as its own spec (open question 3).
- **Other OSes for the server:** RHEL-family, Arch, Windows and macOS. The
  CLI is downloadable for Windows and macOS; `serendipd` and the agent are
  Linux only.
- **Upgrading an install** with the script. Running a newer script on an
  older install refuses, and says so. Upgrades get their own spec.
- **Versioned, signed releases** (tags with semver, a changelog, signatures).
  After v1 GA, as decided on 2026-11-14. Previews carry checksums only.
- **Changing the machine settings from the wizard** (addresses, public URL).
  They stay in the environment file, edited by hand.
- **New providers.** No Keycloak and no external OIDC sign-in here. Where
  only one provider is built, the wizard shows one that can be chosen and the
  others as not available yet.
- **Hardware tiers** (low, medium, high, custom). They aren't designed yet
  (`deployment-profiles.md`, open questions). The wizard pre-ticks optional
  packages by measured fit only.
- **Changing choices after setup, or running setup again.** Packages are
  still added and removed on their own page, as now.
- **Joining more nodes.** That stays the invitation flow from spec 031. The
  wizard's last page links to it.
- **HTTPS** (spec 034). The wizard is served like the console: on
  127.0.0.1 by default, reached on a headless machine through an SSH tunnel
  or the CLI.
- **Sign-up for Serendip Cloud.** SaaS is deferred, not ruled out.

## Affected resources and capabilities

- **Resources:** a new setup record (one per install: state, when, by whom,
  the choices made), and the provider registry's selection per capability.
  Platform backups and their policy (spec 038) and the cost currency are
  written through the same paths they use now.
- **Capabilities:** every required capability is read for its providers and
  its readiness. Identity gains a way to set the first administrator before
  anyone can sign in. Storage (backup) is set up from the wizard.
- **Constitution:**
  - Rule 1: the wizard reads providers from the registry and never names a
    product in `core/`.
  - Rule 3: setup records the desired state and the reconcilers install it,
    as now. The restore keeps ADR 0032's exception.
  - Rule 6: the machine's limits are shown before anything installs.
  - Rule 7: closes ADR 0032's exception.
  - Rule 8: setup is audited.

## Acceptance criteria

Live on kind unless stated.

**Part 0** (live on fresh Google Cloud VMs: Ubuntu 24.04 and Debian 12 on
amd64; arm64 too if the trial allows one, otherwise its binaries are checked
to start under emulation)

A. **One command.** On a fresh VM the command ends with the setup address
   and code, `serendipd` running as `serendip` under systemd and K3s ready.
   The time it takes is recorded.
B. **Checks first.** An unsupported OS, too little memory, a busy port and a
   tampered download (checksum mismatch) each stop the script before any
   change, naming the check.
C. **Again is a no-op.** Running it a second time changes nothing and ends
   with the same address. A hand-edited environment file is left as it was.
D. **Dry run and uninstall.** `--dry-run` changes nothing (no package, user,
   file or service is new). `--uninstall` leaves no service, binary or K3s,
   and keeps the store aside.
E. **A preview release** is made from `main` by one script, holds every
   download and `SHA256SUMS`, and the script fetches from it.
F. **From nothing to signed in.** On a fresh VM, the command then the
   wizard end with a person signed in to the console.

1. **Waits on a new store.** `serendipd` started on an empty store installs
   nothing: no platform service's namespace is made. It reports "not set up"
   and serves the wizard.
2. **The setup code.** Every setup call without the code, or with a wrong
   one, is refused and audited. The code's file can be read only by
   `serendipd`'s user. After setup the code is refused and the setup calls
   answer that setup is done.
3. **Running installs are left alone.** Upgrading a store that is already
   set up (a copy of the kind store, then the L480) shows no wizard,
   reinstalls nothing, and `GET /v1/setup` reports it as set up.
4. **The machine page is honest.** On one node it recommends `edge-1` and
   lists no HA, no replicated storage and no VMs. On a three-node cluster
   (Google Cloud) it recommends `small-3` and says what that adds.
5. **Defaults and alternatives.** Each required capability shows exactly one
   option labelled recommended, with its reason. Every alternative in the
   catalogue appears. One that isn't built can't be chosen, and the API
   refuses it too.
6. **Choices come from the registry.** A test provider registered for a
   capability appears as an option with no change to the wizard, and
   choosing it is stored as registry data.
7. **Optional packages.** Costs match `GET /v1/packages`. On a machine with
   too little free memory (a kind node with a memory limit) a package that
   doesn't fit can't be ticked and says why. Replicated storage can't be
   ticked on one node.
8. **The first administrator.** With a chosen password, the person signs in
   with it straight after setup. With a generated one, it is shown once and
   never again, and never appears in a log or the API.
9. **The review blocks bad setups.** An unreachable backup destination, or
   too little memory for what's ticked, is named on the review, and setup
   doesn't start until it is fixed or removed.
10. **A full fresh setup.** On a new kind cluster, the console takes a person
    from the first page to signing in, with every required capability ready
    and the ticked packages installed. A fresh Google Cloud VM takes the same
    path after Part 0 (time and memory recorded). The L480 isn't wiped for
    this: it keeps its install (criterion 3).
11. **A failure is shown and recovers.** With one capability's setup made to
    fail, the progress page names it and the reason. Once the cause is
    removed it retries and setup finishes.
12. **Restore through the wizard.** Spec 038's disaster test is repeated
    with the console in place of `serendipd restore`: the same people,
    passwords, roles, Secrets and apps. It ends paused, and resuming works.
13. **Its refusals match the command's.** A store with a Project, a backup
    from a newer Serendip, and a wrong kit are each refused with the same
    message `serendipd restore` gives, and nothing is written.
14. **A cut-short restore goes on.** Stopping `serendipd` mid-restore and
    starting it again resumes from the step it reached, in the wizard or
    with the command.
15. **Every interface.** Fresh setup and restore are each done once by the
    CLI alone. The MCP tool reads what setup chose, with the same answer as
    the API.
16. **Audited.** The audit log of a new install starts with its setup calls,
    each with the interface it came through.
17. **Light.** After setup `serendipd`'s idle memory is no higher than now,
    within measurement noise (measured on the L480). The wizard is a
    separate console chunk, loaded only before setup, so the main bundle
    stays within its budget (RP-164, RP-189).

## Open questions (each with the recommendation)

1. **MCP before anyone can sign in.** MCP clients authenticate as a person or
   an API key, and before setup neither exists. *Decided in the plan
   (changed from the first recommendation):* MCP gets the read only
   (`setup_get`, after setup). Setup carries the administrator's password
   and the recovery kit, which never pass through a model, the same rule
   that keeps the kit and the backup policy off MCP in spec 038. The API,
   console and CLI drive setup.
2. **How the setup code is delivered.** *Recommended:* the log and a 0600
   file beside the store, as Jenkins and Grafana do. Trusting any caller on
   127.0.0.1 instead is rejected: other local users and processes could set
   up the platform.
3. **The zero-touch installer** (a USB that installs Ubuntu, K3s and
   `serendip-agent` on a wiped machine, then bootstraps it or asks to join).
   *Recommended:* add it to the PRD as a proposed spec, its place in the
   order decided by you. It's a different problem (the OS) from this one (the
   platform).
4. **`serendipd`'s environment** (RP-287). *Decided by Part 0:* the install
   script writes the service and `/etc/serendip/serendipd.env`, and the
   wizard's restore writes the backup's settings into that file. Installs
   made another way keep doing it by hand.
5. **How a running install is recognised** (Part A, 3). *Recommended:* set
   up if the store holds any Project or any platform service's setup record,
   or if the administrator's Secret exists in the cluster. Otherwise, new.
6. **Must a new install have a platform backup?** *Recommended:* no. It's
   pre-selected, and skipping it is a second click with a warning. A first
   try on a laptop shouldn't need an S3 store.
