# Hardening backlog (best-practices review, 2026-12-24)

Status: **the list of what needs fixing before v1 GA.** It becomes **spec
039, the pre-GA tightening** (epic #643), a separate spec after spec 035 (Hardening
and console gaps). Spec 035 takes five console items from here, because its
console overhaul rewrites the same files: B3, P2, P3, P4 and P12 (the user,
2026-12-26). When 039 starts, these items feed its spec → plan → tasks as
usual. Anything left out of 039 goes to the risk register with its
reason. Nothing here is fixed earlier unless the user asks.

The spec 034 items (§2) are checked during spec 034's own tasks. Anything
that changes 034's plan comes as an amendment for approval. Whatever 034
doesn't take moves to 039.

Source: the user's cross-project checklist
(`~/.claude/skills/best-practices/SKILL.md`, built from the reels they
collected), checked against the code on `spec-034` at `283ec99` by three
read-only audits (API security, store and reliability, console and CI).
The main findings were re-read in the code before being listed. Line
numbers are from that commit.

Size: S = under an hour, M = a task, L = a spec-sized piece.

## 1. Bugs (not in the risk register): first in 039

| # | Finding | Where | Fix | Size |
|---|---|---|---|---|
| B1 | **A resync drops every ref past the queue's 256 slots.** `resyncAll` runs on the goroutine that drains `workCh` and sends with `default:`, so once 256 refs are queued the rest are skipped. A kind with more than 256 resources never resyncs its tail. Only an event wakes them | `core/reconcile/engine.go:87,169,210-229` | Collect the resync's refs into a pending set the loop works through (deduped), not the bounded channel | M |
| B2 | **The Kubernetes client has no dial, TLS-handshake or response-header timeout.** One reconcile waits for its caller's context only. The engine is one goroutine, so a hung API server stalls every kind. The JWKS fetch goes through this client with no deadline and holds `fetchMu`, so sign-in can stall too | `providers/kubernetes/client.go:110`; `verifier.go:280` | Set `DialContext`, `TLSHandshakeTimeout` and `ResponseHeaderTimeout` on the Transport (not `Client.Timeout`, which would cut watches and log streams). Give the JWKS fetch its own deadline | S |
| B3 | **Fixed in spec 035 (T011, 2026-12-26).** **Prototype pollution in the schema form.** The guard checks the whole property name, so a schema property `__proto__.x` passes. `set()` then splits on `.` and writes to `Object.prototype`. The schema comes from the server (a component type), so the reach is small | `ui/src/lib/schemaForm.ts:79,86-97` | Check every path segment in `get()`/`set()`, or reject names containing `.` | S |
| B4 | **Git-source SSRF.** A Component writer can name any https host or IP. serendipd fetches `/info/refs` from it with a client that has no address check, with a Secret's credentials attached if the caller can name one | `providers/build/openchoreo/builds.go:42`; `core/resource/build.go:160` | Reuse `core/notify`'s dial-time address guard | S |
| B5 | **A malformed `SERENDIP_API_KEYS` entry is logged in clear.** For example, a key typed without `:actor` lands in the journal | `cmd/serendipd/main.go:795` | Log the entry's position, never its text | S |
| B6 | **5xx answers can carry `err.Error()` text** (store or provider internals) | `api/graph_handler.go:62`, `api/registry_handler.go:67`, `api/handler.go:368`, `api/authorization_handler.go:615` | Use `writeStoreErr`'s pattern: a generic detail for 5xx, the error in the log with the request ID | S |
| B7 | **There's no panic-recovery middleware.** net/http drops the connection with no problem body. A panic in a goroutine a handler starts (the log stream) stops serendipd | `api/runtime_handler.go:358` | A recover middleware that logs and answers a problem with the request ID, plus a recover in handler-started goroutines | S |

## 2. Spec 034 (in flight): checked during its tasks

| # | Finding | Proposal |
|---|---|---|
| H1 | **Decided in T011 (2026-12-25): accepted as RP-321, PROXY v2 deferred.** kgateway 2.4.6 can send it (`BackendConfigPolicy`), but behind ServiceLB or a NodePort Envoy sees only the node's address, so T019 checks what arrives on the L480 first. **After the passthrough, every browser arrives from Envoy's address.** The per-IP sign-in limit (10/min, burst 20, `api/console.go:133`) becomes one bucket for everyone: anyone on the LAN or tailnet can block every sign-in. Audit source IPs all read Envoy too. A passthrough can't add `X-Forwarded-For` (the TLS isn't opened) | PROXY protocol v2 from the gateway to serendipd's TLS listener, accepted only from the gateway's addresses. Ask `oss-researcher` whether kgateway 2.4.6 can send it on a TLS passthrough route. Otherwise key the limit on something else, and record the shared bucket in the risk register |
| H2 | **Done in T011 (2026-12-25):** `MinVersion` TLS 1.2, no `CurvePreferences` (`cmd/serendipd/consoletls.go`). **Checked in T019 (2026-12-26, Go 1.24's client, offering `X25519MLKEM768` alone):** the console (`serendipd`) agrees; sign-in and apps (kgateway 2.4.6's Envoy) refuse it, so Envoy doesn't offer the post-quantum group by default. Open: offer it at the gateway, if kgateway's listener TLS options allow (`specs/034-https/testdata/t019-tls.txt`). **The new TLS listener (`cmd/serendipd/https.go`)** | Set `MinVersion`. Don't set `CurvePreferences`, so Go 1.26 offers the post-quantum hybrid `X25519MLKEM768`. Add the check to T019's live run: `openssl s_client -connect lab.serendipinfra.com:443 -brief -groups X25519MLKEM768` (needs OpenSSL 3.5+ on the client), and the same against a `*.lab` name to see what Envoy offers |
| H3 | **Done in T011 (2026-12-25):** every answer over the TLS listener carries `max-age=31536000` (`api/hardening.go`, `hstsOverTLS`). **`identity.D`'s done in T021 (2026-12-26):** T012 had left it out; the route adds it over https (`providers/identity/thunderid/route.go`, `specs/034-https/testdata/t021-hsts.txt`). **HSTS** is planned for `identity.D` (plan decision 7). serendipd's own responses at `D` carry only the console headers today (`api/hardening.go:33-44`; `/v1` gets `no-store` and `nosniff`) | Send HSTS from serendipd on the TLS listener too |
| H4 | **The domain sends no mail**, so anyone can spoof `@serendipinfra.com` | At T019, beside the CAA record (a user action at Cloudflare): `TXT v=spf1 -all` on the apex, `_dmarc TXT "v=DMARC1; p=reject"`, and a null MX (`MX 0 .`). Change them if mail is ever sent from the domain. The docs' "Network safety" list can recommend the same for any own domain |

## 3. Security (039)

| # | Finding | Proposal |
|---|---|---|
| S1 | **Failed bearer and API-key auth have no rate limit**, and neither does the API in general. There are no `RateLimit-*` headers | Rate-limit failed auth per source and per key prefix, and the API per actor. Answer 429 with `Retry-After` and `RateLimit-*` |
| S2 | **Resource names only need to be non-empty** (`core/resource/validate.go:35-37`): no length, control-character or bidi rules, and look-alikes (Latin `web`, Cyrillic `wеb`) are two names | A name rule: length cap, no control or bidi characters, NFC-normalized. Consider a confusables check |
| S3 | **Projects, Applications, Environments, Orgs and Teams have no unique name key**, and there are no idempotency keys, so a retried POST creates a duplicate (`server.go:474-477`) | Mirror Azure: a name is unique within its parent scope, and a create by name is idempotent (ARM PUT). Or support `Idempotency-Key` on POST |
| S4 | **Generic lists are unbounded**, and `Store.List` decodes the whole kind, then filters in Go (`store.go:187-212`, `handler.go:242`). Only approvals have a cursor | Cursor paging with a page-size cap on every list (Azure: `nextLink`). This revisits RP-017 |
| S5 | **Static API keys are kept in plaintext in an env var** and looked up in a map (`middleware.go:205`) | Store a hash, compare in constant time, and give keys a prefix so they can be identified and rotated |
| S6 | **The AI base URL (Owner only) has no SSRF guard**, and the connection test echoes the endpoint's response text (`wiring.go:877`, `ai_handler.go:363`) | Reuse the notify guard, with a loopback/LAN opt-in for local models. Trim the echoed text |
| S7 | **`SERENDIP_ADDR` defaults to `:8080`**, every interface, plain HTTP (`main.go:92`). The installer sets `127.0.0.1:8088`, so this affects manual runs only. With the global setup-code lockout (RP-289), anyone on the LAN can block a fresh install's setup | Default to loopback |
| S8 | **Status codes:** `POST /v1/ai/connection/test` answers 200 with an error inside (`ai_handler.go:361-371`), while a channel test answers 422/502 | Make the two agree |
| S9 | **Exposure check of a real node** (Kubernetes NodePorts and ServiceLB bypass a host firewall, like Docker's ports bypass UFW) | `nmap -p- -sV` the L480 from the LAN and over Tailscale (only nodes we own). Every open port is either documented as expected or closed |
| S10 | **Thunder's own sign-in settings** (lockout, reset-link expiry, MFA code reuse) were not checked | Check and document them in `identity.md` |
| S11 | **A threat model file** | `docs/threat-model.md`: every way in (console, `/v1`, MCP, the agent channel, the gateway, node ports, webhooks out, git and S3 fetches), with a risk rating and the test that proves each control |
| S12 | **Closed by spec 040 (2026-12-29).** `serendipd` has a credential of its own (T003), so the administrator changes their password on *Your account* or with `serendip account password`; a forgotten one is `serendipd break-glass reset-password`; ThunderID's console opens privately with `serendipd identity console` (T012). How: `docs/guides/people-and-groups.md`, `identity.md`. **Left to do:** the L480 gets it with its next update, and its password changes then. *As found:* **There's no supported way to change the first administrator's password after setup.** `serendipd` signs in to ThunderID's management API as that administrator, reading the password from the Secret `serendip-identity/serendip-identity-admin` (the live directory, the HTTPS switch, platform backups), so a change made in ThunderID alone breaks those, and nothing changes both. Found in spec 034 T019 (2026-12-26), when the L480's password reached a chat and had to change. **No browser path either (2026-12-26):** the gateway routes only ThunderID's sign-in paths, never its admin console (`providers/identity/thunderid/route.go`), and a port-forward's console sign-in returns to `https://identity.D/console`, which isn't routed; so on an HTTPS install the console can't be used at all, and `identity.md`'s "add more people in ThunderID's own console" needs checking too. **Decided 2026-12-26:** the L480's password waits for this item (low risk: LAN and Tailscale only), no one-off script | A supported change, Owner only, through the API, CLI and console: set it in ThunderID through its management API, then the Secret, audited without the value (Azure analogue: a VM's "Reset password", VMAccess). Better still, stop depending on a person's password: give `serendipd` its own management credential in ThunderID (a client-credentials app), so the administrator's password is theirs alone (Azure: automation runs as a managed identity, not as a user). Then change the L480's password. Size M |
| S13 | **The internal CA has no name constraints** (RP-337): it signs whatever domain the setting names, and people are asked to trust its root on their machines and phones. Since spec 034 T022 only an Owner (or their assistant) chooses the domain | Constrain the root to the install's domains (a domain leaving them needs a new root, trusted again), or keep the root offline and issue a name-constrained intermediate per domain. Decide with CA rotation (RP-208, RP-339). Size M |

## 4. CI and supply chain (039)

All in `.github/workflows/ci.yml` unless noted.

- `govulncheck ./...` in the Go job, and `pnpm audit --audit-level high`
  in the UI job (ADR 0012 already makes the audit part of verification).
- A one-off `gitleaks` scan of the whole history (981 commits), then
  gitleaks in CI. The current tree's matches are test fixtures only.
  `profiles/edge-1/bench/observability-load/signoz-query.env` holds the
  SigNoz chart's default password (fine, but say so in the file).
- `persist-credentials: false` on both checkouts (`:24,47`).
- `timeout-minutes` on both jobs.
- `cancel-in-progress: ${{ github.event_name == 'pull_request' }}`, so
  main runs aren't cancelled (`:15-17`).
- `cache: pnpm` on `setup-node` (`:48-50`).
- Skip the Go and UI jobs on docs-only changes with a path filter.
  Prefer a filter step that still reports success, because branch
  protection after GA will make the checks required.
- A `go mod tidy` diff check. Optionally staticcheck through `go run`.
- Pin actions to commit SHAs (Dependabot keeps SHA pins updated).
- The contrast check (`ui/scripts/check-contrast.mjs`) in the UI job.
- Release signing and an SBOM are already planned for after GA
  ("releases" in `docs/PROGRESS.md`).

## 5. Performance, low-spec tier first (039)

| # | Finding | Proposal |
|---|---|---|
| P1 | **No compression.** The console's 176 KiB gzip budget is shipped uncompressed, and so is `/v1` JSON | Gzip at build time (Vite output plus the stdlib) and serve by `Accept-Encoding`. Brotli would need a dependency and an ADR |
| P2 | **Moved to spec 035 (2026-12-26, its item 45).** **The console fires the same request several times**: `/v1/nodes` 3× on Alerts, `/v1/readiness` per `useOptional`, `/v1/session` again on Incidents | A shared in-flight cache in `usePoll` (no new dependency) |
| P3 | **Moved to spec 035 (2026-12-26, its item 45).** **There's no ErrorBoundary.** After an upgrade, an open tab asks for an old lazy chunk, gets a 404, and the whole console goes blank | A boundary that offers a reload (and reloads once on a chunk-load error) |
| P4 | **Moved to spec 035 (2026-12-26, its item 45).** **The log view renders up to 5,000 rows with `key={i}`**, so every new line re-renders all of them (`LogView.tsx:33`, `Runtime.tsx:197`) | Stable keys plus windowed rendering, or a lower rendered cap |
| P5 | **SQLite pragmas run with `Exec` on the pool**, so a replaced connection loses `busy_timeout` (`conn.go:27-31`) | Put the pragmas in the DSN (`_pragma=`), as bench-edge1 already does |
| P6 | **`EverAssignedRole` runs `json_extract` over every RoleAssignment audit row**, and the audit log is never pruned (`principals.go:186-190`, RP-003). With one connection, a long read blocks every write | A derived table or an expression index |
| P7 | **Each Build lists every Build** (`build.go:374,406`), which is O(n²) per resync. The resync lister decodes full rows to get IDs (`packages.go:424`). Cascade delete makes one query per node (`store.go:773`) | Index or batch them |
| P8 | **Kubernetes `List` has no paging and no body cap** (`client.go:342-356`), unlike `GetRaw`'s 8 MiB | `limit`/`continue` paging plus a cap (memory on the 8 GB L480) |
| P9 | **Backoff without jitter:** the engine goes 2→8 s, the agent polls a fixed 30 s, and its report retries double (`engine.go:286-310`, `agent/run/loop.go:443-481`) | Add jitter, so a node pool's agents don't poll in step |
| P10 | **HTTP shuts down last** (`main.go:531`), so writes after the engine stops wait for the next start's resync | Stop taking requests first |
| P11 | **serendipd has no request log or levels** (`log.Printf`), no `/metrics` and no tracing | Belongs to the open "Serendip's own logging" item: `slog` plus a request log (method, path, status, duration, request ID), then opt-in metrics on loopback |
| P12 | **Moved to spec 035 (2026-12-26, its item 45).** **Loading is the text "Loading X…"** (`States.tsx:34-39`), so a table's space jumps when the data arrives | A static skeleton (rows in the table's shape) in `LoadingState`, with no shimmer, so it keeps `ui/DESIGN.md`'s rule that only the spinner moves |

## 6. Later, on a trigger

- **If serendipd ever runs active on more than one node** (the `--role`
  split): in-process mutexes and the file lock (`storelock.go:18`) stop
  being enough. It would need a Kubernetes Lease **plus a fencing token**
  that the store checks, so a paused old leader's late writes are
  refused. Don't build consensus: the K3s etcd already has it.
- **The vault owner mark** (RP-272): a conditional PUT (`If-None-Match:
  *`) closes the race, wherever the S3 target supports it.
- **The PostgreSQL capability (after GA, item 3):** pool through
  CloudNativePG's `Pooler` (PgBouncer), set `shared_buffers`/`work_mem`
  per hardware tier (`work_mem` counts per sort, per connection), and
  turn on `pg_stat_statements`. If row-level security is ever offered,
  views need `security_invoker`.

## 7. Already done (don't redo)

- **Console and API:** CSP `'self'`, frame-ancestors none, nosniff,
  Referrer-Policy, COOP. The session cookie is HttpOnly, SameSite=Strict,
  and Secure on https, with its ID stored as SHA-256. CSRF uses a header
  plus an exact Origin match. No CORS headers at all. A sign-in rate
  limit, and a setup-code lockout. Forwarding headers are ignored.
  `crypto/rand` everywhere, and constant-time compares for codes and
  state. The JWT algorithm allow-list is tied to the key type. Problem
  JSON with a request ID. Server timeouts and a 1 MiB body cap. No
  template parsing of values. No WebSockets. No pprof. Outbound webhooks
  are signed, and the notify client has an SSRF guard.
- **Store:** compare-and-swap on `resource_version`, UNIQUE keys on most
  kinds, atomic counters, transactions for join, setup and approvals,
  `VACUUM INTO` backups, retention for alerts, incidents, deliveries,
  costs and investigations, graceful shutdown, slow work in Jobs and
  workers, and no `SELECT *`.
- **Console:** route-level code splitting with a size budget in CI,
  self-hosted fonts, no third-party scripts, a debounced typeahead,
  streamed AI answers, no HTML sinks, http(s)-only links, and immutable
  caching for hashed assets.
- **Platform:** spec 034's HSTS, CAA, wildcard (it hides app names from
  CT logs), `__Host-` cookie and nothing-inbound posture. The L480 is
  key-only SSH and reached over Tailscale. small-3 uses an odd number of
  etcd members. Spec 038's backups are restore-tested. Spec 030 covers
  spend, and spec 024 covers alerting.

## 8. Not applicable here, and why

- **CDN, Redis, SSR or edge rendering, speculation rules, image formats:**
  a self-hosted console on one node with no images. Caching and
  compression (P1) cover what's left.
- **Row-level security, PgBouncer, Postgres tuning:** the control plane is
  on SQLite (see §6 for the PostgreSQL capability).
- **ReDoS and XXE:** Go's `regexp` is linear-time, and `encoding/xml`
  doesn't resolve external entities.
- **Padding oracle:** no CBC anywhere.
- **Password hashing, bcrypt's 72 bytes, reset links, MFA:** serendipd
  stores no passwords. Thunder owns them (S10 checks its settings).
- **SAML, GraphQL alias brute force, card data:** not used.
- **Motion, transitions and marketing effects:** `ui/DESIGN.md` already
  decides this: the console is "an operator's tool", and its only motion
  is the progress spinner, with none under `prefers-reduced-motion`. Of the
  UX rules, the 400 ms target applies (P2, P12). There are no modals, so
  "stage the focus" has nothing to apply to. Fitts's and Hick's laws need
  a look at the screens themselves, not the code: a candidate for spec
  035's console gaps.
