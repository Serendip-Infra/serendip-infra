# edge-1 footprint — 2026-11-29 05:31 UTC

## Machine

- Host: linux/amd64, Intel(R) Core(TM) i5-8250U CPU @ 1.60GHz
- Node: serendip-l480 (Ubuntu 24.04.5 LTS, kernel 6.8.0-151-generic, containerd://2.3.4-k3s1.36, kubelet v1.36.4+k3s1)
- Node capacity reported by Kubernetes: 8 CPU, 7892572Ki memory
- Settle 180s, then 12 samples every 10s

### Platform at idle (no workloads)

| Group | Memory mean (MiB) | Memory max | CPU mean (mcores) | CPU max |
|---|---|---|---|---|
| Kubernetes system | 69.3 | 72.9 | 20.8 | 34.0 |
| Secrets (OpenBao) | 18.0 | 18.3 | 11.6 | 14.1 |
| Certificates (cert-manager) | 72.5 | 79.6 | 4.5 | 7.1 |
| Application platform: control plane | 56.7 | 58.2 | 8.7 | 11.0 |
| Application platform: data plane | 6.5 | 6.7 | 0.1 | 0.5 |
| Gateway (kgateway) | 55.7 | 65.6 | 12.0 | 15.8 |
| Identity (ThunderID) | 12.2 | 12.2 | 0.6 | 1.6 |
| Networking (Cilium) | 248.0 | 257.2 | 97.5 | 120.0 |
| Node overhead outside pods (kubelet, container runtime, system) | 1436.0 | 1456.2 | 341.8 | 434.3 |
| **Node total** | 1974.9 | 1992.9 | 497.6 | 605.5 |

Container images on disk: 3185 MiB. (Node filesystem used: 12170 MiB; on kind this is the whole Docker VM disk, not Serendip's.)

Largest pods by memory:

| Pod | Group | Memory mean (MiB) | CPU mean (mcores) |
|---|---|---|---|
| kube-system/cilium-tbnp6 | Networking (Cilium) | 193.2 | 78.4 |
| kube-system/cilium-operator-6f4dcb6cf5-mm58w | Networking (Cilium) | 40.3 | 11.3 |
| kgateway-system/kgateway-75ff9596b5-lrv77 | Gateway (kgateway) | 36.0 | 3.7 |
| cert-manager/cert-manager-cainjector-6468bc96c7-snrzn | Certificates (cert-manager) | 30.7 | 1.7 |
| cert-manager/cert-manager-76ffbfcbfc-4mps2 | Certificates (cert-manager) | 28.5 | 1.9 |
| openchoreo-control-plane/controller-manager-797956f968-fbcth | Application platform: control plane | 23.1 | 6.9 |
| kube-system/traefik-59b7647586-cpkkj | Kubernetes system | 22.3 | 2.2 |
| kube-system/metrics-server-6dc596dfb8-j8rjc | Kubernetes system | 21.9 | 11.3 |
| kgateway-system/serendip-external-6f85f66999-fq5nh | Gateway (kgateway) | 19.7 | 8.3 |
| serendip-system/openbao-0 | Secrets (OpenBao) | 18.0 | 11.6 |

Volumes (PersistentVolumeClaims):

| Volume | Group | Used first (MiB) | Used last (MiB) | Capacity (MiB) | Growth over the phase | Per day (extrapolated) |
|---|---|---|---|---|---|---|
| serendip-identity/thunderid-certs-pvc | Identity (ThunderID) | 0.0 | 0.0 | 16 | +0.0 MiB in 1m57s | 0.0 MiB |
| serendip-identity/thunderid-database-pvc | Identity (ThunderID) | 1.1 | 1.1 | 1024 | +0.0 MiB in 1m57s | 0.0 MiB |
| serendip-identity/thunderid-secrets-pvc | Identity (ThunderID) | 0.0 | 0.0 | 16 | +0.0 MiB in 1m57s | 0.0 MiB |
| serendip-system/openbao-data | Secrets (OpenBao) | 4.4 | 4.4 | 1024 | +0.0 MiB in 1m57s | 0.0 MiB |

### serendipd (host process)

| | Mean | Max |
|---|---|---|
| RSS (MiB) | 28.2 | 28.2 |
| CPU (millicores) | 0.4 | 2.0 |

### Constitution rule 4 (control plane < 256 MiB RSS, < 5% CPU at idle)

- RSS 28.2 MiB: **PASS**
- CPU 0.01% of 8.0 cores: **PASS**
- covers serendipd only: serendip-agent is not a long-running daemon yet and is not measured


### 16 GB headroom

**Verdict: not computed: no light-workload data.**

### Timings

- Cold start (fresh cluster, includes image pulls): 159s
- Warm restart (everything installed): 36s
- Component create → Serving:  (includes the image pull; status is re-checked about 2, 6, 14, 22 and 30s after create)

## Package: openchoreo-observability-plane

Install (create → Ready, with image pulls): 3m10s

### Installed, idle (60 samples)

| Group | Memory mean (MiB) | Memory max | CPU mean (mcores) | CPU max |
|---|---|---|---|---|
| Kubernetes system | 69.6 | 71.4 | 20.8 | 26.9 |
| Secrets (OpenBao) | 18.5 | 18.7 | 14.0 | 15.6 |
| Certificates (cert-manager) | 69.1 | 69.6 | 4.5 | 8.7 |
| Application platform: control plane | 56.5 | 57.3 | 9.1 | 13.8 |
| Application platform: data plane | 6.1 | 6.1 | 0.1 | 0.5 |
| Gateway (kgateway) | 58.3 | 58.4 | 12.3 | 16.9 |
| Identity (ThunderID) | 12.3 | 12.6 | 0.5 | 1.8 |
| Observability | 266.8 | 287.8 | 34.3 | 40.8 |
| Networking (Cilium) | 258.3 | 259.5 | 111.2 | 137.4 |
| Node overhead outside pods (kubelet, container runtime, system) | 2110.2 | 2123.1 | 409.8 | 571.7 |
| **Node total** | 2925.6 | 2944.5 | 616.5 | 766.9 |

Container images on disk: 4195 MiB. (Node filesystem used: 13588 MiB; on kind this is the whole Docker VM disk, not Serendip's.)

Largest pods by memory:

| Pod | Group | Memory mean (MiB) | CPU mean (mcores) |
|---|---|---|---|
| kube-system/cilium-tbnp6 | Networking (Cilium) | 204.4 | 91.2 |
| openchoreo-observability-plane/openobserve-0 | Observability | 119.2 | 13.3 |
| openchoreo-observability-plane/openchoreo-observability-prometheus-6845d48798-hp7wk | Observability | 80.4 | 9.2 |
| kube-system/cilium-operator-6f4dcb6cf5-mm58w | Networking (Cilium) | 39.2 | 11.3 |
| kgateway-system/kgateway-75ff9596b5-lrv77 | Gateway (kgateway) | 37.6 | 3.2 |
| cert-manager/cert-manager-cainjector-6468bc96c7-snrzn | Certificates (cert-manager) | 30.0 | 1.6 |
| cert-manager/cert-manager-76ffbfcbfc-4mps2 | Certificates (cert-manager) | 26.3 | 1.8 |
| kube-system/metrics-server-6dc596dfb8-j8rjc | Kubernetes system | 23.2 | 12.4 |
| openchoreo-control-plane/controller-manager-797956f968-fbcth | Application platform: control plane | 23.0 | 7.1 |
| kube-system/traefik-59b7647586-cpkkj | Kubernetes system | 20.8 | 1.1 |

Volumes (PersistentVolumeClaims):

| Volume | Group | Used first (MiB) | Used last (MiB) | Capacity (MiB) | Growth over the phase | Per day (extrapolated) |
|---|---|---|---|---|---|---|
| openchoreo-observability-plane/data-openobserve-0 | Observability | 6.4 | 6.3 | 5120 | -0.1 MiB in 10m3s | -11.2 MiB |
| openchoreo-observability-plane/observer-alerts-data | Observability | 0.1 | 0.1 | 128 | +0.0 MiB in 10m3s | 0.0 MiB |
| openchoreo-observability-plane/openchoreo-observability-prometheus | Observability | 0.6 | 1.0 | 3072 | +0.4 MiB in 10m3s | 58.2 MiB |
| serendip-identity/thunderid-certs-pvc | Identity (ThunderID) | 0.0 | 0.0 | 16 | +0.0 MiB in 10m3s | 0.0 MiB |
| serendip-identity/thunderid-database-pvc | Identity (ThunderID) | 1.2 | 1.3 | 1024 | +0.1 MiB in 10m3s | 15.7 MiB |
| serendip-identity/thunderid-secrets-pvc | Identity (ThunderID) | 0.0 | 0.0 | 16 | +0.0 MiB in 10m3s | 0.0 MiB |
| serendip-system/openbao-data | Secrets (OpenBao) | 4.4 | 4.4 | 1024 | +0.0 MiB in 10m3s | 0.0 MiB |

serendipd with the package idle: 29.0 MiB RSS, 2.71 mcores mean (without the package, same run: 28.2 MiB, 0.45 mcores). Resync on the fingerprint path: **+2.26 mcores**.

### Under load (60 samples over 10 min)

| Group | Memory mean (MiB) | Memory max | CPU mean (mcores) | CPU max |
|---|---|---|---|---|
| Kubernetes system | 70.2 | 71.4 | 20.4 | 24.4 |
| Secrets (OpenBao) | 18.6 | 18.9 | 12.3 | 18.0 |
| Certificates (cert-manager) | 69.1 | 69.6 | 4.6 | 8.3 |
| Application platform: control plane | 56.5 | 56.8 | 8.7 | 11.6 |
| Application platform: data plane | 6.1 | 6.1 | 0.1 | 0.5 |
| Gateway (kgateway) | 57.6 | 59.0 | 11.9 | 17.8 |
| Identity (ThunderID) | 12.3 | 12.3 | 0.5 | 1.8 |
| Observability | 344.2 | 425.6 | 107.5 | 192.7 |
| Networking (Cilium) | 269.1 | 273.8 | 115.1 | 193.2 |
| Other: serendip-obs-load | 3.2 | 3.3 | 3.3 | 44.5 |
| Node overhead outside pods (kubelet, container runtime, system) | 2201.5 | 2255.3 | 446.1 | 686.6 |
| **Node total** | 3108.6 | 3158.9 | 730.5 | 951.4 |

Container images on disk: 4217 MiB. (Node filesystem used: 13638 MiB; on kind this is the whole Docker VM disk, not Serendip's.)

Largest pods by memory:

| Pod | Group | Memory mean (MiB) | CPU mean (mcores) |
|---|---|---|---|
| kube-system/cilium-tbnp6 | Networking (Cilium) | 215.2 | 96.1 |
| openchoreo-observability-plane/openobserve-0 | Observability | 184.3 | 64.4 |
| openchoreo-observability-plane/openchoreo-observability-prometheus-6845d48798-hp7wk | Observability | 85.6 | 11.6 |
| kube-system/cilium-operator-6f4dcb6cf5-mm58w | Networking (Cilium) | 39.3 | 10.7 |
| kgateway-system/kgateway-75ff9596b5-lrv77 | Gateway (kgateway) | 36.9 | 3.1 |
| cert-manager/cert-manager-cainjector-6468bc96c7-snrzn | Certificates (cert-manager) | 30.0 | 1.6 |
| cert-manager/cert-manager-76ffbfcbfc-4mps2 | Certificates (cert-manager) | 26.2 | 1.9 |
| kube-system/metrics-server-6dc596dfb8-j8rjc | Kubernetes system | 23.5 | 12.0 |
| openchoreo-control-plane/controller-manager-797956f968-fbcth | Application platform: control plane | 23.1 | 7.0 |
| kube-system/traefik-59b7647586-cpkkj | Kubernetes system | 20.8 | 1.1 |

Volumes (PersistentVolumeClaims):

| Volume | Group | Used first (MiB) | Used last (MiB) | Capacity (MiB) | Growth over the phase | Per day (extrapolated) |
|---|---|---|---|---|---|---|
| openchoreo-observability-plane/data-openobserve-0 | Observability | 6.5 | 12.8 | 5120 | +6.3 MiB in 10m4s | 895.5 MiB |
| openchoreo-observability-plane/observer-alerts-data | Observability | 0.1 | 0.1 | 128 | +0.0 MiB in 10m4s | 0.0 MiB |
| openchoreo-observability-plane/openchoreo-observability-prometheus | Observability | 1.1 | 1.7 | 3072 | +0.6 MiB in 10m4s | 88.3 MiB |
| serendip-identity/thunderid-certs-pvc | Identity (ThunderID) | 0.0 | 0.0 | 16 | +0.0 MiB in 10m4s | 0.0 MiB |
| serendip-identity/thunderid-database-pvc | Identity (ThunderID) | 1.3 | 1.4 | 1024 | +0.1 MiB in 10m4s | 16.8 MiB |
| serendip-identity/thunderid-secrets-pvc | Identity (ThunderID) | 0.0 | 0.0 | 16 | +0.0 MiB in 10m4s | 0.0 MiB |
| serendip-system/openbao-data | Secrets (OpenBao) | 4.4 | 4.4 | 1024 | +0.0 MiB in 10m4s | 0.0 MiB |

serendipd: 29.1 MiB RSS, 3.09 mcores mean.

### Disk phase, still under load (61 samples over 60 min)

| Group | Memory mean (MiB) | Memory max | CPU mean (mcores) | CPU max |
|---|---|---|---|---|
| Kubernetes system | 72.8 | 73.9 | 20.2 | 25.9 |
| Secrets (OpenBao) | 19.2 | 19.4 | 11.8 | 18.8 |
| Certificates (cert-manager) | 69.3 | 69.6 | 4.0 | 5.6 |
| Application platform: control plane | 67.5 | 68.0 | 10.1 | 18.4 |
| Application platform: data plane | 7.6 | 7.9 | 0.7 | 5.2 |
| Gateway (kgateway) | 58.7 | 58.8 | 11.2 | 13.7 |
| Identity (ThunderID) | 12.1 | 12.2 | 0.5 | 1.9 |
| Workloads | 15.1 | 15.8 | 26.1 | 28.4 |
| Observability | 437.6 | 592.7 | 142.6 | 316.6 |
| Networking (Cilium) | 283.6 | 284.8 | 145.6 | 190.4 |
| Other: serendip-obs-load | 3.3 | 3.3 | 2.5 | 2.9 |
| Tracing (collector) | 50.1 | 50.4 | 5.1 | 5.8 |
| Node overhead outside pods (kubelet, container runtime, system) | 2724.2 | 2846.7 | 425.5 | 647.4 |
| **Node total** | 3820.9 | 3934.1 | 806.0 | 1161.9 |

Container images on disk: 4618 MiB. (Node filesystem used: 14282 MiB; on kind this is the whole Docker VM disk, not Serendip's.)

Largest pods by memory:

| Pod | Group | Memory mean (MiB) | CPU mean (mcores) |
|---|---|---|---|
| openchoreo-observability-plane/openobserve-0 | Observability | 260.1 | 96.8 |
| kube-system/cilium-tbnp6 | Networking (Cilium) | 228.1 | 111.4 |
| openchoreo-observability-plane/openchoreo-observability-prometheus-6845d48798-hp7wk | Observability | 98.1 | 13.3 |
| openchoreo-observability-plane/opentelemetry-collector-664fdc54f4-2cssr | Tracing (collector) | 50.1 | 5.1 |
| kube-system/cilium-operator-6f4dcb6cf5-mm58w | Networking (Cilium) | 39.6 | 10.2 |
| kgateway-system/kgateway-75ff9596b5-lrv77 | Gateway (kgateway) | 37.2 | 2.6 |
| openchoreo-control-plane/controller-manager-797956f968-fbcth | Application platform: control plane | 32.9 | 8.2 |
| cert-manager/cert-manager-cainjector-6468bc96c7-snrzn | Certificates (cert-manager) | 30.0 | 1.3 |
| cert-manager/cert-manager-76ffbfcbfc-4mps2 | Certificates (cert-manager) | 26.2 | 1.5 |
| kube-system/metrics-server-6dc596dfb8-j8rjc | Kubernetes system | 24.9 | 11.8 |

Volumes (PersistentVolumeClaims):

| Volume | Group | Used first (MiB) | Used last (MiB) | Capacity (MiB) | Growth over the phase | Per day (extrapolated) |
|---|---|---|---|---|---|---|
| openchoreo-observability-plane/data-openobserve-0 | Observability | 25.9 | 62.6 | 5120 | +36.7 MiB in 1h0m13s | 877.7 MiB |
| openchoreo-observability-plane/observer-alerts-data | Observability | 0.1 | 0.1 | 128 | +0.0 MiB in 1h0m13s | 0.0 MiB |
| openchoreo-observability-plane/openchoreo-observability-prometheus | Observability | 4.3 | 7.5 | 3072 | +3.2 MiB in 1h0m13s | 76.7 MiB |
| serendip-identity/thunderid-certs-pvc | Identity (ThunderID) | 0.0 | 0.0 | 16 | +0.0 MiB in 1h0m13s | 0.0 MiB |
| serendip-identity/thunderid-database-pvc | Identity (ThunderID) | 1.1 | 1.2 | 1024 | +0.1 MiB in 1h0m13s | 2.1 MiB |
| serendip-identity/thunderid-secrets-pvc | Identity (ThunderID) | 0.0 | 0.0 | 16 | +0.0 MiB in 1h0m13s | 0.0 MiB |
| serendip-system/openbao-data | Secrets (OpenBao) | 4.4 | 4.4 | 1024 | +0.0 MiB in 1h0m13s | 0.0 MiB |

serendipd: 30.0 MiB RSS, 5.74 mcores mean.

## HTTP traffic and tracing

A caller calling a server every 100 ms (t012-otel:2), under the log load.

| Phase | Node mean / max (MiB) | Node CPU mean / max (mcores) | Networking (Cilium) MiB / mcores | Observability MiB / mcores | Tracing (collector) MiB / mcores | Workloads MiB / mcores | serendipd RSS / CPU |
|---|---|---|---|---|---|---|---|
| HTTP traffic | 3337 / 3515 | 808 / 1065 | 279 / 145 | 393 / 128 | – | 29 / 26 | 29.7 MiB / 3.98 mcores |
| HTTP traffic, traced | 3753 / 3992 | 830 / 1196 | 283 / 144 | 418 / 137 | 49 / 6 | 15 / 26 | 29.8 MiB / 5.61 mcores |

- Tracing installed in 50s; traced − untraced, node: **+415 MiB mean (+477 at max), +22 mcores mean (+132 at max)**
- Observability volumes, untraced: +6.5 MiB over 20m8s, about 469 MiB a day
- Observability volumes, traced: +8.9 MiB over 20m12s, about 638 MiB a day
- The server's Deployment listed 50 traces from the last 5 minutes at the end

The load driver's queries:

```
metrics: 216 queries, 0 not 2xx, mean 0.036 s, max 0.271 s
logs: 648 queries, 0 not 2xx, mean 0.901 s, max 6.368 s
```

### Stated cost (Requirements)

The node's use beyond the platform phase above (1975 MiB, 498 mcores mean), never below the package's own pods.

| | Idle memory | Idle CPU | Peak memory | Peak CPU |
|---|---|---|---|---|
| **Stated (node)** | 951 MiB | 119 mcores | 1960 MiB | 665 mcores |
| Package's own pods | 267 MiB | 35 mcores | 593 MiB | 317 mcores |

Disk: the package's 3 volumes grew 39.9 MiB over 60 min of the disk phase, **955 MiB a day** extrapolated, of 8320 MiB capacity.
