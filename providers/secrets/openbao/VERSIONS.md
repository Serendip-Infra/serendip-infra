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
  `audience`, `roleName`, `objects`. Rotation works (`requiresRepublish`); the kubelet's republish
  period (~90 s) is a floor below any poll interval. Worked on K8s 1.34 (kind) and 1.36 (K3s).
- **Re-check on an upgrade:** the declarative-only audit rule, SIGHUP certificate reload, the CSI
  parameter names (`baoAddress` since provider 2.0.0) and the charts' providers directories.
