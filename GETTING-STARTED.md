# Getting started

Install Serendip on a machine, or build and run it from source. For how the
project is worked on (specs, tasks, reviews), see `CLAUDE.md` and
`CONTRIBUTING.md`.

## Install on a machine (spec 033)

On a fresh Ubuntu 22.04+ or Debian 12+ machine with systemd (amd64 or
arm64):

```sh
curl -fsSL https://github.com/Serendip-Infra/serendip-infra/releases/latest/download/install.sh | sudo sh
```

Add `-s -- --dry-run` to see every check and step without changing
anything, or download `install.sh` and read it first. It ends with an
address, an SSH tunnel command for another machine, and a setup code:

1. Open http://localhost:8088/ on the machine, or tunnel to it first:
   `ssh -L 8088:127.0.0.1:8088 -L 30080:127.0.0.1:30080 <you>@<machine>`.
2. Give the setup code. The wizard shows the machine, each capability's
   recommended provider and the alternatives, the optional packages that
   fit, a domain and certificates for HTTPS (or plain HTTP on this machine
   alone, to choose later), and asks for the first administrator's name
   and password. With HTTPS on, the console is at `https://<domain>` from
   any machine on your network; the tunnel above still works.
3. Confirm. When the platform is up, sign in as that administrator, then
   choose the cost currency and Serendip's own backup, and **Finish**.
4. Add others under **People**: `docs/guides/people-and-groups.md`.

The code is also in `/var/lib/serendip/serendip.db.setup-code` (readable
by root and the `serendip` user).

To remove it, run the script again with `--uninstall`; the store is moved
aside, not deleted. Everything else: `docs/architecture/operations.md`, "Installing".
From a terminal instead of a browser: `serendip setup …`
(`docs/cli-and-mcp.md`).

## Build from source: serendipd and the web console (spec 016)

1. Build the console once, then serendipd (which embeds it):
   ```sh
   corepack pnpm -C ui install --frozen-lockfile   # no GITHUB_TOKEN/NPM_TOKEN in the env
   corepack pnpm -C ui build
   go build -o serendipd ./cmd/serendipd
   ```
2. Make serendipd a kubeconfig in Serendip's own name, from an
   administrator's, which is only read:
   `serendipd cluster-identity ensure --admin-kubeconfig ~/.kube/config --kubeconfig serendip.kubeconfig`.
   Run serendipd with it (`SERENDIP_KUBECONFIG=serendip.kubeconfig`) and open
   http://localhost:8080 (not 127.0.0.1) in a browser on the same machine.
3. A new store waits to be set up: open `/setup` and give the code from
   `<store>.setup-code` (the store is `SERENDIP_DB_PATH`). The wizard asks
   for the first administrator. An install from before spec 033 is adopted
   as set up: sign in as `admin`, with the password in the Secret
   `serendip-identity/serendip-identity-admin`, key `password`.

`serendipd` runs on the host, not in the cluster's container, so
`docker start` alone doesn't bring the console back. On Windows,
`scripts/dev-up.ps1` does both: it starts the kind node, builds `serendipd`
and runs it in the background with the settings in its state dir
(`~\.serendip-t018` by default; see the script's help for `dev-up.env`).
It listens on http://localhost:8088, not 8080. `-Restart` rebuilds and
restarts `serendipd`, and `-BuildUI` rebuilds the console first.

Without a cluster the console still loads, but sign-in reports the identity
provider as unavailable; API keys work as always. Details:
`docs/architecture/identity.md` "Console sessions" (since spec 034
`serendipd` registers the console's sign-in addresses itself). HTTPS:
`docs/architecture/operations.md`, "HTTPS".

## CodeRabbit (PR review)

Config lives at `.coderabbit.yaml` (path-scoped review instructions for
core/, providers/, specs/, ADRs). Takes effect once the GitHub App is
installed -- one-time, browser-only, requires an org owner:

1. Go to github.com/apps/coderabbitai (or github.com/marketplace/coderabbitai).
2. Install/Request for the `Serendip-Infra` org, select `serendip-infra`
   (or all repos).
3. If prompted, approve under org Settings -> Third-party access (org
   owner only).

No API-driven install path exists -- this step can't be scripted.

Once installed, CodeRabbit only auto-reviews PRs from **outside the org**
(`.coderabbit.yaml`'s `auto_review.labels` allowlist +
`.github/workflows/label-external-contributions.yml`, which labels a PR
`external-contribution` based on `author_association`). Org members' PRs
aren't auto-reviewed -- internal review already covers those. Any
maintainer can still request a review manually on any PR by commenting
`@coderabbitai review`.

### Local review (advisory, WSL2)

CodeRabbit CLI ships Linux/macOS binaries only. On Windows it runs through
WSL2. `git config core.hooksPath .githooks` is already set for this repo
clone -- `.githooks/post-commit` fires after every commit, runs
`coderabbit review --light` in the **background** (never delays or blocks
`git commit` -- a full review can take several minutes), and writes
findings to `.coderabbit/review-<sha>.log` (gitignored, local only). If the
CLI isn't installed anywhere it can find, the hook silently no-ops --
nothing breaks for a clone that skips this setup.

**State on the maintainer's machine (checked 2026-12-06):** the CLI is
installed in WSL2 (`~/.local/bin/coderabbit`, v0.7.3; set up on
2026-08-16 with a small `unzip` shim instead of `apt-get`), but it is
**signed out**, so the hook has never produced a review. Until
2026-12-06 the hook also passed WSL a `D:/...` path it couldn't `cd` to;
that is fixed. Each `.coderabbit/review-<sha>.log` holds the CLI's
answer, so an error is visible there.

**One remaining manual step** (needs your browser, can't be scripted):

```sh
wsl
coderabbit auth login   # opens a browser; or --api-key "cr-..." for headless
```

After that, every commit gets a background review automatically -- check
`.coderabbit/review-<sha>.log` whenever you want the findings.

## History: the day 1 runbook

How this repository was started, kept for the record. It no longer
describes how to work here: see `CLAUDE.md` and `CONTRIBUTING.md`.

1. git init; copy this kit in; commit as chore(repo): scaffold.
2. Drop the two founding conversation exports into docs/raw/ (create it).
3. Open Claude Code at repo root. First session:
   "Use the docs-keeper subagent approach: extract docs/architecture/*.md
    from docs/raw/ per docs/architecture/README.md. Decisions only,
    exploration dropped, open questions at the bottom of each file."
   Review each file yourself. This is your architecture freeze.
4. /clear. Then: "/plan-spec 001-resource-model" -> review plan.md and
   tasks.md carefully (this is the highest-leverage review of the project).
5. Implement task by task. /ship before every commit. /clear between tasks.
6. Only after 001 merges: /new-spec 002-http-api, then 003-reconciler,
   then 004-bootstrap-agent.

Rules of thumb:
- You review plans and contracts; Claude writes code and tests.
- Never accept "done" without the Verify line output.
- Anything upstream (K3s flags, Longhorn CRDs) -> oss-researcher, never
  pasted into the main session.
