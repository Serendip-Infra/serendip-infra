# Spec 035: Hardening and console gaps

Status: Approved, 2026-12-26, with its eleven decisions and the design in
`mockup.html`. Part F (the console overhaul) was added the same day at the
user's request.

Epic: #76 (opened 2026-11-14 as a placeholder; its body is rewritten when the
tasks are approved).

Azure analogues:
- **Activity:** the **Activity log**: every control-plane change at a scope,
  who made it and whether it was allowed, readable by anyone who can read the
  scope, on the resource's own page and across the subscription.
- **Only Serendip writes platform objects:** an AKS **node resource group
  lockdown** and managed applications' **deny assignments**: resources a
  service manages for you can be read, but changed only through the service.
- **Terminal:** Container Apps' **Console** page and `az containerapp exec`.
  One idea is taken from AWS instead, because it's safer: ECS Exec is off
  until it's turned on for a service.

- **Console:** the Azure portal's **resource menu**: open a resource and the
  menu beside it is that resource's own, in the same order everywhere (Overview,
  Activity log, Access control, then its settings and monitoring), with a
  command bar on top.

## Problem

1. **Nobody can read the audit log.** Every change is recorded with who, what,
   when, the interface and the decision (constitution 8), but no API, CLI
   command, MCP tool or console page reads it. Only an Incident's timeline
   shows a part. "Who changed this?" takes a SQL query on the machine.
   A plain list wouldn't be enough either: on the dev store (47 days), 26,819
   of 28,383 rows (94%) are Serendip's own, mostly status writes. People and
   agents made about 1,300.
2. **Changes can go around Serendip.** Anyone with the cluster's admin
   kubeconfig can edit the application platform's objects directly, with no
   role check, approval or audit record. It has happened: on the dev cluster,
   10 of 67 platform objects sampled carry a direct `kubectl` change (9
   bindings' state, one workload's image). Serendip uses that same admin
   credential, so the cluster can't tell Serendip from a person.
3. **Looking inside a running container means leaving Serendip.** Logs,
   metrics, traces and events are in the console, but checking a file or a
   connection from inside takes `kubectl exec` with the admin kubeconfig: the
   strongest credential, for a small job, with no record.
4. **Some everyday work isn't possible in the console**, though the API and CLI
   do it (checked against every API route, 2026-12-26):

   | Work | Console today |
   |---|---|
   | Create a Secret, write its value | Neither. Components, alerts, backups and AI settings all ask for one |
   | Custom roles | Can be assigned, not created, changed or deleted |
   | Delete an Environment | No |
   | A capability's default provider | Not shown or changed |
   | Revoke a node's credential | No |
   | Publish or delete a template version | "Publish one through the API or the CLI" |

5. **The console is hard to find your way in, and says too much** (the user,
   2026-12-26). It grew one spec at a time, and the code shows it:
   - **The menu never changes.** Twelve flat entries stay the same whatever is
     open. Nothing shows you're inside a Project.
   - **A Project isn't a place you work in.** Its page has three tabs. Its
     Environments aren't links and have no page. Its Secrets, Volumes, Alerts
     and Incidents are in global lists. An Application's path starts at
     "Applications", not at its Project, and "Create application" on a Project
     asks for the Project again.
   - **Every kind of page is laid out differently.** An Application has no tabs:
     components, log search, alerts, delivery, costs and conditions are stacked
     on one page, while Access control, Topology and Secrets are buttons beside
     Delete.
   - **Numbers are shown as sentences and tables.** The cost page opens with a
     list of notes about coverage and policy; the total is one figure among them,
     and where the money goes is a table of core-hours. Its data (days, groups,
     budget, forecast) already supports real charts.
   - **Too much text.** About 70 passages of 20 words or more (some 2,000 words)
     are written into the screens. Most explain how Serendip works to someone
     who came to do something.

## Scope

### In

**A. Activity**

1. **One activity log, readable through every interface** (API, CLI, MCP,
   console). Each entry says: when; who (with an agent's sponsor); through
   which interface; what was done to which resource; whether it was done,
   refused or sent for approval; the decision behind it; the changed fields;
   the cause, when there is one; and the request ID.
2. **Where it's read:** a page for the whole platform, and an Activity entry in
   the menu of every resource that has one (part F). A scope's
   activity includes what's under it.
3. **People and agents first.** Serendip's own writes are hidden by default,
   with a visible switch to show them. A write that changed only status is
   labelled as that; Serendip's own are only on the page of the resource they
   changed, not on those above it (T021: writing them everywhere cost too much).
4. **Filters:** time range, actor, kind, resource, interface and result.
   Answers are paged and bounded, whatever the log's size.
5. **Who may read it:** whoever may read the resource, as in Azure. An entry
   about a resource the caller can't read isn't shown, and its existence isn't
   hinted at by a count. A deleted resource's entries stay readable at the
   scope that owned it; where the log can't tell which scope that was, only
   readers at `/` see them.
6. **Never a secret.** An entry shows no Secret value, key, token or password,
   including in rows written before this spec.
7. **Read-only.** No interface edits or deletes an entry.
8. **Reads of Secret values through Serendip are recorded** (who, which Secret,
   when; never the value). That closes half of RP-031.

**B. Only Serendip writes platform objects**

9. **Serendip has its own identity in the cluster**, separate from the admin
   credential people hold, with a way to renew it.
10. **The cluster refuses anyone else's change** (create, update, delete) to the
    objects Serendip manages on the application platform. The refusal says
    what to use instead. Reading stays open. The platform's own controllers,
    and Kubernetes' clean-up, keep working.
11. **It holds while Serendip is stopped**, and never stops the cluster or
    Serendip from starting or recovering.
12. **Two settings:** *enforce* and *report only* (warn, don't refuse). A new
    install enforces. An upgraded install starts in report only, and an Owner
    at `/` turns enforcing on, so an upgrade breaks nobody's scripts.
13. **A documented break-glass** for a cluster administrator when Serendip
    itself is broken, and the way back.
14. **Existing direct changes are reported:** which managed objects were
    changed by something other than Serendip, by what and when, as far as the
    cluster recorded it.
15. **Honest status** (constitution 6): the console and API say whether
    protection is enforced, report only, or not available on this cluster
    (for example, an external cluster that doesn't allow it), and that it
    stops mistakes and side doors, not a cluster administrator who removes it.
16. **The platform's own API stays closed** to pods (RP-018), and Serendip
    reports it if that block stops matching anything.

**C. Terminal**

17. **A terminal into a running instance of a Deployment**, from the console and
    the CLI: choose the instance and container, type, resize, close.
18. **Off until an Owner turns it on for an Environment**, so production can
    stay closed while development is open.
19. **Its own permission**, not part of Reader or Contributor: a person in a
    container can read every secret given to it. Owner has it, and a new
    built-in role grants it.
20. **People only.** Never on MCP, and an agent can't hold the permission or use
    it through its person (constitution 5: AI never gets a raw shell).
21. **Every session is recorded:** who, which instance and container, start, end
    and why it ended. What was typed and shown isn't recorded, because it can
    hold secrets; the page says so before connecting.
22. **Bounded:** limits per person and for the server, an idle and a maximum
    time. A session ends when the person signs out or loses the permission.
23. **Said plainly:** changes inside a container are lost when it restarts and
    aren't part of the Deployment; an image with no shell says so.

**D. Console gaps**

24. **Each row of the table in Problem 4 becomes possible in the console**,
    under the same permissions, confirmations and approvals as the API.
25. **A person can set a secret's value in the console.** It shows one only as
    item 63 allows (until 2026-12-28: never).
26. **The list of what the console leaves out is kept, with reasons,** and a
    check fails when a new API operation is in neither the console nor the list.

**E. Follow-ups that name this spec**

27. **RP-257** (what's readable in the cluster after a backup search): decided
    here, fixed or accepted for good.
28. **Notes that say internet exposure waits for "spec 035's hardening"**
    (`operations.md`, ADR 0034, RP-310) are corrected: it waits for spec 039,
    which has the rate limits, exposure check and threat model.

**F. Console overhaul (built first, so A, C and D land in the new layout)**

The people, their journeys and the checks for each are in
[`user-journeys.md`](user-journeys.md), which is part of this spec.

*Finding your way*

29. **Every resource has its own menu.** Opening a Project, Environment,
    Application, Component, Node or Secret shows that resource's menu, always in
    the same order: Overview, Activity, Access control, then what belongs to it,
    then monitoring, then settings. For example:

    | Project | Component |
    |---|---|
    | Overview, Activity, Access control | Overview, Activity, Access control |
    | Applications, Secrets, Volumes | Deployments, Builds, Configuration, Secrets, Volumes |
    | Alerts, Incidents, Delivery, Costs | Logs, Metrics, Traces, Network, Alerts, Costs |
    | Settings (environments, promotion order, budgets, delete) | Terminal, Settings (delete) |

    **There is one menu, and it switches:** entering a Project replaces the
    global menu, with "All projects" at the top to go back, never two menus side
    by side. It stays visible on a desktop, has two levels at most, and something
    found in both menus has the same name and place in each.
30. **The global menu is short and grouped:** Home, Projects; operations
    (Incidents, Alerts, Approvals, Activity); platform (Nodes, Packages, Backup,
    Costs, Templates); settings. Lists across all Projects stay reachable.
31. **You stay where you are.** The path always reads Project / Application /
    Component; an Application named like its Project is left out of it, on its
    apps' pages. What's opened or created inside a Project stays in it and never
    asks for the Project again. Moving to another Project takes one step.
32. **An environment switch at the top of a Project's menu:** all environments, or
    one. It's picked once, kept while moving around, and part of the address.
    - **All environments** shows a board: every component against every
      environment, with its version and health.
    - **One environment** is that Environment's page: what runs there, its health,
      its settings (including whether terminals are allowed), its activity.
    - **Every action names its environment,** and asks when none is chosen.
33. **Old addresses keep working,** since alert and incident messages already
    sent link to them.

*Pages*

34. **One page, one job.** An Overview answers "is it well, and what needs me?"
    with the essentials on top and a short preview of what belongs to it, each
    linking to its full list. Details have their own menu entry instead of being
    stacked below.
35. **Actions sit in one bar in one place** on every page, the main one first and
    deleting always last. The more a delete takes with it, the more it asks: one
    that removes other things or data asks for the name to be typed.
36. **Forms ask only for what's required,** with working defaults. The rest is
    under "Advanced". **Getting a first app running is one flow:** a Project (with
    environments suggested), then a name, an image or repository, and a port,
    created and deployed together. Everything is made inside a Project; today an
    Application can be made without one, and then can't deploy anywhere.
37. **Home shows what needs attention** (firing alerts, open incidents, waiting
    approvals, failed deployments) and the caller's Projects.

*Words*

38. **Much less text.** A page's own help is one short sentence at most; the rest
    moves behind a link that names its topic ("About promotion", never a bare
    "Learn more") or a hint beside the field. Buttons start with a verb and have
    two to four words. Every message, label and empty state is rewritten to that
    rule.
39. **What must be said is still said,** short: data loss, no protection from a
    node failure, replication isn't backup, security warnings, why an action is
    unavailable (constitution 6).
40. **Show the essentials, open the rest on request.** Nothing is removed; it's
    one click away, in the place that fits it:

    | What | Where it goes |
    |---|---|
    | Technical detail (conditions, reconciliation stages, IDs, the API request) | A closed section that expands in place |
    | A quick look at a row while going through a list (an alert, a build, an activity entry) | A panel beside the list, which stays visible, with previous and next. It has its own address and can open as a full page |
    | Actions used less often, and delete | A "More" drop-down |
    | A field's explanation | A one-sentence hint beside the field; more behind a named link. Nothing needed to finish the task is only in a tooltip |
    | Anything with its own menu, sections or real work in it | Its own page |

    Never more than one level of opening inside another. Never hidden: a
    problem, a warning, a cost, or why something is unavailable.

*Look*

41. **A refreshed look, one design system:** clearer hierarchy and spacing, icons
    in menus, the same tables, states and forms on every page, in light and
    dark. The setup wizard and sign-in get it too; the wizard's steps stay.
42. **You approve the design first.** `mockup.html` in this folder is a clickable
    mockup of the main pages (Home, a Project's board, one environment, a
    component, the first-app flow, a list with its side panel, costs), following
    the journeys, and no screen is rebuilt before you accept it.
43. **Every page has all its states designed:** empty (what to do next), loading
    (the page's shape, no jump), error (what happened, how to fix it), success
    (confirmed, so nobody clicks twice), unavailable (why), and connection lost
    (what was last known, marked as old).
44. **"Wow" comes from speed, clarity and finish, not decoration.** Pages react
    at once; people can work from the keyboard; motion is short and only
    confirms or keeps you oriented (a panel sliding in, a check on save), and is
    off for people who turned motion off. A click that's instant and easily
    undone (acknowledging an alert) shows at once; a change to infrastructure, or
    a delete, reads "Requested", then "In progress", and never looks done before
    it is (constitution 6).
    **A quick menu (Ctrl+K)** jumps to any page, Project or common action by
    typing.

46. **Costs, delivery and usage are shown, not described.** As in Azure Cost
    Management, the picture comes first:
    - **Costs:** this month's total large, against the budget and the forecast;
      spend building up day by day; then where it goes, by app, environment or
      kind of cost, switched in place. Choosing a part of it filters the rest.
    - **Delivery, a component's CPU and memory, and Home** get the same treatment:
      the answer first, a chart that shows it, the table behind "Show as table".
    - **How it was worked out** (coverage, prices, sharing rules) is one step away.
      What changes the meaning stays beside the number: "at least" when data is
      missing, "estimated", or no prices entered (constitution 6).
    - **Still light:** drawn by the console itself, with no chart library, and
      loaded only when opened.

*Console hardening, moved here from spec 039 because the same files are rebuilt*

45. From `docs/hardening-backlog.md`: **B3** (unsafe names in generated forms),
    **P2** (repeated requests), **P3** (a blank page after an upgrade or a
    crash), **P4** (slow long logs), **P12** (pages that jump while loading).

**G. An address for each app** (added 2026-12-27 at the user's request, after a
React app opened as a blank page: RP-342)

47. **Every open port has an address of its own,** `development-web-shop.<domain>`, with
    the app at its root, as Azure App Service, Netlify and Vercel do it. Nothing to
    set up: it's there when the app runs, over HTTPS when the platform is.
    - **It's the app's for good.** It never moves to another app while this one
      exists. It says the environment, the app and the Project, in that order (the
      user's choice, 2026-12-27), and an app named like its Project once.
    - **Apps already running get one too,** without a new version.
    - **Addresses given out before keep working.**

    - **One label, with hyphens,** not `development.web.shop.<domain>`: the platform's
      certificate covers one level under the domain.

48. **The right port, or a plain word about it** (added 2026-12-27; approved by the
    user after their app said "Running" on a port nothing listened on).
    - **An app built from Git needs no port:** left empty, it's the one its image
      says it listens on, else 8080.
    - **An app from a ready image doesn't need it looked up either** (added 2026-12-27,
      after the user called changing it afterwards clunky). The form reads it from the
      image before anything is deployed. When a public registry can't say, it asks.
    - **An app nothing can reach doesn't look fine.** "Nothing answers on port 8080"
      shows on its page, the board and Home, with the port its image names, when
      that's another, and a link to change it.
    - **When the image names one port, one press changes to it.**
    - An app without any port isn't offered: the platform can't run one.

49. **A Project holds apps, and nothing in between** (added 2026-12-27; the user:
    "why would i need to have an app inside an app"). The board, the *Apps* page and the
    path show one flat list.
    - **The level stays, as a "group",** because it decides something: apps in one group
      can call each other, and a role can be given on it. The API still calls it an
      Application.
    - **Nobody has to choose one.** New apps go in the Project's first group; another is
      under "Advanced". A group shows only when a Project has more than one.
50. **Addresses say names:** `/projects/newconsole/development/apps/web/logs`. The
    environment is part of the path. Links with IDs, sent before or used where two things
    share a name, keep working.
51. **A new app has its own name in the cluster too** (added 2026-12-27; the user asked
    for names a person can read, and to tell development from production): a pod reads
    `web-12d7-production-08c9-…`, in the namespace `dp-openchoreo-co-shop-…-production-…`.
    - **Only new apps, groups and environments.** What runs already keeps its name: a new
      one would start a second copy and leave its volumes behind.
    - **A name is given once.** Renaming an app doesn't change it, and nothing else ever
      gets it.
52. **Production stands out** (added 2026-12-27, from the user's question how to tell
    environments apart). An environment has a setting, "This is production", and its name
    then shows as a solid label on the board, on an app's page and in the switch.
    - **A person says so.** The server never guesses it from a name. *New project* marks
      the `production` it suggests, and shows that; *Add environment* offers it ticked for
      that name. *Edit* changes it at any time.
    - **It only changes what's shown.** Who may deploy there is decided by roles, and
      protection (Part B) is a switch of its own.
53. **The order is dragged** (added 2026-12-27; the user asked for it "like in Uber").
    The environments are a list of stops: dragging one by its handle, or the arrow keys
    on it, moves it, and it gets versions from the one above.
    - **The "from" fields follow** while it's dragged. Choosing the same "from" twice
      lets one environment lead to several.
    - **Where the order is in the way,** on an app's page, *Change the order* opens the
      same list there. Nothing is sent before *Save order*.
    - **One Promote button:** with several places to go, it asks which.
54. **The Logs page is the accepted mockup** (`logs-mockup.html`, accepted by the user on
    2026-12-27): one list with the app's lines, its builds, deploys and stops in between;
    live; found by text, level, source and time; bars over time that narrow it; a line
    opens in place and has a link of its own; and *Why did it fail?* beside a failure.
    - **Nothing invented:** a level is read from the line's own words, bars count only
      lines that were read, and what isn't known is left out.
    - **AI answers on request.** The first answer is Serendip's own, from what it knows;
      asking AI opens an incident with an investigation (spec 029), and says so first.

### Out

- **The rest of `docs/hardening-backlog.md`** (spec 039), as decided on
  2026-12-24. Only the five console items in 45 move.
- **Removing old audit entries.** It stays with 039 (P6, RP-003): role checks,
  delivery records and timelines read the log, so it needs its own design. This
  spec keeps reads fast without it.
- **Recording log reads** (the other half of RP-031): the console refreshes
  logs often, so the entries would bury the rest.
- **Sending the activity log elsewhere** (Azure's diagnostic settings), and
  alert rules on it.
- **Refused direct changes in the activity log.** The cluster tells the person
  who tried; Serendip doesn't see it.
- **Protecting a cluster from its own administrator**, or Secrets in the cluster
  from one (RP-096).
- **OpenChoreo's `occ` for administrators.** Still later, off by default.
- **A domain of the user's own per app** (`shop.example.com` for one app), or
  choosing the name before the dot: a later spec.
- **Terminals on nodes, on the platform's own services, or in debug containers;
  file copy and port forwarding.**
- **Organizations and Teams in the console:** nothing in it uses them yet. They
  go on the list in 26.
- **Searching every resource by name:** useful, but it needs the paged lists of
  039 (S4) first. The quick menu in 44 covers pages, Projects and actions.
- **Customizable dashboards, themes of one's own, translations.**
- **Changing what features do.** Part F moves, trims and restyles; apart from
  part D, the environment switch and board, the first-app flow and the quick menu, it adds no feature.
55. **Settings holds what's set up once** (added 2026-12-27; the user: "tuck in setting
    what needs to in settings like vercel or github"). It changes items 29, 30 and 35.
    - **Rename in place:** a Project's, a group's and an app's Settings start with the name.
      Nothing restarts, web addresses stay, links with the old name in them stop working
      once nobody has them open (links with IDs keep working).
    - **Tabs in Settings:** *Access control*, and for an app also *Configuration*, *Secrets* and
      *Volumes*. They leave the side menu; their addresses don't change.
    - **Delete is the last thing in Settings,** apart from the rest, and nowhere else.
    - **Three dots** instead of the word "More", for what's done to the thing on the page. A
      Project's page has none: a "+" after the last environment adds one.
    - **One order of environments everywhere:** the one in Settings.
56. **A build that looked in the wrong folder says so, and offers the right one** (added
    2026-12-27, from the user's own failed build of a repository with many apps in it).
    It names what's missing and where it looked, lists the folders that do have a
    Dockerfile, and builds the one picked. An older build, of code the app has moved
    on from, offers nothing.
57. **Builds read like Netlify's** (added 2026-12-27, from the user's try of their own
    repository on both).
    - **The list:** a line each, with the code (`main@7e870ea`), the environments it reached,
      its state and its time. Pressing one opens its page.
    - **The log is in stages:** fetch the code, build the image, store it, deploy. Each opens
      and closes; the one that runs or failed is open by itself, and live. *Show full log*
      gives every line in one list.
    - **A changed repository** clears the branch, folder and Dockerfile, which were the other
      one's. It says what it cleared, and *Put it back* undoes it.
    - **No Dockerfile anywhere** is said plainly.
58. **A plain website needs no Dockerfile** (approved by the user, 2026-12-27; plan decision 30).
    - **A third choice** where an app is made and in its Configuration: *A plain website in
      Git*, with its folder and its home page (`index.html` unless named).
    - **Its files are served as they are.** Hidden files and links are left out, and the form
      says that everything else in the folder can be opened.
    - **A failed build without a Dockerfile offers it,** with the web pages it found.
    - **Not built:** Node, Python and others without a Dockerfile. After GA (the user agreed).

59. **ThunderID has its security fixes** (added 2026-12-28, approved by the user): 1.0.4 instead of 1.0.1.
60. **Light or dark is the person's choice** (added 2026-12-28; the user asked for a light mode). The menu under
    the person's name has *System*, *Light* and *Dark*. It's kept in the browser. *System* stays the default.
61. **One sign-in page, and it's Serendip's** (added 2026-12-28; the user: "better remove 2 signing page approach").
    - Opening the console, signing out, or a session that ended goes straight to the sign-in form.
      Serendip's own page shows only when a sign-in failed, so a failure never loops.
    - The form has Serendip's name, logo and colours, light and dark by the computer's setting, without
      ThunderID's advertising (`signin-mockup.html`; the user's word on it comes before T052).
    - **Not here:** Google and GitHub, people and groups pages, a way into ThunderID's console, and privacy and terms
      links. They're a spec of their own, "People and sign-in", after this one.
62. **An app's variables are one list on a page of their own** (added 2026-12-28, from the user's walk of J5; the
    user accepted `variables-mockup.html`). Plain and secret ones together, each with its value or dots, and where it's
    for: everywhere, or one environment. One *Add variable*, one dialog, saved at once.
63. **A saved secret can be seen, after the person's password again** (added 2026-12-28: the user asked for an eye, as
    Vercel has; Azure's analogue is Key Vault's *Show Secret Value*). Its eye in Variables asks the person to enter
    their password again, unless they did in the last 5 minutes, then shows the value for 30 seconds. Only for
    someone whose role lets them read secret values, which an Owner's alone doesn't, and each look is in Activity first.
    The recovery kit, which holds three secrets' values, takes the password too.
64. **Variables is the only page an app's secrets need** (added 2026-12-28, as Vercel and Netlify do it). A secret typed there is
    just that variable; which saved secret it uses shows only when that has another name. Removing it offers to delete
    its secret when nothing else uses it. A project's Secrets are for what several apps use.
65. **Home warns while Serendip was never backed up** (added 2026-12-28).

## A constitution question to settle

**Rule 3** forbids "imperative side-channels that mutate infrastructure directly
from an API handler", and a terminal is imperative. My reading is that it's
allowed: it changes no resource's desired state, only a container's own
temporary files or the app's data, as the app itself could. Items 18–23 are the
conditions for that. **Approving this spec approves that reading**, and an ADR
will record it. If you disagree, part C comes out and the rest stands.

## Affected resources and capabilities

- **Audit (core):** gains reading, and records of actions that aren't changes
  (a value read, a terminal session).
- **Application Platform:** managed objects protected; terminal sessions.
- **Compute:** Serendip's cluster identity.
- **Environment:** whether terminals are allowed.
- **Authorization:** the terminal permission and its role; activity decided by
  the resource's own read permission.
- **Secrets:** value reads recorded; no change to storage.
- **Installer, upgrade, platform backup and restore:** carry Serendip's cluster
  identity and the protection setting.
- **Console:** every screen's place, layout and text; `ui/DESIGN.md` and the
  console's address scheme. `ui/DESIGN.md`'s rule that only the spinner moves
  changes to item 44's. No API change is needed for part F, and any the
  plan finds goes to the CLI and MCP too (constitution 7).
- **Console, CLI, MCP:** as above. The console's rule against calling the Secret
  value route changes to "only for the eye" (item 63).

## Acceptance criteria

**Activity**
1. After a person, an agent and Serendip each change a Component, its Activity
   page shows the person's and the agent's changes with actor, sponsor,
   interface, decision and changed fields. Serendip's appear only with the
   switch on. API, CLI and MCP give the same entries.
2. A refused change and one sent for approval appear as such, with the reason.
3. Someone with Reader on Project A sees nothing about Project B: no entry, name
   or count. Entries of a Component deleted from A are still readable at A.
4. Every filter works alone and combined, and paging neither repeats nor skips
   an entry while new ones arrive.
5. A search of every activity answer on a store with real history finds no
   Secret value, key, token or password. Reading a Secret's value leaves an
   entry without it.
6. With 1,000,000 entries, the first page of any filter answers in under 500 ms
   at p95 on the L480, and changes made meanwhile aren't held up noticeably.

**Only Serendip writes**
7. Enforcing, with the admin kubeconfig: creating, editing and deleting a
   managed object are each refused with a message naming Serendip. Reading
   works.
8. Still enforcing, the platform's whole life works: create, build, deploy,
   promote, roll back, restart, delete, install and remove a package, change
   the domain, back up and restore.
9. With Serendip stopped, a direct change is still refused, and running apps
   stay up. After the node restarts, everything comes back by itself.
10. An upgraded install starts in report only and behaves as before, except for
    the warning. Turning enforcing on or off is an Owner's at `/`, and audited.
11. The break-glass steps work as written, and so does the way back. Status
    shows the gap while it's open.
12. On the dev cluster, the report names the objects that already carry direct
    changes.
13. Serendip no longer uses the shared admin credential in normal running, and
    renewing its own needs no reinstall.

**Terminal**
14. With terminals allowed in the Environment and the permission held, a person
    runs commands in a chosen instance from the console and from the CLI,
    including over HTTPS through the gateway.
15. Each of these is refused with its reason: the Environment doesn't allow it;
    Reader; Contributor; an agent, directly or for a person who has the
    permission. No MCP tool offers it.
16. A session leaves a record of who, where, start, end and why it ended, and
    none of its content is in the log, the store or Serendip's own logs.
17. Idle, too long, signed out, permission removed, instance gone: each ends the
    session within a minute, with the reason shown. The limits hold.
18. Another website can't open or use a terminal through a signed-in browser.

**Console**
19. Each piece of work in Problem 4 is done in the console by someone with the
    permission, and is unavailable, with the reason, to someone without it.
20. The console reads a Secret value only for item 63's eye, and the server gives
    it none, in a recovery kit either, unless that session's person entered their password in the last 5
    minutes. No value, typed or shown, appears in a URL, stored state or
    "Same request through the API" box. (Until 2026-12-28: it read none.)
21. The check in item 26 fails for an unlisted new operation, and passes on the
    finished spec.

**Console overhaul**
22. Each resource in item 29 has its menu in the same order. Opening an entry
    keeps the menu, and its address can be bookmarked and shared.
23. Starting at Home, each of these takes at most three clicks without leaving
    the Project: a Component's logs, its last deployment, a Project's Secrets, a
    Project's costs, who has access to an Application.
24. Creating an Application, Component, Environment or Secret from inside a
    Project never asks for the Project. The environment chosen stays chosen
    across pages and in a shared link, and no action runs in an environment it
    didn't name.
25. Every address the console had before opens the matching new page.
26. No page shows a passage of 20 words or more in its normal state, except the
    warnings in item 39 and text people or the AI wrote. A check keeps it so.
    Each of today's 70 passages is cut, moved or listed as such a warning.
27. Every feature the console had is still there, checked against a list made
    before the work starts.
28. Each state in item 43 is shown on every page it can happen on. No page has
    more than one main action, or more than three actions outside "More". Every
    page works by keyboard, from 390 px wide, in light and dark, with the
    contrast check passing. On the L480, a click shows a reaction within 0.1 s
    and a page its data within 1 s at p95; no motion is longer than 0.3 s.
29. The five backlog items in 45 are fixed, each with its test: a crafted name
    changes nothing it shouldn't, one page makes each request once, an old open
    tab recovers after an upgrade, 5,000 log lines scroll smoothly, and tables
    don't jump when data arrives.
30. On the cost page, without scrolling on a laptop screen, a person can say what
    this month costs, whether it will pass the budget, and what costs the most.
    Every chart works by keyboard and in light and dark, and has its table. No
    chart library is added.
31. The user walks every "Must" journey in `user-journeys.md` on the real console
    and accepts it, its targets are met, and each of its QA lines has a test or a
    recorded check.

34. **(Part G)** The user's React sample, pasted as a folder link, opens and shows
    its page; two apps of the same name in different Projects get different
    addresses; an app that ran before the upgrade has a new address and still
    answers at its old one; deleting an app removes its address; with a domain, the
    address is HTTPS and its certificate is trusted like the others.
35. **(Part G)** The same sample with its port left empty runs on 80 and opens. An
    app on a wrong port says so within a minute of running and stops saying so when
    the port is put right. An app that works gets one request per rollout.
36. **(Part G)** A new app's pods and namespaces in two environments carry the names of
    the app, the project and the environment; its address, logs and costs are found;
    deleting it leaves nothing. No object of an app from before the upgrade changes.

**Sign-in and theme** (added 2026-12-28)
37. After ThunderID's upgrade the sign-in keys, open sessions and accounts are the same.
38. *Light*, *Dark* and *System* each hold after a reload, with no flash of the other.
39. Opening the console signed out shows the sign-in form at once, in Serendip's look and without ThunderID's
    advertising. A failed sign-in says why and doesn't loop.

**Overall**
32. Idle memory and CPU of the control plane before and after, on the L480: over
    10 MiB or 1% CPU more gets a risk entry. The console's first load stays
    within its 176 KiB budget.
33. Criteria 7–9 and 14 pass on kind and on the L480.

## Decisions for you to confirm

Each is my recommendation; say if you want it otherwise.

1. **The terminal is in**, with the reading of rule 3 above, off by default per
   Environment.
2. **Contributor doesn't get the terminal.** Azure's Contributor does, but
   Serendip already keeps Secret values away from Contributor, and a terminal
   would hand them over.
3. **Session content isn't recorded**, only the session. ECS Exec can record it,
   but the recordings would hold secrets and need their own protection.
4. **Upgraded installs start in report only.** New ones enforce.
5. **The console may write Secret values** (never read them), which changes a
   rule in `ui/CLAUDE.md`.
6. **Old audit entries are kept until spec 039** decides how to remove them.
7. **The overhaul is in this spec and goes first.** It roughly doubles the spec,
   but building Activity, Terminal and Secrets in today's layout would mean
   building them twice.
8. **Five console items move here from 039** (item 45), changing the
   2026-12-24 decision for those five only.
9. **Azure's structure, not its density:** the resource menu, order and command
   bar are taken; the crowded pages, and panels opening on top of panels, aren't.
   The rules in part F were checked against published guidance on 2026-12-26
   (Microsoft's portal docs, Nielsen Norman Group, Cloudscape, Carbon, Fluent,
   GOV.UK, Vercel, Linear); the plan lists the sources. No study was found that
   compares ways of switching the menu, so that one is a judgement, tried in the
   mockup first.
10. **A Project is the root, with an environment switch inside it,** rather than
    apps first (today) or environments first. Environments first would show one
    app as three and hide promotion. The data model doesn't change (ADR 0019).
11. **Plain words in the console** ("app", "running", "version"), with Serendip's
    own words kept in the CLI, API and technical details. The mockup
    uses these words; the full list comes with the plan.
12. **Each app has an address of its own** (part G; approved by the user on
    2026-12-27: "100% i need it"). It's built before Activity, because a web app
    that opens blank is a bad first experience.
