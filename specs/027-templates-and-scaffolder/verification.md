# Spec 027 verification (T011, kind)

Run 2026-11-28 on `serendip-t018` (kind, `kindest/node:v1.34.0`): the
spec 017–026 stack (OpenBao, kgateway, OpenChoreo 1.3.1, ThunderID) with
the builds and observability packages. Times are local (UTC+05:30).
T012 (the L480) is the last section.

## Summary (T014)

Every acceptance criterion has a result:

| # | Criterion | Result |
|---|---|---|
| 1 | Starter templates work as installed | PASS live (kind; `web-and-api` on the L480 too) |
| 2 | Multi-Component | PASS live (kind and the L480) |
| 3 | All or nothing | PASS live; the write failure unit-tested (T004, T010) |
| 4 | Preview matches create | PASS, unit-tested (T010), live spot check |
| 5 | Versions are immutable | PASS, unit-tested, live spot check |
| 6 | Parameters only substituted | PASS, unit-tested (T003, T010) |
| 7 | No escalation | PASS live |
| 8 | Scopes | PASS, unit-tested (T010), live spot check |
| 9 | Provenance and audit | PASS live; no Secret values, unit-tested |
| 10 | Deletes | PASS live (CLI, and MCP through Approvals) |
| 11 | Ordinary afterwards | PASS live |
| 12 | Parity | PASS live (API, CLI, MCP, console) |
| 13 | Validation | PASS, unit-tested (T003, T006, T010) |
| 14 | Lightweight | PASS on the L480: +0.5 MiB idle RSS, no pods, `go.mod` unchanged |

- **Findings:** F1 (`approvals_request` couldn't name a
  `TemplateVersion`) was fixed in T011. F2 (Component names aren't
  unique within an Application) is older than spec 027 and stays open
  as bug #399 and RP-113.
- **Accepted risks:** RP-104 to RP-113 (`docs/risk-register.md`).
- **Every task issue** (#385 to #397) was closed by its commit. T014
  (#398) closes with this commit.

## Setup

- **`serendipd`:** built from `spec-027` after T009 (T010 added tests
  only), with the console embedded, on `127.0.0.1:8088`
  (`~/.serendip-t018/t027/start.sh`). Its store `t027/t027.db` is a copy
  of the spec 026 store.
- **CLI:** built from `spec-027` with fix F1 (below). `serendip mcp`
  signed in as `admin` (Owner at `/`), through `live/cli-login.mjs`.
- **Principals** (API keys):
  - `verifier` is Owner at `/` and Secrets Officer at `t014-builds`.
  - `t014-contrib` is Contributor at Project `t014-builds`.
  - `t023-other` is Contributor at Project `t023-other` only.
- **Target:** Project `t014-builds`, Environment `t014-dev` (and
  `t014-prod` for the promote).
- **Tooling** in `~/.serendip-t018/t027/live/`: `lib27.py`, one script
  per criterion (`c1*.py`, `c3*.py`, `c7.py`, `c10*.py`, `c11.py`,
  `c12.py`), IDs in `ids.txt`. Evidence is in `t027/evidence/c*.txt`.
- **A source repository for criterion 1:**
  `github.com/serendipinfra/serendip-t027-source` (public, made for this
  run, the user's choice). It's nginx listening on **8080**, the
  `service-from-source` default. The spec 022 test repository serves on
  80, so with only its required parameter it builds but can't serve.

## Criteria

1. **Starter templates work as installed. PASS.**
   - `web-server` and `web-and-api`, given only `project`,
     `applicationName` and `environment` (no parameters): preview 200,
     then create 201. The Deployments were Ready in 24 s, and each
     exposed endpoint answered 200 through the gateway on :30080
     (`c1.txt`).
   - `service-from-source` with only `repository`
     (`serendip-t027-source`): create 201, the build succeeded in 60 s,
     the Deployment went Ready and the endpoint answered 200
     (`c1-source-8080.txt`). The same with `serendip-t014-public` and
     `port: 80` built in 50 s and served too (`c1-source.txt`).
   - **Without the builds package:** a second `serendipd` (:8089, no
     cluster, a copy of the store) answered `service-from-source`'s
     preview and create with **409 "package needed"** ("this template
     needs the builds package: … install it by creating a
     ProviderInstance"). The Application, Component and Deployment counts
     were unchanged, and `web-server`'s preview on the same server was 200
     (`c1-nobuilds.txt`). That server was stopped afterwards.
2. **Multi-Component. PASS.** In the `web-and-api` front end's pod,
   `API_URL` held
   `cmp-ea487104ff.dp-…-70f060dd.svc.cluster.local:80`, and
   `wget -qO- $API_URL` returned the API's nginx page, exit 0 (`c2.txt`).
3. **All or nothing (live). PASS.** `web-and-api` with
   `webImage: "Not An Image!"`: the `api` Component comes first and is
   valid, and `web`'s image is refused. Preview and create both gave 400
   with `errors: [{field: components[web], …}]`, and no Application,
   Component or Deployment was left (`c3.txt`). Refusals by
   authorization made nothing either (criterion 7). The failure while
   writing is unit-tested (T004, T010).
4. **Preview matches create. PASS** (unit-tested in T010). Live, every
   preview above listed the same Components and Deployments that create
   then made. One request with three bad parameters (`port: 0`, a
   600-character `image`, an unknown `nope`) got all three in one 400,
   through the API and MCP alike (`c12-errors.txt`).
5. **Versions are immutable. PASS** (unit-tested). Live, publishing
   `1.0` twice through the CLI was refused ("a published version can't
   change, so publish a new label"). A create through MCP with no
   version took `1.1`, the latest (`c12.txt`).
6. **Parameters only substituted.** Unit-tested (T003, T010); no live
   step.
7. **No escalation. PASS** (`c7.txt`).
   - `t023-other` (Contributor in another Project) can read the built-in
     (200). Using it in `t014-builds` was **403** on preview and create:
     - for a new Application, "missing serendip/applications/write at
       Project/…";
     - into an existing Application, "missing serendip/components/write at
       Application/…".
   - `t014-contrib`, naming Secret `t014-priv-cred` as
     `credentialSecret`: 403, "missing serendip/secrets/value/read at
     Secret/…: a build reads its credential's value".
   - `t014-contrib` deploying to Environment `t023-dev`: 403, "missing
     serendip/deployments/write at Environment/…".
   - The four creates were audited as `deny: …` rows with request IDs (the
     previews weren't, by design), and nothing was created.
   - With the role (`t023-other` in its own Project, and `t014-contrib`
     in `t014-builds` in criterion 11) the same request was 201.
8. **Scopes.** Unit-tested (T010). Live, the CLI's and MCP's lists showed
   the built-ins first, then the Project templates.
9. **Provenance and audit. PASS.** The `web-and-api` create left one
   audit record set under one request ID: five rows (the Application, 2
   Components, 2 Deployments), each with its own `allow …` decision, and
   the parameters in the Application's `createdFrom` only
   (`c9-audit.txt`). The console's Application page shows provenance
   (T009, `t027/evidence/t027-*-after.png`). The checks that no Secret
   value appears anywhere are unit-tested (T010).
10. **Deletes. PASS** (`c10.txt`).
    - `serendip templates delete` without `--cascade` is refused ("resource
      has children"), as the plan says: a Template's delete cascades to
      its versions (plan, "Deleting a Template cascades").
    - With `--cascade`: "Recorded as approval …", Executed, and it removed
      `Template/t027v-cli-tpl` and `TemplateVersion/1.0`. Both are 404
      afterwards.
    - Through MCP (an agent): `template_versions_delete` and
      `templates_delete` answer 403 "approval required". After F1,
      `approvals_request` for the `TemplateVersion` and for the
      `Template` (cascade) were approved by `verifier` and Executed.
    - Afterwards `t027v-cli` and `t027v-mcp` still have `createdFrom`
      naming the deleted template, version and ID, and their Components
      are untouched (Ready).
11. **Ordinary afterwards. PASS** (`c11.txt`), as `t014-contrib`:
    - create `web-server` with Environment `t014-dev`: 201, Ready, 200;
    - edit the Component (`env EDITED=yes`): 200, with `createdFrom`
      kept; the Deployment rolled to a new release and `printenv EDITED`
      in the pod gave `yes`;
    - promote to `t014-prod`: 201, Ready, 200;
    - delete the Component: 204, and its cluster Deployments went.
    - Its two Deployments stay in the API, still reading Ready. That's
      RP-095, the same for a hand-made Component.
12. **Parity. PASS.**
    - **CLI** (`c12.txt`): `templates create`, `list`, `get`;
      `template-versions create`, `list`, `get`; `templates preview` (with
      a field error printed per line); `templates create-from`;
      `templates delete --cascade`.
    - **MCP** (`c12.txt`): `templates_create`,
      `template_versions_create` (1.0 and 1.1), `templates_list`,
      `templates_get`, `template_versions_list` (1.1 marked latest),
      `template_versions_get`, `template_preview` (good and bad),
      `template_create_from`, then the deletes through approvals.
    - **Console** (T009, same cluster): the gallery, a template's page,
      and preview and create-from for all three built-ins, with errors
      beside their fields (`t027/evidence/*.png`).
13. **Validation.** Unit-tested (T003, T006, T010).
14. **Lightweight.** No new pods and no new Go dependency (`go.mod`
    unchanged on the branch). The RSS measurement is T012's, on the L480
    (below): **PASS**, +0.5 MiB.

## Findings

- **F1, fixed: `approvals_request` couldn't name a `TemplateVersion`.**
  `template_versions_delete` tells an agent to ask with
  `approvals_request`. The server accepts that kind (`approvableNested`),
  but the catalogue's kind enum was only the generic kinds, so the CLI
  and MCP refused it. `Heartbeat` (a singleton) was missing the same
  way. The enum is now `approvableKinds()`, and
  `TestApprovalRequestKindsMatchTheAPI` holds it equal to what the API
  accepts. Checked live, criterion 10.
- **F2, pre-existing (not spec 027): Component names aren't unique
  within an Application.** A template create into `t027v-web` added a
  second `web`, and a hand-made `POST /v1/components` named `web` there
  was 201 too. Cluster names come from IDs, so nothing clashes in
  Kubernetes. But two Components with one name in a Project is
  confusing, and a template's dependency names assume they're unique.
  Logged as bug #399 and RP-113.

## Clean-up

Left for the reinstall, or delete in the console (each delete needs
Approvals): the Applications `t027v-*` (in `t014-builds` and
`t023-other`), and the Deployments left by criterion 11 (RP-095). The
duplicate `web` Components from F2 are in `t027v-web`.

## T012: the L480

Run 2026-11-29 (times UTC) on the ThinkPad L480 (i5-8250U, 8 GB, Ubuntu
24.04.5), freshly reinstalled for daily use: K3s v1.36.4+k3s1 with Cilium
1.20.5 through `serendip-agent bootstrap`, no packages, and `serendipd`
as its systemd service. Evidence is in `~/.serendip-l480/t012/evidence/`
on the desktop.

- **`serendipd`:** built from `spec-027` `409718d` (linux/amd64, console
  embedded), in place of `main` `ae70292` (kept on the node as
  `serendipd.ae70292`). Every capability was ready at 03:33, 78 s after
  the start.
- **Daily-use resources, recreated with the CLI:** Project `demo`,
  Environment `development`, Application `web`, and Component and
  Deployment `nginx` (`nginx:1.27`), Ready.

**Create from the console. PASS** (`console.txt`, `preview.png`,
`after.png`). As `admin`, in headless Chrome over the SSH tunnel:
- the gallery listed the three built-ins;
- `web-and-api` into Project `demo`, Application name `web-and-api`,
  deploying to `development`: the preview listed the Application, the
  Components `api` and `web` (`web` exposed, `API_URL` from `api`) and
  their two Deployments, with no errors;
- Create led to the new Application's page, "Created from web-and-api
  1.0 by admin";
- both Deployments were Ready about 3 minutes later.

**Reached from the desktop. PASS** (`reach.txt`): `web`'s endpoint
through the tunnel's port 30080 answered **200** (14 ms), and so did
`nginx`'s. From the `web` pod, `API_URL`
(`<api service>.svc.cluster.local:80`) answered 200.

**Criterion 14, idle RSS. PASS** (`rss-ab.txt`). Both binaries ran on the
same node, store and workload (`demo` plus `web-and-api`, 3 Components):
restarted, left 5 minutes, then 20 samples 15 s apart.

| Binary | RSS mean | Range | VmHWM |
|---|---|---|---|
| `main` `ae70292` | 27.25 MiB | 27.0–27.8 | 27.2 MiB |
| `spec-027` `409718d` | **27.75 MiB** | 27.5–28.1 | 27.8 MiB |

- Spec 027 adds **+0.5 MiB**. It's also within 2 MiB of benchmark run 1
  (28.2 MiB) and run 2 (27.8 MiB).
- An earlier reading of about 30.0 MiB came after the console session,
  without a restart. It was the process's state, not the build: the A/B
  run, restarted, settles at 27.75.
- CPU read 0.4% for both (`ps`, which averages over the process's life).

**RP-108, the transaction benchmark. PASS.** `BenchmarkAtomically_20Components`
(41 creates) cross-compiled and run on the node, 5 × 50 iterations:
**11.8–15.0 ms** (11.8, 12.4, 12.5, 13.2, 15.0). That's under the 50 ms
limit, so the 20-Component limit stays.
