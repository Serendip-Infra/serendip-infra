# Spec 037: Disable K3s's bundled Traefik

Status: Approved by the user, 2026-12-12 ("spec approved, write the plan").

Epic #516. A small spec, run before spec 031's T028 (the user, 2026-12-12: "make it
a small spec before T028"), so the L480 migrates once, while it is still
one machine and before its HA conversion. It takes the number after the
planned specs 032–036, which keep theirs. From bug #515 (spec 031's
T030 live run, finding F15); the research is in #515's comment of
2026-12-12.

## Problem

- **Two owners of the Gateway API definitions.** K3s v1.36 ships Traefik
  as a bundled addon, and its CRD chart (`traefik-crd`) installs the
  Gateway API CRDs. Serendip installs the same CRDs itself (pinned,
  for kgateway and OpenChoreo; ADR 0011). Whichever goes first owns
  them:
  - **Serendip first** (a fresh primary, T030 on Google Cloud): K3s's
    Helm install refuses CRDs it didn't create. Traefik never installs
    and its two installer pods crash-loop forever, in `kube-system`, for
    the cluster's life.
  - **Traefik first** (the L480, T026): Serendip's definitions belong
    to a Helm release Serendip doesn't control. A later K3s upgrade that
    brings a new chart can change their version under kgateway, which
    supports only a narrow range (today the bundled and pinned versions
    are both v1.6.1; nothing keeps them so).
- **Traefik runs for nothing.** Nothing in Serendip routes through it:
  external routes go through the Gateway capability on a NodePort
  (ADR 0011, which left it running as "a known footprint cost" and
  called disabling it "a deliberate later step, with its own migration
  story"). It costs memory on every primary, against the reference
  hardware's budget (constitution 4), and holds ports 80/443 through
  K3s's ServiceLB.
- **Which case a new install lands in is timing.** The bootstrap keeps
  K3s's defaults (spec 005), and `serendipd` starting a few minutes
  earlier or later decides the outcome. An install must be the same
  every time.

## Scope

### In

1. **New installs:** the bootstrap installs K3s with Traefik disabled.
   Machines that join later as control-plane members get the same
   setting (they copy the primary's, spec 031).
2. **Existing clusters:** a one-time migration that disables Traefik on
   every control-plane member of a running cluster, keeping the Gateway
   API definitions and every object of them (Gateways, routes), and
   leaving Serendip their only owner. It is an operation a person
   approves (it changes each server's K3s settings and restarts K3s,
   one server at a time), audited, and offered the same way through the
   API, the CLI, the MCP tools and the console (constitution 7).
3. **Serendip owns the Gateway API definitions alone:** after either
   path, no Helm release claims them, and Serendip's own install of
   them (unchanged rules: create what's missing, upgrade an older
   bundle, never downgrade a newer one) is their only writer.
4. **Detection:** a cluster that still runs the bundled Traefik is
   reported (on the primary's Node, with the migration as the way to
   fix it), so an existing install doesn't stay half-done silently.
5. **Docs:** ADR 0011 amended (Traefik no longer runs), the bootstrap
   and gateway architecture docs, `build-vs-adopt.md`, `operations.md`
   (the migration, and putting Traefik back by hand if someone wants
   it), the risk register.
6. **Checked live** on throwaway Google Cloud VMs in both orders
   (Traefik first, Serendip first), then on the L480 before spec 031's
   T028.

### Out

- **Serving on ports 80/443** through the Gateway capability (needs a
  LoadBalancer or host ports): spec 034 (HTTPS) decides it.
- **Disabling ServiceLB** or any other bundled component: nothing here
  needs it; ServiceLB keeps serving other LoadBalancer Services.
- **K3s v1.37's separate Gateway API CRD chart** (`gateway-api-crd`) and
  its switch: Serendip pins v1.36.
- **Users who want Traefik:** Serendip doesn't install or manage it.
  They can re-enable it by hand (documented), outside Serendip's
  support.
- **Downgrading a newer Gateway API bundle** to Serendip's pin: the
  rule stays "never downgrade". If a cluster's bundle is newer than the
  Gateway provider supports, that is reported, not changed.

## Affected resources and capabilities

- **Compute (bootstrap):** the K3s install's settings for a new primary.
- **Node** (a primary's or member's): its reported cluster settings
  (the `disable` list, already compared across members for drift), and
  a condition or finding saying the bundled Traefik is still present.
- **Approval:** a new action for the migration, with its preview (which
  servers restart, what's removed, what's kept).
- **NodeOperation:** whatever the agent runs on each server to change
  its settings and restart K3s.
- **Gateway capability:** owner of the Gateway API definitions; its
  install rules unchanged.
- **Audit:** every write of the migration.

## Acceptance criteria

1. **A new primary has no Traefik:** after `serendip-agent bootstrap`
   and `serendipd`'s start, in either order and timing, no Traefik
   Deployment, Service, HelmChart or installer pod exists, and the
   Gateway API definitions carry no Helm ownership. Checked on a fresh
   VM, with `serendipd` started right after the bootstrap (the T030
   case) and again after a delay.
2. **A joined control-plane member matches:** a machine that joins (or
   is promoted) as a member has Traefik disabled too; the members show
   no settings drift.
3. **A running cluster with Traefik is reported:** its primary Node says
   the bundled Traefik is present, naming the migration. A cluster
   without it says nothing.
4. **The migration is approved, previewed and audited:** asking for it
   files an Approval naming each server that will restart, what will be
   removed (Traefik, its CRDs other than the Gateway API's) and what is
   kept (the Gateway API definitions and the count of their objects).
   Nothing changes before a person approves; an AI agent's request
   waits for a person (constitution 5). Every write has an audit row.
5. **The migration keeps every Gateway API object:** on a cluster where
   Traefik installed first (Helm owns the definitions), after the
   migration: Traefik and its installer gone; every Gateway API
   definition present, at the same bundle version, with no Helm
   ownership; every Gateway, route and other Gateway API object present
   with the same IDs; Serendip's external routes answer as before.
6. **The migration works where Traefik never installed:** on a cluster
   where Serendip went first (crash-looping installer), the installer
   pods are gone after it, and nothing else changes.
7. **One server at a time:** on a cluster with several control-plane
   members, servers restart one at a time, each Ready before the next;
   the cluster's API stays reachable throughout; at the end every
   member's settings agree (no drift).
8. **A failure stops safely:** if a server doesn't come back, or a
   Gateway API object is missing after a step, the migration stops,
   reports where it stopped and the state the cluster is in, and points
   to the by-hand steps in `operations.md`. Nothing is deleted to
   "finish" it.
9. **Repeating it is harmless:** asking again on a migrated cluster
   files nothing (or is refused: "already disabled"); re-running a
   step that already ran changes nothing.
10. **Interface parity:** the request, its approval and the report are
    reachable through the API, the CLI, the MCP tools and the console.
11. **The footprint is measured:** the primary's memory before and after
    (the L480, and a Google Cloud VM), recorded in the risk register or
    the profile's bench results, not assumed.
12. **Live:** criteria 1–9 on Google Cloud VMs (both orders, and one
    three-member cluster), then 3, 4, 5 and 11 on the L480 before spec
    031's T028, which then runs on the migrated L480.
13. **Docs match:** ADR 0011 amended, `bootstrap-agent.md`, `gateway.md`,
    `operations.md`, `build-vs-adopt.md` and the risk register updated;
    #515 closed by this spec.

## Unknowns the plan resolves

- Whether disabling the addon on v1.36.4 really keeps the Gateway API
  definitions (their `helm.sh/resource-policy: keep` says so; the K3s
  docs say releases before v1.35.4 deleted them). Checked on a
  throwaway cluster before anything else depends on it.
- What happens to K3s's Traefik CRDs (`traefik.io`) and whether any of
  Serendip's components use them (none known; kgateway only watches).
- How the migration fits Serendip's existing shapes (a plan step, a
  Node operation, an approval verb) without a new mechanism.
