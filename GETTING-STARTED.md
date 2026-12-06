# Getting started

Build and run Serendip locally. For how the project is worked on (specs,
tasks, reviews), see `CLAUDE.md` and `CONTRIBUTING.md`.

## Run serendipd and open the web console (spec 016)

1. Build the console once, then serendipd (which embeds it):
   ```sh
   corepack pnpm -C ui install --frozen-lockfile   # no GITHUB_TOKEN/NPM_TOKEN in the env
   corepack pnpm -C ui build
   go build -o serendipd ./cmd/serendipd
   ```
2. Run serendipd with a cluster (`SERENDIP_KUBECONFIG`) and open
   http://localhost:8080 (not 127.0.0.1) in a browser on the same machine.
3. Sign in as `admin`. The password is in the Secret
   `serendip-identity/serendip-identity-admin`, key `password`.

`serendipd` runs on the host, not in the cluster's container, so
`docker start` alone doesn't bring the console back. On Windows,
`scripts/dev-up.ps1` does both: it starts the kind node, builds `serendipd`
and runs it in the background with the settings in its state dir
(`~\.serendip-t018` by default; see the script's help for `dev-up.env`).
It listens on http://localhost:8088, not 8080. `-Restart` rebuilds and
restarts `serendipd`, and `-BuildUI` rebuilds the console first.

Without a cluster the console still loads, but sign-in reports the identity
provider as unavailable; API keys work as always. Details, and the
one-time step for installs that predate the console:
`docs/architecture/identity.md` "Console sessions".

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
