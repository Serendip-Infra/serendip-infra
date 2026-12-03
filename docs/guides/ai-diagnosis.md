# AI diagnosis with your own Claude Code

Serendip can diagnose an Incident: a runner claims a pending
investigation, reads the platform through Serendip's read-only tools,
and submits a report (root causes with evidence, excluded causes,
recommendations). The design is in `docs/architecture/ai-operations.md`;
this guide sets up the runner that uses **your own Claude Code**: the
Serendip plugin, on demand, and the watcher, for automatic runs.

The built-in runner (an endpoint you connect on the AI page) needs none
of this.

## What you need

- **Claude Code 2.x**, signed in with your own subscription
  (`claude --version`).
- **The `serendip` CLI on your `PATH`**, signed in to your Serendip
  (`serendip --server https://serendip.example login`). The plugin starts
  `serendip mcp --investigate`, which reads with your sign-in and your
  roles.
- **Roles:** Incident Responder (or Contributor or Owner) where the
  Incident is, to claim and submit. A run reads only what you may read.

## Install the plugin

The plugin is in this repository (`plugins/serendip`, listed by
`.claude-plugin/marketplace.json`). In a terminal (`--sparse` checks out
only the two folders the plugin needs):

```
claude plugin marketplace add Serendip-Infra/serendip-infra --sparse .claude-plugin plugins
claude plugin install serendip@serendip-infra
```

Or inside Claude Code: `/plugin marketplace add Serendip-Infra/serendip-infra`,
then `/plugin install serendip@serendip-infra`. From a clone, use the
folder instead: `claude plugin marketplace add ./serendip-infra`. Run
`/reload-plugins` (or restart Claude Code), then `/mcp` should show
`plugin:serendip:serendip` connected.

It gives you:

| Part | What it is |
|---|---|
| `/serendip-investigate` | The skill: the investigation method (`investigate/method.md`, the same one the built-in runner follows) and the report's schema |
| `serendip-investigator` | A subagent that can use Serendip's tools and nothing else, for focused reads |
| The `serendip` MCP server | `serendip mcp --investigate`: Serendip's read-only investigation tools plus claim, renew and submit |

The plugin's version follows the CLI's (`0.29.0` now). Update it with
`claude plugin marketplace update serendip-infra` when you update the
CLI.

## Diagnose an Incident, on demand

1. **Ask for an investigation**, in the console (**Investigate** on the
   Incident's page) or with the CLI:

   ```
   serendip incidents investigations start <incident-id> --runner plugin
   ```

   (`serendip incidents list` shows the IDs.) It waits, pending, for a runner (30 minutes by default).
2. **In Claude Code**, run:

   ```
   /serendip-investigate INC-12
   ```

   The skill finds the pending investigation, claims it, reads, and
   submits. `INC-n` is looked up among your newest 20 Incidents; give the
   Incident's ID for an older one.
3. **Judge and apply** the report in the console, or with `serendip
   incidents investigations judge|apply`. Claude never applies anything:
   you apply a prepared action under your own roles.

**Skip step 1 with `autoStart`.** The plugin has one option, off by
default: `autoStart`. With it on, `/serendip-investigate INC-12` starts
an investigation itself (as you, `runner: plugin`) when none is pending,
then claims it. Set it in `/plugin` (the serendip plugin's options);
Claude Code asks for it when the plugin is enabled. Starting needs
`serendip/incidents/investigations/write` where the Incident is, as step
1 does.

You can keep asking about the Incident in the same Claude Code session.
After the submit, reads are made with your own sign-in again and aren't
numbered in the investigation.

**What a run can do:** after the claim, every call carries the run's own
token, so the server lets it read only the investigation tool set, masks
Secret values, refuses every write, and numbers each read for the
report's evidence. The skill also tells Claude to use no shell, files or
web, but that is an instruction, not a fence: in your interactive
session Claude Code's other tools are still there, under your usual
permission prompts. The watcher's runs leave them out.

## Automatic runs: the watcher

`serendip investigate --watch` runs investigations and chat answers with
Claude Code on your machine, headless, while it runs. It is off unless
you start it:

```
serendip investigate --watch                       # what you ask for
serendip investigate --watch --scope <project-id>  # plus automatic runs there
```

It uses the installed plugin's skill (or `--plugin-dir <folder>` for a
clone), but only its own MCP server: `--strict-mcp-config` keeps the
plugin's `serendip` server out, so every read goes through the run's
token. The details (tools left out, limits, how a run ends) are in
`docs/cli-and-mcp.md`, "The watcher".

- **Your plan, not the API.** `ANTHROPIC_API_KEY` is never passed to
  `claude`, since it would win over your subscription and bill the API.
  Runs count against your plan's limits; one stopped by a limit goes back
  to pending.
- **Unattended use.** Anthropic's terms aren't explicit about unattended
  personal use of a subscription. Read them and decide for yourself.
- **The machine must be on**, and the watcher running.

## What leaves your machine

With the plugin or the watcher, what Claude reads goes to Anthropic as
part of your Claude Code session: the Incident, its timeline and
comments, logs, events, metrics, resource definitions and Secrets'
names (never their values, which the server masks). If that's not
acceptable for an Incident, use the built-in runner with a local or LAN
model instead.

## When it doesn't work

| Symptom | Cause |
|---|---|
| `/mcp` shows the server failed | `serendip` isn't on `PATH`, or isn't signed in (`serendip login`) |
| "No pending investigation" | Start one first (step 1), or it waited past its window |
| `not pending` on claim | Another runner (a watcher, the built-in runner) claimed it first |
| The report is refused | The server says why; the skill fixes it and submits again |
