# Tasks: Spec 027, Templates and a scaffolder

Status: Approved, 2026-11-28 (with `plan.md`).

[P] = can run in parallel with the task before it. [A] = subagent-eligible.
Every commit touching `core/` or `providers/` gets a `contract-guardian`
review first. Each task commit says `Closes #N` for its issue.

## T001: Spec wording, the ADR, and the provider check

- **Do:**
  - Reword `spec.md` scope item 5 and criterion 8 (built-ins readable by
    anyone signed in, plan decision 5), and item 8 and criterion 9 (one
    request, one record set by request ID, decision 9).
  - Write ADR 0025, "Templates": the two kinds, parameters as JSON
    Schema, substitution only, one transaction, and provenance as a
    field, with Template Specs as the Azure analogue and the rejected
    options.
  - Add a provider unit test showing a ComponentSpec field the provider
    doesn't map leaves the Workload unchanged.
- **Files:** `specs/027-templates-and-scaffolder/spec.md`,
  `docs/decisions/0025-templates.md`,
  `providers/application/openchoreo/*_test.go`.
- **Verify:** `go test ./providers/application/openchoreo/...` passes
  with the new test; the ADR and the spec changes are read back.

**Done as** (2026-11-28): `spec.md` scope items 5 and 8 and criteria 8
and 9 reworded (built-ins readable by anyone signed in; one request ID
ties the creation's audit rows). ADR 0025, "Templates". The provider
test is `unmapped_test.go`, table-driven: a change to a field the
provider doesn't put on the Workload (today `secretEnv`) leaves the
Workload's generation, the writes and the releases (compared whole)
unchanged. `secretEnv` is a stand-in, since `EnsureComponent` never
reads it; T002 adds the `createdFrom` rows (Component and Application)
once the field exists. The plan's risks are registered as RP-104 to
RP-108, because the ADR cites them. contract-guardian: PASS.

## T002: The kinds and their validation (core)

- **Do:**
  - Add `KindTemplate` and `KindTemplateVersion`, with their specs and
    statuses.
  - Add `TemplateOrigin` and `CreatedFrom` on `ApplicationSpec` and
    `ComponentSpec`.
  - Add `ValidateTemplateVersion` for decision 2's checks (parameters:
    the schema subset, defaults, limits) and decision 3's (body:
    unknown or unused `$param`, duplicate names, local dependencies,
    cycles, 20 Components).
  - Add the version's unique key (template ID and label).
- **Files:** `core/resource/template.go`, `core/resource/template_test.go`,
  `core/resource/app.go`.
- **Verify:** `go test ./core/...` with table-driven cases for each
  criterion 13 failure, each naming its field; `bash
  .claude/scripts/check-imports.sh`.

**Done as** (2026-11-28): `core/resource/template.go`, with
`TemplateSpec`, `TemplateVersionSpec` (parameters as raw JSON Schema,
body Components as raw JSON until rendered), `TemplateOrigin`,
`FieldErrors` (every problem, each naming its field, an
`ErrValidation`), `TemplateParams`, `ParamPlaceholder`, `StringParams`,
`ValidateTemplate` and `ValidateTemplateVersion`. The store's unique key
sees only the spec, so a version's spec carries `template` and
`version` (set by the server from the owner and the name, checked to
agree), and `TemplateVersionKey` is `<template>/<label>`. Duplicate
JSON keys are refused (`encoding/json` would keep the last silently),
which is criterion 13's "duplicate parameter". A Secret-reference
parameter has no default. `createdFrom` is on `ApplicationSpec` and
`ComponentSpec`, and `unmapped_test.go` has its Component and
Application rows. `go test ./core/... ./api/... ./providers/...` and
`check-imports.sh` pass. contract-guardian: PASS. Its findings fixed
here: a refused parameter or a duplicated Component name no longer
causes knock-on errors, and the non-list `required` and non-object
`properties` cases are tested. Number parameters also take `enum` (plan
decision 2 updated). Refusing a client-set `createdFrom` is T006's, and
rendering at publish is T003's.

## T003: Rendering and the built-ins (core) [P]

- **Do:**
  - Add `core/template` with `Render(version, params) (Rendered, []FieldError)`:
    - check the parameters against the schema (every error, with
      defaults applied);
    - whole-value and in-string substitution on the decoded tree;
    - drop omitted optional parameters;
    - decode into `ComponentSpec` with unknown fields refused.
  - Add publish-time rendering with every default (decision 3).
  - Add the three built-ins (decision 11) with fixed UUIDs.
- **Files:** `core/template/render.go`, `core/template/builtin.go`, tests.
- **Verify:** `go test ./core/template/...`, including the hostile values
  (criterion 6): `${x}`, `{"$param":…}` as text, YAML, a JSON object as
  a string, and a newline in an image. Each built-in renders and passes
  `ValidateTemplateVersion`.

**Done as** (2026-11-28): `core/template`. `Render` round-trips the
parameters through JSON, applies the defaults, checks them against the
version's schema (every problem, as `parameters.<name>`), substitutes on
the decoded tree (whole-value and `${}`; the template's own text is the
only text scanned, so a value is copied and never read again), decodes
each Component with unknown fields refused (a `createdFrom` in a body is
refused by name), runs the pure validators, and checks that each
dependency names a port of its target. Components come back in
dependency order with their local names, plus the parameters used.
`ValidatePublish` runs `ValidateTemplateVersion`, then renders twice
(optional parameters left out, then filled with stand-ins); a refusal
names the parameters that were stood in for. Parameters may give
`examples` (the first is the stand-in; each must fit its schema), so
plan decision 3 is updated. The port checks moved from
`core/reconcile` to `resource.ValidateComponentPorts`, and a new
`resource.ValidateComponentImage` (letters, digits and `._/:@-`, at most
512, later with `+[]`) refuses a newline or a space in an image. The reconciler uses both,
so a hand-made Component with such an image is now `InvalidSpec` rather
than a platform failure. The API applying them on create is T005/T006.
The built-ins (`web-server`, `service-from-source`, `web-and-api`, each
version `1.0`) have fixed IDs `0190d1c0-0027-7000-8000-0000000000NN`
(templates 01 to 03, versions 101 to 103), and `BuiltIns` returns fresh
copies. Each passes `ValidatePublish` and renders with only its required
parameters. The hostile-value tests cover `${x}`, `$${`, a `$param`
object as text, YAML, JSON objects as strings, a quote breakout and
newlines: all land literally in the field they fill, and as an image
they're refused naming `components[web]`. contract-guardian: PASS. Its
findings fixed here: the image set also takes `+` and a bracketed IPv6
registry host (`resource/app_test.go`); a required parameter whose
stand-in breaks its own schema (say `maxLength: 3`, no example) is
refused at publish asking for `examples`; and a placeholder error stops
that Component's other checks, so one mistake gives one error. By
design: the ports' `InvalidSpec` message now has the same
`resource: validation failed:` prefix as the source errors. The API not
yet checking images at write is RP-109 (T005/T006).

## T004: One transaction across kinds (store)

- **Do:**
  - Extract `createTx` from `sqlite.Store.Create`.
  - Add `Atomically` and `CreateIn`, with events published after commit
    in order (decision 8).
  - Add the `store.Atomic` and `store.TxCreator` interfaces.
  - Add a benchmark of 20 Components plus 20 Deployments in one
    transaction (RP-108).
- **Files:** `core/store/store.go`, `core/store/sqlite/store.go`,
  `core/store/sqlite/tx.go`, `core/store/sqlite/tx_test.go`.
- **Verify:** `go test ./core/store/...`:
  - a batch with a failing third create leaves no row, edge, audit
    record or event;
  - a duplicate unique key rolls back all of it;
  - a committed batch publishes one event per resource after commit;
  - existing `Create` tests unchanged.

  Record the benchmark's time.

## T005: Reusable admission (api)

- **Do:**
  - Extract `checkDependencies`, `coherent`, the secret-variable checks
    and the source check so they take a `workloadView` (decision 7).
  - The handlers pass their stores; add an overlay type that answers
    from a pending batch first.
  - Guard `createdFrom` (refused on client create, kept or refused on
    update, decision 9) in the Application and Component handlers.
- **Files:** `api/topology_handler.go`, `api/deployment_handler.go`,
  `api/secretenv_check.go`, `api/build_handler.go` (source check),
  `api/workload_view.go`, tests.
- **Verify:** `go test ./api/...` passes with **no existing test
  changed**. Add overlay unit tests (a dependency on a pending
  Component, ancestry of a pending Application) and `createdFrom` guard
  tests.

**Done as** (2026-11-28): `api/workload_view.go`. `workloadView` has the
Component and Application getters, the Deployment list, existence,
ancestry, and `scope`: where a permission at a resource is decided. The
handlers share one `storedView` (wired in `server.go`); `pendingView`
answers from a batch first. A pending resource's `scope` is its nearest
stored owner, following its first owner ref, because the engine resolves
a scope through the graph and a resource not stored has no ancestors
there (it would otherwise be decided at `/` only). That is exactly what
it inherits once stored, and no assignment can name it yet, so no rule
changes. `ComponentHandler.admit` (image, dependencies, source, secret
variables) and `DeploymentHandler.admit`/`coherent`/`checkConfig` take a
view; `secretEnvChecker` and `sourceChecker` read existence and ancestry
from it, and `projectOf` is a function of the view. `createdFrom`: a
client's create is 400 on Components and Applications, and an update
keeps the stored one when it's left out or repeated, and is 400 when it
sets or changes one (compared as JSON). Applications get it through a
new `ResourceHandler.WithServerFields` hook. The image is now checked at
write (RP-109 closed). Tests: `workload_view_internal_test.go` (a
dependency on a pending Component decided at the Project, refused
without a role there and through the stores; a pending Component's
ancestry and Secret reachability; a pending Deployment against the
one-per-Environment rule) and `createdfrom_test.go` (the guards on both
kinds, and bad images on create and update). Every existing test passes
unchanged.

## T006: Template and version routes (api)

- **Do:**
  - Add `/v1/templates` (generic, with Ready status on write), the
    built-ins merged into list and get, and 400 on changing a built-in.
  - Add the versions routes as a `nestedPaths` kind: publish validated
    by T002 and T003, no update, and delete with an Approval.
  - Add every rule to `routeTable()`, and the two action namespaces.
- **Files:** `api/template_handler.go`, `api/authz.go`, `api/server.go`,
  tests.
- **Verify:** `go test ./api/...`:
  - the route-table and `deleteactions_test` pass;
  - a Project template is invisible to a principal with no role there;
  - a `/` template needs write at `/`;
  - built-ins: list and get for a role-less signed-in principal, 400 on
    change;
  - a version can't be changed, and a newer one is "latest";
  - deleting a Template cascades with one Approval.

**Done as** (2026-11-28): `api/template_handler.go`. Templates use the
generic handler (server status, `Ready=True` on write, a built-in's ID
refused, a client's ID dropped on create, `ValidateTemplate`, which
now requires a name), with list, get
and delete of its own: the list puts the built-ins first (left out under
an owner or label filter), and a built-in answers get, and 400 to PUT,
DELETE or a publish. Versions (`nestedPaths`, `serendip/templates/versions/*`)
are listed oldest first with the newest marked `latest` (`LatestVersion`
for T007), read by label, published through `ValidatePublish` with the
owner, template, version, ID and status set by the server (409 on a
label taken), and deleted by label. Their DELETE uses a new
`targetTemplateVersion`, so the Approval names the version itself, and
`approvableNested` lets an approval request name one. A rule's
`builtInPublic` lets anyone signed in read a built-in and its versions.
By design: a version `PUT` answers 404 (no route), as every unserved
method does through the catch-all, not 405 (plan decision 1 corrected).
Pulled forward from T008, because the parity tests need them: the
`templates` kind and the four `template_versions_*` operations in the
catalogue, and their rows in `docs/cli-and-mcp.md`. T008 keeps preview
and create, the help text, and the CLI, MCP and live checks.
`approvals_routes_test` learned the new target. Tests:
`template_handler_test.go` (scope, built-ins, publish once and latest,
the cascade under one Approval). `authorization.md` has a Templates section. contract-guardian: PASS.
Its findings: a client-chosen Template ID is now dropped (fixed here); a
version published while its Template is deleted can be orphaned
(RP-110, accepted, as for every kind's owner); and the version delete's
second lookup is safe, because the store refuses an Approval whose
target isn't the deleted ID (`sqlite/approval.go`).

## T007: Preview and create (api)

- **Do:**
  - Add `POST /v1/templates/{id}/preview` and `/create` (decision 4):
    - authorize the template, then check the parameters (every error);
    - render, assign IDs, and admit through the overlay (T005);
    - check required packages;
    - write in one transaction (T004), setting `createdFrom`.
  - Add the problem `errors` extension.
- **Files:** `api/template_create.go`, `api/problem.go`, tests.
- **Verify:** `go test ./api/...` with:
  - criterion 3: an auth failure on the last Component, and an injected
    store failure, each leaving nothing;
  - criterion 4: preview equals create, minus IDs, and returns all
    errors at once;
  - criterion 7: the three 403s audited, then success with roles;
  - criterion 9: `createdFrom` and the audit rows share the request ID,
    with no Secret value;
  - a missing builds package gives 409;
  - adding to an existing Application.

**Done as** (2026-11-28): `api/template_create.go`. Preview and create
share one path, under the rule `serendip/templates/versions/read` at the
template (`builtInPublic`). The path:
- decodes the body strictly;
- picks the version (the latest when none is named; 404 for none);
- collects the request's own problems and `template.Render`'s into one
  400 with the problem's new `errors` list (`writeFieldErrors`, which
  `writeStoreErr` now uses for any `FieldErrors`);
- admits through a `pendingView`. A new Application needs
  `serendip/applications/write` at the Project, and an existing one
  `serendip/components/write` at it. Each Component needs
  `serendip/components/write` at its Application, then
  `ComponentHandler.admit`. Each Deployment needs
  `serendip/deployments/write` at the Environment, then
  `DeploymentHandler.admit`. Every permission is decided before what it
  names is looked up;
- writes a create through `store.Atomic`, each resource with its own
  context, so its audit row names its own decisions.

A body's `requires` gives a 409 naming the package, checked after the
first write decision (readiness is shown by `GET /v1/packages` only at
`/`). `createdFrom` is set on everything made, with the parameters on
the new Application, or on each Component when they join an existing
one. Preview shows the IDs it would assign as `new:<Kind>/<name>`. A
create's 403 is audited (kind `Template`), and a preview's isn't.

Also in this task:
- **`template.Render`** now refuses a parameter the version doesn't
  declare (a misspelt name), once, even when the schema allows extra
  properties.
- **Pulled forward from T008:** `template_preview` and
  `template_create_from` in the catalogue (the parity test needs them;
  the plan's names), and their `docs/cli-and-mcp.md` rows.

Tests in `template_create_test.go`:
- criterion 2 and 4: preview equals create minus IDs and write times,
  with the depends-on edge stored;
- criterion 4: every problem at once, the same list from both verbs;
- criterion 3: a refusal on the last Component, and a trigger failing
  the last insert, each leave no row, audit or edge;
- criterion 7: three audited 403s, each naming its scope, then success;
- criterion 9: five rows share the request ID, the parameters in the
  Application's row;
- the builds package: 409, a 403 for a caller with no role, an unknown
  package, then success once it's ready;
- adding to an existing Application, and editing the result keeps
  `createdFrom`;
- a table of the request's other refusals.

Reviews:
- **go-reviewer:** fixed:
  - the lock now covers only a create's admission and write, not the
    audit or the response;
  - a preview doesn't take the lock;
  - a cancelled request stops after the lock;
  - a failed refusal audit is logged, as `auditRefusal` does;
  - a missing dependency ID is an error;
  - the tests, which were too loose.

  By design: names aren't unique per owner in the store, by hand or
  from a template, so there's no collision to preview.
- **contract-guardian:** PASS. Its findings:
  - plain parameter values in `createdFrom` are RP-111, accepted (the
    same exposure as a hand-typed `env`);
  - the package check moved after the first write decision (fixed);
  - refusals are audited against the Template, by design: the text names
    the action and scope;
  - a dependency inside the batch still needs Component read, failing
    closed, by design;
  - the singular operation names are the plan's (decision 12).

## T008: CLI and MCP [P]

- **Do:** add the catalogue operations (decision 12) and their help text.
- **Files:** `api/catalog/operations.go`, `cmd/serendip/*_test.go`,
  `mcp/server_test.go`.
- **Verify:** `go test ./api/... ./cmd/serendip/... ./mcp/...`, with
  `catalog_parity_test` covering each new route.
  `serendip templates list` and `serendip templates create-from <id>
  --project … --applicationName … --parameters @params.json` run against
  a local `serendipd`. (Corrected: the path is `templates create-from`,
  and a field-bodied operation takes each field as a flag, as
  `approvals request` does, so there's no `--file`.)

**Done as** (2026-11-28): the operations were already in the catalogue
(T006, T007), and the help text is generated from them. This task:
- the `parameters` description says a number or true/false must be
  JSON (the CLI's `name=value` pairs give only text);
- the CLI prints a problem's `errors` list one per line (`printFailure`);
  MCP already shows them all, in the problem's detail;
- the server takes an empty preview or create body
  (`decodeOptionalBody`) and answers with the request's field problems.
  The CLI and MCP send no body when no field is given, which was a
  "malformed body" 400 before.

Tests: `cmd/serendip/templates_test.go` (the requests each command sends,
the built-ins listed, preview writes nothing, every problem one per line,
create-from sets `createdFrom`, the help); `mcp/server_test.go` (the
template tools listed, a create's fields as the body, every problem in a
refusal); `template_create_test.go` (no body, both verbs).

Live, against a local `serendipd` (SQLite, an API key):
`templates list` showed the three built-ins; a preview with a misspelt
and a mistyped parameter printed both and exited 1; `templates
create-from` made Application `site` and Component `web` (nginx:1.27,
8080), each with `createdFrom`.

## T009: Console

- **Do:** build decision 12's console screens:
  - the gallery, the template page with its versions, and the
    create-from-template form (`SchemaForm` plus a Secret picker);
  - the preview list and its error display;
  - provenance on the Application page;
  - the empty-state link from Applications.
- **Files:** `ui/src/screens/Templates.tsx`, `ui/src/lib/template.ts`,
  `ui/src/api/types.ts`, `ui/src/api/client.ts`,
  `ui/src/screens/Applications.tsx`, `ui/src/lib/router.tsx`, tests.
- **Verify:** `npm test` and `npm run build` in `ui/`. Then, against a
  local `serendipd`, create from each built-in through the browser;
  preview shows errors per field.

**Done as** (2026-11-28): the screens live under Applications at
`/applications/templates` (the gallery), `/applications/templates/{id}`
(its versions, parameters, and what each makes) and `.../create`. The
routes went into `App.tsx`, where the console's routes are, not
`lib/router.tsx`. The Applications header links to the gallery too, not
only the empty state.

- `ApiError` keeps a problem's `errors` (`fieldErrors`), and
  `lib/template.ts`'s `sortErrors` puts each beside its parameter or
  request field. A rendered Component's errors are listed under the form
  (RP-112). Two errors on one field are joined with "; ".
- The parameter fields start at their defaults, so what's sent is what's
  shown. Secret parameters get a picker.
- The "needs the builds package" notice shows only while the build
  capability isn't ready (`useOptional`, as the source form does). The
  server's 409 and 403 are shown as they come, not as `FormFailure`'s
  "someone changed this".
- Tests: `ui/src/screens/templates.test.tsx` (8). The whole suite and
  the build pass (131.5 KiB gz JS).

Live, against `serendipd` on :8088 with `serendip-t018` (headless Chrome,
signed in as `admin` on ThunderID; script and screenshots in
`~/.serendip-t018/t027/`): all three built-ins previewed and created
into Project `t014-builds`.
- `web-server` deployed to `t014-dev` (`Deployed`).
- A bad prefix showed beside Name prefix. A bad image or repository
  showed as `components[web]: image: …` or
  `components[service]: source.repository: …`.
- Each Application page showed "Created from <template> 1.0 by admin on
  Nov 28, 2026". The API showed `createdFrom` with the parameters, and
  `web`'s `API_URL` dependency on `api`.

## T010: Acceptance tests (api) [A]

- **Do:** add `spec027_acceptance_test.go` for criteria 3–11 and 13 end
  to end through the HTTP server with SQLite.
- **Files:** `api/spec027_acceptance_test.go`.
- **Verify:** `go test ./api/ -run Spec027` passes; `go vet ./...`.

**Done as** (2026-11-28): one test per criterion (`TestSpec027Criterion3`
to `…13`), over `world026` (spec 026's deploy world with Secrets). They
run each criterion as a user meets it, beside the per-handler unit tests:
- 3: a bad image on the second Component, a missing Application write,
  and a failed insert of the second Component each leave no resource,
  mutation audit row or event; the same request then succeeds.
- 4: a Project's own two-Component template; preview equals create, and
  five problems are named at once by both.
- 5: a version has no PUT or PATCH, its label can't be republished and
  its body doesn't change; with 2.0 published, no version gets 2.0 and
  `1.0` still renders 1.0.
- 6: seven hostile values land literally in `env`, stored as answered;
  three hostile images are refused and make nothing.
- 7: a Contributor in another Project reads the built-in but gets 403 on
  preview (not audited) and create (audited) here, and succeeds with a
  role here.
- 8: a Project's template is invisible to nobody and to the neighbour
  (list, get, version, preview); a `/` template needs write at `/`;
  built-ins are read by anyone and refuse PUT, DELETE and publish.
- 9: provenance in the API; three audit rows, all with the request's ID,
  the parameters on the Application's; three created events; a written
  Secret value is in none of the answer, the audit log, the events or
  the standard log.
- 10: a cascade delete leaves an Approval whose blast radius is only the
  Template and its versions; the Application is byte for byte the same.
- 11: edit, deploy, promote to staging and delete, through the ordinary
  routes, each delete with its Approval.
- 13: nine malformed versions, each 400 or 422 naming its field; none
  published, and the label then publishes.

`authzWorld` keeps its event bus (`w.bus`) for criterion 3 and 9.
`go test ./api/` and `go vet ./...` pass.

## T011: Live check on kind

- **Do:** on a kind cluster with the platform and the builds package:
  - criterion 1: each built-in with its required parameters only serves
    traffic (and without builds: 409, nothing created);
  - criterion 2: from the `web` pod, `wget $API_URL` answers;
  - criterion 7 with a Contributor scoped to another Project;
  - criterion 11: edit, deploy, promote and delete a templated Component;
  - criterion 10: delete the template, and the Application's provenance
    stays;
  - criterion 12 through the console, CLI and MCP.

  Write the results into `verification.md`.
- **Files:** `specs/027-templates-and-scaffolder/verification.md`.
- **Verify:** every criterion above has a recorded result in
  `verification.md`.

## T012: Live check on the L480

- **Do:**
  - On the L480 (reinstalled for daily use), create `web-and-api` from
    the console and reach `web` from the desktop.
  - Measure `serendipd` idle RSS (criterion 14) against benchmark run
    1's 28.2 MiB and run 2's number.
  - Run T004's transaction benchmark on the node.
- **Files:** `verification.md`.
- **Verify:** criterion 14 holds (within 2 MiB). The RP-108 time is
  recorded; if it's over 50 ms, lower the Component limit and say so.

**Done as** (2026-11-29): the L480 reinstalled, running `spec-027`
`409718d`. `web-and-api` was created from the console into `demo` and
deployed to `development`; `web` answered 200 from the desktop and
reached `api` through `API_URL`. Criterion 14 was an A/B on the same
node and store: `ae70292` 27.25 MiB, `spec-027` 27.75 MiB (+0.5). RP-108:
11.8–15.0 ms, so the limit stays. Also updated `templates.md`'s costs and
RP-108 (T013 ran first).

## T013: Docs [A] [P]

- **Do:**
  - Write a new `docs/architecture/templates.md`.
  - Update:
    - `resource-model.md` (the kinds, `createdFrom`, the owns edges);
    - `authorization.md` (the actions, built-in visibility, the
      combined check);
    - `cli-and-mcp.md`;
    - `application-platform.md` (a link);
    - `docs/build-vs-adopt.md` (the plan's section);
    - `docs/risk-register.md` (RP-104–108).
- **Files:** those docs.
- **Verify:** every new route and action named in the docs exists in
  `routeTable()` (grep), and the RP numbers are unique.

**Done as** (2026-11-28): a new `docs/architecture/templates.md` (the
kinds, parameters, body, checks at publish, preview and create,
`createdFrom`, built-ins, routes, costs), listed in the architecture
README. `authorization.md`'s "Templates (spec 027)" section was already
written in T006 and T007 and still matches, so it's unchanged.
`cli-and-mcp.md` is `docs/cli-and-mcp.md`, not under `architecture/`. It
gains a "Templates" section; its command table already came from the
catalogue. The risk register's table gains RP-104 to RP-113 (their
sections were written as each one was found). Verify: all six template
routes are in `templateRoutes()`, the generic ones come from
`resourcePaths`, and the actions come from the `templates` and
`templates/versions` namespaces. No RP number repeats in the table or
the sections. `go test ./api/catalog` passes.

## T014: Close the spec

- **Do:**
  - Write `verification.md`'s summary.
  - Update `docs/PROGRESS.md`.
  - Rewrite epic #68's body (DONE, what got built, the checklist).
  - Open the `spec-027` PR (`Closes #68`) as Yasindu007.
- **Files:** `verification.md`, `docs/PROGRESS.md`.
- **Verify:** every task issue is closed and every acceptance criterion
  has a result in `verification.md` before the PR is opened.
