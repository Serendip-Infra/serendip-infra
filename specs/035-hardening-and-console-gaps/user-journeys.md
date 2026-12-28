# Spec 035: who uses the console, and how

Part of spec.md, part F. The mockup is built from these journeys, and the
finished console is checked against them. "Today" was read from the console's
code on 2026-12-26.

## 1. The shape: a Project, then an Environment, then what runs there

An app is described **once** (its image, ports, settings) and runs **many times**
(development, staging, production). A console has to pick which comes first.

| Option | Good | Bad |
|---|---|---|
| **App first** (today): Project → Application → Component → pick an environment on each tab | Matches how things are stored | "What's running in production?" has no page. The environment is picked again on every tab |
| **Environment first:** Project → development → its resources | Matches how people think, and Azure's resource groups | The same app looks like three unrelated ones. Promoting between them is hidden |
| **Project first, with an environment switch (chosen)** | Both questions have a place. The environment is picked once | The switch must always be clear, so nobody acts on the wrong environment |

**The choice:** the Project is the root. An **environment switch** sits at the top
of its menu: *All environments*, or one of them. It stays set while you move
around.

```
┌──────────────────────┬──────────────────────────────────────────────────┐
│ ‹ All projects       │  shop                              [ New app ]    │
│ shop               ▾ │                                                  │
│ [ All environments ▾]│  1 needs attention: api is failing in staging  › │
│                      │                                                  │
│ Overview             │              development   staging    production  │
│ Activity             │  storefront                                      │
│ Access control       │    web       ✓ v14         ✓ v13      ✓ v12      │
│                      │    api       ✓ v31         ✕ v30      ✓ v28      │
│ Applications         │  billing                                         │
│ Secrets              │    worker    ✓ v9          not deployed  –       │
│ Volumes              │                                                  │
│                      │                                                  │
│ Alerts  1            │                                                  │
│ Incidents            │                                                  │
│ Delivery             │                                                  │
│ Costs                │                                                  │
│                      │                                                  │
│ Settings             │                                                  │
└──────────────────────┴──────────────────────────────────────────────────┘
```

- **All environments** shows the board above: every component against every
  environment, in promotion order. One look answers "what runs where, and is it
  well?". A cell opens that component in that environment.
- **One environment** shows only what's in it: what runs, its health, addresses,
  volumes and cost. This is the Environment's page.

**What the switch changes**

| Follows the switch | The same in every environment |
|---|---|
| What runs, logs, metrics, traces, network, volumes, alerts, costs, terminal, activity, access | Applications and components as described, builds, secrets, the promotion order |

A page the switch doesn't change says "Same in every environment" instead of
ignoring it silently.

## 2. Who uses it

One person may be all of these on a laptop install. The console mustn't make
that person feel the others' weight.

| Person | Comes to | Comes how often |
|---|---|---|
| **Developer** (Contributor on a Project) | Ship a change, see why something broke | Many times a day |
| **On call** (Incident Responder, Log Reader) | Find out what's wrong, fast, perhaps on a phone | When paged |
| **Project lead** (Owner of a Project) | Approve, give access, watch cost and delivery | Weekly |
| **Platform owner** (Owner at `/`) | Keep machines, packages, backups and certificates healthy | Weekly, or when warned |
| **Reviewer** (Reader) | Find out who did what | Rarely |
| **AI assistant** | Read, suggest, ask for approval, through MCP | Doesn't use the console; people see its work here |

## 3. Journeys

**Must** ships with this spec. **Should** may move to a later spec if the plan
shows it's too much, with the user's agreement.

### J1. First app running (Must)

> As a developer, I want to get my image or repository running without learning
> Serendip's words first, so I see it work in minutes.

- **Today:** create a Project; on its page, add an Environment; create an
  Application and pick the Project again; create a Component in a long form; open
  its Deploy tab; deploy; find the address. Six steps in four places. An
  Application can also be created with no Project, and then it can't deploy
  anywhere.
- **New:** *New project* (a name; `development` and `production` suggested, both
  can be changed or removed) → *New app* (a name, an image or repository, a port)
  → *Create and deploy* → progress → the address to open. A template is offered in
  the same place.
- **QA:** a wrong image name; a private image; no port; a name already used; the
  tab closed halfway (what was made is there, and says what's left); a person who
  may create but not deploy; no Environment left.

### J2. Ship a change and promote it (Must)

> As a developer, I want to see my new version in development and then move it on,
> so production gets exactly what I tested.

- **New:** the board shows the new version in development → open the cell → check
  it → *Promote to staging* → a confirmation says from, to, version and what
  differs → "Requested", "In progress", then "Running" or what failed.
- **QA:** skipping an environment (refused, with the reason); the target changed
  since the page was opened; promotion into an environment I can't write to; a
  failed rollout (the old version still serving is said plainly); rolling back.

### J3. Something is broken (Must)

> As the person on call, I want to go from the alert to the cause without
> searching, so it's fixed sooner.

- **Today:** the alert → its component → pick a tab → pick the environment → and
  again on the next tab.
- **New:** the message's link → the alert, beside the list → *Open component*,
  already in the right environment → its Overview says what's wrong in one
  sentence, with the last change and who made it → logs → *Roll back*, or a
  terminal where it's allowed.
- **QA:** on a phone; the component has since been deleted; no permission for
  logs; the logs package isn't installed; the alert resolved while being read;
  many alerts at once.

### J4. "Who changed this?" (Must)

> As a reviewer, I want one place that says who did what, so I don't need the
> database.

- **New:** Activity, on the resource, Project or platform → people and AI agents
  first, each easy to tell apart → an entry opens beside the list with what
  changed.
- **QA:** a deleted resource; a person who can read only one environment; a
  refused action; a change made by an agent for a person; a very long history.

### J5. A password the app needs (Must)

> As a developer, I want to store a password and give it to my app without anyone
> seeing it who shouldn't.

- **Today:** the Secret and its value are made with the CLI, then named in the
  Component's form.
- **New:** in the app's settings, *Variables* → *Add variable* → its name and
  value, *Secret* ticked, or a saved one → saved; it can be replaced, and seen after
  your password again (T054).
- **QA:** the person may write the app but not Secrets; the value has several
  lines; the save fails halfway (nothing half-made is used); the same name twice;
  the browser offering to remember the value.

### J6. Decide on a request (Must)

> As a project lead, I want to see what I'd be allowing, so I can answer in
> seconds.

- **New:** Home says "2 wait for you" → the request, beside the list: who asks
  (person or AI agent), what goes with it, in which environment → *Approve* or
  *Reject*.
- **QA:** my own request; already decided by someone else; expired; what it
  removes has grown since it was asked.

### J7. Give someone access (Must)

> As a project lead, I want to let a teammate work in development but not
> production.

- **New:** Project → choose development → Access control → *Give access* → person,
  role → done. The page always names the scope: "in development", or "in the whole
  project".
- **QA:** the wrong scope chosen by accident (the confirmation names it); access
  inherited from above (where to remove it); removing the last Owner; giving
  oneself more.

### J8. Is the platform healthy? (Must)

> As the platform owner, I want one page that says whether anything needs me.

- **New:** Home → "All good", or what needs doing, worst first (a machine, a
  failed backup, an ending certificate) → each opens the page that fixes it.
- **QA:** a new install with nothing on it; Serendip can't reach the cluster (what
  was last known, and when); one machine (says there's no protection from its
  failure).

### J9. What does it cost? (Must)

> As a project lead, I want to see at a glance what we spend, on what, and whether
> we'll pass the budget.

- **Today:** a list of notes on coverage and policy, daily bars, then tables of
  core-hours. The answer is there, but has to be worked out.
- **New:** Project → Costs, following the environment switch → the month's total
  against the budget and forecast → spend building up over the month → the biggest
  costs first, by app, environment or kind → choose one to see only that.
- **QA:** no prices entered (units, and says so); part of the month not measured
  ("at least"); no budget; over budget already; the first day of the month; one
  app costing nearly everything; twenty apps.

### J10. Remove something safely (Must)

> As a developer, I want to delete an old app and be sure what goes with it.

- **New:** *More* → *Delete* → what goes with it, in all environments → type the
  name if anything else, or data, goes too → it runs, or waits for approval.
- **QA:** volumes with data and no backup; another app calls it; approval needed;
  half of it fails.

## 4. Rules that come out of this

1. **The environment is picked once** and kept in the address, so a link shared
   with a colleague opens the same thing.
2. **Every action names its environment** in the button or the confirmation. With
   *All environments* chosen, an action that needs one asks for it, and never
   guesses.
3. **Everything is made inside a Project.** The console no longer offers an
   Application without one. Existing ones are listed under "Not in a project",
   with a way to move them if the API allows it.
4. **A Project with one Application** doesn't make people click through it:
   components are on the Project's board.
5. **People with access to one environment only** find it on Home, and see no
   sign that others exist.
6. **An empty page offers the next step,** and only one the person may take.
7. **Words people know first.** "App", "running", "version"; Serendip's own words
   (Component, Deployment, release) stay in the CLI, API and technical details,
   and are used the same way everywhere in the console. The mockup uses
   these words; the full list is agreed with the plan.

## 5. How we'll know it works

- **Each Must journey is walked on the real console,** by the user, on kind and
  the L480, without help. What makes them stop or go back is written down and
  fixed, or listed with a reason.
- **Each QA line becomes a test,** automated where it can be; the rest are walked
  once and recorded in `verification.md`.
- **Targets:** J1 from sign-in to an open address in under 5 minutes, not counting
  the image's download or build. J3 from the alert's link to the right logs in at
  most 3 clicks. J4 in at most 3 clicks from Home.
