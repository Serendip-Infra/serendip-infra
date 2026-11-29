# Templates (spec 027)

A template is a named, versioned, parameterized set of Components. Using
one makes an Application's Components (and the Application, if it's new)
in one all-or-nothing request, and can deploy them to one Environment.
The model is Azure's template specs (`templateSpecs` and
`templateSpecs/versions`). The spec is `specs/027-templates-and-scaffolder/`,
and the decisions are in its `plan.md` and ADR 0025.

Templates live only in Serendip's store. Nothing new runs in the
cluster: what a template makes is the Applications, Components and
Deployments that specs 011, 020, 022 and 026 already reconcile.

## The kinds

`core/resource/template.go`.

| Kind | Owner | Spec | Status |
|---|---|---|---|
| `Template` | a Project, or none (platform-wide, at `/`) | `displayName`, `description` | `Ready=True`, set on write |
| `TemplateVersion` | its Template | `template` and `version` (set by the server), `parameters`, `body` | `Ready=True`, set on write |

- **A version's name is its label** (`1.0`, `2026-11`), unique within its
  Template through the store's unique key (`TemplateVersionKey`).
- **A published version can't change.** There's no update route: a
  `PUT` is 404. To fix one, publish another label.
- **"Latest" is the version created most recently,** not the highest
  label. Labels are free text and aren't sorted (RP-104).
- **Deleting a Template** with `cascade=true` takes its versions under
  one Approval. Without it, a Template with versions is 409.
- **Neither kind is reconciled.** The engine skips kinds with no
  reconciler.
- **Limits:** at most 50 parameters, 20 Components, and 256 KiB per
  version (`MaxTemplateParameters`, `MaxTemplateComponents`,
  `MaxTemplateVersionLen`).

## Parameters

A version's `parameters` is a JSON Schema object, in the subset
`core/jsonschema` validates (spec 020), so the console's `SchemaForm`
renders it.

- The top level is `type: object` with `properties` and `required`.
- A property is a `string` (`pattern`, `minLength`, `maxLength`,
  `enum`), an `integer` or `number` (`minimum`, `maximum`, `enum`), or a
  `boolean`. Nested objects and arrays are refused at publish.
- Annotations: `default`, `description`, `title`, `examples`, and
  `x-serendip-ref: Secret`, which marks a string as a Secret's ID (the
  console shows a Secret picker).
- **Values never pass through a template.** A Secret parameter is an ID
  that fills `secretEnv[].secret` or `source.credentialSecret`, and the
  spec 026 and 022 checks see it like a hand-written one. Plain values
  are kept in `createdFrom` (RP-111), so a secret belongs in a Secret
  parameter, not a string.

## The body

`body.requires` names the packages the Components need (`builds`), and
`body.components` lists Components shaped like `ComponentSpec`, plus a
template-local `name`.

```json
{
  "requires": [],
  "components": [
    {"name": "api", "image": {"$param": "apiImage"},
     "ports": [{"name": "http", "port": {"$param": "apiPort"}}]},
    {"name": "web", "image": "nginx:${tag}",
     "ports": [{"name": "http", "port": 80, "expose": true}],
     "dependencies": [{"component": "api", "port": "http", "env": "API_URL"}],
     "secretEnv": [{"env": "DB_PASSWORD", "secret": {"$param": "dbSecret"}, "key": "password"}]}
  ]
}
```

- **Whole-value:** an object that is exactly `{"$param": "<name>"}` is
  replaced by the typed value, so a port stays a number.
- **In-string:** `${name}` inside a string is replaced by the value's
  text (string, integer and number parameters). `$${` is a literal `${`.
- **An optional parameter with no value and no default** removes the
  field it fills, or the list entry it alone makes up. A string using
  `${name}` without a value is removed the same way.
- **Substitution works on the decoded JSON tree, never on text,** and a
  value is never parsed again. A value that looks like JSON, YAML or a
  placeholder lands as literal text. There are no expressions,
  conditionals or loops. Object keys are always literal.
- **Dependencies name template-local names,** which rendering turns into
  the new Components' IDs. The local names become the resource names,
  after the request's `prefix`.
- **Rendering** (`core/template.Render`) decodes each Component into a
  `ComponentSpec` with unknown fields refused, then runs the kind's own
  validators (source, image, ports, dependencies, secret variables).
  Components come out in dependency order.

### Checked at publish

`core/template.ValidatePublish` refuses a version that could never be
valid, with every problem at once:

- an unknown `$param`, a declared parameter that's never used, two
  Components with the same `name`, a dependency on a name the body
  doesn't have, or a cycle among the Components;
- a `default` that doesn't satisfy its own property;
- a body that fails to render. It's rendered twice: with defaults and
  stand-ins for required parameters only, and with every optional
  parameter filled too. A stand-in is the property's first `examples`
  value, else its first `enum` value, else a dummy of its type.

## Using a template

`api/template_create.go`. Both routes take the same body:

```json
{"version": "1.0", "parameters": {...}, "project": "<id>",
 "application": "<id>" | "applicationName": "shop",
 "prefix": "shop-", "environment": "<id>"}
```

- `version` is optional (the latest). Give exactly one of `application`
  (an existing one) and `applicationName` (a new one in `project`).
  `environment` is optional and deploys each new Component there with
  the latest release.
- **`POST /v1/templates/{id}/preview`** answers what would be made, with
  IDs shown as `new:<Kind>/<name>`, or every problem at once. It changes
  nothing and takes no lock.
- **`POST /v1/templates/{id}/create`** answers 201 with the Application
  (when new), the Components and the Deployments.

What a create does, under `workloadWrites` (the Component and Deployment
handlers' lock):

1. Checks `serendip/templates/versions/read` at the template (a built-in
   passes for anyone signed in).
2. Validates the parameters against the version's schema, collecting
   every error, and refuses undeclared ones.
3. Renders the body and checks `requires` with `buildReadiness`: a
   missing package is 409, naming it.
4. Gives each new resource an ID, then admits each one as its own route
   would: the route's write check, then `ComponentHandler.admit` and
   `DeploymentHandler.admit` over a `pendingView`
   (`api/workload_view.go`), which answers from the batch first and the
   stores second, so Components can depend on each other before any of
   them exists. A pending resource's permission is decided at its
   nearest stored owner.
5. Writes everything in one `Atomically` transaction
   (`core/store/sqlite`). A failure rolls back every row, edge and audit
   record. Events are published after the commit, in creation order, so
   the reconciler never sees a resource before its batch has committed.

Problems come as one RFC 7807 problem with an `errors` list of
`{field, detail}` (`parameters.port`, `components[web].image`). The
console shows `parameters.*` beside their fields and the rest in a list
(RP-112). Authorization in full: `authorization.md`, "Templates (spec
027)".

## Provenance: `createdFrom`

`ApplicationSpec` and `ComponentSpec` have
`createdFrom` (`resource.TemplateOrigin`): the template's ID and name,
the version's label and ID, who, when, and the parameters used (on the
new Application, or on each Component added to an existing one).

- **Server-set only.** A client's create with `createdFrom` is 400; an
  update must keep it (copied if left out, 400 if changed). RP-105.
- **It's a field, not a graph edge,** so deleting the template neither
  is blocked nor changes the Application, and the names keep it
  readable afterwards.
- **The provider ignores it:** Component fields reach the platform one
  by one, so a `createdFrom` change doesn't change the Workload (T001's
  test).
- **Made resources don't follow their template.** A later version
  doesn't reach Applications made earlier (RP-107).
- Each created resource has its own audit row, all with the request's
  ID.

## Built-in templates

`core/template/builtin.go`: declared in Go with fixed IDs
(`0190d1c0-0027-…`), like the built-in role definitions, not stored.
`GET /v1/templates` lists them first, marked `builtIn`. Changing,
deleting or publishing to one is 400. Anyone signed in may read and use
them (RP-106), but every resource they make still needs its own
permission.

| Built-in | Components | Parameters (required in bold) |
|---|---|---|
| `web-server` | one, port 80 exposed | `image` (`nginx:1.27-alpine`), `port` (80) |
| `service-from-source` | one, built from Git; needs `builds` | **`repository`**, `branch` (main), `path` (.), `port` (8080), `credentialSecret` (a Secret, optional) |
| `web-and-api` | `api` and `web` (exposed); `web` calls `api` through `API_URL` | `webImage`, `apiImage` (`nginx:1.27-alpine`), `apiPort` (80) |

## Routes

| Route | What |
|---|---|
| `GET`, `POST /v1/templates`; `GET`, `PUT`, `DELETE /v1/templates/{id}` | The generic routes; the list merges the built-ins in |
| `GET /v1/templates/{id}/versions` | Oldest first, the latest marked |
| `GET /v1/templates/{id}/versions/{version}` | One version, by label |
| `POST /v1/templates/{id}/versions` | Publish (checked by `ValidatePublish`); a taken label is 409 |
| `DELETE /v1/templates/{id}/versions/{version}` | Through an Approval |
| `POST /v1/templates/{id}/preview` | What a create would make |
| `POST /v1/templates/{id}/create` | Make it |

The CLI's `serendip templates …` and `serendip template-versions …`
commands and their MCP tools come from the catalogue
(`../cli-and-mcp.md`). The console has a gallery at
`/applications/templates`, a template's page, and create-from with
preview (`ui/src/screens/Templates.tsx`).

## Costs and limits

- No new pods, dependency or reconciler. The built-ins are a few KiB.
- A create holds SQLite's write lock for its batch: 41 creates (an
  Application, 20 Components, 20 Deployments) take 12–15 ms on the L480
  (RP-108).
- `serendipd` idles 0.5 MiB higher with templates: 27.75 MiB against
  27.25 MiB on the L480 (spec 027 `verification.md`, T012).
- Not done: no template editor, re-apply or drift report, nested
  parameters, semver ordering, YAML input, cycles among a template's
  Components, or more than one Environment per create. Component names
  aren't yet unique within an Application (RP-113, bug #399).
