# Verification: Spec 037, disable K3s's bundled Traefik

## T001: POC on a throwaway VM (2026-12-12)

One Google Cloud VM (`small3-1`, e2-standard-2, `asia-southeast1-a`),
K3s v1.36.4+k3s1 with Cilium through `serendip-agent bootstrap --cni
cilium` (spec 031's build). Each step was done by hand, the way the
plan will do it. Deployed 08:50 Sri Lanka time and torn down after the run; only the `default` network is left.

### Case A: Traefik first (the L480's case)

- Traefik up 2 min after the bootstrap. Its chart `traefik-crd
  40.1.4+up40.1.0` installed **Gateway API v1.5.1** (8 CRDs: backendtlspolicies, gatewayclasses, gateways, grpcroutes, httproutes,
  listenersets, referencegrants, tlsroutes). Each was annotated
  `helm.sh/resource-policy: keep`, labelled `managed-by: Helm` and in
  release `traefik-crd`. The chart's own 31 `traefik.io` /
  `hub.traefik.io` CRDs carried no `keep`. The chart installs no
  admission policy.
- Made: a GatewayClass, a Gateway and an HTTPRoute (namespace `poc`).
- Step 2 by hand: the Gateway API CRDs' `meta.helm.sh/release-name`,
  `-namespace` and `managed-by` removed (`keep` stays).
- The drop-in `/etc/rancher/k3s/config.yaml.d/60-serendip-bundled-ingress.yaml`
  (`disable+: [traefik]`), then `systemctl restart k3s`: 13 s. **Every
  Traefik part was gone 32 s later**: both HelmCharts, the Deployment,
  the Service, the ServiceLB pod, the installer pods, both Helm
  releases' Secrets, and the manifest.
- **All 8 Gateway API CRDs kept their UIDs; the GatewayClass, Gateway
  and HTTPRoute kept theirs.** The 31 Traefik CRDs were deleted (as
  expected: no `keep`).
- A second restart: Traefik stays gone. On every start K3s writes
  `traefik.yaml` and then deletes it at once (event
  `DeletingManifest`), so nothing is ever deployed.
- The agent's settings reader (`agent/ops` `serverSettings`, run on
  copies of the VM's drop-in and unit): `disable=traefik
  disable-network-policy=true flannel-backend=none
  secrets-encryption=true`. So `disable+:` is read as the plan assumes.

### Case B: Serendip first (T030's case)

- K3s uninstalled and bootstrapped fresh; Serendip's pinned Gateway API
  v1.6.1 applied as soon as K3s was ready (the manifest's SHA-256
  `24d931f2…` equals `providers/internal/gatewayapi`'s). Both Traefik
  installers then failed and restarted (the `traefik-crd` one on the
  existing CRDs); no `traefik.io` CRD was installed (the chart failed
  as a whole).
- The drop-in and a restart: **the installer pods and jobs were gone 43 s
  later**. The Gateway API CRDs were unchanged (same UID, v1.6.1, no
  Helm ownership).

### Case C: the drop-in before the install (new installs)

- K3s uninstalled; the drop-in written; bootstrapped. 2.5 min later: no
  Traefik HelmChart, Deployment, Service, pod, Job or CRD at any point;
  only Cilium's HelmChart. No Gateway API CRDs (Serendip installs them).

### What this changes

- **No plan amendment.** Every unconfirmed point held: the Gateway API
  definitions and their objects are kept; `disable+:` in a drop-in
  works and the agent reads it; an uninstall where the chart never
  installed ends cleanly (B); the `traefik.io` CRDs go.
- **A correction to plan fact F5:** K3s v1.36.4 ships Gateway API
  **v1.5.1**, not v1.6.1. The L480's CRDs read v1.6.1 because Serendip's
  gateway provider upgraded them in place while Helm still owned them
  (exactly the two-owners problem). After the migration Serendip owns
  them alone, so nothing will change their version back.
- The chart installs no admission policy: step 2 needs only the CRDs
  (the safe-upgrades policy is Serendip's own).
