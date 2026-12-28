# ADR 0035: Only Serendip writes the platform's objects: the cluster's own admission rules, and an identity to tell Serendip by

Status: Accepted
Date: 2026-12-28 (spec 035 T024 to T029)

## Context

Serendip decides what runs: each change is checked, audited and reconciled. The
objects it writes for the application platform are ordinary objects in the
cluster, though, so whoever had a kubeconfig could edit them around all of that.
It happened: on the dev cluster ten objects carried changes made with `kubectl`
(T028). Constitution 3 forbids such side doors and 8 wants every change recorded.

Two things were in the way. The cluster couldn't tell Serendip from its
administrator, because `serendipd` used a copy of the administrator's
kubeconfig (RP-295). And whatever refuses such changes must not depend on
Serendip: it has to hold while Serendip is stopped, and must never keep the
cluster, or Serendip, from starting.

## Decision

- **Kubernetes' own admission rules** (ValidatingAdmissionPolicy, GA since 1.30)
  refuse them, inside the API server. Two policies: one for the platform's
  objects and the network policy that closes its API, one for deleting its
  Namespaces and CRDs. The refusal says to use Serendip.
- **Who passes is a list of user names,** found by running the platform's whole
  life with an audit log (T024): Serendip, the platform's controllers and install
  job, and Kubernetes' clean-up.
- **Serendip has a user of its own,** `serendip:control-plane`: a client
  certificate from the cluster's CA, made as root before each start by `serendipd
  cluster-identity ensure`, and renewed by `serendipd` itself (T025, T026).
- **One setting, two modes:** `enforce` or `report` (a warning). New installs
  enforce. Upgraded ones start in `report`, so an upgrade breaks nobody's scripts.
- **A reconciler keeps the rules as set** and puts back what was removed, with an
  Activity entry for the gap and one for its end. It applies nothing until the
  cluster knows Serendip by its own name, or Serendip would lock itself out; only a
  change to `report`, which lifts a refusal, is applied before that.
- **Changing it is an Owner's at `/`, a person's only.** An assistant may hold
  cluster access of its own, and this is what holds it.
- **Break-glass is a cluster administrator's,** with nothing to install or keep:
  act as `serendip:control-plane` for one fix, or stop Serendip and delete the
  bindings. Starting Serendip is the way back (`operations.md`, "Break-glass").
- **What happened anyway is reported,** from the cluster's own record of which
  tool wrote which field, read when asked and never stored.

## Rejected

- **A webhook of Serendip's own.** Refusing while Serendip is stopped would stop
  the platform's controllers too, and letting through then would be no protection.
  It's also a second server to run on a small machine.
- **A policy engine** (Kyverno, Gatekeeper). A webhook, and more memory, for two
  rules that the API server can evaluate by itself.
- **RBAC alone.** It only adds rights: an administrator has all of them, and nothing
  can take one away.
- **A service account's token** for Serendip's identity. Several of its clients
  authenticate by certificate only.
- **Undoing direct changes** instead of refusing them. They would take effect
  first, and whoever made them wouldn't learn why they went away.
- **A break-glass user or a switch file.** One more credential to keep safe, for
  what an administrator can do already.

## Consequences

- A `kubectl` change to the platform's objects fails with the reason. Scripts that
  made them must use the API or the CLI.
- **It isn't a wall against a cluster administrator,** who can remove it or act as
  Serendip. The console, the API and the docs say so (constitution 6).
- A new version of the platform can bring a writer the list doesn't have (RP-354):
  `testdata/t024-life.py` runs before its version moves.
- Serendip's certificate can't be revoked and has every right in the cluster
  (RP-355).
- A release that words its rules differently shows as a gap at its first start
  (RP-356), and the report goes by the name a tool gives itself (RP-357).
- Before going back to a release from before spec 035, the setting must be `report`.
- **Not covered:** the Kubernetes objects the platform makes for apps, which it
  puts back by itself.

## Revisit

- When Serendip can run with fewer rights than cluster-admin.
- When a cluster that Serendip doesn't own must be supported, where it may not
  write admission rules: the status says `NotAllowed` today.
