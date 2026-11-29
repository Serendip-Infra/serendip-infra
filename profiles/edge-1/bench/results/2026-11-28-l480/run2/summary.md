
# edge-1 footprint — 2026-11-28 12:39 UTC

## Machine

- Host: linux/amd64, Intel(R) Core(TM) i5-8250U CPU @ 1.60GHz
- Node: serendip-l480 (Ubuntu 24.04.5 LTS, kernel 6.8.0-151-generic, containerd://2.3.4-k3s1.36, kubelet v1.36.4+k3s1)
- Node capacity reported by Kubernetes: 8 CPU, 7892584Ki memory
- Settle 180s, then 12 samples every 10s

### Platform at idle (no workloads)

| Group | Memory mean (MiB) | Memory max | CPU mean (mcores) | CPU max |
|---|---|---|---|---|
| Kubernetes system | 70.9 | 72.2 | 22.3 | 36.5 |
| Secrets (OpenBao) | 17.9 | 18.0 | 15.0 | 18.8 |
| Certificates (cert-manager) | 70.4 | 72.2 | 4.8 | 8.1 |
| Application platform: control plane | 56.7 | 59.2 | 9.4 | 13.1 |
| Application platform: data plane | 6.3 | 6.5 | 0.1 | 0.5 |
| Gateway (kgateway) | 57.1 | 66.2 | 11.4 | 14.1 |
| Identity (ThunderID) | 11.9 | 12.0 | 0.6 | 1.7 |
| Networking (Cilium) | 245.7 | 246.3 | 96.7 | 103.2 |
| Node overhead outside pods (kubelet, container runtime, system) | 1434.9 | 1439.0 | 363.6 | 494.3 |
| **Node total** | 1971.8 | 1976.4 | 523.8 | 655.6 |

Container images on disk: 3155 MiB. (Node filesystem used: 11948 MiB; on kind this is the whole Docker VM disk, not Serendip's.)

Largest pods by memory:

| Pod | Group | Memory mean (MiB) | CPU mean (mcores) |
|---|---|---|---|
| kube-system/cilium-gp6cn | Networking (Cilium) | 192.0 | 77.6 |
| kube-system/cilium-operator-6f4dcb6cf5-lcrdr | Networking (Cilium) | 39.2 | 11.0 |
| kgateway-system/kgateway-75ff9596b5-kxmq7 | Gateway (kgateway) | 37.4 | 3.0 |
| cert-manager/cert-manager-cainjector-6468bc96c7-v7f5q | Certificates (cert-manager) | 29.8 | 1.7 |
| cert-manager/cert-manager-76ffbfcbfc-h22mv | Certificates (cert-manager) | 27.2 | 1.9 |
| kube-system/traefik-59b7647586-s2mps | Kubernetes system | 24.0 | 2.7 |
| openchoreo-control-plane/controller-manager-797956f968-c9d8m | Application platform: control plane | 22.9 | 7.5 |
| kube-system/metrics-server-6dc596dfb8-52mcg | Kubernetes system | 21.9 | 12.4 |
| kgateway-system/serendip-external-6f85f66999-n8clj | Gateway (kgateway) | 19.7 | 8.4 |
| serendip-system/openbao-0 | Secrets (OpenBao) | 17.9 | 15.0 |

Volumes (PersistentVolumeClaims):

| Volume | Group | Used first (MiB) | Used last (MiB) | Capacity (MiB) | Growth over the phase | Per day (extrapolated) |
|---|---|---|---|---|---|---|
| serendip-identity/thunderid-certs-pvc | Identity (ThunderID) | 11941.6 | 11948.2 | 118555 | +6.6 MiB in 1m58s | 4859.3 MiB |
| serendip-identity/thunderid-database-pvc | Identity (ThunderID) | 11941.6 | 11948.2 | 118555 | +6.6 MiB in 1m58s | 4859.3 MiB |
| serendip-identity/thunderid-secrets-pvc | Identity (ThunderID) | 11941.6 | 11948.2 | 118555 | +6.6 MiB in 1m58s | 4859.3 MiB |
| serendip-system/openbao-data | Secrets (OpenBao) | 11941.6 | 11948.2 | 118555 | +6.6 MiB in 1m58s | 4847.9 MiB |

### serendipd (host process)

| | Mean | Max |
|---|---|---|
| RSS (MiB) | 27.8 | 27.9 |
| CPU (millicores) | 1.5 | 12.9 |

### Constitution rule 4 (control plane < 256 MiB RSS, < 5% CPU at idle)

- RSS 27.8 MiB: **PASS**
- CPU 0.02% of 8.0 cores: **PASS**
- covers serendipd only: serendip-agent is not a long-running daemon yet and is not measured

### With 3 light Components deployed

| Group | Memory mean (MiB) | Memory max | CPU mean (mcores) | CPU max |
|---|---|---|---|---|
| Kubernetes system | 69.0 | 69.4 | 20.0 | 22.1 |
| Secrets (OpenBao) | 18.5 | 18.5 | 13.5 | 15.5 |
| Certificates (cert-manager) | 69.3 | 69.5 | 4.8 | 7.7 |
| Application platform: control plane | 66.4 | 66.6 | 10.6 | 13.3 |
| Application platform: data plane | 7.5 | 7.7 | 0.1 | 0.6 |
| Gateway (kgateway) | 58.2 | 58.3 | 13.0 | 17.0 |
| Identity (ThunderID) | 12.0 | 12.1 | 0.7 | 1.7 |
| Workloads | 21.5 | 21.5 | 0.0 | 0.0 |
| Networking (Cilium) | 253.5 | 254.0 | 99.8 | 112.2 |
| Node overhead outside pods (kubelet, container runtime, system) | 1490.0 | 1499.8 | 363.5 | 427.1 |
| **Node total** | 2065.9 | 2075.1 | 526.1 | 588.3 |

Container images on disk: 3205 MiB. (Node filesystem used: 12026 MiB; on kind this is the whole Docker VM disk, not Serendip's.)

Largest pods by memory:

| Pod | Group | Memory mean (MiB) | CPU mean (mcores) |
|---|---|---|---|
| kube-system/cilium-gp6cn | Networking (Cilium) | 199.7 | 78.4 |
| kube-system/cilium-operator-6f4dcb6cf5-lcrdr | Networking (Cilium) | 38.7 | 10.3 |
| kgateway-system/kgateway-75ff9596b5-kxmq7 | Gateway (kgateway) | 38.1 | 3.5 |
| openchoreo-control-plane/controller-manager-797956f968-c9d8m | Application platform: control plane | 32.2 | 8.7 |
| cert-manager/cert-manager-cainjector-6468bc96c7-v7f5q | Certificates (cert-manager) | 29.6 | 1.9 |
| cert-manager/cert-manager-76ffbfcbfc-h22mv | Certificates (cert-manager) | 27.0 | 2.0 |
| kube-system/metrics-server-6dc596dfb8-52mcg | Kubernetes system | 23.1 | 12.1 |
| kube-system/traefik-59b7647586-s2mps | Kubernetes system | 20.7 | 1.0 |
| kgateway-system/serendip-external-6f85f66999-n8clj | Gateway (kgateway) | 20.2 | 9.6 |
| serendip-system/openbao-0 | Secrets (OpenBao) | 18.5 | 13.5 |

Volumes (PersistentVolumeClaims):

| Volume | Group | Used first (MiB) | Used last (MiB) | Capacity (MiB) | Growth over the phase | Per day (extrapolated) |
|---|---|---|---|---|---|---|
| serendip-identity/thunderid-certs-pvc | Identity (ThunderID) | 12026.3 | 12026.4 | 118555 | +0.1 MiB in 1m55s | 41.0 MiB |
| serendip-identity/thunderid-database-pvc | Identity (ThunderID) | 12026.3 | 12026.4 | 118555 | +0.1 MiB in 1m55s | 41.0 MiB |
| serendip-identity/thunderid-secrets-pvc | Identity (ThunderID) | 12026.3 | 12026.4 | 118555 | +0.1 MiB in 1m55s | 41.0 MiB |
| serendip-system/openbao-data | Secrets (OpenBao) | 12026.3 | 12026.4 | 118555 | +0.1 MiB in 1m55s | 84.9 MiB |

### serendipd with 3 web-console tabs polling

159 requests (1.31/s), 0 errors.

| | No tabs | 3 tabs |
|---|---|---|
| RSS mean (MiB) | 28.9 | 28.7 |
| CPU mean (millicores) | 2.9 | 5.9 |

- CPU 0.07% of 8.0 cores (budget < 5%, no request errors): **PASS**
- RSS 28.7 MiB (budget < 256 MiB): **PASS**


### 16 GB headroom

Budget = 16 GB − 2 GB host OS = 14336 MiB. Projected = platform 2000 MiB + 10 × 14.0 MiB per Component = 2140 MiB (15% of budget).

**Verdict: fits 16 GB comfortably.**

### Timings

- Cold start (fresh cluster, includes image pulls): 158s
- Warm restart (everything installed): 37s
- Component create → Serving: 34s, 34s, 40s (includes the image pull; status is re-checked about 2, 6, 14, 22 and 30s after create)
