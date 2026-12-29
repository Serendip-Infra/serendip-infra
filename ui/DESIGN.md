# Serendip Console — design system

The contract every screen follows. Direction: **quiet and quick** (spec 035;
the accepted mockup is `specs/035-hardening-and-console-gaps/mockup.html`).
It replaced spec 016's "Combined". The rule sources and how their conflicts
were settled are in `design-rules/README.md`.

**Consistency rule:** screens use only the tokens in
`src/styles/tokens.css` and the components in `src/components/`. Screens
have no CSS, no inline `style`, and no one-off colours or sizes. When a
screen needs something new, it becomes a component here first and is
documented below.

## Character

- **An operator's tool.** People come to get a job done, so familiar
  controls and scanability come before expression (Impeccable "Operate").
- **The essentials first, the rest on request.** A page answers its one
  question at the top. Detail waits in `Expand`, `SidePanel` or `More`.
- **Never hidden:** problems, warnings, costs, what can't be undone, and why
  something is unavailable.
- **Quiet:** one accent colour, tone steps instead of boxes, and one side
  menu that belongs to what's open.
- **"Wow" is speed and calm:** instant response, full keyboard use, a page
  that never jumps while it loads. Never an effect for its own sake.
- **Two signature elements:** IBM Plex type, and the **reconciliation
  path**: where a resource is on its way from saved to serving, drawn as a
  line of stages taken from its real Conditions.

## Density

- **One main action** per page, at most two more beside it, the rest under
  `More`, deleting last (`Actions`).
- A long list is counted and grouped before it's listed: "13 builds", not
  13 IDs.
- **Expand once:** never an `Expand` inside another.
- A dialog asks; a side panel is a quick look; anything someone works in is
  a page.

## Tokens (`src/styles/tokens.css`)

| Group | Tokens | Notes |
|---|---|---|
| Type | `--font-sans` (IBM Plex Sans), `--font-mono` (IBM Plex Mono); `--text-xs` 13 · `--text-sm` 14 · `--text-md` 15 (body) · `--text-lg` 16 (section titles) · `--text-xl` 26 (page title) | Five sizes, no more, and `--text-figure` 46 for a page's one headline number. Fonts are bundled; nothing loads from another origin. |
| Space | `--space-1` 4 … `--space-12` 48 | A 4 px grid. More space above a heading than below it. |
| Radius | `--radius-sm` 8 (controls), `--radius-md` 12 (panels) | Two radii, by hierarchy. |
| Surfaces | `--surface-page`, `--surface-raised`, `--surface-sunken`, `--surface-hover` | Depth comes from a tone step. `--shadow` is only for what floats over the page (a menu, a dialog), `--backdrop` for what's behind a dialog. |
| Text | `--text`, `--text-muted` | Running text is always `--text`. |
| Lines | `--border` (dividers, buttons), `--border-strong` (inputs) | |
| Accent | `--accent`, `--accent-hover`, `--accent-text`, `--focus`, `--selection` | The primary action, links, and focus. |
| Menu | `--menu-bg`, `--menu-hover`, `--menu-active`, `--menu-text`, `--menu-text-strong` | |
| Status | `--ok`, `--ok-mark`, `--progress`, `--warn-text`/`-bg`, `--danger`/`-bg`/`-text`, `--unknown` | Each is always paired with an icon and a word. |
| Motion | `--quick` | 0.18 s. Only to confirm or orient: a panel sliding in, a message appearing. |
| Charts | `--chart-series` | The one data hue (spec 023): the dataviz reference palette's slot 1, `#2a78d6` light and `#3987e5` dark, validated against `--surface-raised` in each theme. Never used for text; status colours are never used for data. |

**Dark theme:** the same names, redefined under
`prefers-color-scheme: dark` and under `[data-theme="dark"]`. The menu
under the person's name chooses System, Light or Dark; `public/theme.js`
applies the choice before the first paint, and `lib/theme.ts` keeps it in
the browser. What draws its own colours (the terminal) listens with
`onColours`.

**Sign-in page:** ThunderID's, in these colours
(`providers/identity/thunderid/design.go`; its test compares them with
`tokens.css`, so change both).

**Contrast:** `node scripts/check-contrast.mjs` checks every
text/surface pair in both themes, at 4.5:1 for text and 3:1 for UI
boundaries and focus, and that the two dark blocks agree. It must pass
before merging any token change.

## Status vocabulary

There are exactly five states, rendered only by `StatusText`, as an icon
plus a word in the state colour:

| Kind | Icon | Used for |
|---|---|---|
| `ok` | check | Condition `True` |
| `progress` | spinning arc | `Progressing`, `Pending`, `WaitingForApplication`, `WaitingForComponent`, `ProviderNotReady` |
| `warn` | triangle | `False` with an unrecognised reason |
| `error` | circled x | `DeployFailed`, `Unsupported`, `InvalidSpec`, `EnsureFailed`, `RouteRejected` |
| `unknown` | circled i | no Condition yet, or `Unknown` |

The reasons come from `core/reconcile/application.go` and
`deployment.go`. A new reason is shown as `warn` with its real text until
it's added here; it's never guessed at. A status longer than a few words
(a reason's own sentence) wraps; a short one stays on one line.

Two other vocabularies map onto the same five (`src/lib/health.ts`):

- **A runtime object's health** (spec 020): `Healthy` is `ok`,
  `Progressing` is `progress`, `Degraded` is `error`, `Unknown` is
  `unknown`, and anything else (`Suspended`) is `warn`, with the
  platform's word shown.
- **An optional package's availability**, from `GET /v1/readiness`:
  `Ready` (`ok`), `Installing` (`progress`), "Not ready" for
  `InstallFailed` or any other reason (`error`), "Not installed"
  (`unknown`), and "Not available yet" for `Unavailable` or a capability
  the server doesn't report (`unknown`). Installed but not ready never
  reads "not available".

**Volumes and backups** (spec 032, `src/lib/volumes.ts`) have their own
words on the same five. Two facts are never merged or worded as each other:
a volume's **protection from node loss** (how many nodes hold its data) and
its **backups**. One machine reads "Its files are lost: they're on one
machine" under "If its machine is lost", never "degraded". A backup made while the app ran reads "Good, but may be
inconsistent" (`warn`), never plain "Good".

**Serendip's own backup** (spec 038, `src/lib/platformbackup.ts`): the
health comes from `GET /v1/availability`'s `platformBackup`, as the server
words it ("Never backed up" is `unknown`, never `ok`). The recovery kit is
"Not made yet", "Nobody has confirmed they saved it", "Saved" or "Out of
date". A backup's stop of sign-in and Secrets is always given in seconds
next to it, and before anyone turns the schedule on: the one measured here,
or that it hasn't been. The kit is shown once, like a vault's key. While
Serendip is paused after a restore, a banner on every page links to the
review; "Start empty" is never preselected there.

## Components (`src/components/`)

| Component | Purpose |
|---|---|
| `Shell` | The side menu (Overview, Projects, Applications, Secrets, Volumes, Incidents, Approvals with how many wait for a decision, Costs, Platform, Packages, Settings), skip link, signed-in person, sign-out, the top bar with the alerts bell (firing counts by severity in words, linking to the Alerts page; spec 024), and the banner slot. |
| `NameForm`, `DeleteSection` | What Settings starts and ends with (spec 035 item 55): renaming in place, and deleting, in a box of its own. Delete is nowhere else for a Project, a group and an app. |
| `Tabs` | Sections of one page as links (`?tab=`), the current one marked `aria-current="page"`, so a tab can be bookmarked and opened in a new tab. A tab with its own `to` is a sibling page instead (the settings pages: Notifications, AI). A resource's Settings tabs come from `lib/menus.ts`, drawn by the frame. With `inside` they look like `Segmented`: a choice within a page that's a tab itself. |
| `PageHeader` | Breadcrumb, title, status, actions, and a meta line ("Updated 12 seconds ago"). |
| `StatusText`, `ReadyStatus` | The status vocabulary above. |
| `Activity` (screen) | Who did what, with one entry in the `SidePanel` or on its page (spec 035 T023). Its words come from `src/lib/activity.ts`: a kind, field or decision it doesn't know is shown as the API gives it, never guessed at. Serendip's own is behind a button that says so. `hooks/useActivity.ts` goes on through short pages. |
| `ReconciliationPath` | The signature element. Stages come from real Conditions only, and each stage's state is spoken to screen readers. |
| `ConditionsTable` | Conditions exactly as the API reports them: type, status, reason, message, since. |
| `KeyValueList` | Configuration facts. |
| `SafeLink` | Links API-supplied URLs only when they are `http(s)`; otherwise plain text. |
| `ApiEquivalent` | The request a screen sends (method, path, JSON body), never headers or credentials. On every form and detail page. A form that sends several shows them all, in order. With a `summary` it shows another request instead, open: what a recommendation's Apply sends, as the server built it (spec 029). |
| `TextField` | Label, hint and error tied to one input with `aria-describedby`. |
| `SelectField` | `TextField` for a fixed set of choices. |
| `TextAreaField` | `TextField` for multi-line text: monospace (a JSON value) by default, or `prose` for what people write (comments, a postmortem). Show that text back in a `.text-block`, which keeps its line breaks; never as HTML. |
| `SecretItemDialog`, `SecretItemActions`, `AddSecretItem` | A secret an app gets, as a variable or a file: one dialog for its name and value, the Secret made behind it and used only once the value is stored, or an existing one chosen. Listed ones have Edit, Replace value and Remove. |
| `AppVariables` (`screens/app/Variables`) | An app's variables, plain and secret, as one list of bordered rows: name, value or dots, where it's for, and a menu. On a phone a row's parts stack, with the menu beside the name. A saved secret is named only when it isn't the variable's own. What's wrong with one is a status of two words and **Fix**; the reason is in the dialog. |
| `SecretPeek` | A saved secret as dots with an eye, for those who may see it. The eye asks for the password again, then shows the value for 30 seconds. `lib/passwordAgain` does the asking, for the recovery kit too. |
| `UnusedSecret` | After a variable is removed: `DeleteConfirm` for its secret, when nothing else uses it. |
| `NewSecret`, `SetValue`, `SecretValueFields` | Making a secret and setting its value (spec 035 T034): one or more keys, each value over as many lines as it has, as dots until its eye is pressed. A replaced value starts with the keys apps ask for, since what's stored can't be read. |
| `SchemaForm` | Fields generated from a platform JSON Schema (spec 020): text, numbers, booleans and enums as fields, nested objects as fieldsets, anything else as JSON. Optional fields say so, and "Not set" leaves the platform's default. The server checks the values again. |
| `ActionConfirm` | A `Dialog` that asks before a change that isn't a delete (deploy, promote, roll back, install): what it does, the exact request, and the failure. With `inline` it's part of the page instead: for a form that's there without being asked for, such as "confirm it's saved" beside a key shown once, which a dialog would cover. `send` replaces how it's sent, for an edit that retries past a status change, or a body that mustn't be shown whole (a backup key's characters). |
| `EnvironmentPipeline` | A Project's Environments in the order releases move through them, each a panel with its state, what runs there and its actions, and where it promotes to in words. |
| `LogView` | Workload log lines as plain text in a scrolling box (`role="log"`), time and instance muted. Only the lines in view are in the page (at most 5,000 are kept), keyed by the line itself. With the newest last it stays at the end until the person scrolls up, and then the line being read stays put. Instances are named by what tells them apart, and not at all when there is one. Lines of several apps always name the app. |
| `Lines` | The list inside `LogView` (spec 035): draws only the rows in view, stays at the end while new ones come, offers "N new" when the person has scrolled up, and goes to one row when told. The app's Logs page puts its own rows in it. |
| `LineBars` | How much an app logged over a time, its errors in `--danger`. Each bar is a button with its numbers as its name, and choosing one shows only that time. A part that wasn't read is marked and never counts as 0. |
| `MetricChart` | One measured series over a time range (spec 023): a 2 px `--chart-series` line with a 10% wash, hairline grid, gaps in the samples left as gaps, the latest sample dotted. Request and limit are neutral reference lines on the same axis (the request dashed), named at the plot's right end. A line above states the latest, highest, request and limit. A crosshair tooltip follows the pointer, and the arrow keys, Home and End when it has focus; every sample is also in "Show as a table". No samples is said in words, never drawn. Never two y-axes: CPU and memory are two charts. |
| `TopologyDiagram` | An Application's declared calls drawn as boxes and arrows, callers left of callees. It's a picture (`role="img"`) of a table on the same page, which carries the facts for screen readers. Declared, never presented as observed traffic, except under spec 025's overlay, which is off until turned on: an observed call is labelled with its rate and failed share ("5.4/s, 9.9% failed") and stroked in a status colour (ok, warn above 0%, error at 5% or more), as an edge's health is a status, not data; an observed call nobody declared is dashed. The live traffic table beside it carries the same numbers. |
| `ChartTable` | "Show as table": the numbers behind a chart. Every chart in `components/charts/` has one. |
| `SpendChart` | A month's spend (spec 035): building up as a 2 px line with a wash towards the budget (a dashed neutral line) and a dotted line to what's expected, or each day's own bar. The axis covers the whole month. Pointing or the arrow keys read a day. A day with nothing recorded is said so, never drawn as 0, and a budget far above the spend is left to the figures, so it can't press the line flat. |
| `PartBars` | What a total is made of: one row each, the largest first, on one scale, its amount always written. Choosing one shows only that and the others fade. More than nine are cut at eight, with "Show all". |
| `EventChart` | What happened over a period (spec 035): a bar for each week's count, or a dot for each thing and how long it took. Nothing is averaged: a dot is one deploy. Times use an axis that steps 1 min, 10 min, 1 h, 1 day, so one slow deploy can't flatten the rest; bars always count from 0. |
| `Spark` | Weeks as small bars in a table's row, no axis: the number is written beside it. |
| `BudgetMeter` | A month's spend as one bar on a sunken track, against the budget amount as a solid neutral reference line and the forecast as a dashed one, each named at its line (spec 030). The same facts are written beneath it, "at least" when the data is partial. |
| Trace waterfall | A trace's spans as table rows (spec 025): name indented by depth (classes `waterfall-depth-N`, never inline style), component, duration, and an SVG bar placed by start time in `--chart-series`, a failed span's in `--danger` with an "Error" status word. Choosing a span lists its attributes. |
| Terminal (screen) | A shell in an app's instance (spec 035 T033): what to know first, as `.notes`, then the screen (`.shell-box`), which fills the page. Its state is a `StatusText` in words above it, and its end stays there with "Open again". Ctrl+C copies when something is selected and Ctrl+V pastes, as everywhere else. The shell takes Tab, so Ctrl+Shift+Enter moves the focus out, and the page says so. Colours come from the tokens, a program's own are kept readable (4.5:1). |
| `AvailabilityGate` | A feature that needs an optional package: the feature once ready, otherwise the section greyed out (sunken surface, muted text) with the package's state, why, and the package's name. Nothing is mocked in its place. |
| `DeleteConfirm` | A `Dialog` that asks before a delete (spec 019): what goes with it, counted by kind and named, with every ID one click away; a note when secrets' values or files are erased, the volumes that were never backed up by name, what calls or uses it; and the DELETE request. When other things or data go too, the name must be typed. The server records the delete as an Approval; the screen then opens it. `words` replaces "Delete" where a person would say something else (removing someone, taking them out of a group), `goes` lists what goes too and isn't in the ownership graph, and `mustTypeWord` always asks for that word. |
| `LinkBox` (`screens/people/parts`) | A password link, shown once with its Copy button and when it ends. It's in component state only, and gone when the box closes. |
| `RolesTable`, `GiveRole` (`screens/people/parts`) | Someone's or a group's roles: which, where, and whether it's their own or through a group; and giving one. |
| `.input--find` | The search box over a list, no wider than what's typed in it. |
| `.pick-list` | Choosing several out of many in a dialog: checkboxes in a box that scrolls. |
| `Dialog` | The browser's own modal dialog: focus stays inside, Escape closes it, and focus returns to what opened it. |
| `Actions`, `More` | A page's action bar and its drop-down, three dots, for what's done to the thing on the page. What's set up once is in Settings. Arrow keys, Home, End and Escape work; an action that can't be used stays listed with its reason; deleting is last and red. |
| `OrderList` | The order versions move through the environments (spec 035): a list of stops, each dragged by the handle at its end or moved with the arrow keys on it. A stop takes versions from the one above, and its "from" field follows while it's dragged. One environment may lead to several by choosing the same "from". Escape puts it back, and nothing is sent before "Save order". |
| `PromoteTo` | One Promote button, however many environments come next: with several, it's a menu of them. |
| `WithPanel`, `SidePanel` | A quick look at one row beside its list, with previous, next, its full page and close (Escape). On a small screen it takes the list's place. The item is in the address (`?item=`). |
| `Expand` | Detail that isn't needed at first, opened in place. |
| `.notes` | What to know before doing something: a few short sentences, one a line. |
| `.chips` | A short list being put together in a form (a new Project's environments): each a pill with its own remove button, named for what it removes ("Remove development"). |
| `Segmented` | How the same thing is shown (Total, Per day), switched in place. Another page's worth of content is a menu entry, not this. |
| `Initials` | Beside a name: a person round, an AI agent or Serendip square. Decoration only: the name is always written. |
| `say`, `Toast` | "Saved", once, for four seconds. Never a problem: that stays on the page. |
| `BlastRadius` | What an action removes: kind, name and ID, the target first. Used before a delete and on an approval. |
| `Guarded` | An action the caller may take, or the same action disabled with the reason beneath (spec 017). Disabled while the caller's permissions are still loading, never offered on a guess. |
| `Banner`, `Notice` | Page-wide and inline notices (warn or danger). |
| `EnvironmentName` | An environment's name. One marked as production is a solid label, so use it wherever a name is a heading, a column or a row. |
| `EmptyState`, `LoadingState`, `ErrorState` | Every screen's non-happy states. `LoadingState` is still, empty rows that keep the page's place, and says what loads to screen readers. `ErrorState` shows the request ID. |
| `Icon` | One set of stroke icons (Lucide, and the menus' own on the same grid), inline SVG, `aria-hidden`. |
| `SetupFrame` | The setup wizard's page (spec 033): no menu, since nobody is signed in yet, the steps numbered in one line (a phone names only the current one), a done one leading back to it, and a title, which gets the focus on each new step. Used only by the wizard (`/setup`, loaded on demand); Finish setting up is an ordinary page in the `Shell`. |
| `Choice` | One option as a card: a radio button or a checkbox, its name, a line or two under it. Only for a real choice: one possible answer is a line of text, and what can't be chosen here is listed in an `Expand` with its reason, not greyed out among the rest. |

### Lists that are gone through

Alerts, incidents, approvals, builds and activity: things looked at one after
another. `ItemTable` is the list (at most four columns; what qualifies a row
goes in its muted second line), `WithPanel` and `SidePanel` show the chosen one.

- The item is in the address (`?item=`), set with `openItem`. Filters are too,
  set with `narrow`.
- The panel reads its item by itself: it stays, and stays right, when the item
  leaves the list.
- What the panel shows and what the item's own page shows is one component.
- A small change that can be undone shows at once ("You're on it"), and is
  taken back with the reason if it's refused. A deploy, a delete or a decision
  waits for the server.
- A list that's cut says so, with the number it stops at.

### Settings and the platform's pages

- Settings are tabs over their own addresses (`SettingsTabs`), the last being
  Platform: the services with a broken one first, which is where Home's "isn't
  ready" leads.
- **Protection** (T029) says what the cluster does now, never what was asked for: "Refused"
  is the only `ok`. The report beside it says what the record can't show, also when it's empty.
- A form that isn't the page's own work opens in a `DialogForm`: fields, what
  went wrong, the request, Cancel, one action.
- A package goes by what it does ("Logs and metrics history"); its own name is
  under "About". A capability without a name in `packageNames` goes by its key.
- A machine: "Take no new apps" (cordon), "Move apps off" (drain) and "Remove
  machine" are under More; the request shown has the API's own words. Healthy
  machines on TLS say nothing about it; plain HTTP is said.
- What must be done before something works comes first on its page (the
  recovery kit, until it's saved), and moves down once it's done.

### Who has access, and where

- The page's first line says where its roles apply ("the whole project shop",
  "development", "secret db-password"), and the sentence above the button says
  who gets what, where, before it's given. No role is chosen for the person.
- A role from higher up links to where it was given: it's changed there.
- An identifier is shown only when a name doesn't tell two people apart.
- **People and groups** (spec 040): the list says who and how they are, never
  roles; those are on the person's page. What the caller may not do to someone
  is said once, on the page, with the reason the server gives (`needsOwner`,
  `needsRoles`). A person's own page sends them to Your account.
- When people are managed at another identity provider, the pages say so and
  link there. They still list who has signed in, and still block.
- What can't be read is said ("Your roles don't show who has which role"),
  never shown as none.

### A page about one number

Costs, and what follows it (delivery, usage): the answer, then a picture of it,
then what it's made of.

- The number is `.figure`, one per page. What changes its meaning stands beside
  it ("At least"), never in a footnote. No prices means units, never 0.
- What it's held against (budget, expected) is `.facts` in the same row, and the
  verdict a `StatusText` in words.
- Choosing a part, a split or a period is in the address, and everything on the
  page follows it.
- How it's worked out, and the numbers as a table, are one step away.

When several figures weigh the same (delivery), they're `.measures`: four at
most, each a button, and the pressed one is the chart below. A figure with too
little behind it says so ("None yet", "2 deploys"), never 0% or an average.

## Writing

- Sentence case everywhere, including buttons ("Create project").
- An action keeps its name through the flow: the "Create project"
  button leads to the "Project created" state.
- Errors say what happened and what to do, in the interface's voice. No
  apologies, no vagueness.
- No eyebrow labels above headings, no uppercase section labels, no "·"
  separators in meta lines, no "→" on buttons.
- **An app** is what runs (a Component), **an application** the group it is in.
  Technical details, the API and the CLI keep Component.
- Use the product's own words: Application, Condition. Don't
  replace them with Kubernetes terms, and don't invent marketing words.

## Making something

- A form asks only what it can't know. What's optional waits in one
  "Advanced", which opens by itself when a field in it needs attention.
- It never asks for what the address already says, such as the Project.
- What it will do is said before the button (which environment an app starts
  in), and the button says it too ("Create and deploy").
- When a later step fails, what was made is kept and named, and the button
  carries on from there. Never a second copy.
- A new app's page shows the steps to its first address (`firstRunStages`),
  from real Conditions, until it runs.

## Rules that are checked

- **No raw HTML from data.** `grep -r "dangerouslySetInnerHTML\|innerHTML" src`
  must be empty.
- **No fabricated content:** no fake metrics, charts, activity or
  placeholder statistics. A feature that isn't built is labelled "not
  available yet".
- **Every delete goes through an approval** (constitution 5, spec 019).
  A delete is offered only through `DeleteConfirm`: it shows what will be
  removed and the request, and the server records the delete as an
  Approval, which the console then opens. Removing a role assignment on
  the Access control page keeps its own confirmation (spec 017); the
  server records an Approval for it too. As in Azure, an inherited
  assignment is removed where it was made.
- **Approving and rejecting** are offered only to someone who may decide:
  never the requester, and only when their roles allow the delete
  themselves. Otherwise they're shown disabled with the reason.
- **Permission-aware controls** (spec 017): an action the caller can't
  take is hidden when it creates something, and disabled with a reason
  (`Guarded`) when it changes something that's on screen. The decision
  comes from `GET /v1/authorization/permissions`; the server still
  decides every request.
- **Short texts** (spec 035): `scripts/check-copy.mjs` fails on any text of
  20 words or more that isn't folded away. Cut it, or split what's really a
  list. `copy-exceptions.json` is for a warning about data or security that
  can't be shorter, with its reason; it's empty.
- **Monospace for real data only:** image references, IDs, condition
  reasons, API text.
- **Motion:** the progress spinner, and `--quick` for a panel or a message
  appearing. None under `prefers-reduced-motion`.
- **Keyboard:** every action is reachable and visibly focused
  (`:focus-visible`), and a skip link leads to `#main`.
- **Filters** (spec 023) sit in one row above what they scope (`form-row`): Environment, then time range presets.
- **Layout:** works from 390 px wide. The menu becomes a top bar under
  720 px, controls are at least 44 px high there, and wide tables scroll
  inside their own box.
