# Secrets

This document describes the Secrets & PKI capability
(`capability-model.md:40`) as it actually exists today: spec 008's
OpenBao deployment foundation (init/unseal, credential custody, KV v2
mount lifecycle, Service-proxy reachability) plus spec 009's real
capability built on top of it (the `Secret` resource kind, the
`SecretsProvider` interface, `SecretReconciler`, and the `api/`
value-read/write surface), spec 026's secret variables, and spec 036's
TLS and workload identity (ADR 0030). ADR 0009 remains the authoritative decision
record for *why* OpenBao and *why* the foundation's implementation
constraints — this doc adds the supporting detail ADR 0009
intentionally kept out of scope (exact manifests, lifecycle mechanics,
file paths, and now the real capability's design).

The split below ("Deployment model" through "Service-proxy
reachability") is spec 008's foundation — same shape as specs 005+006
(Kubernetes access foundation) vs. spec 007 (the real Storage
capability). "The `Secret` resource kind" onward is spec 009, the real
capability.

## Deployment model

OpenBao runs as a **standalone** instance (ADR 0009: not `-dev`, not
HA/Raft) in the `serendip-system` namespace (shared with
`providers/storage/localpath`), built directly via the existing generic
`providers/kubernetes.Client` — **no Helm**, same precedent spec 007
set. `providers/secrets/openbao.Deployer.Ensure` server-side-applies
(field manager `serendip`, spec 014; `provider-model.md`), in dependency
order, so a changed image rolls the StatefulSet and an object deleted by hand
is recreated on the next setup (until spec 014 these were create-if-missing
only):

1. **Namespace** `serendip-system`.
2. **TLS objects** (spec 036, below): cert-manager Issuers and
   Certificates for the internal CA and OpenBao's certificate. `Ensure`
   waits for cert-manager first, then for the `openbao-tls` Secret.
3. **ConfigMap** `openbao-config` — one key, `server.hcl`:
   ```hcl
   storage "pebbledb" {
     path = "/openbao/data"
   }

   listener "tcp" {
     address       = "0.0.0.0:8200"
     tls_cert_file = "/openbao/tls/tls.crt"
     tls_key_file  = "/openbao/tls/tls.key"
   }
   ```
   Storage backend is **`pebbledb`, not `file`** — OpenBao 2.7.0
   removed the `file` backend entirely (`unknown storage type file` is
   a genuine fatal startup error, confirmed upstream via issue #4077/PR
   #4088). `pebbledb` is the documented non-HA, single-node durable
   replacement; nothing else about the deployment shape changes.
   The listener is TLS only since spec 036: plain HTTP gets a 400 and
   no data. **No `disable_mlock` directive at all** —
   OpenBao 2.7+ removed `mlock` entirely, and that directive is now a
   fatal startup error, not a no-op.
4. **PVC** `openbao-data` — 1Gi, `ReadWriteOnce`, no
   `storageClassName` set (picks the cluster's default, K3s's bundled
   `local-path`, standard `WaitForFirstConsumer` dynamic provisioning —
   untouched). This works here, unlike `providers/storage/localpath`
   bypassing the provisioner entirely: the StatefulSet's Pod is a real
   consuming Pod that triggers scheduling-driven binding, so no
   workaround is needed.
5. **Service** `openbao` — ClusterIP, port 8200. **Cluster-internal
   only** — no NodePort, no Ingress, nothing external in this spec.
6. **ServiceAccount** `openbao` and the ClusterRoleBinding
   `serendip-openbao-tokenreview` (spec 036: Kubernetes auth reviews
   pods' tokens with it). On Cilium, also the CiliumNetworkPolicy
   `serendip-openbao-ingress`, before the StatefulSet ("Workload
   identity (spec 036)" below); elsewhere a leftover one is deleted.
7. **StatefulSet** `openbao` — 1 replica, image
   `quay.io/openbao/openbao:2.7.1`, runs as the `openbao`
   ServiceAccount, mounts the ConfigMap at `/openbao/config`, the PVC at
   `/openbao/data` and the `openbao-tls` Secret (read-only) at
   `/openbao/tls`. `BAO_ADDR=https://127.0.0.1:8200` and
   `BAO_CACERT=/openbao/tls/ca.crt` let `bao` commands run in the pod. Container `args`
   is just `["server"]` — relying entirely on the official image's
   entrypoint default (`bao server -config=/openbao/config "$@"`).
   This looks redundant but is load-bearing: an earlier version also
   passed `-config=/openbao/config` explicitly to "match the
   entrypoint exactly," which instead made the flag appear twice in
   the final command line and, since `-config` in directory mode
   scans/merges every config file in the directory, bound the TCP
   listener twice in the same process — a deterministic crash on first
   boot (`bind: address already in use`), reproduced identically on
   two unrelated clusters (K3s and `kind`). A `startupProbe`
   (`tcpSocket`, 2s period, 30 failure threshold — generous for
   PebbleDB's WAL replay on cold hardware) and a `preStop` (5s sleep,
   so an in-Pod container restart fully releases port 8200 before
   rebinding) mirror `openbao-helm`'s own convention for this class of
   restart race. Resource requests/limits (`100m`/`128Mi` requests,
   `250m`/`512Mi` limits) are a **conservative estimate, not an
   OpenBao-official minimum** — no such minimum exists for
   standalone/pebbledb mode; revisit once real T470 measurement exists
   (`profiles/*/bench/`), same "measure, don't assume" discipline ADR
   0006 applied to Thunder.

`Ensure` does not return once the StatefulSet object exists — it polls
the StatefulSet's status (2s interval, 90s timeout) until it has rolled
out: the controller has seen the new generation, and the one Pod is the
updated one and ready. Without this, the caller's subsequent bootstrap call
always raced a Pod still pulling its image or replaying PebbleDB's WAL
and crashed on a "no endpoints available" 503.

## TLS (spec 036)

OpenBao serves TLS only (spec 036 plan decision 13). cert-manager,
installed by the application platform's setup, issues the certificate;
`providers/secrets/openbao/tls.go` applies, in `serendip-system`:

- Issuer `serendip-selfsigned`, which signs only the CA;
- Certificate `serendip-internal-ca` (the CA: ECDSA P-256, 10 years,
  `rotationPolicy: Never`, so what it signed still chains after it
  renews) and the CA Issuer of the same name;
- Certificate `openbao-tls`: the names `openbao`,
  `openbao.serendip-system`, `….svc` and `….svc.cluster.local`, plus
  `127.0.0.1` for in-pod commands; 1 year, renewed 30 days before it
  ends, with a new key each time. Its Secret holds `tls.crt`, `tls.key`
  and the CA as `ca.crt`.

**Waiting for cert-manager.** The Secrets setup starts at once, before
the application platform has installed cert-manager. While cert-manager's
API is missing (404) or its webhook doesn't answer (5xx), the setup
reports `SettingUp` with "waiting for cert-manager: …" and tries every
5 s. There is no plain-HTTP fallback (RP-207).

**Renewal.** OpenBao reads its certificate files only at start and on
`SIGHUP`. `CertReloader`, started once the Secrets setup succeeds, reads
the `openbao-tls` Secret once a minute. When it differs from the
certificate OpenBao serves (a TLS handshake through a port-forward) and
the mounted file already holds it, it runs `kill -HUP 1` in OpenBao's pod
through `pods/exec`. There's no roll and no outage; checked by a forced
renewal on `serendip-t018` (`specs/036-workload-identity/testdata/t005-live.txt`,
RP-206). While a check fails, the `secrets` capability stays ready with
reason `CheckFailing` and the error, in `GET /v1/readiness`.

**The CA.** `Deployer.CACert` reads it from the `openbao-tls` Secret;
the Provider gives it to pods through `SignIn`, and `CertReloader` hands
on a changed one. `Deployer.EnsureCAConfigMap` applies it as the
ConfigMap `serendip-secrets-ca` (`ca.crt`) in another namespace, for the
secret-files package's CSI provider. Its private key is a Secret in
`serendip-system` (RP-208).

**The same CA for the platform's own names (spec 034, ADR 0034).** The
Certificates capability (`providers/certificates/certmanager`) only reads
this Issuer, never makes it: the Secrets setup does. With HTTPS on, it
signs the agent channel's certificate (`serendip-agent-channel`, always)
and, when the platform's source is the internal CA, the console's
(`serendip-console`, `D`) and the wildcard (`serendip-wildcard`, `*.D`).
Browsers, the CLI (by the root's SHA-256) and agents trust it, so its key
is now worth a certificate for `D` too (RP-208, revisited).

**Platform credentials aren't Secrets of this capability.** cert-manager
reads its issuers' material from Kubernetes Secrets beside the Issuer, so
the DNS provider's token (labelled `serendip.dev/certificate-material`),
the ACME account's key (`serendip-acme-account`) and an uploaded key pair
(`serendip-imported`) live in `serendip-system`, next to the CA's key, not
in OpenBao (RP-301). The API answers them as `"<set>"`, audit diffs name
them the same way, and the store keeps only names, fingerprints and dates.

## Init/unseal lifecycle

`providers/secrets/openbao.Bootstrap(ctx, client, credentialsPath)`
runs on every `serendipd` startup, in the secrets capability's background
setup step after `Deployer.Ensure` (spec 014; `reconciliation.md`). It checks `/v1/sys/health` first, then
branches:

- **Fresh instance** (`!Initialized`): calls `Init(ctx, 1, 1)` — a
  **1-of-1 Shamir split** (ADR 0009's documented custody
  simplification: one unseal key share, one root token, no
  multi-party threshold). Writes the resulting credentials to
  `credentialsPath`, then unseals with the key just received.
- **Already-initialized instance**: reads `credentialsPath` instead of
  calling `Init` again. **A missing file here is a hard error, not a
  fallback** — there is deliberately no "reset and re-init" escape
  hatch; a human operator would need to wipe the PVC by hand to
  recover. This is the correct behavior for ADR 0009's custody model,
  not an oversight.

Either branch then calls `SetToken` and, if the instance currently
reports sealed, calls `Unseal` with the stored key. **Re-sealed after
a restart is the normal, expected case** — OpenBao always starts
sealed after a process/Pod restart unless auto-unseal is configured
(explicitly out of scope, ADR 0009) — not an error path. This is what
lets a restarted `serendipd` detect "already initialized, currently
sealed," skip `Init`, and unseal from the existing file; confirmed
end-to-end against a real `kind` cluster (kill-and-rerun `serendipd`
against the same OpenBao instance: no re-init, credentials file
unchanged, successful unseal).

**Re-unseal while running (spec 026 T012, ADR 0009 amended).** OpenBao
also comes back sealed when only its pod restarts (eviction, OOM, an
upgrade). Before T012 it then stayed sealed until `serendipd` restarted
(RP-094, now closed). `openbao.NewProvider(...).WithUnseal(path)`, wired
in `cmd/serendipd/wiring.go`, handles that case:
- `Exists`, `ReadValue`, `WriteValue`, `Delete` and `EncryptionAtRest`
  ask OpenBao's health when a call finds it unavailable.
- **Sealed:** the provider reads the unseal key from the credentials
  file for that one attempt, unseals, and retries the call once.
  **Already unsealed** by another call: it just retries.
- **Unreachable** stays not ready (`ErrProviderNotReady`, 503).
  **Uninitialized** is never initialized again, because it means the
  storage was lost and a silent `Init` would hide that every value is
  gone. It stays not ready, and the log says so.
- **At most one attempt every 10 s,** under one mutex. The Secrets
  reconciler checks every Secret on each 30 s resync, so with any Secret
  present OpenBao recovers without waiting for a user. Live, it was
  unsealed within seconds of a pod restart.
- The log line says it unsealed with the stored key, and never carries
  the key. `core/` sees only `ErrProviderNotReady` until OpenBao answers.

## Credential custody

Root token + unseal key are written as JSON to a **root-only, mode
`0600`** file at a Serendip-owned path (not reused from K3s's own
`/etc/rancher/k3s/`):

- **Env var**: `SERENDIP_OPENBAO_CREDENTIALS_PATH`
- **Default**: `/var/lib/serendip/secrets/openbao-init.json`
- Parent directory is created mode `0700` if missing.

This follows the same `/var/lib/serendip/` state-root convention
`serendip-agent` already established (spec 004,
`SERENDIP_AGENT_STATE_DIR`) rather than inventing a new one. This is
**explicitly a temporary, documented simplification** (ADR 0009), the
same tier as spec 002's static API keys — not a production-grade
secret-custody story. ADR 0009's revisit triggers: once spec 009's
Secrets capability can represent its own bootstrap credential, or once
an auto-unseal mechanism (cloud KMS, or a future TPM-backed story) is
in scope, replace the local-file approach rather than let it age into
a permanent pattern.

The credential file's content must never be logged or echoed in an
error message anywhere in `providers/secrets/openbao` — `client.go`'s
`unexpectedStatus` only ever embeds OpenBao's own `{"errors": [...]}`
response body, which cannot contain a token or key (those only appear
in a successful `200` body from `Init`, never passed through that
helper).

**Known verification gap**: the file's mode-`0600` requirement is
exercised by `bootstrap_test.go` but gated behind
`runtime.GOOS == "linux"`, since NTFS (the current dev machine) has no
POSIX permission bits to check. The write path itself
(`os.WriteFile(path, buf, 0o600)`) is simple and untouched by anything
found during real-cluster testing, but a real Linux run (the eventual
T470/WSL target, or Linux CI) would close this out for certain.

### In a platform backup (spec 038)

`providers/secrets/openbao/state.go` (`StateKeeper`). A platform backup
(`operations.md`, "Serendip's own backup") holds OpenBao's data volume and, in
its `host` part, the credential file above. So **whoever holds the recovery
kit and can reach the vault can read every Secret** (RP-281): keep the kit
offline.

- **Stopped, not sealed** (ADR 0032): OpenBao is scaled to zero for the copy,
  and started and unsealed again after it. No Secret can be read or written
  for about 12 seconds; workloads keep the values they hold. Automatic
  unsealing isn't paused, since there's nothing to unseal while it's stopped.
- **A stop that doesn't end** fails the backup after 2 minutes, and every
  start of `serendipd` and reconcile pass starts it again (RP-282).
- **The values pass through a pod** in the cluster while they're uploaded
  (RP-283). A cluster admin could read them there, as they can read the
  volume today.
- **Restored** by a platform restore (`serendipd restore` or the setup
  wizard): the volume is filled before OpenBao
  first starts, and the credential file is written to
  `SERENDIP_OPENBAO_CREDENTIALS_PATH` (`--credentials`); a file already there
  is moved aside. Values changed after the backup come back as they were
  (RP-285).
- **The certificates' Secrets (spec 034 T017):** the internal CA's key
  pair, the ACME account's key, the DNS token and an uploaded pair go into
  the same `host` part as `https-secrets.json`, encrypted the same way.
  The restore writes them back before `serendipd` starts, so cert-manager
  takes the restored CA as the one it issued and its certificate stays the
  same byte for byte: agents' `ca.pem` and the CLI's pinned root keep
  working (RP-328). A Secret that can't be read fails the backup (RP-329).

## KV v2 mount lifecycle

A production (`Init`'d, non-`-dev`) OpenBao instance mounts nothing
but its built-in system backends (`sys/`, `cubbyhole/`, `identity/`)
— unlike `-dev` mode, which auto-mounts a KV v2 engine at `secret/`.
Without an explicit mount step, `ReadSecret`/`WriteSecret` 404 with
"no handler for route" despite matching the documented wire protocol
exactly.

`Client.EnsureKVv2Mount(ctx, mount)` (idempotent — `GET
/v1/sys/mounts` first, only `POST /v1/sys/mounts/<mount>` to enable if
absent) covers this. It is called **unconditionally from `Bootstrap`**,
on every startup, not just the fresh-init path — "initialized" is
permanent, OpenBao-side state, so an instance that reached
"initialized" on a prior `Bootstrap` call whose mount step then failed
would otherwise have no path back to this check on a later restart.
`DefaultKVMount = "secret"` is the only mount point this spec uses.

## Service-proxy reachability

`serendipd` runs outside Kubernetes (same model as `providers/
kubernetes` since spec 002) and OpenBao's Service is deliberately
cluster-internal only (no NodePort, no Ingress — spec 008's explicit
Scope-OUT). The two are reconciled by routing every OpenBao REST call
through the **Kubernetes API server's Service-proxy subresource**
(`/api/v1/namespaces/<ns>/services/<name>:<port>/proxy/<path>`) — a
stable, long-standing core Kubernetes API feature, not a new exposure
surface, since it rides the same authenticated connection
`wireKubernetes` already holds.

`providers/kubernetes.Client` exposes two accessors for this:

```go
func (c *Client) HTTPClient() *http.Client
func (c *Client) ProxyURL(namespace, service string, port int) string
func (c *Client) HTTPSProxyURL(namespace, service string, port int) string
```

The secrets setup step builds the OpenBao `Client` as
`openbao.NewClient(client.HTTPSProxyURL(openbao.Namespace,
openbao.ServiceName, openbao.ListenPort), client.HTTPClient())` —
reusing the already-TLS-configured, already-authenticated transport
instead of reconstructing kubeconfig-derived TLS config a second time.
Since spec 036 the URL names the `https:` scheme
(`/services/https:openbao:8200/proxy`), so the API server opens TLS to
OpenBao. It doesn't check OpenBao's certificate: that hop is encrypted
and trusted through the API server (RP-205).

This mechanism was the single biggest unverified assumption going into
spec 008 (nothing in this codebase had exercised a Service-proxy call
before). **Confirmed working end-to-end against a real `kind`
cluster**: `/v1/sys/health` via this path reported
`initialized=true, sealed=false`, and a KV v2 write/read round-trip
through the real client returned byte-for-byte identical data.

## Registration

The secrets setup step registers a `*providers/secrets/openbao.Provider`
(not the bare `*openbao.Client` spec 008 registered — superseded, not
left alongside it) under `"secrets"` in `core/provider.Registry`, and
hands it to the lazy `SecretsProvider` handle that `SecretReconciler` and
`api.SecretHandler` were wired with at startup (spec 014). Until then
the handle returns `reconcile.ErrProviderNotReady`: Secrets report
`Reachable=Unknown`, reason `ProviderNotReady`, and the value endpoints
answer **503** ("capability not ready") instead of 500, so callers know
to retry. `/v1/secrets` is therefore always mounted when
`SERENDIP_KUBECONFIG` is set, even before OpenBao is up.

**Startup no longer dies on a slow OpenBao (spec 014).** The 90s
readiness wait still bounds one setup attempt, but a missed wait is
retried (5s doubling to 2m) instead of exiting `serendipd`. Seen live
during spec 014's verification: a slow image pull missed the wait (the
failure that stopped spec 013's run), the next attempt 5s later
succeeded, and the API was up throughout.

## The `Secret` resource kind

`core/resource/secrets.go` adds `KindSecret` with one field:

```go
type SecretSpec struct {
    Path string `json:"path"`
}
```

`SecretSpec`/`SecretStatus` structurally cannot hold the secret's
value — not a style choice. Every `core/store` mutation writes an
**unconditional, whole-resource JSON snapshot** into the audit log's
`Before`/`After` columns, with no per-field redaction anywhere in
`core/audit`/`core/store` (confirmed directly against
`core/store/sqlite/store.go`). A value in `Spec`/`Status` would be
captured verbatim, forever, in the audit trail — exactly what a
dedicated secrets engine is supposed to prevent. `Path` is a
user-chosen, human-meaningful reference (e.g. `"myapp/db-password"`),
not derived from `Metadata.ID` the way `Volume`'s PVC name is. The KV
v2 "mount" concept stays out of `core/` entirely — it's a single
deployment-wide constant (`openbao.DefaultKVMount`), not a per-`Secret`
choice.

`SecretStatus` adds one field to the usual `Status`/`Conditions`:
`LastSyncedAt *time.Time`, set only by a successful value write so
that write has real `Status` content to audit (see "Audit" below).
Spec 036 adds three, none of which can hold a value (the structural
guard test lists every field and its type):
- `providerPath`: where the provider keeps the value, for an
  application that reads it itself;
- `valueVersion`: the provider's version of the value as Serendip last
  recorded it;
- `lastWrittenBy`: `{type: serendip | workload, principalId}`, when known.

Since spec 036 `LastSyncedAt` also moves when Serendip notices a write it
didn't make ("Writes by workloads are noticed" below).

## `SecretsProvider` and `SecretReconciler`

```go
type SecretsProvider interface {
    Exists(ctx context.Context, sec resource.Secret) (bool, error)
    WriteValue(ctx context.Context, sec resource.Secret, value map[string]any) error
    ReadValue(ctx context.Context, sec resource.Secret) (map[string]any, error)
    Delete(ctx context.Context, sec resource.Secret) error
}
```

**`Exists`, not `Ensure`** — a deliberate departure from
`StorageProvider`'s shape (`provider-model.md`): there's nothing
analogous to provision here (the KV v2 mount already exists, set up
once by spec 008's `Bootstrap`), so all a reconcile loop can honestly
do is observe whether a value exists and report that (constitution
rule 6). `Reconcile` is thin: `Exists` → one Condition, `"Reachable"`
(`True`/`"ValueExists"`, `False`/`"NoValueWritten"`, or
`Unknown`/`"CheckFailed"`) — named `"Reachable"`, not `"Synced"`,
since there's no desired value in `Spec` to compare against.
Since spec 036, a provider with value versions is asked for the version
instead of `Exists`: one GET either way, and it notices writes made past
Serendip ("Workload identity (spec 036)" below).

**`WriteValue` and `ReadValue` are two separate,
synchronous methods on `SecretReconciler` — called directly by `api/`,
never from `Reconcile` or the async resync loop.** A secret's value
has no "desired state" to reconcile toward; routing it through the
async loop would only add latency and eventual-consistency surprise
for a caller who just wrote a value and expects to read it back
immediately. They live on `SecretReconciler` as a convenience (reuse
its `store`/`provider` fields), doc-commented as synchronous, not
reconcile-loop, concerns.

### Deleting a Secret (spec 019, ADR 0016)

**The record goes first; its value is erased afterwards from the
Approval's record.** This replaces spec 009's erase-then-delete order
(`DeleteWithValue`, removed).

A `Secret`'s `Path` is not derived from anything, so once the record is
gone, `Path` is gone with it. The store therefore keeps it: every delete
records an Approval (`approvals.md`) that lists each removed resource
with its last spec, and the Secret's last spec holds the path.

1. `DELETE /v1/secrets/{id}` is the generic store delete, like any
   kind's. It records the Approval and removes the record in one
   transaction, and answers with `Serendip-Approval-Id`.
2. The approval reconciler then calls `SecretReconciler.EraseValue` with
   the removed Secret's ID and recorded spec, which rebuilds the
   `resource.Secret` the provider needs and calls `provider.Delete`. It
   retries until it succeeds, across a provider outage and a `serendipd`
   restart.
3. The approval is `Verified` only when the record is gone **and** the
   value is erased.

- **Idempotent:** erasing an already-erased value succeeds (the OpenBao
  provider treats "not found" as done), which is what makes a retry after
  a crash safe.
- **The window:** from the record's deletion until the erase, seconds
  normally, or as long as the provider is down (RP-005). In between the
  value can't be reached: access is decided per Secret record, and Secret
  IDs are server-chosen and never reused.
- **Cascades:** a cascade that removes Secrets (deleting an Application
  or Project) lists them in the blast radius, so their values are erased
  too. Before spec 019 they were left in the provider for good.
- `Reconcile`'s own `ErrNotFound` branch is a plain no-op.

## `providers/secrets/openbao.Provider`

A thin adapter (`providers/secrets/openbao/provider.go`) wrapping spec
008's `*Client` — no new wire-protocol code. `Exists` calls
`ReadSecret`, mapping `ErrSecretNotFound` to `(false, nil)`;
`WriteValue`/`ReadValue`/`Delete` call `WriteSecret`/`ReadSecret`/
`DeleteSecret` against the single `DefaultKVMount`.

**Where a value lives (spec 017 T011):** under the Secret's **ID, then its
path** (`<escaped id>/<path>`), never at the path alone. Authorization is
decided per Secret, so two Secrets must never share a value; with a
shared path, a Secret in one project could reach another's value. Values
written at a bare path before T011 are not read (falling back would
reopen the alias) and need rewriting. `Spec.Path` is validated
(`ValidateSecretSpec`: at most 256 characters, no empty, `.` or `..`
segment, no `?`, `#`, `%`, backslash or control character) and can't
change after creation (400); the server always chooses the Secret's ID.

The adapter mirrors `providers/storage/localpath.Provider`'s naming/placement.

### Encryption at rest in the cluster (spec 026)

Values delivered to Components rest in the cluster as plain Kubernetes
Secrets, so whether the cluster's own store encrypts them matters.
`core/reconcile` names it without any vendor term: `EncryptionAtRest` is
`on`, `off` or `unknown`, in an `EncryptionReport` with a reason and a
message. `EncryptionReporter` is optional on a `SecretsProvider`, like
`PackageUsage` on an installer.

`openbao.Provider.WithCluster(client)` gives the provider the cluster.
Since bug #403, `EncryptionAtRest` reads what the API server actually
does rather than a node annotation: its `/metrics` count every Secret it
stores, by the transformer that wrote it
(`apiserver_storage_transformation_operations_total{resource="secrets",
transformation_type="to_storage",status="OK"}`, label
`transformer_prefix`). The response is streamed and only matching lines
are kept (8 MB on a busy L480), and the answer is cached for 5 minutes.

| What the API server counted since it started | Answer | Reason |
|---|---|---|
| Secret writes with a `k8s:enc:<provider>:…` prefix only | `on` (naming the provider, e.g. aescbc) | `EncryptingWrites` |
| Only `identity` | `off` | `PlainWrites` |
| Both | `unknown` | `MixedWrites` |
| None: Serendip writes `serendip-system/serendip-encryption-probe` (no data) and reads again; still none means no encryption configuration (kind) | `off` | `NoEncryptionConfig` |
| `/metrics` answers 401 or 403 (a managed cluster) | `unknown` | `MetricsNotReadable` |
| The probe can't be written | `unknown` | `NoSecretWrites` |
| No cluster given | `unknown` | `NotReported` |

The probe is an observation, not desired state: it holds no data, is
written at most once per API server start (once a write is counted, the
counters answer), stays in `serendip-system`, and isn't an audited
Serendip mutation (RP-115). Any other failure reading `/metrics` is an
error, not a guess. Changing
the setting needs an API server restart, which resets the counters, so
they describe the current setting. `on` says nothing about Secrets
written before encryption was turned on: they stay plain until rewritten
(`operations.md`'s reencrypt step), and the message says so. On K3s the
key sits on the server's own disk, so encryption protects a copied
datastore, not a stolen disk.

spec 026 read K3s's `k3s.io/encryption-config-hash` node annotation, but
K3s sets it once and never changes it, so `on` outlived `k3s
secrets-encrypt disable` (checked on the L480, RP-096).

The agent turns it on for new installs (`bootstrap-agent.md`). In
`serendipd`, `lazySecrets` forwards the report, and is `unknown` for a
provider without one.

**`GET /v1/secrets/status`** answers `{ready, encryptionAtRest, reason,
message}` under `serendip/secrets/read` at `/` (so a Project-only user
gets 403 and no console banner, RP-103). `ready` follows OpenBao's
health. Without a reporter the reason is `NotConfigured`; while not
ready, `NotReady`; a failed metrics read is `unknown` with `CheckFailed`
(the cause is logged, not answered). The console's Secrets page shows it
as a banner, the CLI as `serendip secrets status`, and MCP as
`secrets_status`. Existing installs aren't changed: `operations.md`
gives the steps to turn encryption on.

## `api.SecretHandler` and the value routes

A value cannot live in `Spec`/`Status`, so the generic
`ResourceHandler[S,St]` pattern can't set, read, or clean one up.
`api/secret_handler.go` adds `SecretHandler`: Create/Get/List/Update
delegate to an embedded `*ResourceHandler[...]` (reuse, not
reimplementation), plus:

```
POST   /v1/secrets/{id}/value   -> SecretReconciler.WriteValue
GET    /v1/secrets/{id}/value   -> SecretReconciler.ReadValue (the console: after the
                                   password again, identity.md)
DELETE /v1/secrets/{id}         -> the generic delete (spec 019; see "Deleting a Secret")
```

**This is the first `api/` handler depending on a `core/reconcile`
type instead of only `core/store`** (`api/CLAUDE.md`'s prior status
quo) — because a value's read/write/delete lifecycle can't go through
the generic whole-resource CRUD pattern at all. Documented as a
one-off for `Secret`'s specific shape, not a new general rule; the
next capability should default back to `core/store` directly unless
it hits the same structural wall.

### A deliberate, bounded exception to constitution rule 3

Constitution rule 3 requires state changes to flow desired state ->
reconciliation engine -> provider -> verification, with "no imperative
side-channels that mutate infrastructure directly from an API
handler." `SecretHandler.WriteValue`
calls the `SecretsProvider` synchronously from the HTTP request path,
bypassing the async reconcile engine — a `contract-guardian` review
flagged this directly, and it is real.

It is accepted as a **deliberate, narrow exception**, not a violation
to fix later: a secret's value has no "desired state" to reconcile
toward, so there's nothing for the engine to diff or converge, and
routing it through the async loop would add latency and
eventual-consistency surprise for a caller expecting to read back a
value they just wrote. The exception is scoped to exactly two
methods — `SecretReconciler.WriteValue`/`.ReadValue` — not a general pattern other handlers should
follow. A future capability facing the same "no desired state" shape
should make the same case explicitly in its own plan.md, not assume
this precedent extends automatically.

## Secret variables: values reaching workloads (spec 026)

A Component or Deployment names a Secret and a key of its value for an
environment variable (`application-platform.md`, "Secret variables";
ADR 0024). On the Secrets side:

- **Who reads the value:** `DeploymentReconciler`, through
  `SecretsProvider.ReadValue`, only when a Deployment's version changes.
  This is the first value read outside the value route. It's the
  system's read, so the permission is checked when a person names the
  Secret: `serendip/secrets/value/read` at it (`authorization.md`).
- **Where it goes:** straight from `core/reconcile` to the application
  provider, in memory, into one plain Kubernetes Secret per Deployment
  (`<component>-secret-env`). It never enters Serendip's store, the audit
  log, a condition, an event, a log line or an OpenChoreo object (T009
  searched each). Errors are built to hold IDs and keys only, and the
  provider drops Kubernetes' error bodies.
- **`SecretReconciler.OnValueWritten`:** after a value write, the
  Deployments that use the Secret are enqueued, so a rotation reaches
  their pods within a pass (each rolls, RP-098).
- **The delete guard** covers the new `depends-on` edges: deleting a
  Secret a Component or Deployment names is 409, naming them.
- **A sealed or unreachable OpenBao** blocks new deliveries only. The
  Deployment reads `ProviderNotReady`, nothing in the cluster changes,
  and running pods keep their values. The re-unseal above shortens it.
- **Not audited:** the reconciler's reads (RP-100). A person's or an agent's
  read of a value is (below).
- **At rest:** the cluster Secret is plain (RP-096). See "Encryption at
  rest in the cluster" above. Since spec 036, a value that mustn't rest
  in the cluster can be a secret file or a fetch by the application
  instead ("Workload identity (spec 036)" below).

## Workload identity (spec 036)

ADR 0030. A Deployment with an identity (`identity.md` section 3) reaches
OpenBao itself, with its pod's own credential. Serendip no longer has to
read every value on a workload's behalf. On the Secrets side:

### Kubernetes auth

`Bootstrap` calls `EnsureKubernetesAuth` (`kubeauth.go`) after the KV
mount, on every start. It turns `auth/kubernetes` on if it's off, and
writes the config, only `kubernetes_host=https://kubernetes.default.svc`,
when the read-back differs. The comparison covers the CA, the reviewer
JWT and the PEM keys, so a hand edit is undone. OpenBao reviews pods'
tokens with its own ServiceAccount (`openbao`, bound to
`system:auth-delegator`).

### One role and one policy per identity

`WorkloadAccessProvider` (`workload.go`) is optional on a
`SecretsProvider`. The Deployment reconciler calls it with
`WorkloadAccess{name, namespace, serviceAccount, audience, grants}`.

- **Names:** both are `serendip-wl-<principalId>`.
- **The role** binds exactly one ServiceAccount (`<component>-identity`)
  in one namespace, with the audience `serendip-secrets`, its own policy
  only, and tokens of 15 minutes (1 hour at most). Every other role field
  is pinned, because a role write keeps the fields it leaves out.
- **The policy** is a JSON ACL policy. Each grant becomes the Secret's
  `secret/data/<storage key>` path: `read` for a read grant; `read`,
  `create` and `update` for a read-write grant. A grant never gives
  `delete`, `destroy` or a `metadata/` path, so a workload can't delete
  a value. A Secret path holding `{{` is refused for workloads, because
  OpenBao would read it as a template (RP-204).
- **Idempotent:** `EnsureWorkloadAccess` reads both back and writes only
  on a difference, policy first. `DeleteWorkloadAccess` removes the role,
  then the policy; missing counts as done.
- **The grants come from core.** For each Secret in the Deployment's
  Project's reach, the policy engine decides value read, then value
  write, for the `workload` principal (`authorization.md`, "Workload
  identities"). The provider knows paths; core knows roles.
- **`SignIn`** answers what a pod needs: the address, the auth path, the
  role, the audience, the CA, the CA's variable (`BAO_CACERT`) and the
  pod labels the network policy asks for. It answers
  `ErrProviderNotReady` until it has the CA, so no pod gets an `https:`
  address before TLS is served.

### Where an application finds a Secret

`status.providerPath` (`SecretLocator`) is the path the policy grants,
`secret/data/<storage key>`. It names a location, never a value. A pod
with an identity reads it like this (the variables are set by the
component type, `application-platform.md`):

```sh
JWT=$(cat "$SERENDIP_IDENTITY_TOKEN_FILE")
curl --cacert "$SERENDIP_SECRETS_CACERT" -X POST \
  "$SERENDIP_SECRETS_ADDR/v1/$SERENDIP_SECRETS_AUTH_PATH" \
  -d "{\"role\":\"$SERENDIP_SECRETS_ROLE\",\"jwt\":\"$JWT\"}"   # → auth.client_token
curl --cacert "$SERENDIP_SECRETS_CACERT" -H "X-Vault-Token: <client_token>" \
  "$SERENDIP_SECRETS_ADDR/v1/<providerPath>"
```

`BAO_ADDR` and `BAO_CACERT` are set too, so OpenBao's and Vault's own
clients work unchanged. Serendip ships no client library.

### Writes by workloads are noticed

A Secrets Officer workload writes through OpenBao's API, past Serendip.
- **Each pass reads the value's version** (`SecretValueVersioner`: KV
  v2's metadata, no value) **in place of `Exists`**, so it costs no
  extra GET. A provider without versions answers
  `ErrValueVersionsUnsupported`, and `Reconcile` falls back to `Exists`.
- **A version Serendip didn't record is a write it didn't make.**
  `lastSyncedAt` moves and `OnValueWritten` wakes the users: spec 026's
  variables roll, and secret files' `valueChangedAt` moves. That also
  covers an operator writing straight to OpenBao (RP-224).
- **`WriteValue` records the version it made,** with `lastWrittenBy:
  serendip`. A value Serendip wrote before spec 036 is recorded as a
  baseline on the upgrade, with no wake-up. A lost status update is
  retried from a fresh read, up to 3 times (RP-014, fixed).
- **`lastWrittenBy`** is `workload` when the Secret is one some identity
  may write (`WorkloadMayWrite`, from the grants OpenBao accepted).
  That's inferred, not observed: KV v2's versions don't say who wrote
  them (RP-223). With the audit on, the writer's principal comes from
  OpenBao's recent log (RP-226). Any other unrecorded write has no
  writer.

### The opt-in workload audit

- **The switch** is the `SecretsSettings` singleton's `workloadAudit`
  (`GET`, `PUT /v1/secrets/settings`; Owner at `/`, audited). It's off
  by default.
- **The device** is OpenBao's file audit device to stdout, declared in
  its own `audit.hcl` in `openbao-config`, under its own field manager
  (`serendip-openbao-audit`), so the deployer's `server.hcl` apply never
  removes it. OpenBao 2.7 refuses `sys/audit` writes ("use declarative,
  config-based audit device management").
- **`SecretsSettingsReconciler`** asks the provider each pass. The
  provider applies the file, waits until the mounted file shows it, sends
  `SIGHUP`, and checks `GET sys/audit`. The settings report
  `WorkloadAuditApplied`: `Applied`, `Pending`, `ProviderNotReady`,
  `Unsupported` or `Failed`. A `PUT` that changes the setting marks it
  `Pending` in the same write. It applied in 15 s on, 81 s off on the
  L480 (RP-232). Once applied, a pass costs one ConfigMap GET.
- **Entries hold HMACs, never values.** Each carries the role
  (`serendip-wl-<principalId>`, so the Deployment), the ServiceAccount
  and its namespace. Searches for written values found nothing (spec
  036 criterion 16).
- **Every caller is audited,** Serendip's own 30 s checks included,
  because OpenBao has no audit filter (RP-225). On the L480 a read costs
  3.9 KB of log, +0.5 ms of OpenBao CPU and about +2 ms of latency.
- **If OpenBao can't write its log,** it refuses requests (RP-227).
  Stdout rarely fails.
- **A Secret's access log,** `GET /v1/secrets/{id}/accesslog` (Log
  Reader at the Secret; CLI `secrets access-log`, MCP
  `secrets_access_log`), answers the Secret's entries newest first,
  paged: the time, the operation (`read`, `write`, `delete`, `other`),
  the outcome (`allowed`, `denied`, `failed`) and who (`workload` with
  its principal and, for a caller who may read it, its Deployment;
  `serendip`; or `other`). Only answers on the value path count, so the
  metadata checks stay out (RP-228). `audit.state` says whether the audit
  records now, so an empty list isn't read as "nobody". The provider
  names where its entries are logged (`SecretAuditReader`), and the
  observability provider reads them (`PlatformLogSearcher`, SQL on
  OpenObserve). Without the logs package it answers 503, naming it.

### Who may reach OpenBao

- **On Cilium,** the deployer applies `serendip-openbao-ingress`
  (`netpol.go`) before the StatefulSet. Port 8200 is let in only from
  the `kube-apiserver`, `host` and `remote-node` entities (`serendipd`'s
  service proxy), the `serendip-secretfiles` namespace (the CSI
  provider), and pods labelled `serendip.dev/identity: "true"` in any
  namespace. Every other pod is refused.
- **The label is self-asserted:** anyone who may create a pod can set
  it, so the sign-in and the role stay the gate (RP-229). The policy is
  applied at `serendipd`'s start, not repaired in between (RP-230).
- **Elsewhere** a leftover policy is deleted, so it exists only where
  Cilium enforces it.
- **`GET /v1/secrets/status`** adds `podAccessRestricted`: true only when
  the stored policy has the applied spec, Cilium calls it `Valid`, and
  the networking facts say policies are enforced. On kind it's `false`.

### Secret files

The optional `secretfiles` package (`csi.go`, `FilesInstaller`) installs
the CSI driver and OpenBao's CSI provider. The provider reads each file's
value on the pod's node, signed in as the pod. `SecretFilesSource`
(`files.go`) gives the platform the SecretProviderClass's parameters
(`roleName`, `baoAddress`, `baoCACertPath`, `audience`, `objects`) as an
opaque `MountSource`, so neither provider knows the other. The package,
its settings and the `SecretFilesDelivered` condition are in
`application-platform.md`, "Workload identity and secret files".

### What it costs (spec 036)

- Per identity, each resync: two OpenBao GETs (the role and the policy
  read back) and one cluster GET. A role-assignment change, or a Secret
  created or deleted, wakes every identity (RP-209), and each pass lists
  the Secrets (RP-210).
- In OpenBao: one role and one policy per identity, a login every 15
  minutes or less per pod that fetches, and one read per mounted pod per
  refresh.
- `serendipd`'s idle RSS on the L480: 38.4 MiB on spec 036, 40.8 MiB on
  spec 037 (40.3 MiB an hour later). No pods are added without the
  package.

## Audit: writes piggyback, reads get a row of their own

`WriteValue` sets `Status.LastSyncedAt` and the `"Reachable"`
Condition, then calls ordinary `store.Update` — that call is the
entire audit mechanism for value writes, no `core/audit` change
needed. `Before`/`After` are whole-`Secret` snapshots, safe because
the value never lives in `Spec`/`Status`; verified directly against
real `audit_log` rows on a `kind` cluster, no plaintext present.

**A value read through Serendip leaves an entry** (spec 035): who read
which Secret, when and through what, never the value. `GET .../value`
writes it (`sqlite.RecordRead`, verb `read`) after fetching the value and
before answering; if it can't be written, the answer is 503 without the
value. It's a row of its own, so the Secret's `ResourceVersion` doesn't
move and nobody's metadata edit conflicts. An entry means the value was
fetched for the caller: a dropped connection can still lose the answer. A
refused read leaves no entry, only a log line. Serendip's own uses of a
value (deliveries, builds, alerts, AI) leave none (RP-100), and a recovery
kit, which prints its vault's keys, is recorded on the platform's backup
policy, not on those Secrets.

**Workloads' reads and writes** pass straight to OpenBao, so they're in
neither Serendip's audit log nor its value routes. Since spec 036 an
Owner can turn on OpenBao's own audit of them ("The opt-in workload
audit" above), kept for as long as the logs package keeps logs
(RP-234).

## Explicitly deferred

Spec 008's foundation-level deferrals, now narrowed by spec 009, plus
spec 009's own Scope-OUT:

- **Auditing value reads through Serendip** — built in spec 035 (see
  above). Workloads' own reads are audited by OpenBao when an Owner opts
  in (spec 036).
- **Secret rotation, versioning, leasing, or expiry** — KV v2 keeps
  multiple versions server-side regardless; this capability only ever
  reads/writes the latest version. Since spec 036 it records which
  version that is (`valueVersion`), to notice writes, and never pins
  one.
- **Gating who may read or write which Secret** — done in spec 017, not
  deferred: role assignments decide it, and values need the
  `serendip/secrets/value/*` data actions (`authorization.md`).
- ~~**Kubernetes auth method / workload-identity integration**~~ —
  done in spec 036 ("Workload identity", above). User-assigned
  identities and federated credentials are a proposed spec.
- **PKI secrets engine, dynamic database credentials, or any OpenBao
  engine beyond KV v2.**
- ~~**`Application`/`Component` wiring that injects a Secret's value
  into a running workload**~~ — done in spec 026 ("Secret variables",
  above).
- **AI-initiated secret access by an AI operations engine** — none
  exists yet. An assistant or agent can use the value tools through MCP
  with the data permission (`ai-operations.md`, spec 021).
- **A console surface for values** — the CLI and MCP have value commands
  (spec 021, `docs/cli-and-mcp.md`); the console doesn't.
- **Multiple concurrent `SecretsProvider` instances / per-Environment
  provider selection** — one default provider via the registry, same
  as every capability so far.
- **HA/Raft mode, multi-replica, auto-unseal** — deferred per ADR 0009
  until a real multi-node profile justifies it.

## Open questions

- **Resource requests/limits are an unverified guess**, not an
  OpenBao-official minimum — watch real RSS on T470-class hardware
  once `profiles/*/bench/` exists, not just "it started."
- **Mode-`0600` file permission is unverified on this Windows dev
  machine** (NTFS has no POSIX bits) — needs a real Linux run to close
  out `bootstrap_test.go`'s `runtime.GOOS`-gated assertion for real.
- **A Secret's name is unique where it belongs** (a Project, an Application, or the
  platform's own): a second one, by creating or renaming, answers 409 (RP-360).
- **A deleted Secret's value is erased after its record** (RP-005), in
  `docs/risk-register.md`. Writing a new Secret's value could answer 409
  after writing it (RP-014); spec 036 T010 fixed that with a retry.
- **A concurrent edit racing `WriteValue`'s internal fetch-then-update**
  surfaces as an ordinary `ErrConflict`, same as any other optimistic-
  concurrency race in this codebase — not a new risk class, just a new
  call site for an existing, already-accepted one.
