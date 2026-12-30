# Identity

Serendip separates three distinct identities that are easy to conflate.
Keeping them separate is a deliberate design decision from the founding
discussion, not an accident of implementation.

```
1. Human identity     — a person logging into Serendip
2. Platform identity  — Serendip's own controllers talking to providers
3. Workload identity  — an application/service acting as itself
```

## 1. Human identity

```
Person → Identity Provider (OIDC/OAuth2) → Serendip
```

Used for logging into the Serendip UI/CLI/API/MCP. The identity provider
behind it is a capability (`capability-model.md`), default Thunder,
replaceable with Keycloak, Entra ID, or any OIDC-compatible external IdP.

## 2. Platform identity

```
Serendip controller → Provider API (e.g. Kubernetes API) → underlying infra
```

The identity Serendip's own control plane uses to act on providers on the
platform's behalf (constitution 2: providers are called through the
registry, never bypassed). This is distinct from both human and workload
identity — it is not something end users configure.

## 3. Workload identity

The identity an application/service uses to authenticate — the one most
directly analogous to Azure App Registrations / Service Principals or AWS
IAM roles. This is where Serendip's abstraction work matters most: a
developer should not need to know the underlying IdP's object model to give
their application an identity.

### What's built (spec 036, ADR 0030)

**A Deployment can have a system-assigned identity,** as each Azure App
Service and deployment slot can. It's off by default and turned on per
Deployment, so each Environment's copy of a Component has its own, and
development and production never share access.

```
PUT /v1/deployments/{id}   spec.identity: {"type": "SystemAssigned"}
  → status.identity.principalId: 0193…        (in this write's answer)

POST /v1/authorization/roleAssignments
  principal: {"type": "workload", "id": "0193…"}
  roleDefinitionId: Secrets User,  scope: Project/…
```

- **The principal** is `workload`, with a new ID each time the identity
  is turned on. It never signs in to Serendip; it exists to be named in
  role assignments (`authorization.md`, "Workload identities").
- **It holds Secrets User or Secrets Officer only,** in its own Project
  or above it, so Serendip never has to read on its behalf.
- **On the cluster** it resolves to a ServiceAccount per Deployment, a
  projected token with the audience `serendip-secrets`, and an OpenBao
  Kubernetes-auth role and policy that grant exactly the Secrets its
  assignments cover (`secrets.md`, "Workload identity").
- **What the pod can do with it:** mount Secret keys as files, through
  the optional `secretfiles` package, or read and write values itself
  through OpenBao's own API and clients (`application-platform.md`,
  "Workload identity and secret files").
- **Turning it off, or deleting the Deployment** (or its Component,
  Application or Project), removes the identity, its role assignments
  and everything it made in the cluster and in OpenBao.

### The direction (partly built)

The fuller picture below stays the direction. Spec 036 built only the
Kubernetes row, for Secrets:

| Environment | Resolves to |
|---|---|
| Kubernetes / on-prem | ServiceAccount → projected token → OpenBao Kubernetes auth (**built**, spec 036); OIDC / SPIFFE between services (not built) |
| Entra ID / Azure | App/Federated Credential → Azure RBAC → Key Vault |
| AWS | IAM Role → IAM Policy |
| Thunder | Native OIDC/OAuth2 client |

- **User-assigned identities, federated identity credentials, and
  workloads calling Serendip's API** with their identity are a proposed
  spec of their own (PRD), placed before the Terraform provider.
- **Roles beyond Secrets.** Later capabilities (a database, object
  storage) add their data roles to the list a workload may hold
  (`policy.WorkloadAssignableRoles`), with no new mechanism.

Same Serendip-level concept, a different implementation per provider —
the same pattern as every other capability in `capability-model.md`.

## Application authentication, end to end

### Human login (frontend)

A Component marked "Authentication: Enabled" gets an OIDC issuer, client ID,
redirect URI, and scopes provisioned automatically. The user sees "Login
with SSO"; the backend validates the resulting access token and reads
standard claims (`sub`, `email`, `groups`, `roles`, `tenant`). Serendip does
not reinvent OAuth2/OIDC — it provisions standard clients against the
configured Identity provider.

### Service-to-service

When Component A declares a dependency on Component B, Serendip creates a
workload-identity relationship between them rather than requiring the
developer to hand-manage `CLIENT_ID`/`CLIENT_SECRET` pairs. Short-lived or
federated credentials are preferred over long-lived static secrets where the
underlying provider supports it.

### Access to external/cloud resources

A developer declares "this workload needs `Secrets.Read` on this Key Vault"
at the Serendip Application level; Serendip translates that into the
provider-specific object graph (Entra App Registration + federated
credential + RBAC assignment, or an IAM role + policy, or a ServiceAccount +
OIDC trust) rather than the developer configuring the cloud console
directly. Inside the cluster this is built for Serendip's own Secrets
(spec 036): the "declaration" is a role assignment to the Deployment's
`workload` principal. Federation to clouds is not built.

### AI-assisted configuration

Because authentication is modeled as a declarative property of the
Application (not imperative console clicks), it is expressible as an AI
Action subject to the same approval engine as any other change
(`ai-operations.md`): e.g. "add OIDC authentication to `shop` and restrict
`/admin/*` to the Engineering group" is a proposed diff, not an
auto-applied change.

## Where the application platform fits

The Application Platform capability (default: OpenChoreo,
`capability-model.md`) owns the workload/deployment side — secrets
injection, resource dependency wiring, network policy for a Component. It
does **not** own Identity Provider selection or the higher-level Identity
resource model; Identity sits alongside Application Platform as its own
capability, feeding into it rather than being owned by it.

```
Serendip
├── Identity        → Thunder / Entra / Keycloak / ...
├── Application Platform → OpenChoreo
└── Operations
```

## What's built (spec 015)

Human identity (section 1) is real. Workload identity (section 3) is
built since spec 036, for Secrets. Platform identity is still each
provider's own credential (a kubeconfig, OpenBao's root token), not a
modelled identity. Detail and evidence: `specs/015-identity-foundation/`.

### Two ways into the API

`api.AuthMiddleware` resolves every `/v1/` request's caller:

1. **Static API keys** (`SERENDIP_API_KEYS`, spec 002) are checked first,
   unchanged. Scripts, the agent and the bench harness keep using them.
   A key's name can't be `serendipd` or start with `person:`, `agent:`, `system:`
   or `node:`: such an entry is skipped at startup, with a warning.
2. **Otherwise the bearer token goes to the Identity capability's
   `identity.Authenticator`.** A valid OIDC **access token** from the
   configured issuer becomes the audit actor `person:<username>`
   (`identity.Actor`).

Outcomes:
- A rejected token gets a **401** problem+json that never says which
  check failed. The reason is logged, with the request ID.
- A token that can't be checked yet (the identity provider is still being
  set up, or its keys are unreachable and none are cached) gets a **503**.
  It may well be valid.
- API keys may not use the `person:` prefix for their actor names, so a
  key can't pose as a person.

Without a cluster (`SERENDIP_KUBECONFIG` unset), no identity provider is
wired, and API keys are the only way in, exactly as before.

### The verifier: provider-neutral

`providers/identity/oidc` is a standard-library JWT verifier with no
dependency (ADR 0009's reasoning).

What it checks:
- the signature, with an algorithm allow-list (RS/PS/ES/EdDSA; `none`
  and HMAC are rejected), and the key's type, curve and `alg` must match
  the token's algorithm;
- `iss`, `aud` (the client ID `serendip`), and `exp`/`nbf`/`iat`, with
  30 s leeway;
- a required `client_id`, which rejects ID tokens: they share the
  audience but are meant for the client, not the API.

Key handling:
- Keys come from discovery, or from an override URL.
- An unknown `kid` refetches at most once per 30 s.
- Cached keys keep working while the provider is down.

Pointing it at any other OIDC issuer is configuration only. That's the
planned `external-oidc` escape hatch, not registered yet.

### The default provider: ThunderID

`serendipd` installs it (`providers/identity/thunderid`, chart and image
1.0.4, `VERSIONS.md`) after the gateway, in parallel with the application
platform, under spec 014's background setup. It reports as `identity` in
`GET /v1/readiness`.

The install:
- **One instance, no node-failure protection** (constitution rule 6). It
  runs one replica with SQLite on three PVCs: database, certs (signing
  and encryption keys), secrets.
- **Signing keys** are generated once per install onto the certs PVC.
  They survive pod and `serendipd` restarts, so a token issued before a
  restart still verifies.
- **Issuer**: `http://identity.<SERENDIP_GATEWAY_HOST>:<gateway NodePort>`,
  by default `http://identity.localhost:30080`; override with
  `SERENDIP_IDENTITY_ISSUER`. With HTTPS on, `https://identity.<D>`
  ("HTTPS", under "The console's address at the identity provider"); with
  the override set, the issuer never moves.
  - It must equal what tokens carry, so changing it (including the
    gateway NodePort) invalidates tokens issued under the old one.
  - `serendipd` fetches keys through the Kubernetes Service proxy, so the
    host doesn't need to resolve `*.localhost`. Browsers do.
- **Exposed through the shared gateway**: only the login paths, as an
  allowlist of exact `/oauth2`, `/flow` and `/design` paths plus the
  `/.well-known` and `/gate` prefixes (`gateway.md`). The admin console, the management APIs, MCP and
  health are not routed.
  - The foundations loop re-creates the route if it's deleted.

### Logging in

The OIDC client is `serendip`: public, authorization code + PKCE. Its
redirect URIs are the fixed loopback `http://127.0.0.1:8250/callback` (for
the CLI, spec 021) and the web console's callback (below). ThunderID matches
redirect URIs exactly and imports its client definition on first install
only.

The bootstrap administrator:
- The password is in the Kubernetes Secret
  `serendip-identity/serendip-identity-admin`, key `password`: readable by
  a cluster admin, never logged, never in the API. That's the same custody
  tier as OpenBao's init file.
- The Secret is created once, on a fresh install. If it's deleted later,
  it is **not** recreated: a new random password wouldn't be the stored
  admin's. `serendipd` logs that instead.
- `serendipd` uses it once, to make its own credential (below). After that
  the password can change freely, and after a restore the Secret's is nobody's
  ("In a platform backup").
- They're a person like the others since spec 040: they change their password
  on their account page, or with `serendip account password`. More people are
  added in Serendip (`serendip people add`).

### Serendip's own credential (spec 040, ADR 0037)

`serendipd` manages ThunderID as an application of its own, `serendipd`, not
as the administrator (`providers/identity/thunderid/credential.go`). Azure's
analogue is a service principal.

- **What it is:** a `client_credentials` application, a role `serendipd` with
  ThunderID's `system` permission (RP-368), and a random secret in
  `serendip-identity/serendip-identity-client`, key `clientSecret`.
- **Made by itself,** on a fresh install and on one from before it existed: at
  the first management call, `serendipd` signs in once with the
  administrator's password. The Secret is written before ThunderID is told,
  so an interrupted try is finished by the next one. Activity has an entry
  before it's made and one after; if the first can't be written, it isn't
  made.
- **Made again by itself** when ThunderID refuses it, or its Secret is gone,
  for as long as the install's password still works (a refused one is tried
  again after a minute). ThunderID or the cluster not answering isn't a
  refusal.
- **If that password was changed,** also after a restore of an older backup,
  `serendipd` says so in its log. On a machine that `install.sh` set up:

  ```
  read -rs SERENDIP_IDENTITY_ADMIN_PASSWORD; export SERENDIP_IDENTITY_ADMIN_PASSWORD
  sudo --preserve-env=SERENDIP_IDENTITY_ADMIN_PASSWORD -u serendip \
    env PATH=/usr/local/lib/serendip/bin:$PATH serendipd break-glass identity-credential \
    --kubeconfig /var/lib/serendip/kubeconfig --db /var/lib/serendip/serendip.db
  ```

  Elsewhere, give `serendipd`'s own kubeconfig and store. The command takes the current password from the environment, never a flag, and keeps
  it nowhere. Until then people sign in as before, but the live directory and
  changes to sign-in wait.

### A forgotten administrator password (spec 040)

Anyone else gets a new link from an Owner. For the last Owner, or when nobody can
sign in, there's a command on the server itself. On a machine that `install.sh`
set up:

```
sudo -u serendip env PATH=/usr/local/lib/serendip/bin:$PATH \
  serendipd break-glass reset-password --username admin \
  --kubeconfig /var/lib/serendip/kubeconfig --db /var/lib/serendip/serendip.db
```

It prints a link, which works once, for 24 hours, and ends any earlier one.
Whoever opens it chooses the password; the old one works until then. The link
is at the sign-in address, so open it where you'd sign in. `serendipd` may be
running.

- Activity has it with the interface `break-glass`, never the link.
- Access to the machine is the permission: none of the rules about who may
  manage whom are asked.
- It doesn't unblock anyone, and it gives no role: that's `grant-owner`
  (`authorization.md`).

### ThunderID's own console (spec 040)

For what Serendip has no page for. It's closed on the public address, together
with its API (`gateway.md`), and stays closed: `serendipd identity console`
serves it on `localhost` of the machine it runs on, through a tunnel into the
cluster (`providers/identity/thunderid/console.go`). It needs the cluster's
kubeconfig and Serendip's store, where it records that it was opened and closed, by whom. What you do in
there has no entry in Activity.

From your own machine, on a server that `install.sh` set up:

```
ssh -t -L 8095:127.0.0.1:8095 USER@SERVER \
  'sudo -u serendip env PATH=/usr/local/lib/serendip/bin:$PATH serendipd identity console --kubeconfig /var/lib/serendip/kubeconfig --db /var/lib/serendip/serendip.db'
```

Then open http://localhost:8095/console and sign in as ThunderID's
administrator. Ctrl+C closes it. With another `--port`, use that port on both
sides of `-L`: the browser's address must match.

- **While it's open,** ThunderID accepts sign-ins at that address (a redirect on
  its `CONSOLE` client). It's taken away at the end; if the command was killed,
  `serendipd` does it within the hour.
- **It answers this address only:** a request under another host name or from
  another site's page is refused. Other users of the same machine can reach it,
  and need the administrator's password as you do.
- **Serendip puts these back within the hour** if you change them there (Activity
  says so): the flows `serendip-link` and `serendip-sign-out`, `serendip-sign-in`
  and `serendip-confirm`; which flow makes links and how long they last; the
  attributes `serendip_link` and `serendip_signin` of a person, and the second one
  in tokens; the organisation's name. Also the `serendipd` application and its role, when
  they stop working, and the `serendip-confirm` client. The addresses that
  Serendip's sign-in needs, and the sign-in page's look and words, come back when
  `serendipd` next starts; a design of your own is kept. A sign-in flow of your own, chosen for the
  `serendip` client, is kept.
- **People and groups changed there** count in Serendip within 5 minutes, and
  have no entry in Activity. Block and remove people in Serendip instead.

### The first administrator (spec 033)

Since spec 033 the setup wizard asks for the bootstrap administrator's name
and password (`operations.md`, "Installing"), so nobody reads the Secret
with `kubectl` to sign in the first time. An install from before spec 033
keeps `admin`.

- **`core/identity.FirstAdmin`**, an optional interface of the identity
  provider: `SetFirstAdmin(ctx, username, password)` stores the password
  where the provider's install reads it, and refuses with
  `ErrFirstAdminExists` once the provider is installed.
  `ValidateAdminUsername` (3–32 of `a-z 0-9 . _ -`),
  `ValidateAdminPassword` (12 characters to 128 bytes, UTF-8, no control
  characters; the error never holds it) and `GeneratePassword` (20
  characters with no look-alikes, about 116 bits) are the rules, shared by
  the API, the console and the CLI.
- **ThunderID's `Deployer`** implements it: it writes the Secret above
  before ThunderID's first install, and keeps the name. The name goes to
  the chart's `setup.admin.username`, which ThunderID imports on its first
  install only, so setup is the only place that sets it (RP-300). `serendipd`
  makes its own credential under the same name (`choices.adminUsername` in
  the setup record, read at every start).
- **The subject stays fixed** (`AdminSubject`), so the bootstrap Owner and
  Secrets Officer assignments (`authorization.md`, "Bootstrap, lockout and
  recovery") and spec 038's restore don't depend on the name.
- **Confirm** writes the password before the platform installs, and its
  audit row holds no password. A generated password is shown once. The
  write is made from the request, a bounded exception to constitution 3
  like a Secret's value (ADR 0033, Amendment 1).
  If confirm then fails, the stored one stays until the next confirm
  (RP-291).

### In a platform backup (spec 038)

`providers/identity/thunderid/state.go` (`StateKeeper`). A platform backup
(`operations.md`, "Serendip's own backup") holds ThunderID's three volumes
(database, certs, secrets) and, in its `host` part, the secret of Serendip's
own credential (`identity-credential`, format 4, spec 040). The backup signs in
with it first, and has it made again if ThunderID refuses it. Older backups,
and one made while `serendipd` has no credential that works, hold the password
the administrator was installed with instead. If ThunderID doesn't answer, the
backup fails.

- **Stopped for the copy:** nobody can sign in for about 12 seconds. Tokens
  already issued keep verifying; a console session that refreshes then waits.
- **Restored** by a platform restore (`serendipd restore` or the setup
  wizard): the credential's Secret is
  written, ThunderID is installed with no replicas, and its volumes are
  filled before it first starts. People keep their IDs (`sub`), passwords and
  groups, so their role assignments still match, and tokens are signed with
  the same keys.
- **A new address:** if the issuer or the console's public URL differ on the
  new machine, set them (`SERENDIP_IDENTITY_ISSUER`, `SERENDIP_PUBLIC_URL`)
  and add the console's URIs as in "The console's address at the identity
  provider": the restored client lists the old ones only.
- **The Secret `serendip-identity-admin`** then holds a random password that is
  nobody's: only the chart's setup job reads it, and what that job makes is
  replaced. The administrator keeps the password they had at the backup.
- **From an older backup,** `serendipd` makes its credential at its first start,
  while still paused, with the password in the backup. If that had been
  changed, its log names the command ("Serendip's own credential" above).
- **What came after:** a person removed or blocked, a sign-out everywhere or a
  password changed after the backup is back as it was (RP-285). The review
  says so.

### Limits

- **No authorization (as of spec 015).** Since spec 017, what a person
  can do depends on their role assignments; see `authorization.md`.
- **Plain HTTP until a domain is chosen.** Fine for a browser on
  `localhost`; other machines sign in at `https://identity.<D>` once HTTPS
  is on (spec 034, below). Browsers won't do OIDC over plain HTTP on other
  hosts anyway.
- **Signing out ends one sign-in only.** Bearer tokens are verified
  offline, so another copy of a token stays valid until it expires (1 h by
  default). Blocking a person, or signing them out everywhere, ends them all
  at once (spec 040, "Blocking and signing out everywhere" below).
- **The audit actor is the username.** Since spec 017 each audit row
  also records the stable `sub` (`actor_subject`); rows from before that
  have only the username, so a renamed or reused one is ambiguous there.
  Names are cleaned of control characters and capped at 128 characters.
- **ThunderID's RSA signing certificate is valid for 365 days.** What
  happens at expiry is untested upstream; it's a follow-up.

## Console sessions (spec 016)

The web console logs people in through `serendipd` itself (ADR 0013).
Detail and evidence: `specs/016-ui-mvp/`.

### What the browser holds

- **Only an opaque session ID**, in the cookie `serendip_session`
  (`HttpOnly`, `SameSite=Strict`, `Path=/`, host-only; `Secure` once the
  public URL is https). Over the console's TLS listener (`https://<D>`,
  spec 034) the session and pre-login cookies are `__Host-serendip_session`
  and `__Host-serendip_login`: `Secure`, `Path=/`, no `Domain`, so no other
  name under `D` (an app) can set them, and a cookie planted under the plain
  name is never read there (RP-307).
- **Tokens stay in `serendipd`'s memory.** The access, refresh and ID
  tokens never reach page JavaScript, browser storage, URLs or logs, so
  an XSS or a compromised npm package has no token to steal.
- **Session IDs are stored only as their SHA-256.**

### How a login runs

1. `GET /auth/login?return=<path>`. `serendipd` generates `state`, a
   nonce and a PKCE verifier, remembers them for 10 minutes (single use,
   at most 256 pending), sets a pre-login cookie scoped to `/auth`, and
   redirects to the identity provider.
2. The person signs in at the provider.
3. `GET /auth/callback`. `serendipd` checks that `state` matches the
   pre-login cookie, exchanges the code with the verifier, checks the ID
   token (signature, issuer, audience, expiry, nonce) and the access
   token, and requires both to name the same subject.
4. It creates a fresh session ID (no fixation possible) and redirects to
   the requested path. Only a same-origin path is accepted, so there's no
   open redirect.

Login routes are rate limited per client address. Errors go to
`/signin?error=<code>`, with a fixed code that never reflects the request.

### Using the API from the console

- **The cookie is a third credential** in `AuthMiddleware`, after API keys
  and bearer tokens. It resolves to the same `person:<username>` actor, so
  audit rows look the same whichever way a person came in.
- **CSRF protection.** Every cookie request must carry
  `X-Serendip-Csrf: 1`. Anything that changes state must also send an
  `Origin` exactly equal to the listener's own origin: the public URL on
  the plain listener, `https://<D>` on the TLS one. No CORS headers are
  ever sent. A request carrying both a bearer token and the cookie is
  refused. Apps under `*.D` are the same site as the console, so these
  checks, not `SameSite`, are what keep an app's page from acting as a
  signed-in person (RP-307).
- **`GET /v1/session`** says who the caller is and when the session ends.
  It never returns a credential. It also has the privacy and terms links that
  are set, since someone with no role can't read `/v1/signin/settings`.

### Expiry, refresh and removing someone

- **Expiry:** idle 30 minutes, absolute 12 hours, at most 1024 sessions.
  Sessions live in memory, so restarting `serendipd` signs everyone out.
- **Refresh:** the access token is renewed when it has under a minute
  left, **one refresh per session at a time**. ThunderID rotates refresh
  tokens and revokes the whole family when an old one is replayed, so
  concurrent refreshes would end the session. The rotated token is stored
  before anything else can fail.
  - A refused refresh ends the session.
  - An unreachable provider keeps it and answers 503.
- **Someone deleted in ThunderID itself:** their next refresh fails, so
  console access ends within one access-token lifetime (≤ 1 hour). To end
  it at once, block them first.

### Logout

`POST /auth/logout` (with the CSRF checks):
- ends the session and clears the cookie;
- revokes the refresh token at the provider, best effort;
- answers with the provider's end-session URL, which the browser then
  visits to end the provider session. The URL carries no ID token.

### The console's address at the identity provider

The `serendip` client must list `<public URL>/auth/callback` as a redirect
URI and `<public URL>/` as a post-logout URI. The public URL is
`SERENDIP_PUBLIC_URL`, by default `http://localhost:<port>`. Plain http on
any other host needs `SERENDIP_ALLOW_INSECURE_ORIGIN=1`, because the
cookie would then cross a network in clear.

- **Fresh installs: automatic.** The bootstrap client already lists both
  URIs.
- **Every startup and re-ensure: a read-only check.** `serendipd` probes
  the provider's public authorize and logout endpoints with no credentials
  to confirm that both URIs are accepted. It logs `console login enabled`
  once they are.
- **An install that predates the console, or after changing
  `SERENDIP_PUBLIC_URL`: registered by `serendipd` (since spec 034
  T012).** When the check finds a URI missing, `serendipd` signs in to the
  management API through spec 018's port-forward (ADR 0015; the Service
  proxy strips the `Authorization` header) and adds it, then logs
  `registered the console's URIs`. It only adds. Until that works, the
  console reports the identity provider as unavailable; API keys and
  bearer tokens are unaffected. `cmd/serendip-identity-redirects` stays
  as an operator's tool for the rest of what a fresh install's client
  has (token attributes, the logo, the `serendip-mcp` client).
- **HTTPS (spec 034 plan decision 10).** Turning HTTPS on moves the
  issuer to `https://identity.<D>`, and the console gets a second login
  client, under `https://<D>`. The identity step registers, before the
  chart changes, `<new issuer>/console` on ThunderID's `CONSOLE` client
  (it keeps the redirect it was installed with, and the administrator signs
  in through it) and `https://<D>/auth/callback` and
  `https://<D>/` on the `serendip` client. Then the chart takes the new
  `publicUrl`, and the route, the verifier, both logins and the directory
  follow. Once that's done, what the previous HTTPS domain registered is
  removed, so a domain given up leaves no redirect behind; the install's
  URIs and loopback's stay. Tokens under the old issuer are refused from
  then on, so people sign in once (RP-306).
  - **The switch runs in the background** (`providers/identity/thunderid/
    https.go`): the step answers `Switching` with its phase, and a failure
    is `SwitchFailed`, tried again after a minute. On the kind bed it took
    7 to 8 s; ThunderID restarts once (the chart's upgrade), which fails a
    platform backup copying at that moment (RP-324). It edits the clients
    as the first administrator (RP-323).
  - **The route** moves to `identity.<D>` on the gateway's `https`
    listener; `http://identity.<D>` gets the gateway's redirect. ThunderID
    sends no HSTS, so the route adds `Strict-Transport-Security:
    max-age=31536000` (a ResponseHeaderModifier, only over https; added in
    T021, `testdata/t021-hsts.txt`).
  - **Two relying parties:** the plain console's, and the TLS listener's
    (`Console.TLSLogin`: callback `https://<D>/auth/callback`,
    post-logout `https://<D>/`), picked by the connection as the cookies
    are. A refresh uses either.
  - **At start,** an https `publicUrl` already in the release is kept
    with its domain, so a restart neither restarts ThunderID nor signs
    anyone out.
  - **The CLI** signs in at `https://<D>`; with the internal CA it trusts
    the root by its fingerprint (`cli-and-mcp.md`, RP-326). On the node,
    `serendip login --server http://127.0.0.1:8088` can't verify the
    https issuer and refuses: use an API key there (RP-327).

### Limits

- **No RBAC** (as of spec 015). Since spec 017, roles at scopes decide
  what each person can do; see `authorization.md`.
- **Plain HTTP works only for a browser on the same machine.** Remote
  browsers use `https://<D>` once HTTPS is on (spec 034).
- **Sign-in and sign-out are logged with the actor** but aren't audit
  records yet. The audit log covers mutations.

### The password again (spec 035 plan decision 35)

Before the console is given a secret's value, the person at it enters their
password again. `GET /v1/secrets/{id}/value` with the session cookie answers
403, type `urn:serendip:problem:confirm-sign-in`, unless they did within the
last 5 minutes. API keys and bearer tokens are as before. The recovery kit
(`POST /v1/platformbackup/policy/kit`), which holds three values, needs the same.

**Two things need it with a bearer token too** (spec 040 plan decision 9): opening a terminal, and changing one's own password
(`refuseUnproved`, `api/confirm.go`).

- The request carries the proof in **`Serendip-Sign-In-Proof`**: an ID token of `serendip-confirm`. `serendipd` checks its signature, that it's
  for that client, that it's the caller's own, and that they entered the password within the last 5 minutes. ThunderID makes it last a minute, so in
  practice it's good for one command. It signs nobody in, and is never logged or kept.
- Without it the answer is the same 403 as the console's. While `serendipd` can't check one it's a 503.
- A proof that isn't accepted is in Activity as a refusal. **Nobody makes a password link for themselves,** an Owner included: with one, a stolen
  sign-in could choose a new password and prove itself with that (`CheckManagePerson`).
- The CLI finds the client in `/.well-known/oauth-protected-resource` (`serendip_confirm_client_id`), and comes back to its own loopback address,
  which the client has beside the console's. It asks only a provider that its person signed in with before, and keeps the proof in memory.

- `GET /auth/confirm?return=<path>` sends the signed-in browser to the
  provider, and `/auth/callback` finishes it. The browser then goes back to
  the path whatever happened; the next read says whether it worked, and why
  not. Another app's page, under the same domain, can't send it there.
- The proof is an ID token for the client **`serendip-confirm`**, with the
  nonce of this try, an `auth_time` from now (a minute either way for the
  clocks) and the session's own subject. It counts for that session alone.
- That client has a sign-in flow of its own, which only asks for the password
  and checks it. ThunderID 1.0.4 ignores `prompt=login` and `max_age`, and
  gives a sign-in it reused a fresh `auth_time`, so **a step that can reuse a
  sign-in must never be added to this flow.** `serendipd` makes the client and
  the flow if they're missing, and puts them back if someone changed them: at
  startup and each hour (an entry in Activity, `SignInPage`). While it can't
  look, the console shows no value. It
  registers the callback of each address the console has, and takes a given-up
  domain's off again. It gets no refresh token, and `serendipd` refuses its
  access token everywhere.
- Until the client is there the console shows no value; nothing else waits for it.

### What Serendip sets up in ThunderID (spec 040 plan decision 2)

At startup and each hour `serendipd` looks at the following, and puts back
what isn't as it should be. Activity (`IdentitySetup`) names each before it's
written and again once it's done; without the first entry nothing is written (`providers/identity/thunderid/setup.go`, `flows.go`):

| What | For |
|---|---|
| The attribute `serendip_link` on people | Refusing an earlier link once a newer one is made |
| The attribute `serendip_signin` on people, and in the tokens of the `serendip` and `serendip-mcp` clients | Telling a sign-in from before *Sign out everywhere* from a new one |
| The flow `serendip-link`, as ThunderID's onboarding flow, for 24 hours | Links with which a person sets their password |
| The flow `serendip-sign-out` | Ending a person's browser sign-ins |
| The flow `serendip-sign-in`, used by the `serendip` and `serendip-mcp` clients | The sign-in page: one field for an email or a username, looked up as the one and then the other, and the password of the person found. With the privacy and terms links that are set. An unknown person and a wrong password get the same words |
| The organisation unit's name | The name of Serendip's Organization, when there's exactly one |

- **The link and sign-out flows start only for a caller with ThunderID's
  permission to manage people.**
- **The link flow ends on a page** that says the password is set. ThunderID's
  page would otherwise leave the form as it was. Only a caller that asks for
  pages (`verbose`) is shown it; for others the flow is complete at once.
- **ThunderID's own *invite a user* stops working**, since 1.0.4 has one
  onboarding flow at a time and starts it in no other way.
- **An operator's own sign-in flow stays.** The clients move only from
  ThunderID's default flow, and only if that was never edited: an edited one
  may ask for more than Serendip's does.
- **Privacy and terms links** (`SignInSettings`, one at `/`): a reconciler writes them
  into `serendip-sign-in` as soon as they change, and the hourly look keeps
  them. They're under the form and open in a new tab. With none set, nothing
  shows. Only `https://` addresses are taken. The condition `LinksShown` says
  whether they're there: with a sign-in flow of your own they aren't
  (`OwnSignInPage`), so add them to it. The page that asks for the password
  again has none.
- The credential's role isn't in the list: `serendipd` can only look with a
  credential that works, and makes it again when it doesn't.

## Subjects and groups (spec 017)

Authorization identifies a person by their **subject** (`sub`), which
survives a renamed or reused username. The audit actor stays
`person:<username>` for readability, and each audit row also records the
subject (`actor_subject`).

- **Groups** come from the live directory, by ID (spec 040; "Groups by ID"
  below). The access token's `groups` claim counts only for a provider
  without a directory, and until an older install's role assignments have
  been moved to IDs: names, flat as sent, at most 100 of up to 128
  characters each.
  - A malformed or oversized claim rejects the token rather than being
    trimmed, so which groups apply never depends on an arbitrary cut.
  - ID tokens never carry groups (T001 spike), so only the access token
    is read.
  - Where the claim counts, a group change applies when the person's next
    token is issued: their next sign-in, or the console's session refresh.
- **ThunderID** puts `groups` in access tokens through the `serendip`
  client's token attributes. Fresh installs get it from the bootstrap
  file. Existing installs run `serendip-identity-redirects` once, which
  adds any missing token attributes, Serendip's logo on the sign-in page
  (when the client has none) and, with `--public-url`, the console URIs.
- **One sign-in page** (spec 035 item 61). The console goes straight to
  ThunderID's form; its own page shows only why a sign-in failed, with
  *Try again*, so a failure never goes round. At each start `serendipd`
  checks, without credentials, that the form has Serendip's theme, layout
  and words, and if not writes them through the management API to the
  `serendip` and `serendip-mcp` clients. A `serendip` client whose layout
  isn't Serendip's is the operator's own, a copy of Serendip's too, and
  nothing is written then. Each writing has an entry in Activity
  (`SignInPage`). The `serendip-confirm` client's page looks the same. The two texts it sets (the title and the button) are ThunderID's
  for every application, and are written again with a new design. The form follows the computer's light or dark, not
  the console's own choice, which lives under another address.
- **Known principals.** `serendipd` records each person and API key that
  authenticates, and each of a person's groups, at most once a minute per
  unchanged principal. This is what the console offers when assigning a
  role, and the fallback for Check access when the live directory can't be
  read.
  - It's a snapshot from sign-ins. Since spec 018, the live directory
    below is asked first, and this snapshot is the fallback.
- **The bootstrap administrator's subject** is ThunderID's fixed
  bootstrap user ID (`thunderid.AdminSubject`), made Owner and Secrets
  Officer at `/` on first start.

## The live directory (spec 018)

`core/identity.Directory` reads the identity provider's people and groups
as they are now. Its three methods:
- `People(query)`;
- `Groups(query)`;
- `GroupsOf(subject)`, the groups whose roles reach a person, with IDs and names: those they're in, and those around them.

It answers `reconcile.ErrProviderNotReady` when it can't, and
`ErrUnknownSubject` for someone the provider doesn't hold.

- **How `serendipd` reaches ThunderID** (ADR 0015):
  - through a port-forward over the Kubernetes API
    (`providers/kubernetes` `ServiceDialer`, the kubelet's
    `v4.channel.k8s.io` WebSocket protocol), which keeps the
    `Authorization` header the Service proxy strips;
  - with `serendipd`'s own credential (above). Its secret is read per
    sign-in and the token is kept in memory only.
  - `Directory` itself only reads. Writes are below.
- **Search:** ThunderID 1.0.1 filters by exact match only. So a search
  pages through at most 1,000 entries and returns at most 50 substring
  matches, with `truncated` set when it stopped early.
  - A person's entry uses ThunderID's user `id`, which is the token `sub`.
    It doesn't use `attributes.sub`, which holds the username.
- **The API:**
  - `GET /v1/authorization/directory?type=person|group&q=` and
    `GET /v1/authorization/principals/person/{id}/groups`.
  - Both are gated like `/principals`: the caller must be able to assign
    roles somewhere.
  - Each answer carries `source`: `live`, or `signedIn` when the directory
    couldn't be read within 10 s and the known-principals snapshot
    answered instead.
  - A person the provider doesn't hold is a 404.
  - Errors are logged in short form, never returned, since they can name
    pod internals.
- **The console:**
  - the Person and Group pickers search as you type;
  - Check access shows a person's live groups, labelled;
  - both say when they fall back to sign-ins.
- **Cost** (spec 018 T010):
  - about 7 ms per read on a warm tunnel;
  - about 39 ms when a new tunnel opens (idle ones close at 30 s);
  - about 300 ms for the admin login, which is cached.

### Managing people and groups (spec 040, ADR 0037)

How to do it is in `../guides/people-and-groups.md`.

A directory may also be a `PeopleManager` and a `GroupManager` (`core/identity/people.go`): optional interfaces, which ThunderID's has
(`people.go`, `groups.go`). They write at once and read back. They don't check who may do it or record it: their callers do, `/v1/people`,
`/v1/groups` and `/v1/account` (`api/directory_admin.go`).

- **No record, no write.** Each change is in Activity as started before it's made, and as done or failed after. If the first can't be written,
  nothing is changed. A password, a link or a token is never in Activity, a log or an error; a new link is in one answer, once.
- **A removal** is an Approval: Serendip refuses the person and ends their roles at once, and the approval reconciler removes them at the provider
  (approvals.md).
- **Changing one's own password** takes the old one, entered at the identity provider within 5 minutes ("The password again"), and signs the person out
  everywhere. The console and the CLI can do it.
- **`GET /v1/account`** has the person's own roles, their groups' too, so they need no right to read role assignments. `managedAt` is where their account
  is kept when that's another identity provider.
- **Another identity provider** may not be managed from here. Then these routes answer 501 and say where people are managed; blocking and signing out still work.

- **People and groups go by ID.** A name can be used again; an ID can't.
- **`PasswordLink`** puts a new stamp on the person, which ends an earlier link, then has ThunderID's flow make one. It works once, for 24 hours.
- **`ProviderManaged`** marks whoever controls ThunderID: anyone, or any group, given a role there, and a group inside such a group. Those groups can't be
  changed through Serendip, whoever asks. If ThunderID can't say who controls it, no group is changed.
- **ThunderID keeps group names escaped for HTML** (`R &amp; D`), in tokens too. The directory answers them as written.

### Blocking and signing out everywhere (spec 040 T008)

ThunderID 1.0.4 can't disable a person, and its tokens can't be called back. So Serendip keeps a `PersonAccess` for each person it matters for
(`blocked`, `signInStamp`), and `core/identity.Access` checks it on every request, from memory. It wraps the `Authenticator`, so the console, the CLI, the API,
MCP and an assistant's tokens all go through it. `POST /v1/people/{id}/block`, `unblock` and `signOut` set it, also while the identity provider doesn't answer: then only an Owner may.

- **Signing out everywhere** gives the person a new stamp. A token carries the stamp from its sign-in, and one renewed or exchanged from it carries the same,
  so all of them are refused (401) from the next request. Someone who was never signed out has no stamp, and any valid token of theirs counts.
- **Blocking** refuses the person whatever their token says, and gives them a new stamp too. Unblocked, they sign in again and have the roles and groups they had.
- **What's open ends at once:** console sessions, terminals, followed logs, chat answers and the person's AI runs.
- **The identity provider follows.** A reconciler ends the person's browser sign-ins there, and only then writes the new stamp to them; the other way round, a
  browser still signed in would get a token with the new stamp. `SignInsEnded` in the status says how it went. Until it's written, old tokens are refused and
  new sign-ins wait. It's looked at again each hour, and put back if someone changed it.
- **`serendipd` doesn't start** if it can't read who is blocked: it would let them in.
- **Another identity provider** has no stamp in its tokens. Blocking works the same; signing out everywhere ends the console's sessions, and other tokens last
  until they expire.

### Groups by ID (spec 040 T006)

`core/identity.Memberships` says which groups a person is in, for every request, an assistant's and an investigation's too, and for an open terminal's re-check.

- **Groups inside groups count,** as they do in ThunderID's tokens. 1.0.4 can't list the groups around a group, so the directory reads every group's
  members and keeps that for a minute (RP-377).
- **A reading is kept for 4 minutes,** so a change made in ThunderID counts within 5. A change made through Serendip (`Memberships.Managing`) drops the person's reading, so it counts from their next request.
- **ThunderID not answering:** the last reading counts for up to an hour, with a new attempt every 30 seconds. After that no group counts, only roles given
  to the person directly. Someone whose groups aren't known also can't give a role to a group through a limited delegation, since it might be their own.
- **The one-time move.** Before anyone is let in, `serendipd` turns the group names in role assignments into IDs, each with an entry in Activity by
  `system:group-ids` (`sqlite.MoveGroupAssignments`, marked in `group_ids`). If it can't, names in tokens go on counting and it tries again, so nobody loses access.
- **An assignment whose group doesn't exist,** or whose name two groups have, keeps the name and grants nothing. Its `PrincipalFound` condition is False, Access
  control says so, and the log lists them. A new group of that name brings it nothing.
- **Giving a role** to a group takes its ID; a name is a 400. Before the move has succeeded it's a 503.
- An Owner assignment to a missing group doesn't count as an Owner, so the last real one stays protected.

## Agent identities (spec 018)

An AI agent has its own identity from a **trusted agent issuer**, an
OIDC provider other than the human one. The first is WSO2 Agent Manager's
ThunderID, run beside Serendip (`specs/018-agent-manager-poc/findings.md`).

- **Configuration:** `SERENDIP_AGENT_ISSUERS`, comma-separated
  `alias=issuer|audience[|maxLifetime]`, for example
  `am-dev=http://default-idp.amp.localhost:8080|https://serendip.local/api`.
  - **A malformed entry stops startup.** So do a duplicate alias or
    issuer, and an issuer that is also the human issuer. The collision is
    checked again at identity setup, comparing URLs without a trailing
    slash.
  - **The alias** is 1–32 characters of a–z, 0–9 and `-`.
  - **The lifetime** defaults to 1 h and is capped at 24 h.
  - The issuer's discovery document and keys must be reachable from
    `serendipd` by name. In the POC on Windows that needed a hosts entry,
    because Go doesn't resolve `*.localhost` subdomains there.
- **Routing:** `oidc.IssuerRouter` reads a token's `iss` without trusting
  it, only to pick the verifier for exactly that issuer. That verifier
  then checks everything, and no other verifier is ever tried.
- **Agent tokens must:**
  - say `grant_type: client_credentials`, so a person's login token from
    the same issuer is refused;
  - carry `iat`;
  - live at most the maximum lifetime, plus 30 s of leeway;
  - carry the exact audience;
  - have a printable `sub` of at most 256 bytes.

  Their groups are ignored: group names belong to their issuer.
- **In the other direction,** the human verifier refuses a
  `client_credentials` token, because a machine is never a person.
- **The principal and the audit actor:**
  - The principal is `agent` with ID `<alias>/<sub>`, so the same `sub`
    from two issuers is two agents.
  - The audit actor is `agent:<alias>/<sub>`. API keys may use neither
    `agent:` nor `person:`.
  - Every audit row also records the agent's sponsor in `actor_sponsor`.
    If the sponsor can't be read, the request gets 503 rather than being
    recorded without one.
- **What a valid token grants: nothing.** Every agent in the issuer can
  get a token for Serendip's audience. Only role assignments give access,
  and agents have their own guardrails (`authorization.md`).
- **Not done:** managing agent issuers through the API, and creating
  agents from Serendip. A person's own assistant is not an agent identity:
  it acts for the person (next section).

## The CLI and AI assistants (spec 021)

ADR 0018, `docs/cli-and-mcp.md`, evidence in `specs/021-mcp-and-cli/`.

### CLI sign-in

- **Discovery:** the CLI needs only the server's address. It reads the
  identity provider from `/.well-known/oauth-protected-resource`
  (RFC 9728, `api/resource_metadata.go`, no credential needed), which
  also names the CLI and assistant clients in two extension members.
- **Flow:** authorization code with PKCE through the `serendip` client,
  received on `127.0.0.1:8250/callback`. Without a browser, or with the port
  taken, `login --no-browser` prints the link and takes the address pasted
  back (`state` checked). ThunderID 1.0.1 has no device grant, hence the
  paste-back.
- **Credentials** are kept in `credentials.json` in the user's configuration
  directory, the folder owner-only (an access list on Windows, 0700
  elsewhere), refreshed under a lock file because rotated refresh tokens are
  single-use. A sign-in goes only to the server it was made for, and plain
  `http` only to this machine unless `--insecure`.
- **`logout`** revokes the refresh token and deletes the file.
- **Scripts** use `SERENDIP_API_KEY` or `SERENDIP_TOKEN` from the
  environment, never a flag.

### Delegated principals (`Via`)

A person's AI assistant is **the person acting through an assistant**, not
a separate identity with its own roles.

- **The exchange:** `serendip mcp` exchanges the person's access token
  (RFC 8693) through the public client **`serendip-mcp`**. ThunderID keeps
  `sub`, `iss`, scope and groups, sets `client_id` and `aud` to the
  exchanging client, and issues no refresh token. The lifetime is
  `DelegatedTokenLifetime`, 5 minutes. No actor token is used, so there's
  no secret on disk.
- **The verifier** (`providers/identity/oidc`) takes `DelegateClients`,
  here `serendip-mcp`. A token for a delegate client must carry
  `grant_type` token-exchange, audience equal to the client, `iat`, and a
  lifetime of at most 1 hour (`MaxDelegatedLifetime`) plus leeway. It then
  yields the person with `Via` set to the client. A delegate client's
  token that isn't an exchange is refused, and so is a token exchanged for
  any other client. Serendip trusts the signed `client_id`, not `act`.
- **The principal:** `identity.Principal.Via`, copied to
  `policy.Principal.Via` and, in an Approval's `requestedBy`, to
  `PrincipalRef.Via`. Roles are never assigned to a `Via` principal
  (validation 400): they belong to the person.
- **Audit:** actor `agent:serendip-mcp/<sub>`, subject the person's `sub`,
  and the person as `actor_sponsor`, so the same audit row says who
  asked and through what.
- **Sign-out:** a revoked person session also stops new exchanges, so an
  assistant loses access within about 5 minutes (RP-021).
- **The client's declaration:** `serendip-mcp` is public and allows token
  exchange plus `authorization_code` (ThunderID refuses a public client
  with exchange alone, APP-1037). It is declared in a second bootstrap file,
  `71-serendip-mcp-client.yaml`, on fresh installs, and created when missing
  by the operator tool `cmd/serendip-identity-redirects` on existing ones.
  `serendipd` writes nothing else to the identity provider here (ADR 0015
  stays read-only for this client). Since spec 034 it does edit the
  `serendip` and `CONSOLE` clients' redirect URIs: the console's own, and
  those a change of domain moves sign-in to (RP-323; "The console's address at the identity provider").
  Fresh-install bootstrap is not verified yet (RP-022).
- **Not done:** which assistant it is (Claude Code, an IDE) is only a
  declared label; an actor token (`act`) isn't required or relied on.

## Open questions

- None outstanding. Thunder-as-default is covered by ADR 0006, which
  documents explicit fallback triggers to Keycloak rather than treating the
  default as permanent by inertia. Its first re-check (2026-10-17) kept the
  default. The project is now ThunderID at `github.com/thunder-id/thunderid`
  (it was `asgardeo/thunder` at 1.0.0).
