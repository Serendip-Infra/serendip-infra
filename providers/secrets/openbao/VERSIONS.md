# OpenBao provider: versions and facts checked live

## Spec 036, T001 (2026-12-13)

OpenBao 2.7.1 (`quay.io/openbao/openbao:2.7.1`); Secrets Store CSI driver chart 1.6.2;
OpenBao Helm chart 0.30.8 (CSI only) = `openbao-csi-provider` 2.0.3; cert-manager 1.21.2.
Detail: `specs/036-workload-identity/testdata/t001-*`.

- **Kubernetes auth:** `auth/kubernetes/config` with only `kubernetes_host=https://kubernetes.default.svc`
  works in-cluster (local SA token and CA; `disable_iss_validation` defaults true). OpenBao's own
  ServiceAccount needs `system:auth-delegator`. Roles bind exact SA names and namespaces and an
  `audience`; a deleted pod's token is refused (TokenReview).
- **TLS:** listener with `tls_cert_file`/`tls_key_file`; plain HTTP answers 400 with no data.
  The certificate needs `127.0.0.1` as an IP SAN for in-pod commands. OpenBao does **not** reload a
  renewed certificate by itself; `SIGHUP` to PID 1 reloads it at once without sealing.
- **Audit:** `sys/audit` writes are refused ("use declarative, config-based audit device
  management"). An `audit "file" "<name>" { options { file_path = "stdout" } }` stanza in
  `server.hcl` plus `SIGHUP` adds it; removing it plus `SIGHUP` removes it. Values and the login JWT
  are HMAC'd; `auth.metadata.role`, `service_account_name` and `service_account_namespace` are clear.
- **KV v2 writes:** a policy with `read, create, update` writes; delete, destroy and metadata delete
  are refused. Version metadata doesn't record the writer.
- **CSI:** the driver's `providersDir` (`/var/run/secrets-store-csi-providers`) must be given to the
  provider chart (its default differs). `csi.agent.enabled=false` runs no agent sidecar.
  `tokenRequests: [{audience: serendip-secrets}]` on the driver; SPC `baoAddress`, `baoCACertPath`,
  `audience`, `roleName`, `objects`. Rotation works (`requiresRepublish`): the driver reads again on
  a republish (~90 s) once the poll interval has passed, so the bound is the interval plus ~90 s
  (T016: 177 s at 2 m). Worked on K8s 1.34 (kind) and 1.36 (K3s).
- **Re-check on an upgrade:** the declarative-only audit rule, SIGHUP certificate reload, the CSI
  parameter names (`baoAddress` since provider 2.0.0) and the charts' providers directories.

## Spec 036, T004 (2026-12-13)

Checked on `serendip-t018`'s OpenBao 2.7.1 with a scratch auth mount and policies (since removed).
Detail: `specs/036-workload-identity/testdata/t004-*`.

- **`GET auth/<mount>/config`** returns `kubernetes_host`, `kubernetes_ca_cert`, `pem_keys`, `issuer`,
  `disable_iss_validation`, `disable_local_ca_jwt` and `token_reviewer_jwt_set`. A config write replaces
  every field (Serendip sends only the host).
- **`GET auth/<mount>/role/<name>`** returns `bound_service_account_names`,
  `bound_service_account_namespaces`, `bound_service_account_namespace_selector`, `audience` (a
  string), `alias_name_source` and the token fields (`token_ttl` and `token_max_ttl` as seconds,
  `token_bound_cidrs` as `[]`, `token_type` `"default"`, and OpenBao's `token_strictly_bind_ip`). A
  role write changes only the fields it names, so Serendip sends all of them.
- **Missing objects:** a role or policy GET is 404, and a DELETE succeeds anyway.
- **ACL policies** are accepted in JSON form, and the text is stored verbatim (`data.policy`), so a
  read-back compares as text. A policy with no paths (`{"path":{}}`) is accepted.
- **Policy syntax in paths:** a trailing `*` still matches the literal value. A path with `{{ }}` is
  accepted as a template and never matches the literal value, even for unknown template names
  (RP-204).
- **`GET sys/auth`** lists methods by path at the top level (`"kubernetes/"`), like `sys/mounts`.
- **Re-check on an upgrade:** the role fields compared (a new field that widens access would need
  adding to `kubernetesRole`), and how policy text is stored.

## Spec 036, T005 (2026-12-13)

Checked on `serendip-t018` (kind, K8s 1.34) with cert-manager 1.21.2. Detail:
`specs/036-workload-identity/testdata/t005-live.txt`.

- **cert-manager objects** (`cert-manager.io/v1`): a `selfSigned` Issuer, a CA Certificate (`isCA`,
  ECDSA P-256, `rotationPolicy: Never`), a `ca` Issuer, and `openbao-tls` (`dnsNames`, `ipAddresses`,
  `usages: [digital signature, server auth]`, `rotationPolicy: Always`). All issued within 1 s. The
  CA issuer puts the CA in the leaf Secret's `ca.crt`; `tls.crt` holds the leaf only.
- **A no-op apply of an Issuer goes through cert-manager's webhook**: with the webhook down it's a 500
  ("failed calling webhook"), so the setup's wait sees it.
- **Service proxy:** `/services/https:openbao:8200/proxy` works against the TLS-only listener.
- **Renewal:** a forced renewal (an `Issuing` condition on the Certificate, as `cmctl renew`) was
  issued at once; the kubelet updated the mounted file 41 s later; `SIGHUP` to PID 1 served it at
  once, without sealing.
- **`pods/exec` over WebSocket `v4.channel.k8s.io`** works on K8s 1.34 (kind): an empty first message
  on stdout, then output, then a `metav1.Status` on channel 3 (`Success`, or `Failure` with
  `NonZeroExitCode`).
- **Re-check on an upgrade:** cert-manager's `rotationPolicy` default and the CA issuer's `ca.crt`, the
  webhook's admission of no-op applies, the API server's `https:` proxy scheme, and OpenBao's SIGHUP
  reload.

## Spec 036, T008 (2026-12-13)

The `secretfiles` package on `serendip-t018` (kind, K8s 1.34), at T001's versions. Detail:
`specs/036-workload-identity/testdata/t008-live.txt`.

- **Install:** `helm upgrade --install` from each chart's repository (`--repo`), with
  `--repository-config` set to a file that doesn't exist. Without it, Helm loads the cached index
  of every repository the host's user added, and fails ("no cached repo found") when one's cache
  was cleaned. Both DaemonSets rolled out in 16 s with images cached.
- **Provider chart values:** `server.serviceAccount.create=false` and
  `server.authDelegator.enabled=false` too, or the chart still renders an unused `openbao`
  ServiceAccount bound to `system:auth-delegator` with the server off.
- **The provider's ClusterRole** grants `serviceaccounts/token` `create` cluster-wide, with no value
  to leave it out. Its binding (`<namespace>-openbao-csi-provider-clusterrolebinding`, labelled
  `app.kubernetes.io/instance=<release>`) isn't needed: with the driver's `tokenRequests` the
  provider gets each pod's own token. Deleted, a new pod still mounted and both pods' files
  refreshed (RP-219).
- **Removal** leaves the driver's two CRDs (`secretproviderclasses`,
  `secretproviderclasspodstatuses`): Helm never deletes a chart's CRDs.
- **Requests:** the driver pod requests 70m CPU and 140 MiB (the chart's defaults, three
  containers); the provider sets none.
- **Re-check on an upgrade:** the ClusterRoleBinding's release label and whether a value now drops
  it, the provider still mounting without it, and Helm's `--repo` with an absent repository list.

## Spec 036, T012 (2026-12-13)

Checked in a `rancher/k3s:v1.36.4-k3s1` container with Cilium 1.20.5 (the agent's HelmChart) and
cert-manager 1.21.2, by serendipd's own setup code. Detail:
`specs/036-workload-identity/testdata/t012-live.txt`.

- **`CiliumNetworkPolicy` `cilium.io/v2`** on `app: openbao`, port 8200 only: `fromEntities
  [kube-apiserver, host, remote-node]` keeps the API server's https: Service proxy and the kubelet's
  probe working; `fromEndpoints` with `k8s:io.kubernetes.pod.namespace` lets in a namespace, and
  needs `matchExpressions: [{key: k8s:io.kubernetes.pod.namespace, operator: Exists}]` to match a
  label in every namespace (without it, only the policy's own). Unlabelled pods time out.
- **Stored as applied:** the API server keeps the spec unchanged, and Cilium sets
  `status.conditions[type=Valid]` within a second. `ingress` is replaced whole by server-side apply,
  so a rule added by hand is removed by the next apply.
- **Cilium API missing** (kind): a DELETE of the policy answers 404.
- **Re-check on an upgrade of Cilium:** the entity names, the `Valid` condition, and the
  namespace-label rule for selectors.

## Spec 036, T014 (2026-12-13)

On the L480 (K3s v1.36.4+k3s1, Cilium 1.20.5, cert-manager 1.21.2, OpenBao 2.7.1), by the real
`serendipd`. Detail: `specs/036-workload-identity/testdata/t014-live.txt`.

- **The upgrade from spec 037's build** switched OpenBao to TLS and its own ServiceAccount: one roll
  of OpenBao (about 11 s without the Secrets provider), nothing else rolled.
- **The `secretfiles` package** (driver 1.6.2, `openbao-csi-provider` 2.0.3) installed through the API
  in 51 s, 41 s of it pulling 123 MiB of images over a 100 Mb/s link; mounts, refreshes at 1 m,
  and removal worked on K8s 1.36 as on 1.34 (RP-217).
- **A forced renewal** of `openbao-tls`: the kubelet updated the mounted certificate within 17 s;
  `SIGHUP` reloaded it with no failed request.
