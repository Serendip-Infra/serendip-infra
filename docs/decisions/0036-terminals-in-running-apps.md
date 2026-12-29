# ADR 0036: A terminal in a running app: an action outside desired state, for a person only, over ordinary requests

Status: Accepted
Date: 2026-12-28 (spec 035 T030 to T033)

## Context

Some problems are only found inside a running container: a file that isn't there, a
name that doesn't resolve. Without a terminal in Serendip people used `kubectl exec`
with a kubeconfig, which goes around its roles and its record. Azure Container Apps
has the same thing as its Console page and `az containerapp exec`.

Constitution 3 says that every change goes from desired state through the
reconciler, and forbids "imperative side-channels that mutate infrastructure directly
from an API handler". A terminal is imperative. Constitution 5 says that AI never gets
a raw shell. And a browser can't send Serendip's CSRF header on a WebSocket, which is
how terminals usually reach one.

## Decision

- **The reading of constitution 3** (approved with the spec): a terminal is allowed,
  because it changes no resource's desired state and nothing Serendip reconciles. It
  changes a container's own temporary files or the app's data, as the app itself
  could. The conditions below are what that reading rests on.
- **Off until allowed.** An Environment has `spec.terminals`, off when absent. Only an
  Owner turns it on; whoever may change the Environment turns it off.
- **A permission of its own,** held by Owner and the role Terminal User. Contributor
  hasn't got it, unlike in Azure: a terminal can read every Secret given to the app, and
  Serendip keeps Secret values from Contributor.
- **People only.** No agent, assistant or API key opens one, whatever its roles, and no
  MCP tool offers it.
- **Recorded, without its content.** Who, where, when, and why it ended are Activity
  entries. What was typed and shown isn't kept anywhere, because it can hold secrets. The
  page and the CLI say so.
- **Bounded:** 2 per person, 10 in all, 10 minutes without typing, 60 minutes at most.
  Sign-in, permission, setting and instance are checked again every 30 seconds.
- **What it started ends with it.** Neither container runtime does that, so each shell
  carries a mark and Serendip ends what has it, also after a crash (RP-358 has the limits).
- **Transport: ordinary requests.** Output is a stream, and what's typed goes in small
  numbered `POST`s. Each passes the same sign-in, CSRF, origin and permission checks as any
  other request, over HTTP/2 and through the gateway. The CLI uses the same routes.
- **An answer isn't typing.** Programs ask a terminal things, such as where the cursor is,
  and the console's screen answers by itself. Such input is marked (`"answer": true`), so a
  program that keeps asking can't hold an abandoned terminal open.
- **The screen is xterm,** without weakening the console's CSP (ADR 0012's amendment).

## Rejected

- **No terminal.** People would keep `kubectl exec`, with more rights and no record.
- **A WebSocket for the browser.** Its sign-in and origin checks would be a second set,
  only for this.
- **Recording sessions.** The recording would hold the secrets that were shown, and need
  protection of its own. The spec leaves it out.
- **Approval for each terminal.** It's needed when something is wrong now. The setting and
  the role are decided beforehand instead.
- **Terminals on nodes, in the platform's own services or in debug containers.** Out of the
  spec's scope: they reach far beyond one app.

## Consequences

- With terminals allowed, a person with the role can read the app's Secrets and change its
  data. Neither shows in Activity beyond the terminal itself. Production can stay off.
- What someone changes in a container by hand is lost when it restarts, and no version has it.
- An image without a shell has no terminal.
- **The mark for answers comes from the client,** so a changed client could leave it out. It
  gains its own person at most the 60 minutes. The CLI can't tell an answer from typing: the
  person's own terminal gives it both alike.
- A person's own AI tool that drives the CLI can't be told from the person. The Environment's
  setting is the control (RP-362). Since spec 040 the person enters their password before each terminal, so such a tool can't
  open one unseen.

## Revisit

- When images without a shell are common enough to want debug containers.
- When someone must keep recordings by regulation.
- When the container runtime ends an exec's processes with its connection.
