# Versions: providers/application/openchoreo

Upstream version assumptions for this provider. Update here and in the
constants named below together.

| Item | Version / value | Defined in |
|---|---|---|
| OpenChoreo control-plane chart | 1.3.1, `oci://ghcr.io/openchoreo/helm-charts/openchoreo-control-plane` | `deploy.go` (`openChoreoVersion`, `controlPlaneChart`) |
| OpenChoreo data-plane chart | 1.3.1, `oci://ghcr.io/openchoreo/helm-charts/openchoreo-data-plane` | `deploy.go` (`openChoreoVersion`, `dataPlaneChart`) |
| cert-manager chart | 1.21.2, `oci://quay.io/jetstack/charts/cert-manager` | `deploy.go` (`certManagerVersion`) |
| OpenChoreo API group/version | `openchoreo.dev/v1alpha1` | `defaults.go` (`apiVersion`) |
| Gateway API CRDs | v1.6.1, standard channel (`standard-install.yaml`), upgrade-only | `providers/internal/gatewayapi` (`Version`, `manifestURL`); `gatewayapi.go` here only delegates |
| Gateway API manifest sha256 | `24d931f22abd8e40c973264319ead7cfa09d0fb7716b7ab1ee2ff174cb063a73` | `providers/internal/gatewayapi` (`manifestSHA`) |
| Platform defaults derived from | OpenChoreo v1.3.1 `samples/getting-started/all.yaml` (ClusterProjectType `default`, ClusterComponentType `service`, trimmed) | `defaults.go` |
| Verification cluster | `kindest/node:v1.34.0` (kind 1.31 node image hits a Kubernetes CEL bug on the `ClusterAuthzRoleBinding` CRD, spec 010) | n/a |

Notes:

- Gateway API CRDs are required by OpenChoreo's RenderedRelease controller
  even with `gateway.enabled=false`; the charts need Gateway API >= v1.2.
  Only definitions are installed. Older ones (e.g. spec 011's v1.3.0) are
  upgraded in place by bundle-version annotation; newer ones are never
  downgraded.
- The Gateway API pin moves together with the kgateway pin; kgateway's own
  pins live in `providers/gateway/kgateway/VERSIONS.md`.
- Fresh installs and upgrades download the Gateway API manifest from
  github.com.
- External routes: the `serendip-service` component type renders
  `httproute-external`; verified against OpenChoreo 1.3.1, whose
  `ReleaseBinding.status.endpoints[].externalURLs.http` carries the URL.
- `helm` must be on `$PATH` (ADR 0010).
- **The OpenChoreo API is closed by a NetworkPolicy** (risk register
  RP-018). The control plane runs with `security.enabled=false`, which
  makes `openchoreo-api` anonymous with no authorization, and its
  ClusterIP Service (port 8080) has no NetworkPolicy of its own.
  `serendip-deny-openchoreo-api` (`defaults.go`) denies all ingress to pods
  labelled `app.kubernetes.io/component=api-server`. That rests on these
  facts, verified on 1.3.1 (2026-10-20):
  - those pods carry that label;
  - nothing else in the control plane (controller-manager, event-forwarder,
    cluster-gateway) calls the API; only the kubelet's `/ready` and
    `/health` probes reached it in 24 h;
  - kindnet (kindest/node v1.34.0) enforces NetworkPolicy and still lets
    kubelet probes through (verified live). K3s enforces it with its
    embedded network-policy controller, but that's not yet verified live on
    our K3s pin: check it on the first K3s run.

  Re-check all three on every OpenChoreo upgrade. If Serendip ever calls
  the API, turn its OIDC security on rather than opening the policy.
- Details: `docs/architecture/application-platform.md`.

## Environments, promotion and runtime (spec 020 T001, verified on 1.3.1)

- **An extra environment** needs an `Environment` (`dataPlaneRef`), plus
  a `ProjectReleaseBinding` per project. That binding creates the
  data-plane namespace; without it a `ReleaseBinding` fails with
  "namespaces … not found".
- **Promotion:** a `ReleaseBinding` with the same `releaseName`, Ready in
  about 23 s. There's no pipeline enforcement upstream.
- **Overrides:** `componentTypeEnvironmentConfigs` (schema-governed),
  `workloadOverrides.container.env|files`, and `traitEnvironmentConfigs`.
  They're delivered through an `env-configs` ConfigMap, and kept across
  rollbacks.
- **Releases:** `autoDeploy: true` creates `<component>-<content hash>`
  releases and binds the first environment only. With it off, no release
  is created.
- **`RenderedRelease.status.resources`** lists kind, name, namespace and
  `healthStatus`.
  - The RenderedRelease is named after, and owned by, its
    `ReleaseBinding`.
  - Pods carry `openchoreo.dev/component` and `openchoreo.dev/environment`
    labels (the object names), and the workload container is `main`.
  - Pod logs with `timestamps=true` start each line with an RFC 3339
    nanosecond time. `previous=true` without a previous container
    answers 400 (spec 020 T007).
- **Workload dependencies:** `spec.dependencies.endpoints[]`, resolved
  into an address environment variable (`ConnectionsResolved`).
- **Serendip-made releases (spec 020 T005, verified):** a `ComponentRelease`
  with `{componentType: {kind, name, spec}, owner, workload}` that
  Serendip writes is accepted and runs. The embedded `spec` is the
  `ClusterComponentType`'s, which is exactly what the controller embeds.
  `workload` takes `container` and `endpoints` only; an `owner` there is
  refused (strict decoding).
- **A `DeploymentPipeline` with `promotionPaths: []`** is accepted and
  Available.
- **Since spec 020,** Serendip's Components have `autoDeploy: false`.
  Serendip writes the releases and every binding (`<component>-env-<hash>`,
  plus `<project>-env-<hash>` project bindings, and `pl-<hash>` pipelines
  per Project).

## Spec 026: secret variables (checked 2026-11-24 on OpenChoreo 1.3.1)

Answers: `specs/026-secrets-into-components/testdata/t001-openchoreo.md`.

- **Workload `env[].valueFrom.secretKeyRef`** names a `SecretReference`,
  whose only consumer is External Secrets Operator. Serendip doesn't use
  it.
- **Instead:** a Serendip-written `Secret` in the data-plane namespace,
  loaded with `envFrom`. Only its name and a version travel in the
  ReleaseBinding's `componentTypeEnvironmentConfigs.serendipSecretEnv`.
  Searching every OpenChoreo object found no value.
- **CEL:** concatenating with `configurations.toContainerEnvFrom()` needs
  `dyn(...)`. Without it the type is refused at admission (no `_+_`
  overload for `list(EnvFromEntry)`).
- **A changed pod-template annotation rolls the Deployment.** Nothing
  upstream reacts to a Secret's data changing.
- **`ProjectReleaseBinding.status.namespace`** names the data-plane
  namespace once `NamespaceReady`.
- **A ComponentRelease snapshots its type**, so a release cut before the
  type gained `serendipSecretEnv` accepts the property in its binding
  and silently ignores it. The provider checks the snapshot instead.
- **What the provider does (T004, `secretenv.go`):**
  - `SecretEnvVersion` reads the `serendip.dev/secret-env-version`
    annotation on `<cmp>-secret-env`; no project binding, or no
    `status.namespace` yet, is `ErrSecretEnvPending`.
  - `WriteSecretEnv` server-side applies that Secret (an apply 404, a
    namespace not there yet, is pending too); empty variables delete it.
    API error bodies are dropped from its errors, keeping the status only.
  - `Deploy` sets `serendipSecretEnv {name, version}` only when there's
    a version, so a Deployment without secret variables keeps its
    pre-026 binding. It returns `NeedsNewRelease` before applying the
    binding when the release's type snapshot lacks the property.
  - `Undeploy` deletes the Secret first, while the project binding still
    names the namespace.
  - `ConfigSchemas` strips the property; the validator then refuses it in
    a user's `config`. `Deploy` drops a user's value for it as well.
  - **Re-check on an upgrade:** that `status.namespace` is still where the
    project binding reports its namespace, and that the `dyn()` CEL form
    is still accepted.

## Workload identity on the component type (spec 036, checked live in T001, 2026-12-13)

On `serendip-t018` with a probe copy (`t036-service`) of `serendip-service`; detail in
`specs/036-workload-identity/testdata/t001-2-component-type.txt`.
- **`serendipIdentity`** in `environmentConfigs` is accepted. Pod fields guarded by
  `${on ? x : oc_omit()}` (labels via `oc_merge`, `automountServiceAccountToken`, `volumes`,
  `volumeMounts`) and `env` as `dyn(dependencies.toContainerEnvs()) + (on ? [...] : [])` pass admission.
- **Unset renders byte-identically** to today's type, and a Deployment moved to such a release keeps
  its generation (no roll).
- **`serviceAccountName` alone must not be omitted:** server-side apply drops it, but the deprecated
  `serviceAccount` keeps the old name, so the pods keep the identity's ServiceAccount. T001 rendered
  `${on ? sa : "default"}`; **T007 replaced it** (RP-212): no live template sets the field, so
  `"default"` gave every existing Deployment a new generation. The type sets both
  `serviceAccountName` and `serviceAccount` while on, and omits both while off: applied together
  they're owned by OpenChoreo's field manager, and omitting both cleared both, live
  (`testdata/t007-upgrade.txt`, `t007-1-identity.txt`).
- **A pre-036 release** accepts the property in its binding and silently ignores it, as with
  `serendipSecretEnv`: the provider checks the release's type snapshot.
- **T007, live with the real type:** the property's `env` as an array of `{name, value}` objects and
  `labels` as a string map are accepted and render (`dyn([...]) + (cond ? [...] : [])` for the volumes
  and mounts). The type update moved 9 bindings to new releases and rolled nothing.
- **The secret-files class** is `secrets-store.csi.x-k8s.io/v1` `SecretProviderClass`, applied by
  Serendip in the data-plane namespace (not rendered by OpenChoreo). Unit-tested in T007, live in T009.
- **Re-check on an upgrade:** the deprecated `serviceAccount` behaviour (both fields cleared when
  omitted), and the `oc_merge` and `dyn()` forms.

## HTTPS ingress (spec 034 T002 and T010, verified on 1.3.1, 2026-12-24)

- The DataPlane's `spec.gateway.ingress.external.https` (`listenerName`,
  `port`, `host`) alone, with no `http` block: app routes take hosts under
  `host`, and `ReleaseBinding.status.endpoints[].externalURLs.https`
  carries the URL (scheme `https`, the host, 443, the path). The provider
  reads `https` before `http`.
- The rendered HTTPRoute has no `sectionName`: `listenerName` isn't used
  for parentRefs, so a route attaches to every listener that allows it.
  The gateway's port 80 on `from: Same` keeps app routes off it.
- OpenChoreo stamps a hash of the DataPlane
  (`openchoreo.dev/dp-resource-hash`) on every app's pod template, so a
  DataPlane change rolls every app once (risk register RP-317).
- The DataPlane's `status.observedGeneration` is set, and
  `EnsureAppsHTTPS` reads it. It says the controller has taken the change,
  not that every route has been rendered again. Each Deployment's URL
  switched 10–22 s after the switch (`testdata/t010-serendip.txt`).
- The status heartbeat (`status.agentConnection.lastHeartbeatTime`, from
  the `manager` field manager) moves the DataPlane's resourceVersion every
  few seconds. Compare generations, not resourceVersions.
- **Re-check on an upgrade:** the https block's fields, `externalURLs.https`,
  routes without `sectionName`, and the hash on pod templates.

