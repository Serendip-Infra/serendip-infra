# Plan: spec 033, the setup wizard

Status: Approved, 2026-12-22.

Spec: `spec.md` (approved 2026-12-22, with Part 0). Read with
`docs/constitution.md`, `provider-model.md`, `deployment-profiles.md`,
`bootstrap-agent.md`, `identity.md`, `operations.md` ("Recovering from a
lost machine") and ADR 0032.

## Approach in one paragraph

`serendipd` gets a **setup state** kept in its store. While a store isn't set
up, startup wires everything as now but **holds back** what installs or acts,
the same way spec 038's pause holds things back after a restore. The API
answers only the setup routes, and those need a **setup code** written beside
the store. The wizard (console, CLI, API) reads the machine and the options
from the **provider registry**, which is now seeded at startup from data in
`profiles/`. It collects the choices, and on **confirm** it records them, writes
the first administrator's password and lets the held-back setup run. Once the
platform is up, the person signs in and finishes with the currency and the
platform backup, through the APIs those already have. A **restore** runs
spec 038's restorer inside `serendipd`, then restarts it. Part 0 adds a POSIX
`install.sh`, a systemd unit and a preview release script, so one command takes a
fresh Ubuntu or Debian machine to the wizard.

## Decisions

### 1. The setup state (store)

- Migration `0018_setup.sql`: one row. `state` (`notSetUp`, `installing`,
  `installed`, `done`, `restoring`), `codeHash` (SHA-256 of the setup code,
  never the code), `choices` (JSON: capability defaults, packages, admin
  username, never a password), `confirmedAt/By`, `finishedAt/By`, `adopted`
  (bool, with the reason).
- `installing` becomes `installed` when every required capability is ready
  (the tracker's `allReady`). `done` is set by **Finish** (decision 9), or on
  its own 24 h after `installed` if nobody finishes. That way a forgotten
  Finish leaves nothing half-open (the code is dead from `installed` anyway).

### 2. Recognising a running install (spec Part A, 3; open question 5)

At startup, before anything is held back: with no setup row, the store
counts as set up (`done`, `adopted`, reason logged) if it holds any Project,
any ProviderInstance, or a paused restore. Otherwise, if a cluster is
configured and the administrator's Secret exists there, the same. Otherwise
it's new: `notSetUp`. On the cluster read alone, an unreachable cluster leaves
the store **undecided**. Then nothing is held back and nothing is marked:
`serendipd` behaves as today and decides on the next start. The kind and L480
stores have Projects, so they never reach the cluster check.

### 3. Holding back (constitution 3, 6)

A `setupGate` (like `reconcile.Pause`): a channel closed at confirm. Before it
closes:
- `kube.plan.start` (the platform services), the reconcile engine, the alert,
  cost and network loops, the runner and the agent channel wait for it, as
  they wait for `running` after a restore. The two gates are joined.
- The API answers `GET /v1/setup` (public: the state only), the setup routes
  (code), `GET /v1/readiness` and the console's files. Everything else gets
  409 with `urn:serendip:problem:not-set-up`, audited like `paused`.
- Readiness reports each capability as `NotSetUp`: "waiting for setup".

### 4. The setup code (open question 2)

- 16 characters from a 32-letter alphabet with no lookalikes, shown as
  `XXXX-XXXX-XXXX-XXXX` (80 bits). It's made once, when the state becomes
  `notSetUp` (or `restoring`), and stored only as its hash.
- Written to `<store>.setup-code`: mode 0600, owned by `serendipd`'s user. On
  Windows (dev), the CLI's existing private-file helper sets the ACL. It's
  also logged once per start: `SETUP: open http://… and enter the code in
  <file>`. The code itself goes to the log only when it's a terminal
  (`isatty`), so it doesn't sit in journald (RP, below).
- Sent as `Authorization: Setup <code>`. Five wrong codes in a minute lock
  setup for a minute, and that doubles each time, up to 15 minutes. Every
  try is audited, right or wrong.
- From `installed` on, it's refused with "setup is done: sign in". The file is
  deleted.

### 5. The setup principal (constitution 8)

A request with a valid code is the actor `setup` (kind `setup`). It's allowed
the setup routes only, through a `setupOnly` route target in `api/authz.go`
and not the policy engine: nobody holds roles before identity exists.
Audit records name the actor `setup`, the code's first 4 characters, and
the interface (console, CLI, API).

### 6. Options come from the registry (spec 6; constitution 1, 2)

- **Data:** `profiles/catalogue.json`, embedded by `profiles/catalogue.go`.
  It lists each capability (required, default, the reason for the
  recommendation, whether it's chosen at bootstrap) and its providers (name,
  summary, `built` or `planned`). It also gives each profile what it lacks
  (`edge-1`: no HA, no replicated storage, no VMs). Products are named only
  here and in `providers/`.
- **Seeded** into `CapabilityRegistry` and `ProviderRegistry` at every start
  (an idempotent upsert, so edits to the data reach old stores).
  `ProviderSpec` gains `summary` and `availability` (`built`, `planned`).
  `CapabilitySpec` gains `recommendation` (the reason) and `chosenAt`
  (`setup` or `bootstrap`).
- **Built is checked against the code:** a test fails if the data says
  `built` for a provider the composition root doesn't wire, or the reverse.
  A provider registered later through the registry's own API shows up as an
  option with no wizard change (criterion 6).
- **The choice** is `CapabilityRegistry.SetDefault`. Confirm refuses a
  `planned` provider (criterion 5). The setup code in `wireKubernetes` reads
  the default and reports `NoProvider` readiness if it names something not
  wired. Today that can't happen, because each capability has one built
  provider.
- The CNI (`chosenAt: bootstrap`) is shown from the networking facts, with
  "changing it is a reinstall".

### 7. The machine and the fit (spec 4, 7)

- **Facts:** the Compute provider's node list (CPU, allocatable memory, the
  OS and kernel from node info, disk from the kubelet's summary) and the
  networking facts (the CNI). There's no new discovery code.
- **Profile:** 1 node `edge-1`, 3–4 `small-3`, 5 or more `standard-5` (partly
  built, said so). What it lacks comes from the catalogue data.
- **Always-on providers declare `Requirements`** (closes RP-037), from the
  footprint measured on the L480 (`profiles/edge-1/bench/results/2026-11-29-l480-packages/`).
  The platform's total is their sum.
- **Fit:** allocatable memory − the platform's total − the ticked packages'
  idle cost must leave **1 GiB for apps** (`appHeadroom`). A package that
  breaks that can't be ticked, and says by how much. Pre-ticked:
  packages the data marks `recommended` (observability) that fit. Replicated
  storage needs 3 nodes (its existing rule). Inference keeps its GPU tier
  rule.

### 8. The first administrator (spec 8)

- **Username:** default `admin`, 3–32 characters `[a-z0-9._-]`. The chart value
  `admin.username` comes from `choices`, not the constant. So does the name
  `serendipd` signs in with on ThunderID's management channel (`clients.go`,
  ADR 0015), which used the same constant (found in T001). An install from
  before spec 033 has no choice stored and keeps `admin`. The subject stays
  `AdminSubject`, so role assignments don't change.
- **Password:** at least 12 characters, or `generate: true` (20 characters,
  returned once in confirm's answer and never again). Confirm writes it
  straight away with the existing `thunderid.WriteAdminPassword`, through a
  new optional interface on the identity provider (`FirstAdmin`, in
  `core/identity`, with no product names). It's never stored in the setup row
  or logged. `EnsureAdminSecret`'s rule "present: never updated" then keeps it.
- If confirm fails after the Secret was written, the next confirm writes it
  again. ThunderID hasn't read it yet, because nothing installs before the
  gate opens.

### 9. Confirm, progress, finish (spec 10, 11, 9)

- `GET /v1/setup/options` (code): the capabilities, the packages with their fit,
  and the machine. `POST /v1/setup/review` (code) checks a draft and returns
  the summary and any failures, writing nothing. `POST /v1/setup/confirm`
  (code) runs the same checks, then writes the admin Secret, the registry
  defaults, the package instances (through the packages store, as `PUT
  /v1/packages/{name}` does), `choices`, and the state `installing`, and opens
  the gate. All of it is audited. (The Secret's write from the handler is a
  bounded exception to constitution 3, written down at the close: ADR 0033,
  Amendment 1.)
- `GET /v1/setup` while installing (public): the state and each required
  capability's readiness, plus the ticked packages' phases, as reason codes.
  Failures show the existing readiness reason and message (criterion 11):
  the message, which can carry a backend's words, only to the setup code's
  holder on `GET /v1/setup/progress` (amended in T010; RP-291).
- After `installed`: the console sends the person to sign in, then to
  **Finish setting up**. Currency goes through the cost settings that exist
  now. The backup goes through spec 038's vault, policy and kit calls, as
  they are. `POST /v1/setup/finish` (Owner at `/`) sets `done`. Skipping the
  backup is the console's second click; the API needs nothing extra.
- After `done`: `GET /v1/setup` gives Readers at `/` when it ran, by whom and
  `choices` (criterion 17).

### 10. Restore through the wizard (spec Part C; ADR 0032)

- **The restorer is refactored, not rewritten.** It takes an
  "already locked by this process" option and a progress sink, and its
  printed lines become step events. `serendipd restore` keeps printing them.
  The refusals and the journal are unchanged (criterion 13).
- **Routes** (code; state `notSetUp` or `restoring`):
  - `POST /v1/setup/restore/look` with `{kit, backup?}` gives what the
    command shows first. It writes nothing.
  - `POST /v1/setup/restore` with `{kit, backup, confirm: "restore"}` starts
    it in the background and sets the state to `restoring`.
  - `GET /v1/setup/restore` gives the steps.
  The kit stays in memory only for the restore, is never logged, and is
  refused if it arrives in a query string.
- **An unfinished journal at startup** no longer stops `serendipd`: the state
  is `restoring`, and the wizard says "a restore was cut short: give the kit
  to go on" (criterion 14). The command still works on it while `serendipd`
  is stopped.
- **Settings (spec 13):** if `SERENDIP_SETTINGS_FILE` is set (Part 0 sets it),
  the backup's settings are merged into that file. Lines for machine
  settings (the existing `machineSetting` list) keep this machine's values.
  The old file is kept as `.before-restore` and the new one is written
  atomically. Without the setting, `restored-settings.env` is written as now.
- **Then it restarts:** the store was moved into place under the open one, so
  `serendipd` logs why and exits with code 75. The Part 0 unit restarts on
  failure. Started any other way, the log and the wizard say "start
  serendipd again". It then starts paused, as in spec 038.
- **ADR 0032 amended:** the constitution 7 exception ends, and the
  constitution 3 exception stays.

### 11. CLI and MCP (spec 15; open question 1)

- `api/catalog` operations, `serendip setup …`: `status`, `options`, `review
  --file`, `confirm --file` (the password from `--password-stdin` or
  `--generate`), `restore look|run|status --kit <file>`, and `finish`. The code
  comes from `--code`, `SERENDIP_SETUP_CODE`, or `--code-file`. The CLI
  sends `Setup <code>` in place of its token.
- MCP gets `setup_get` only (Readers, after setup). The setup writes carry a
  password or the kit, and they stay off MCP as spec 038's kit does. The spec
  was amended (open question 1).

### 12. The console (spec Part B, C; RP-164, RP-189)

- `/setup` is one lazy chunk (`lazyNamed`) with these pages: code, machine,
  fresh or restore, capabilities, packages, administrator, review, progress.
  The restore has its own: kit, backup, confirm, steps. Finish setting up is
  a second lazy page after sign-in.
- `App` reads `GET /v1/setup` (no sign-in) first, and goes to `/setup` while
  the state isn't `done` or `installed`. The code is kept in
  `sessionStorage` for reloads and cleared at `installed`.
- `check-size.mjs` holds the first load to the budget, as now. The wizard is
  outside it.

### 13. Part 0: `install.sh` (spec Part 0)

- **Files:** `install/install.sh.tmpl` (POSIX `sh`, `set -eu`),
  `install/serendipd.service`, `install/serendipd.env.tmpl`, and a Go test
  package `install/` that renders and checks them (the agent's join script
  pattern, `agent/install`).
- **Rendered at release** with the release tag and every download's SHA-256
  baked in, so the script fetched over HTTPS from GitHub is the root of trust.
  There's no signing until GA (RP below).
- **Order:**
  1. Checks, changing nothing: root; `/etc/os-release` (Ubuntu ≥ 22.04 or
     Debian ≥ 12); systemd; arch amd64 or arm64; memory ≥ 4 GiB (refuse)
     and ≥ 7 GiB (warn, "edge-1 wants about 8 GB"); 20 GB free on
     `/var/lib`; ports 6443, 8088 and 10250 free; `curl` or `wget`; K3s
     already present without the script's marker (refuse).
  2. Download to a temp dir and check against the baked sums. A mismatch
     stops before anything is written.
  3. Install `serendip-agent`, `serendipd`, `serendip` and `helm` (pinned, with
     the sum from helm's own release, looked up in T016 by `oss-researcher`)
     into `/usr/local/bin`.
  4. Run `serendip-agent bootstrap --confirm` (with `--cni` passed through).
  5. Create the `serendip` system user, `/var/lib/serendip` (0700), the
     kubeconfig copy, and `/etc/serendip/` (0700, owned by `serendip`) with
     `serendipd.env` (0600): `SERENDIP_ADDR=127.0.0.1:8088`, the store, the
     kubeconfig and credentials paths, and `SERENDIP_SETTINGS_FILE`.
  6. Write the unit (`Restart=on-failure`, `User=serendip`,
     `EnvironmentFile=`), then enable and start it.
  7. Wait for `GET /v1/setup` and print the address, the code (read from the
     code file as root), and the SSH tunnel line.
  8. Write the marker `/var/lib/serendip/.install` with the tag.
- **Again:** each step checks before it acts. An env file whose hash differs
  from the one recorded in the marker is left alone, and the script says so.
  A newer tag over an older marker refuses ("upgrades aren't supported by the
  script yet").
- **`--dry-run`** prints each step and each file's content and writes nothing.
  **`--uninstall`** asks, then stops and removes the unit and the binaries,
  runs K3s's own `k3s-uninstall.sh`, moves `/var/lib/serendip` to
  `/var/lib/serendip.removed-<date>`, and prints the Cilium leftovers note
  from `operations.md`.

### 14. Preview releases (spec Part 0, 1)

- `scripts/release-preview.sh` (bash): from a clean checkout (`main`, or the
  open spec branch's head for the first preview), it builds
  the console and cross-compiles with `CGO_ENABLED=0` (modernc SQLite is pure
  Go). It stamps `preview-YYYYMMDD-<sha7>` into a new `buildinfo` package
  (`-ldflags -X`), shown by `serendipd version`, `serendip version` and
  `GET /v1/setup`. Then it writes `SHA256SUMS`, renders `install.sh`, and with
  `--publish` creates the release.
- **A normal release, titled "Preview …", not a GitHub pre-release,** so
  `releases/latest/download/install.sh` works as a fixed one-line address.
  The body says it isn't a versioned release. There's no semver and no
  changelog (the 2026-11-14 decision stands).
- **GitHub pacing:** one create, then one upload a minute (about 12), as a
  background run that stops at the first 403 or 429. It needs your yes
  before each publish.

## Interfaces and types

- `core/resource`: `ProviderSpec.Summary`, `ProviderSpec.Availability`;
  `CapabilitySpec.Recommendation`, `CapabilitySpec.ChosenAt`;
  `SetupState`, `SetupChoices`.
- `core/store/sqlite`: `Setup(ctx, db)`, `SaveSetup`, `AdoptSetup`,
  migration 0018.
- `core/reconcile`: `SetupGate` (`Open()`, `Opened() <-chan struct{}`), joined
  with `Pause` by the caller.
- `core/identity`: `FirstAdmin` interface (`SetFirstAdmin(ctx, username
  string, password []byte) error`), optional. `serendipd` holds the identity
  provider's deployer as one (T008: the registry holds the capability only
  once it's ready, after confirm needs it).
- `core/provider`: `Requirements` on the always-on providers (existing type).
- `api`: `setup_handler.go` (the routes), `setupOnly` target and the `Setup`
  scheme in authn, `ProblemNotSetUp`, `WithSetup(...)`.
- `api/catalog`: the setup operations.
- `cmd/serendipd`: `setupstate.go` (adoption, gate, code), the restore
  refactor, `settingsfile.go` (the merge), `version`.
- `profiles/catalogue.json` and `profiles/catalogue.go`.
- `install/`, `scripts/release-preview.sh`, `buildinfo/`.
- `ui/src/screens/Setup*.tsx`, `ui/src/api/setup.ts`.

## Files touched (beyond the new ones above)

`cmd/serendipd/main.go`, `wiring.go`, `restore.go`, `restore_wiring.go`;
`providers/identity/thunderid/{values,deploy}.go`; each always-on provider's
`requirements.go`; `api/authz.go`, `api/server.go`, `api/platformrestore.go`
(the 409 shape is shared); `cmd/serendip` (Setup auth); `ui/src/App.tsx`;
docs: `operations.md` (a new "Installing" section, and recovery step 3),
`provider-model.md`, `identity.md`, `bootstrap-agent.md`,
`deployment-profiles.md`, `README.md`, `GETTING-STARTED.md`, the PRD (the
zero-touch installer as a proposed spec), ADR 0032's amendment, new ADR 0033,
`risk-register.md`, `build-vs-adopt.md`.

## ADR

**ADR 0033: setup is a held-back start with a one-time code, and preview
releases with a one-command install.** It records decisions 2–5, 10 (the
restart) and 13–14, and the rejected options:
- trusting localhost, because other local users could set up the platform;
- a separate installer binary, because it would be one more binary to ship
  and keep in step;
- GoReleaser, because a plain script does what's needed with no new tool;
- K3s's own install as the only step, because `serendipd` would still need
  its service written by hand.

No new Go dependency.

## Risks (go to `risk-register.md` as they're confirmed)

- **`curl | sudo sh` trusts GitHub's HTTPS and the repo's owners.** There's no
  signature until GA. Mitigated by the baked sums and `--dry-run`, and by
  the script being readable before it runs. The README shows
  download-then-run as well.
- **The setup code in logs:** logged only to a terminal, but anyone who can
  read `/var/lib/serendip` or is root can set up the platform. That's the
  same custody tier as the OpenBao keys (accepted).
- **A store wrongly taken for new** would hold back an install that's already
  running. Decision 2's rules err toward "set up", and an unreachable cluster
  leaves it undecided. It's tested on copies of the kind and L480 stores.
- **The restart on exit 75 needs systemd** (or a person). That's documented.
- **The fit is a projection** from idle measurements, not a guarantee: an app's
  real use can still exhaust memory. It's said on the page.
- **One chart value for the admin username:** ThunderID imports it only on
  its first install, so a later change does nothing. Setup is the only place
  that sets it.
- **The GitHub writes for a release** (about 13): paced, and with your yes
  each time.
- **The console's budget:** the wizard is lazy, but `App`'s setup check adds
  a little to the first load. It's measured in T013.

## Explicitly not done

Everything in spec "Out". Also: no `serendip-agent` resident adoption of the
first node from the script (the wizard links to Nodes); no agent channel set
up by the script; no HTTPS for the wizard; no re-entering setup after
`done`; no upgrade by the script; no arm64 live run unless the trial allows
one (emulation check instead); no Windows or macOS `serendipd`.

## Test beds

- **kind** (`serendip-t018` for the upgrade case, a new kind cluster for the
  fresh path): criteria 1, 2, 5–9, 11, 13, 14 and 16. Criterion 12 needs an
  S3 store: Garage again (`D:\t038\garage\garage.toml`).
- **Google Cloud** (trial project; VMs deleted after each use): Ubuntu 24.04
  and Debian 12 VMs for Part 0 A–F and criterion 10, and a three-VM K3s for
  criterion 4.
- **The L480:** criterion 3 (the upgrade, no wizard) and 17 (idle memory).
  The user runs the `sudo` steps. It isn't wiped.
