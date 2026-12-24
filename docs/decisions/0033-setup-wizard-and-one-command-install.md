# ADR 0033: Setup holds the first start behind a one-time code, and one command installs up to it

Status: Accepted
Date: 2026-12-22 (spec 033 T002)

## Context

Until spec 033, a new install was five manual steps in a terminal. The last
one was reading the administrator's password out of a Kubernetes Secret.
`serendipd` installed every platform service on its first start, with fixed
providers, and nobody saw the choices or their cost. The PRD ("Setup wizard
philosophy") requires each required capability to be shown with its
recommended default and its alternatives. Spec 038 left its restore without
an API, console or MCP form until this spec (ADR 0032).

Four choices need a record:
- how a new `serendipd` waits for a person;
- who may set it up before anyone can sign in;
- how it restarts after a restore;
- how a new person gets the binaries and the service.

## Decision

### A new store waits, held back like a paused one

- The store keeps a setup state. On a store that has never been set up,
  `serendipd` wires everything as usual. Then the things that install or act
  wait for a gate: the platform services' setup, the reconcile engine, the
  alert, cost and network loops, the runner and the agent channel. This is
  the same mechanism as spec 038's pause.
- Until the gate opens, the API answers only `GET /v1/setup`, the setup
  routes, readiness and the console's files. Everything else gets 409
  `not-set-up`.
- **Recognising a running install:** a store with no setup state counts as
  set up if it holds a Project, a package instance or a paused restore, or
  if its cluster already has the administrator's Secret. If the cluster
  can't be read, the store stays undecided. Nothing is held back and nothing
  is recorded, and the next start decides.

### A one-time setup code, not "anyone on localhost"

- 80 bits, shown as `XXXX-XXXX-XXXX-XXXX`. It's written to a file beside the
  store that only `serendipd`'s user can read, and the store keeps only its
  hash. It goes to the log only when the log is a terminal.
- A request carrying it is the actor `setup`. That actor may call the setup
  routes and nothing else, and every try is audited.
- Repeated wrong codes lock setup for a while, doubling each time, up to 15
  minutes.
- It stops working once every required capability is ready. From then on,
  the administrator chosen in the wizard signs in and finishes: the currency
  and Serendip's own backup, through the APIs those already have.

### The options are registry data

Capabilities and providers come from `profiles/catalogue.json`, seeded into
the provider registry at every start. Each provider is marked `built` or
`planned`, and a test keeps that in step with the composition root. A choice
is the registry's default for that capability (provider-model.md,
"Replacement"). The wizard has no list of its own.

### A restore inside `serendipd`, then a restart

The wizard runs spec 038's restorer in the running process. That process
holds the store lock, which the restorer now accepts. The store is moved into
place last, under the open one, so `serendipd` then exits with code 75. The
service installed by `install.sh` restarts it on failure, and it comes back
paused, as after `serendipd restore`.

### One command installs up to the wizard, from preview downloads

- `install.sh` is POSIX `sh`, for Ubuntu 22.04+ and Debian 12+ with systemd,
  amd64 or arm64.
- It checks the machine first and changes nothing if a check fails. Then it
  installs the binaries and a pinned `helm`, runs `serendip-agent bootstrap`,
  and writes the `serendip` user, `/etc/serendip/serendipd.env` and the
  `serendipd` unit. It ends by printing the setup address and code.
- Running it again is safe. It has `--dry-run` and `--uninstall`.
- It's rendered at release time with each download's SHA-256 inside. The
  script, fetched over HTTPS from the repo's releases, is the root of trust.
- **Preview releases** are unversioned: no semver, no changelog and no
  signing, which still wait for v1 GA (decided 2026-11-14; previews approved
  2026-12-22). Each is a normal GitHub release titled "Preview", so
  `releases/latest/download/install.sh` is a fixed address.

## Rejected

- **Trusting any caller on 127.0.0.1.** Other local users and processes could
  set up the platform, and choose its administrator.
- **Driving setup over MCP.** Setup carries the administrator's password and
  the recovery kit, which never pass through a model. That's the same rule
  that keeps spec 038's kit off MCP. MCP reads what setup chose.
- **Restarting the store in-process after a restore.** `serendipd`'s settings
  come from its environment, which only a new process reads, so the restart
  is a real one.
- **A separate installer binary.** One more binary to build, ship and keep in
  step with `serendipd`.
- **GoReleaser.** A plain script builds, sums and uploads what's needed with
  no new tool.
- **K3s's own install script as the only step.** `serendipd`'s service,
  user, settings and `helm` would still be manual.
- **Signed downloads before GA.** Signing comes with versioned releases.

## Consequences

- A fresh install takes one command, then the wizard. There's no `kubectl`
  step to sign in.
- `serendipd` on a new store does nothing until a person confirms. A
  monitoring check that expects the platform within minutes of a first start
  now sees `NotSetUp`.
- The setup code's file is in the same custody tier as OpenBao's key file:
  root, or `serendipd`'s user, can set up the platform.
- `curl | sudo sh` trusts GitHub's HTTPS and the repo's owners until releases
  are signed (RP-297).
- A restore through the wizard depends on the service manager (or a person)
  to start `serendipd` again (RP-299).

## Amendment 1 (2026-12-24, spec 033 T021): two bounded exceptions, written down

`contract-guardian`'s close-of-spec review asked for both to be explicit.

**The first administrator's password is written from the confirm handler**
(constitution 3). `POST /v1/setup/confirm` calls `identity.FirstAdmin.SetFirstAdmin`
in the request, which writes the password Secret in the cluster, then records
the confirm in one store transaction. This is the same shape as
`SecretHandler.WriteValue`'s exception (`secrets.md`, "A deliberate, bounded
exception to constitution rule 3"): a password has no desired state that
Serendip may keep. Putting it in the store for a reconciler to write later
would keep a plaintext password in SQLite and in every platform backup, which
is worse than the side channel. The bounds:

- It's the only provider call in the setup handlers, made only while the
  state is `notSetUp`, and only before the gate opens, so nothing installs
  from it before the confirm is recorded. `SetFirstAdmin` refuses once the
  identity provider is installed (`ErrFirstAdminExists`). The restore's
  routes start spec 038's restorer, which is under ADR 0032's own
  constitution 3 exception, not this one.
- The confirm's audit row names the username and whether the password was
  chosen or generated, never the password. If the transaction fails after the
  write, the Secret holds a password nothing has used, and the next confirm
  replaces it (RP-291).
- Another handler doesn't get this by precedent: it must make its own case.

**Setup is a record, not a resource** (constitution 3's conditions). The setup
state is one row with a state machine (`core/resource/setup.go`), with no
status subresource. Progress is reported per required capability and package
as their own Ready conditions (reason and message), which are resources'.

## Revisit

- At v1 GA: versioned, signed releases, and upgrades through the script.
- With the zero-touch installer (PRD, "Proposed specs").
- If another OS family is to be supported.
