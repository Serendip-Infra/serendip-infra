# edge-1 footprint — 2026-11-28 11:47 UTC

## Machine

- Host: linux/amd64, Intel(R) Core(TM) i5-8250U CPU @ 1.60GHz
- Node: serendip-l480 (Ubuntu 24.04.5 LTS, kernel 6.8.0-151-generic, containerd://2.3.4-k3s1.36, kubelet v1.36.4+k3s1)
- Node capacity reported by Kubernetes: 8 CPU, 7892580Ki memory
- Settle 180s, then 12 samples every 10s

### Platform at idle (no workloads)

| Group | Memory mean (MiB) | Memory max | CPU mean (mcores) | CPU max |
|---|---|---|---|---|
| Kubernetes system | 66.3 | 67.6 | 20.5 | 24.0 |
| Secrets (OpenBao) | 17.9 | 19.0 | 14.2 | 15.6 |
| Certificates (cert-manager) | 70.5 | 75.2 | 4.6 | 6.4 |
| Application platform: control plane | 55.7 | 56.8 | 11.4 | 15.3 |
| Application platform: data plane | 6.5 | 6.7 | 0.1 | 0.5 |
| Gateway (kgateway) | 57.5 | 60.9 | 12.5 | 17.1 |
| Identity (ThunderID) | 12.0 | 12.1 | 0.7 | 1.5 |
| Networking (Cilium) | 251.6 | 267.8 | 92.7 | 100.9 |
| Node overhead outside pods (kubelet, container runtime, system) | 1426.7 | 1443.7 | 370.2 | 500.3 |
| **Node total** | 1964.6 | 1982.7 | 526.7 | 656.2 |

Container images on disk: 3155 MiB. (Node filesystem used: 11937 MiB; on kind this is the whole Docker VM disk, not Serendip's.)

Largest pods by memory:

| Pod | Group | Memory mean (MiB) | CPU mean (mcores) |
|---|---|---|---|
| kube-system/cilium-8svvq | Networking (Cilium) | 197.5 | 72.9 |
| kube-system/cilium-operator-6f4dcb6cf5-zz6bh | Networking (Cilium) | 39.6 | 11.2 |
| kgateway-system/kgateway-75ff9596b5-bgq5t | Gateway (kgateway) | 37.9 | 3.3 |
| cert-manager/cert-manager-cainjector-6468bc96c7-9z9hk | Certificates (cert-manager) | 30.0 | 1.5 |
| cert-manager/cert-manager-76ffbfcbfc-crdr5 | Certificates (cert-manager) | 27.6 | 2.1 |
| openchoreo-control-plane/controller-manager-797956f968-vd9rd | Application platform: control plane | 22.2 | 9.4 |
| kube-system/metrics-server-6dc596dfb8-lwnw8 | Kubernetes system | 22.2 | 12.4 |
| kube-system/traefik-59b7647586-z6jvh | Kubernetes system | 19.6 | 1.1 |
| kgateway-system/serendip-external-6f85f66999-7nwgv | Gateway (kgateway) | 19.6 | 9.2 |
| serendip-system/openbao-0 | Secrets (OpenBao) | 17.9 | 14.2 |

Volumes (PersistentVolumeClaims):

| Volume | Group | Used first (MiB) | Used last (MiB) | Capacity (MiB) | Growth over the phase | Per day (extrapolated) |
|---|---|---|---|---|---|---|
| serendip-identity/thunderid-certs-pvc | Identity (ThunderID) | 11919.8 | 11926.7 | 118555 | +6.9 MiB in 1m56s | 5168.9 MiB |
| serendip-identity/thunderid-database-pvc | Identity (ThunderID) | 11919.8 | 11926.7 | 118555 | +6.9 MiB in 1m56s | 5168.9 MiB |
| serendip-identity/thunderid-secrets-pvc | Identity (ThunderID) | 11919.8 | 11926.7 | 118555 | +6.9 MiB in 1m56s | 5168.9 MiB |
| serendip-system/openbao-data | Secrets (OpenBao) | 11919.8 | 11926.9 | 118555 | +7.1 MiB in 1m56s | 5282.9 MiB |

### serendipd (host process)

| | Mean | Max |
|---|---|---|
| RSS (MiB) | 28.2 | 28.3 |
| CPU (millicores) | 1.1 | 7.0 |

### Constitution rule 4 (control plane < 256 MiB RSS, < 5% CPU at idle)

- RSS 28.2 MiB: **PASS**
- CPU 0.01% of 8.0 cores: **PASS**
- covers serendipd only: serendip-agent is not a long-running daemon yet and is not measured

### With 3 light Components deployed

| Group | Memory mean (MiB) | Memory max | CPU mean (mcores) | CPU max |
|---|---|---|---|---|
| Kubernetes system | 71.6 | 72.6 | 20.2 | 24.6 |
| Secrets (OpenBao) | 18.5 | 18.7 | 13.9 | 14.9 |
| Certificates (cert-manager) | 69.1 | 69.2 | 4.5 | 6.8 |
| Application platform: control plane | 66.1 | 66.2 | 13.2 | 17.7 |
| Application platform: data plane | 7.5 | 7.9 | 0.1 | 0.7 |
| Gateway (kgateway) | 59.2 | 63.3 | 11.7 | 14.5 |
| Identity (ThunderID) | 12.0 | 12.0 | 0.7 | 1.5 |
| Workloads | 21.6 | 21.6 | 0.0 | 0.0 |
| Networking (Cilium) | 254.1 | 254.7 | 96.6 | 107.6 |
| Node overhead outside pods (kubelet, container runtime, system) | 1465.1 | 1468.2 | 410.9 | 602.6 |
| **Node total** | 2044.8 | 2052.1 | 571.6 | 766.3 |

Container images on disk: 3205 MiB. (Node filesystem used: 12010 MiB; on kind this is the whole Docker VM disk, not Serendip's.)

Largest pods by memory:

| Pod | Group | Memory mean (MiB) | CPU mean (mcores) |
|---|---|---|---|
| kube-system/cilium-8svvq | Networking (Cilium) | 201.0 | 75.7 |
| kgateway-system/kgateway-75ff9596b5-bgq5t | Gateway (kgateway) | 39.1 | 3.2 |
| kube-system/cilium-operator-6f4dcb6cf5-zz6bh | Networking (Cilium) | 38.0 | 11.0 |
| openchoreo-control-plane/controller-manager-797956f968-vd9rd | Application platform: control plane | 32.2 | 11.4 |
| cert-manager/cert-manager-cainjector-6468bc96c7-9z9hk | Certificates (cert-manager) | 29.7 | 1.4 |
| cert-manager/cert-manager-76ffbfcbfc-crdr5 | Certificates (cert-manager) | 26.8 | 2.0 |
| kube-system/traefik-59b7647586-z6jvh | Kubernetes system | 23.6 | 1.0 |
| kube-system/metrics-server-6dc596dfb8-lwnw8 | Kubernetes system | 23.2 | 12.2 |
| kgateway-system/serendip-external-6f85f66999-7nwgv | Gateway (kgateway) | 20.1 | 8.5 |
| serendip-system/openbao-0 | Secrets (OpenBao) | 18.5 | 13.9 |

Volumes (PersistentVolumeClaims):

| Volume | Group | Used first (MiB) | Used last (MiB) | Capacity (MiB) | Growth over the phase | Per day (extrapolated) |
|---|---|---|---|---|---|---|
| serendip-identity/thunderid-certs-pvc | Identity (ThunderID) | 12009.4 | 12009.6 | 118555 | +0.2 MiB in 1m56s | 151.7 MiB |
| serendip-identity/thunderid-database-pvc | Identity (ThunderID) | 12009.4 | 12009.6 | 118555 | +0.2 MiB in 1m56s | 151.7 MiB |
| serendip-identity/thunderid-secrets-pvc | Identity (ThunderID) | 12009.4 | 12009.6 | 118555 | +0.2 MiB in 1m56s | 151.7 MiB |
| serendip-system/openbao-data | Secrets (OpenBao) | 12009.4 | 12009.6 | 118555 | +0.2 MiB in 1m56s | 140.0 MiB |

### serendipd with 3 web-console tabs polling

159 requests (1.28/s), 0 errors.

| | No tabs | 3 tabs |
|---|---|---|
| RSS mean (MiB) | 28.6 | 29.0 |
| CPU mean (millicores) | 2.9 | 6.1 |

- CPU 0.08% of 8.0 cores (budget < 5%, no request errors): **PASS**
- RSS 29.0 MiB (budget < 256 MiB): **PASS**


### 16 GB headroom

Budget = 16 GB − 2 GB host OS = 14336 MiB. Projected = platform 1993 MiB + 10 × 12.6 MiB per Component = 2119 MiB (15% of budget).

**Verdict: fits 16 GB comfortably.**

### Timings

- Cold start (fresh cluster, includes image pulls): 148s
- Warm restart (everything installed): 36s
- Component create → Serving: 52s, 34s, 34s (includes the image pull; status is re-checked about 2, 6, 14, 22 and 30s after create)
