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
   you apply a prepared action under your own roles. The console shows
   the exact request (**What Apply sends**) before you confirm, offers
   **Continue with cluster access** when a run found nothing from stored
   data and was refused live reads, and drafts a resolved Incident's
   postmortem (**Draft with AI**) into the editor, where nothing is saved
   until you save it. The connection, the runners seen and the masking
   classes are on **Settings, AI**.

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

## What a run may read: stored first

A run starts at **stored** access: Serendip's own records and stored
telemetry (stored logs, metrics, traces). The live cluster reads (a
Deployment's runtime, its events, and its running instances' logs) are
refused until a person allows them, which is your consent, the way
Azure's SRE Agent asks before it reads with more. Both levels are
read-only, and neither goes beyond your roles.

- **The plugin asks you.** When a run needs a live read, Claude asks,
  and gives you the command to run as yourself in the session:

  ```
  ! serendip incidents investigations access <incident-id> <investigation-id> --cluster
  ```

  The run goes on from its next read. Claude has no tool to do this
  itself.
- **A finished run** that found no proper cause and was refused a live
  read is marked **needs cluster access** (`status.needsClusterAccess`,
  and a line in an automatic run's notification). The same command
  continues it as a new run with cluster access.
- **Start with it:** `serendip incidents investigations start <id>
  --access cluster`. **Chat:** `serendip incidents chat <id> --access
  cluster`, or `serendip incidents conversations access <id> <cid>
  --cluster`.
- **Who may:** a person with Incident Responder, Contributor or Owner
  (`serendip/incidents/investigations/access/action`). An agent, or a
  person acting through an assistant, never may, whatever their roles.
  An automatic run always starts at stored.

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

## The built-in runner with a local model (a GPU node)

Without Claude Code, Serendip's built-in runner can use a model running
in your cluster: the **local-model package** (llama.cpp's
`llama-server` with Gemma 4 E4B). It is offered only where a node has a
GPU with at least 6 GiB free, since on CPU alone an investigation takes
about 25 minutes (measured on T470-class hardware). `GET /v1/ai` (or
`serendip ai watchers`) shows your hardware's tier.

- **The GPU's memory must be labelled:** NVIDIA's GPU Feature Discovery
  (`nvidia.com/gpu.memory`, part of the GPU Operator) or AMD's node
  labeller (`amd.com/gpu.vram`). Without it the package isn't offered,
  and the package list says why.
- **Install it** from the packages page in platform settings (or
  `serendip provider-instances create` naming provider `llamacpp`,
  capability `inference`; `serendip packages list` shows whether it's
  offered). The first start downloads the model (about 5.4 GB). Once
  it's serving, it sets the AI connection, unless you set one by hand,
  which it keeps.
- **It unloads the model** after 10 idle minutes and loads it again on
  the next request.
- **Everything stays in the cluster.** Removing the package deletes the
  model and clears the connection it set.

With no GPU node, connect an OpenAI-compatible endpoint on your LAN
instead (a machine with a GPU running `llama-server`, Ollama or vLLM)
on the AI page.

## What leaves your machine

Whichever runner you use, a run reads the same things: the Incident, its
Alerts, timeline and comments, logs, events, metrics, traces, resource
definitions and Secrets' names. Where that goes depends on the runner:

| Runner | Where what it reads goes |
|---|---|
| The plugin, the watcher | Anthropic, as part of your Claude Code session, under your plan's terms |
| The built-in runner, hosted endpoint | That endpoint's provider, under its terms |
| The built-in runner, the local-model package or a LAN endpoint | Nowhere outside your network |

**Before anything is sent**, the server masks:
- **Secret values**, always: every value of a Secret Serendip holds
  becomes `[secret: NAME]`, and a report quoting one is refused. Values
  under 6 characters, and secrets Serendip doesn't hold (one pasted into
  a log line, say), aren't caught.
- **Emails, public IP addresses and tokens** (JWTs, bearer values, cloud
  and forge keys, private-key blocks), each on by default and switched
  on **Settings, AI** by an Owner. Private and loopback addresses are
  kept, since they help a diagnosis.

Masking is a safety net, not a guarantee. If an Incident's data mustn't
leave your network, use the built-in runner with the local-model package
or a LAN endpoint for it. Design detail and the accepted risks:
`docs/architecture/ai-operations.md` (RP-123, RP-126, RP-144).

### The subscription terms

- **On demand** (the plugin in your own session) is ordinary Claude Code
  use under your own plan.
- **The watcher** runs Claude Code unattended. Anthropic's terms aren't
  explicit about unattended personal use of a subscription: read them
  and decide for yourself (RP-128). They don't allow running others'
  work through your plan: the watcher takes the runs and chats you ask
  for, and automatic runs only in the scopes you name with `--scope`.
  Point it at a shared scope only if your terms allow it. `serendipd`
  never holds a Claude credential.
- **A run stopped by your plan's limit** goes back to pending (or fails
  once its window passes); another runner can take it (RP-127).

## When it doesn't work

| Symptom | Cause |
|---|---|
| `/mcp` shows the server failed | `serendip` isn't on `PATH`, or isn't signed in (`serendip login`) |
| "No pending investigation" | Start one first (step 1), or it waited past its window |
| `not pending` on claim | Another runner (a watcher, the built-in runner) claimed it first |
| The report is refused | The server says why; the skill fixes it and submits again |
