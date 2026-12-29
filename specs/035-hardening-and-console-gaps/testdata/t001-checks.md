# T001: the journeys' checks, numbered

From each QA line of `user-journeys.md`. "Where" is filled in as the task that
covers it closes: a test's name, or a recorded check (criterion 31).

## J1. First app running (Must)

| Check | Case | Where |
|---|---|---|
| J1-1 | A wrong image name | `newapp.test.tsx`: says at once that its image can't be had |
| J1-2 | A private image | the same test, second row |
| J1-3 | No port | `newapp.test.tsx`: may have no port, and then says it has no address |
| J1-4 | A name already used | `newapp.test.tsx`: refuses a name that's taken, for an app, an application and a Project |
| J1-5 | The tab closed halfway (what was made is there, and says what's left) | `newapp.test.tsx`: says on its own page what's left; keeps the app when only deploying it failed; carries on from what was made |
| J1-6 | A person who may create but not deploy | `newapp.test.tsx`: is only created by someone who may not deploy, and says so first |
| J1-7 | No Environment left | `newapp.test.tsx`: keeps at least one environment, and says when there's none to run in |

## J2. Ship a change and promote it (Must)

| Check | Case | Where |
|---|---|---|
| J2-1 | Skipping an environment (refused, with the reason) | `app.test.tsx`: offers only the next environment, and shows the server's reason for a refusal; the refusal itself: `api` promotion tests |
| J2-2 | The target changed since the page was opened | `app.test.tsx`: sends nothing when the target changed (and when the source did) |
| J2-3 | Promotion into an environment I can't write to | `app.test.tsx`: says why it can't be promoted into an environment they can't change; `platform.test.tsx`: a Reader |
| J2-4 | A failed rollout (the old version still serving is said plainly) | `app.test.tsx`: says a new version didn't start, why, and that the one before still runs; the wording table; `core/reconcile` `rollingOut` |
| J2-5 | Rolling back | `app.test.tsx`: roll back from the problem, let new versions in again, someone else's change; `platform.test.tsx`: the PUT |

## J3. Something is broken (Must)

| Check | Case | Where |
|---|---|---|
| J3-1 | On a phone | Looked at 390 px wide on real data (`testdata/pages.mjs --width=390`): the panel takes the list's place, nothing scrolls sideways |
| J3-2 | The component has since been deleted | `alerts.test.tsx`: says the app has since been deleted |
| J3-3 | No permission for logs | `platform.test.tsx`, `observability.test.tsx`: logs need the Log Reader role, and aren't read; `app.test.tsx`: the overview neither |
| J3-4 | The logs package isn't installed | `observability.test.tsx`: the newest lines still show, and "Search older" names the package |
| J3-5 | The alert resolved while being read | `alerts.test.tsx`: stays open, and says so, when it resolves while it's being read |
| J3-6 | Many alerts at once | `alerts.test.tsx`: goes through many without leaving the list, and says when there are more |

## J4. "Who changed this?" (Must)

| Check | Case | Where |
|---|---|---|
| J4-1 | A deleted resource | `activity.test.tsx`: an entry of a deleted thing says what it was, with no link to it and no hidden value; `api/activity_test.go`: still readable at its Project |
| J4-2 | A person who can read only one environment | `activity.test.tsx`: an empty page without a hint of more; what they may read: `api/activity_test.go` |
| J4-3 | A refused action | `activity.test.tsx`: an entry says why it was refused |
| J4-4 | A change made by an agent for a person | `activity.test.tsx`: says what was done, by whom, and an agent for whom |
| J4-5 | A very long history | `activity.test.tsx`: goes on through short and empty pages, stops at a full one until asked, repeats none; a million entries on the L480: `t021-l480.txt` |

## J5. A password the app needs (Must)

| Check | Case | Where |
|---|---|---|
| J5-1 | The person may write the app but not Secrets | `newsecret.test.tsx`: isn't offered to a reader, with the reason; an Owner is told which role sets a value |
| J5-2 | The value has several lines | `newsecret.test.tsx`: made with a value of several lines, which shows nowhere; sent exactly as typed |
| J5-3 | The save fails halfway (nothing half-made is used) | `newsecret.test.tsx`: says when only its value failed, then sends only that; isn't used when its value wasn't stored |
| J5-4 | The same name twice | `newsecret.test.tsx`: says at the name when the server has it already; the refusal itself: the store's unique names (RP-360) |
| J5-5 | The browser offering to remember the value | `t034-log.txt`: the field isn't a password field, so browsers don't offer |

## J6. Decide on a request (Must)

| Check | Case | Where |
|---|---|---|
| J6-1 | My own request | `approvals.test.tsx`: never offers the requester their own decision; the refusal itself: `api` approval tests |
| J6-2 | Already decided by someone else | `approvals.test.tsx`: says someone else decided first, and who |
| J6-3 | Expired | `approvals.test.tsx`: offers nothing once it ran out, even before the server has marked it |
| J6-4 | What it removes has grown since it was asked | `approvals.test.tsx`: says what's new in it since it was asked for, and holds the approval |

## J7. Give someone access (Must)

| Check | Case | Where |
|---|---|---|
| J7-1 | The wrong scope chosen by accident (the confirmation names it) | `access.test.tsx`: in a Project, names every environment it reaches, or gives access in only one; no role is chosen beforehand |
| J7-2 | Access inherited from above (where to remove it) | `access.test.tsx`: says where each role was given, and links to where an inherited one is changed |
| J7-3 | Removing the last Owner | `access.test.tsx`: says why the last Owner can't be removed, and what to do; the refusal itself: `core/policy` `TestLastOwnerAtRoot` |
| J7-4 | Giving oneself more | `access.test.tsx`: says when it's you, and shows why the server refused; the refusal itself: `api` `TestAuthzAPI_ConstrainedDelegation` |

## J8. Is the platform healthy? (Must)

| Check | Case | Where |
|---|---|---|
| J8-1 | A new install with nothing on it | `home.test.tsx`: welcomes a new install with one thing to do; says when the server has no cluster |
| J8-2 | Serendip can't reach the cluster (what was last known, and when) | `home.test.tsx`: names a service that broke, never says all is good when something couldn't be checked; `platform.test.tsx`: the service first, with its reason; a machine says when it was last heard from |
| J8-3 | One machine (says there's no protection from its failure) | `home.test.tsx`: says plainly what one machine means; `nodes.test.tsx`: says one machine protects nothing |

## J9. What does it cost? (Must)

| Check | Case | Where |
|---|---|---|
| J9-1 | No prices entered (units, and says so) | `costs.test.tsx`, and looked at on real data: core-hours in place of money, a line that says why, no budget and no 0.00 |
| J9-2 | Part of the month not measured ("at least") | `costs.test.tsx`, and real data (178 of 623 hours): "At least" beside the total, the hours under the title |
| J9-3 | No budget | `costs.test.tsx`, "Set a budget" for who may, nothing for who may not |
| J9-4 | Over budget already | `costs.test.tsx`, "Over budget by" with the amount |
| J9-5 | The first day of the month | `costs.test.tsx`, its first hour says the month has just begun; after it one point is drawn; last month is one click away |
| J9-6 | One app costing nearly everything | `costs.test.tsx`, the smallest still have a bar and their amount |
| J9-7 | Twenty apps | `costs.test.tsx`, the largest eight, then "Show all 20" |

## J10. Remove something safely (Must)

| Check | Case | Where |
|---|---|---|
| J10-1 | Volumes with data and no backup | `storage.test.tsx`: the delete names the volumes never backed up; the Volumes page counts them |
| J10-2 | Another app calls it | `storage.test.tsx`: the delete names the apps that call it; a secret's delete names what uses it |
| J10-3 | Approval needed | `approvals.test.tsx`: confirms a component's delete, then shows its approval; `project.test.tsx`: the typed name |
| J10-4 | Half of it fails | `approvals.test.tsx`: says what isn't cleaned up yet, and that it goes on. Records go all at once or not at all (`core/reconcile` approval tests) |
