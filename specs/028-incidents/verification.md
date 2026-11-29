# Spec 028 verification (T012 on kind, T013 on the L480)

Run 2026-11-29 on `serendip-t018` (kind, `kindest/node:v1.34.0`): the
spec 017–027 stack (OpenBao, kgateway, OpenChoreo 1.3.1, ThunderID) with
the observability package. Times are local (UTC+05:30) unless they end in
`Z`. T013 (the L480) is the last section.

## Summary (T015)

Every acceptance criterion has a result:

| # | Criterion | Result |
|---|---|---|
| 1 | An Alert opens an Incident | PASS live (kind and the L480) |
| 2 | Grouping | PASS live (and unit-tested, T004, T011) |
| 3 | Below the threshold | PASS live |
| 4 | Lifecycle | PASS live (kind and the L480; and unit-tested) |
| 5 | What changed | PASS live |
| 6 | Related resources | PASS live |
| 7 | By hand | PASS live |
| 8 | Incident Responder | PASS live (and unit-tested) |
| 9 | What a reader sees | PASS, unit-tested (T008, T011) |
| 10 | Postmortem | PASS live |
| 11 | Deletes and retention | PASS live (delete); retention unit-tested (T006, T011) |
| 12 | Numbers | PASS live (and unit-tested) |
| 13 | Parity | PASS live: API, CLI, MCP here; the console in T010 |
| 14 | Agents | PASS live (kind; not repeated on the L480, where MCP refuses an API key) |
| 15 | Lightweight | PASS: no new pods, `go.mod` unchanged (kind); on the L480, idle RSS within 0.3 MiB of `main` and the timeline of 50 Alerts and 200 changes in 50 ms (median) |

- **Findings, both fixed here:**
  - **F1:** an Alert that resolved and then fired again lost its
    `alertResolved` entry from the timeline.
  - **F2:** an Incident with no comments answered `null`.
- **Observation, accepted as RP-122:** a grouped Alert joins any open
  Incident on its Application and Environment, including one made by hand.
- **Accepted risks:** RP-116, RP-117 and RP-120 to RP-122; RP-118 and
  RP-119 were found and fixed in T007 (`docs/risk-register.md`).
- **Every task issue** (#409 to #422) was closed by its commit. T015
  (#423) closes with this commit.

## Setup

- **`serendipd`:** built from `spec-028` after T011, with the console
  embedded, on `127.0.0.1:8088` (`~/.serendip-t018/t028/start.sh`, store
  `t028/t028.db`). It was rebuilt with the F1 and F2 fixes for criterion 12
  (`bin/serendipd-f12.exe`).
- **CLI:** built from `spec-028`. `serendip mcp` was signed in as
  `t028-responder` (below), so it acted as
  `agent:serendip-mcp/<responder>`.
- **Principals:**
  - `verifier` (API key): Owner at `/`.
  - `t014-reader` (API key): Reader at `/`.
  - `t023-other` (API key): Contributor at Project `t023-other` only.
  - `t028-responder`: a ThunderID person made for this run through
    ThunderID's management API, as admin. It holds only Incident
    Responder at Project `t014-builds`. It used the CLI (as a person) and
    `serendip mcp` (as the agent). An API key for it was planned, but
    adding a key to the key file was refused by the session's permission
    check, so the person stood in for it.
- **Target:** Project `t014-builds`, Environment `t014-dev` (and
  `t014-prod`), a new Application `t028-app` with three Components on
  `t024-alerty` (spec 024's test image: busybox `httpd`, plus a `MODE`
  that logs a known error on demand):
  - `t028-api`;
  - `t028-web`, which depends on `t028-api` (`API_URL`) and reads Secret
    `t028-web-key` (`WEB_KEY`);
  - `t028-other`, unrelated to `t028-web`, deployed in development and in
    production.
- **Receiver:** spec 024's webhook receiver on the host's LAN address
  (`http://192.168.1.19:9928/ok`), as Project channel `t028-recv` (both
  allowances, by the Owner). Every rule named it. Its log counts the
  notifications.
- **Crashes are real:** `kill.sh` sends SIGKILL to the container's process
  from the node (`docker exec … kill -9 <pid>`). The kubelet restarts it,
  and the `restarts` condition reads the restart from the metrics.
- **Tooling** is in `~/.serendip-t018/t028/live/` (`lib28.py`, one script
  per criterion, `thunder.py`, `cli-login-responder.mjs`), with IDs in
  `ids.txt` and evidence in `t028/evidence/c*.txt`.

## Criteria

1. **An Alert opens an Incident. PASS.**
   - **The rule:** `t028-web-restarts`, on `t028-web` in development:
     `restarts` above 0 in 10 minutes, critical, default incident
     settings.
   - **What happened:** `t028-web` was killed at 16:46:32. At 11:18:39Z
     the rule's Alert fired and opened INC-2:
     - `new`, severity `high`, `openedBy` the rule;
     - its one Alert, and as affected `t028-web`, `t028-app` and
       `t014-dev`.
   - **One notification:** the receiver got one
     `serendip.incident.v1` `opened` body, with number 2, the
     Project, Application and Environment, and the console link. It got no
     `serendip.alert.v1` for that Alert. One more tick later, it was still
     one Incident.
2. **Grouping. PASS** (rules `g1` to `g5`, critical, window 5 minutes).
   - **Step 1:** `t028-other` was killed in development and in
     production (17:03). At 11:35:09Z:
     - `g2` (grouped, development) opened INC-5;
     - `g3` (default, the same Component and Environment) opened its own
       INC-6;
     - `g2p` (grouped, production) opened INC-7: another Environment, a
       new Incident, though INC-5 was open.
     - Each sent one `opened`.
   - **Step 2, inside the window:** with INC-6 closed and the ungrouped
     `t028-web-restarts` disabled, `t028-web` was killed (17:06:45). `g4`
     (grouped, `t028-web`, the same Application and Environment) joined
     INC-5 at 11:38:09Z. There was no notification for it: INC-5's
     notifications stayed `["opened"]`, with no `alert.v1` for either
     Alert.
   - **Step 3, after the window:** a fresh grouped rule `g5` on
     `t028-api` fired at 11:41:54Z, 6¾ minutes after INC-5 opened. It
     opened a new INC-8.
   - **A first run was set aside** (it's still in `c2.txt`). `g1` (a
     grouped `logMatch` on `t028-api`) fired at 11:33:09Z and joined
     INC-3. INC-3 was the by-hand Incident of criterion 7, open and
     holding `t028-api`'s warning Alert. That is plan decision 3 as
     written (any open Incident on the same Application and Environment),
     so it's recorded as RP-122, not a bug. The rerun closed everything
     else first.
3. **Below the threshold. PASS.**
   - **The rules:** two `warning` rules with default settings (memory
     above 0.1 MiB, on `t028-api` and `t028-other`).
   - **What happened:** both fired, and each sent its usual
     `serendip.alert.v1` `firing` body to the receiver. Their Alerts have
     no `incidentId`, and no Incident holds them.
   - A first try at 1 MiB never fired: the busybox pods use 0.37–0.38 MiB.
4. **Lifecycle. PASS.**
   - **Take:** `incidents take` (the responder) made INC-2 `active`, with
     the responder as owner.
   - **Resolve:** with the Alert firing, `incidents resolve --summary` was
     refused ("an Alert is still firing: say why it's resolved anyway",
     exit 1). With `--overrideReason` it was `resolved`.
   - **Fires again:** the Alert resolved at 11:26:39Z, and `t028-web` was
     killed again at 16:56:45. The same Alert fired again at 11:28:39Z,
     and INC-2 went `resolved` → `active` as `system:alerts`, with a
     `reopened` notification.
   - **Close:** closing as a high true positive was refused without a
     postmortem ("needs a postmortem with a summary and a root cause"),
     and accepted with one (criterion 10).
   - **Timeline:** every change is on it with its actor and interface.
     For example, `person:t028-responder` `cli (declared)` for take and
     resolve, `system:alerts` `reconcile` for opening and reopening. Each
     is an audit row.
5. **What changed. PASS.** INC-2's timeline, each change with its actor
   (`verifier`, `http`):
   - **About 12 minutes before the Alert** (11:06:15–11:06:23Z):
     - `t028-web` updated: image `t024-alerty:1` → `:2`, and `secretEnv`
       named;
     - its Deployment updated: `release` → `cmp-679aeb9985-ccb25b5a89`
       (the new release);
     - `t028-web-key`'s value written (`valueWritten`);
     - the rule's creation.
   - **During the Incident** (11:19:58Z): `t028-web`'s `env` updated, and
     `t028-web-key`'s value written again.
   - **Not on it:** `t028-other`, edited at both times, is nowhere in the
     timeline. Neither secret value is anywhere in the response.
6. **Related resources. PASS.** `t028-api`, which `t028-web` depends on,
   is on INC-2's timeline as `related`: its creation, its `env` edit
   before the Alert, and the one during the Incident.
7. **By hand. PASS** (the CLI, `verifier`).
   - **Create:** `incidents create` with two firing warning Alerts made
     INC-3 (`new`, severity `medium` from its Alerts, `openedBy`
     `verifier`).
   - **Add and remove:** `incidents alerts --add` added a third (`t028-mem`'s
     Alert, from the closed INC-1), and `--remove` removed one. Each is an
     `alertAdded` or `alertRemoved` entry, `verifier`, `cli (declared)`.
   - **Refused:** a second Incident naming an Alert already in INC-3 got
     409 "Alert … is already in INC-3 (…); remove it there first". Adding
     to the closed INC-2 got 409 "a closed Incident takes no Alerts;
     reopen it first".
8. **Incident Responder. PASS** (`t028-responder`, a person, through the
   CLI).
   - **What it did:** it took INC-2, commented, resolved it, and wrote and
     edited the postmortem.
   - **What it couldn't:** `alertrules update` got 403 ("missing
     serendip/alertrules/write"), and so did `components update`
     ("missing serendip/components/write").
   - **Reader** (`t014-reader`): it read the Incident and its timeline
     (200), and its comment got 403 ("missing
     serendip/incidents/comments/write").
   - **No role in the Project** (`t023-other`): INC-2 isn't in its list,
     and a GET is 403.
9. **What a reader sees. PASS, unit-tested** (`TestIncidentTimeline`,
   `TestSpec028Criterion9_WhatAReaderSees`). Every principal used here
   could read all of `t028-app`, so there was no hidden change to show
   live.
10. **Postmortem. PASS.**
    - **Writing it:** on the resolved INC-2, the responder wrote one with
      `incidents update` (summary, impact, root cause, one action with an
      owner). Then `incidents close --classification truePositive`
      closed it.
    - **After closing:** a second `incidents update` added an action. The
      Incident stayed `closed`, with two actions.
    - **The timeline** (25 entries, up to `closedAt`) shows both
      postmortem changes as the responder's.
    - The MCP agent wrote INC-3's postmortem after it closed, too
      (criterion 13).
11. **Deletes and retention. PASS** (the delete live, retention
    unit-tested).
    - **Plain delete refused:** `incidents delete` on INC-3, which has a
      comment, was 409 "resource has children; delete rejected without
      cascade".
    - **With `--cascade`:** an Approval, `Executed` ("removed 2
      resource(s)": the Incident and its comment) and `CleanedUp`.
      INC-3 is then 404.
    - **Its three Alerts were kept,** firing, with `incidentId` cleared.
      Nothing places them again.
    - **Retention:** `TestSpec028Criterion11_DeletesAndRetention`
      (T011).
12. **Numbers. PASS.**
    - **Before the restart:** numbers 1, 2, 4–8 (INC-3 deleted), and the
      store's `incident` sequence at 8. `serendipd` was stopped and
      started on the rebuilt binary.
    - **After:** `incidents create` made INC-9. Every number is unique,
      and 3 isn't reused.
13. **Parity. PASS.**
    - **API:** every route, through the scripts.
    - **CLI:** list, get, create, take, resolve, close, alerts (add and
      remove), comments (add), update (the postmortem), delete, timeline.
    - **MCP** (as the agent): `incidents_list`, `_get`, `_timeline`,
      `_status` (take, resolve, close), `_alerts` (remove and add),
      `_comments_add`, `_comments_list`, `_update` (the postmortem),
      `_create` (INC-4) and `_delete` (403 for the responder).
      - One `incidents_update` got 409 (a version conflict). It had sent
        the version from the resolve answer, and the delivery loop's
        `resolved` bookkeeping had moved the Incident on since. After a
        fresh `incidents_get` it went through. That is the conflict check
        working.
    - **Console:** T010's live run in headless Chrome, with the full
      lifecycle on INC-1 (`t028/evidence/`).
14. **Agents. PASS.**
    - **Its own actions:** `serendip mcp`, signed in as `t028-responder`
      (Incident Responder only), commented on INC-2 and resolved it.
      - Without a reason, with the Alert firing, it got 422 (`isError`).
      - With an `overrideReason`, it was `resolved`.
      - Its delete got 403.
    - **The timeline** shows the comment and the status change as
      `agent:serendip-mcp/01a226f9-…`, interface `mcp (declared)`.
    - **The audit rows** carry that actor, the person as subject and
      sponsor, and "allow: Incident Responder (…) at Project/…". The
      delete's row is "deny: missing serendip/incidents/delete".
15. **Lightweight.** On kind:
    - **No new pods:** spec 028 adds nothing to the cluster.
    - **No new dependency:** `go.mod` and `go.sum` are unchanged against
      `main`.
    - **On the L480 (T013):** `serendipd`'s idle RSS, and the timeline of
      an Incident with 50 Alerts and 200 changes.

## Findings

- **F1, fixed:** the timeline lost an Alert's resolve when the same Alert
  fired again.
  - **Why:** `alertEntries` reads `resolvedAt` from the Incident's copy of
    the Alert, and firing again clears it. INC-2 showed `alertFiredAgain`
    with no `alertResolved` before it, though its audit rows had it.
  - **The fix:** `incidentEntries` now emits `alertResolved` from the
    Incident's own audit rows (firing → resolved, at the Alert's
    `resolvedAt`), and the copy's duplicate is dropped. Test:
    `TestIncidentEntries_AlertResolvedThenFiredAgain`, which fails without
    the fix.
  - **Live, after the restart:** INC-2 shows fired, joined, resolved
    11:26:39, fired again 11:28:39, resolved 11:36:39.
- **F2, fixed:** `GET /v1/incidents/{id}/comments` answered `null` for an
  Incident without comments, where every other list answers `[]`. MCP
  passed the `null` on. It now answers `[]`
  (`TestIncidentRoutes_Authorization`'s reads). Live after the restart:
  INC-4's comments are `[]`.
- **Observation, RP-122:** grouping by Application and Environment joins
  any open Incident on them, including one made by hand or by an
  ungrouped rule. It's as planned, and accepted.

## Afterwards

- **Rules:** every T012 rule, and T010's `t028-mem`, is disabled, not
  deleted, so INC-1 to INC-9 keep their rules. `t028-mem` can't be
  deleted without `cascade`, because its Alert is its child.
- **`t028-api`** is back to `MODE=idle`.
- **Left on kind:** `t028-app`, the channel and the responder.

## T013: the L480

Run 2026-11-29 (UTC) on the L480 (ThinkPad L480, i5-8250U, 8 GB; Ubuntu
24.04.5, K3s v1.36.4, Cilium 1.20.5). The node was the package
benchmark's cluster (`~/bench/2026-11-29-l480-packages`), still up, with
the observability package installed. `serendipd` ran by hand on
127.0.0.1:8088 against a copy of the benchmark's store (the benchmark had
removed its workload), with an API key. The builds were `main` at
`318151c` and `spec-028` at `f56b1e6`, each with its own console. The
script is `t013.py`, and the evidence is in
`~/.serendip-l480/t013/evidence/` on the desktop (`~/t013/` on the node).

**Setup:** Project `demo`, Environment `development`, Application `web`,
Component `nginx` (`nginx:1.27`) and its Deployment, which was Ready in 40 s.

1. **An Alert opens an Incident. PASS** (`c1.txt`).
   - **The rule:** `t013-mem` (critical, memory above 0.1 MiB for 1
     minute, ungrouped), on `nginx` in `development`.
   - **The Alert:** it fired at 12:25:03Z on a real reading (7.2 MiB) and
     opened **INC-1**, `new`, `high`, `openedBy rule:…`.
   - **INC-1's contents:** one Alert, firing; affected: the Component, the
     Application and the Environment.
   - **The next tick** opened no second Incident.
4. **Lifecycle. PASS** (`c4.txt`).
   - **Take:** `active`, owner `t013`.
   - **Resolve with no reason while the Alert fired:** refused, 422
     naming `resolution.overrideReason`.
   - **Resolve with an `overrideReason`:** `resolved`.
   - **Reopen:** `active`. **Resolve again:** `resolved`.
   - **Close:** `closed`, `benignPositive`.
   - **The timeline** shows the changes (the Component, Application,
     Environment and rule creates), the Alert's `alertFired` and
     `alertJoined`, `opened` by `system:alerts`, and the five status
     changes by `t013`.
14. **Agents. Not repeated here.**
    - **Why:** `serendip mcp` refuses an API key, and so does serendipd's
      `/mcp`. An agent needs a person's session or an agent token, and on
      this node that would mean a ThunderID person and a browser sign-in.
    - **Where it's covered:** criterion 14 passed in full on kind (above),
      through the same code. The L480 adds no MCP path of its own.
15. **Lightweight. PASS.**
    - **Idle RSS, A/B on the same node and store.** Each binary was
      started, left 5 minutes, then sampled 20 times, 15 s apart
      (`rss-ab.txt`, `rss-ab2.txt`):

      | Store | Binary | RSS mean | Range |
      |---|---|---|---|
      | Empty (the benchmark's, after its clean-up) | `main` `318151c` | 28.30 MiB | 28.0–28.8 |
      | Empty | `spec-028` | **28.04 MiB** | 27.8–28.2 |
      | With the workload (`nginx`, 51 disabled rules, 2 Incidents, 51 Alerts) | `main` (on a copy) | 28.42 MiB | 28.2–28.7 |
      | With the workload | `spec-028` | **28.56 MiB** | 28.2–28.8 |

      - **Against `main`:** spec 028 is within 0.3 MiB on both stores.
      - **Against spec 027's 27.75 MiB:** within 1 MiB. That figure came
        from the daily-use node without the observability package.
      - **An earlier reading of 32.6 MiB** (`rss-workload.txt`) didn't
        come back. It was taken 3 s after the 51 rules were disabled,
        while their Alerts resolved and the Incidents' notifications were
        queued. The A/B, started 10 minutes later, settles at 28.56.
      - **CPU** read 0.4% for both (`ps`, averaged over the process's
        life).
    - **Timeline, 50 Alerts and 200 changes. PASS: 50 ms median against
      500** (`c15.txt`).
      - **The Incident:** 50 rules on `nginx` (critical, memory, grouped
        by Application and Environment, 5-hour window) filled **INC-2**
        with 50 Alerts within 45 s.
      - **The 200 changes:** the 50 rule creates, plus 150 summary edits
        to 30 of its rules.
      - **The timeline:** 301 entries (200 `change`, 50 `alertFired`, 50
        `alertJoined`, 1 `opened`). `omittedResources` was 4 (54
        resources against the cap of 50, so the 50 resource queries ran),
        and `truncated` was false.
      - **Timing:** 20 GETs on loopback: min 41.2 ms, **median 49.8 ms**,
        p95 56.8 ms, max 69.4 ms.
      - **Before the summary edits:** 150 label-only changes to the
        Application showed nothing, though their rows were read (median
        48.1 ms). That's by design: a change is a spec field or the name
        (`changeEntry`), and labels are neither.
- **Afterwards:** every T013 rule is disabled. INC-1 is closed and INC-2
  is still open. `serendipd` (`spec-028`) still runs by hand on the node
  until the daily-use rebuild.
