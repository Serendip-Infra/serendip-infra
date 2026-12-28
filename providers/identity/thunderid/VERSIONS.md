# ThunderID provider — version assumptions

ADR 0006 records why ThunderID is the Identity default; spec 015's plan.md
records how it is deployed.

| What | Pinned | Where |
|---|---|---|
| ThunderID chart | `oci://ghcr.io/thunder-id/helm-charts/thunderid` `1.0.4` (digest `sha256:923715c8d7bbd9650cd3deb8c7236bb0b772832c880b2e1c4f44aa61a950b581`) | `values.go` (`Chart`, `ChartVersion`) |
| ThunderID image | `ghcr.io/thunder-id/thunderid:1.0.4` | `values.go` (`ImageTag`) |
| Gateway API HTTPRoute | `gateway.networking.k8s.io/v1` | `route.go` |

Bump the chart and image together: chart 1.0.4's `appVersion` is 1.0.4.

**1.0.1 to 1.0.4** (spec 035 T050, 2026-12-28), for GHSA-h4pq-w7fg-3843, GHSA-px55-g4c7-3v6v and GHSA-xw75-h8hg-5phh:
the charts differ in version fields only, the shipped bootstrap defaults are identical, and no database script
changed. A live upgrade kept the keys, tokens, sessions and accounts. The facts below were found on 1.0.1.

## Facts confirmed against chart and image 1.0.1 (spec 015 T001 spike)

- The setup job, the admin-credentials Secret (when generated), the
  bootstrap ConfigMap and the three PVCs (database 1Gi, certs 16Mi, secrets
  16Mi) are `pre-install` hooks. `helm upgrade --install` on an existing
  release re-renders configuration and does not re-seed.
- The certs PVC (`/opt/thunderid/config/certs`) holds the per-install signing
  keys (RSA `signing.*`, ECDSA `ecdsa-signing.*`) and `crypto.key`. The
  JWKS is unchanged across a pod restart.
- `bootstrap.scripts` files are mounted next to the shipped ones in
  `/opt/thunderid/bootstrap/` and imported once, in name order. The shipped
  `01-default-resources.yaml` creates:
  - the default OU `01900000-0000-7000-8000-000000000001`;
  - `default-flow` (`…061`);
  - the `CONSOLE` client;
  - the admin user, whose `sub` is a UUID (`…030`) and `username` is
    `admin`.
- Access-token claims come from
  `inboundAuthConfig[].config.token.accessToken.userConfig.attributes`.
- Access tokens are `typ: at+jwt`, RS256 by default, `aud` = client ID, and
  carry `client_id`. ID tokens are `typ: JWT` with no `client_id`.
- `iss` equals `configuration.server.publicUrl` exactly. Discovery builds
  every endpoint from it, never from the request Host.
- The login flow: `/oauth2/authorize` → `/gate/signin` (SPA) →
  `POST /flow/execute` → `POST /oauth2/auth/callback` → redirect with code.
  The SPA also calls `/flow/meta` and `/design/resolve` (unauthenticated).
- The chart's own `httproute` block can only route `/`, which would expose
  `/console` and the management APIs. Serendip renders its own HTTPRoute.
- That route matches the listed exact paths under `/oauth2`, `/flow` and
  `/design`, plus the prefixes `/.well-known` (discovery) and `/gate` (the
  sign-in page and its assets). See spec 018 T001. A `/oauth2` prefix would also expose
  `/oauth2/introspect`, `/oauth2/dcr/register` and `/oauth2/par`, which
  reach ThunderID's own checks. `/oauth2/auth/callback` must stay
  routed, because the sign-in page POSTs to it. Logout uses
  `/oauth2/logout` and `/oauth2/logout/callback`. Management paths
  (`/users`, `/groups`, `/agents`, `/resource-servers`, `/flows`,
  `/design/themes`, …) are bare top-level paths, so they are never
  matched.
- A `system`-scoped admin token for the management API needs the `CONSOLE`
  client plus `resource=https://localhost:8090/mcp` (RFC 8707). Without it,
  authorize fails with `invalid_target`.

## The directory (spec 018, ADR 0015)

- **The management API answers only with the `Authorization` header,**
  which the Service proxy strips. `Directory` reaches it through
  `kubernetes.Client.ServiceDialer`, a port-forward.
- **The login:** `Directory` logs in as `admin` with `managementToken`.
  The token's `expires_in` is 3600, and a refresh token is issued but not
  used.
- **Endpoints used:**
  - `GET /users?limit=100&offset=`, which returns `{totalResults, users:
    [{id, attributes: {username, name, email, sub, …}}]}`;
  - `GET /groups?limit=100&offset=`;
  - `GET /users/{id}/groups`, the direct groups.
- **`filter` supports `eq` only,** so substring search pages through at
  most 1,000 entries client-side.
- **`attributes.sub` is the username, not the token `sub`.** The user
  `id` is the `sub`.

## Measured footprint

T001, unthrottled kind node: about 11.5 MiB working set and about 0.2 mcores
idle. The simulated-T470 figure is about 10.7 MiB and 0.2 mcores (spec 015 T008), in
`profiles/edge-1/bench/002-edge1-footprint.md`.

## Known limits

- The RSA signing certificate is valid for 365 days. What ThunderID does at
  expiry is unknown.
- Plain HTTP (`httpOnly: true`) is acceptable only on `localhost`, or
  behind the gateway's TLS (spec 034).

## An https issuer (spec 034 T004, verified on 1.0.1)

- **`configuration.server.publicUrl` is the only value to change.**
  `gate_client`'s scheme, host and port default to it, `gate-config.js`
  and `console-config.js` (`resource_identifier: <publicUrl>/mcp`) follow,
  and `jwt.issuer` stays empty, so `iss` follows too. `httpOnly: true`
  stays when Envoy terminates TLS. `helm upgrade` restarts the pod itself.
- authorize redirects to `https://<host>:443/gate/signin`: the default
  port is written out. ThunderID sends no `Strict-Transport-Security`:
  the route `serendip-identity` adds it over https (spec 034 T021).
- **The `CONSOLE` client's redirect URI stays `<publicUrl at
  install>/console`**: a later `publicUrl`, with the pod restarted, left it
  unchanged (bootstrap files are pre-install hooks, imported once, see
  above). A sign-in with `<new publicUrl>/console` is refused ("Invalid
  redirect URI") and the old one keeps working. Adding the new URI through
  `PUT /applications/{id}`, as for the `serendip` client, is expected to
  fix it; not yet tried (spec 034 T012 does).
- **ThunderID refuses tokens from another issuer:** userinfo answers 401
  `invalid_token`; token exchange answers "The subject_token issuer is not
  registered as a trusted token exchange issuer"; a refresh token minted
  under the https `publicUrl` was `invalid_grant` once `publicUrl` was back
  to the old one (that direction only was tried).
- `passkey.allowed_origins` stays the chart's `https://localhost:8090`;
  passkeys aren't used.

## Console redirect URIs (spec 016, verified on 1.0.1 by the T001 spike)

- **Management access:** obtained by driving the default sign-in flow
  (`/oauth2/authorize` → `/flow/execute` ×2 → `/oauth2/auth/callback` →
  `/oauth2/token`) as the built-in `CONSOLE` client, with
  `scope=openid system` and `resource=https://localhost:8090/mcp`. Both
  values are 1.0.1 defaults. Without `resource`, authorize fails with
  `invalid_target`.
- **The credentials step:** action ID `action_001` in the default
  authentication flow.
- **Updating the client:** `GET`/`PUT /applications/{id}`. PUT replaces
  the whole document, so the full fetched document is sent back. Apps
  imported from bootstrap files are editable
  (`declarative_resources.enabled: false`).
- **Refresh tokens:** rotation is on (`renew_on_grant`,
  `revoke_previous_on_renew`), with a lifetime of 86400 s. Replaying an
  old refresh token revokes the whole family.
- **Logout and revocation:** `/oauth2/logout` accepts `client_id`
  without `id_token_hint`. Post-logout URIs match exactly.
  `/oauth2/revoke` accepts a public client by `client_id`.

Any of these may change in a minor release; re-verify them on an upgrade.


## AI assistants through token exchange (spec 021, verified on 1.0.1)

- **Token exchange (RFC 8693) works from a public client** (T001). The
  exchanged token keeps the person's `sub`, `iss`, scope and groups; its
  `client_id` and `aud` are the exchanging client, and `grant_type` is
  `urn:ietf:params:oauth:grant-type:token-exchange`. Asking for more scope
  is silently dropped. No refresh token is issued.
- **Lifetime** is the exchanging client's access token `validityPeriod`
  (`serendip-mcp`: 300 s, `DelegatedTokenLifetime`).
- **Revoking the person's refresh token** (logout) makes ThunderID refuse
  further exchanges of their tokens ("Invalid subject_token"): it revokes
  the token family.
- **`act` appears only with an `actor_token`,** which needs a confidential
  client. Serendip doesn't use it: the signed `client_id` marks delegation.
- **A public client can't have token exchange as its only grant** (APP-1037,
  "native flow not allowed for single-page applications"), so
  `serendip-mcp` also allows `authorization_code`. serendipd refuses a
  `serendip-mcp` token that isn't from an exchange (verified live, T004).
- **Fresh installs** declare `serendip-mcp` in a second bootstrap file,
  `71-serendip-mcp-client.yaml`, imported after the `serendip` client.
  **Not yet verified on a fresh install:** check on the next one.
- **Existing installs** get it from `cmd/serendip-identity-redirects`,
  which creates it when missing and never changes it when present
  (verified live, T004: created once, not duplicated on a second run).

## The sign-in page's application logo (verified on 1.0.1, 2026-12-06)

- An application's logo is its top-level `logoUrl` (management API and
  bootstrap file alike): a URL of at most 2048 characters. The sign-in
  page shows it above "Sign In" ("Application logo"); one logo serves
  the light and dark themes.
- The sign-in page's CSP (`/gate/`) allows `img-src 'self' data:`, so an
  image from another origin is blocked. Serendip's logo is therefore a
  `data:image/svg+xml;base64,…` URI (`logo.go`). ThunderID accepted it
  through `PUT /applications/{id}`, and the page rendered it (kind,
  `serendip-t018`).
- The ThunderID mark and slogan on the page's left side are ThunderID's
  own branding (Gate's static assets and runtime config), not the
  application's. An application with a theme or a layout that isn't empty
  shows neither (1.0.4, below).

## The sign-in page's design (verified on 1.0.4, 2026-12-28)

- `/design/themes` and `/design/layouts`: `GET` lists them, `POST` creates one
  and answers its `id`, `PUT /{id}` replaces it. An application uses them
  through its top-level `themeId` and `layoutId`.
- `GET /design/resolve?type=APP&id=<application>` answers without
  credentials, with the theme's and layout's content; 404 when the
  application has neither.
- A layout's `head.stylesheets` takes inline CSS, which the page adds
  under its CSP nonce. Keys it doesn't know are kept and answered.
- `POST /i18n/languages/{language}/translations/ns/{namespace}/keys/{key}`
  sets a text for every application, over the one there (an upsert, read
  in the source).
- The page follows the computer's light or dark; its own button overrides it.
