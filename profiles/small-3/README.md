# small-3

Three nodes with Kubernetes control-plane redundancy (`deployment-profiles.md`).
The install grows into it from `edge-1` without a reinstall (spec 031):
nodes join through invitations and approvals, and the third node's arrival
brings the HA plan (the first node's datastore converted to embedded etcd,
three control-plane members).

**Status:** in progress (spec 031). Until that spec closes, this profile is
the versions, minimums and ports below plus a Google Cloud test bed; nothing
installs from it on its own.

## Pinned versions

The same as `edge-1`, because joined nodes always get the cluster's own:

| Component | Version | Pinned in |
|---|---|---|
| K3s | v1.36.4+k3s1 | `agent/bootstrap/install.go` (`DefaultVersion`) |
| Cilium (chart) | 1.20.5 | `providers/networking/cilium`, copied in `agent/bootstrap/cni.go` |
| etcd | as embedded in that K3s (3.6 in spec 031's POC) | K3s |

## Node minimums

Checked at join time by the compatibility rules (spec 031 plan decision 9):

| Role | Memory | Free disk | Also |
|---|---|---|---|
| Worker | 2 GB | 20 GB | Linux with systemd, x86-64 or arm64, the CNI's minimum kernel, no K3s already installed, reaches the primary on 6443 |
| Control plane | 4 GB | 20 GB, SSD or NVMe preferred (etcd is write-heavy) | the same, and on the primary's subnet (embedded etcd doesn't work across a WAN) |

The primary (the node running `serendipd` and the platform services) needs
what `edge-1` needs: about 8 GB.

## Ports between nodes

| Port | From → to | For |
|---|---|---|
| TCP 6443 | all → control plane | Kubernetes API, joining |
| TCP 2379–2380 | control plane ↔ control plane | embedded etcd |
| TCP 10250 | all ↔ all | kubelet |
| UDP 8472 | all ↔ all | Cilium VXLAN |
| TCP 4240 | all ↔ all | Cilium health |
| TCP 4244 | all ↔ all | Hubble |
| TCP 8089 (or the chosen port) | nodes → primary | Serendip's agent channel (`SERENDIP_AGENT_ADDR` on `serendipd`; TLS since spec 034) |
| TCP 8443 (`SERENDIP_TLS_ADDR`) | the gateway's proxy (any node) → primary | The console over TLS, passed through by the gateway (spec 034, HTTPS on) |
| TCP 80, 443 | browsers, the CLI → the address the domain's records name | The gateway with HTTPS on: the console, sign-in and apps; 80 only redirects. Under ServiceLB every node answers too (RP-303) |

Etcd's metrics stay on 127.0.0.1:2381; the node's own agent reads them.

## Google Cloud test bed (`gcp/`)

For developing and testing spec 031 on the free trial, before the real
machines. Three VMs in one zone: `small3-1` (e2-standard-2, 8 GB, for
`serendipd`) and `small3-2`, `small3-3` (e2-medium, 4 GB), Ubuntu 24.04,
50 GB pd-balanced. No VM has an external IP: SSH goes through Google's IAP
over HTTPS (it works where outbound port 22 is blocked), and Cloud NAT
lets the VMs download K3s, charts and images. The firewall allows
everything between the VMs and SSH only from IAP's range. A schedule stops
every VM at 23:00 Sri Lanka time.

| Script | Does |
|---|---|
| `quota.sh` | Shows billing and the quotas the deploy needs. Read-only. |
| `deploy.sh [--dry-run]` | Creates the network, NAT, firewall, schedule and VMs. |
| `tunnel.sh` | Opens IAP tunnels to `localhost:2221`, `2222`, `2223` and prints the `ssh` commands. |
| `toggle.sh start\|stop [--dry-run]` | Starts or stops every VM. |
| `teardown.sh [--dry-run]` | Deletes everything, VMs and disks first, then lists what's left. |

Settings (project, region, zone, machine types, disk size, names, stop
time) are at the top of `common.sh` and can be overridden from the
environment. `gcloud` isn't on Git Bash's PATH on the desktop, so
`common.sh` defaults to its install path there.

**Cost** (Google's list prices, approximate): the three VMs about $0.14 an
hour while running, Cloud NAT a few cents an hour, disks about $0.50 a day
whether running or not. A test day is a few dollars of trial credit.

**Rules:**
- Never upgrade the trial to a paid account; the trial can't charge the
  card.
- Run `teardown.sh` when a test is over: a stopped VM still bills for its
  disk.
- Use plain `ssh` through `tunnel.sh`. `gcloud compute ssh` on Windows
  offers to overwrite `~/.ssh/id_ed25519` to make a PuTTY key.
- `deploy.sh` grants Compute Engine's service agent
  `roles/compute.instanceAdmin.v1` on the project, which the nightly stop
  schedule needs to stop the VMs.
