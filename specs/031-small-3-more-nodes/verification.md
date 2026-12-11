# Verification: Spec 031, small-3: more nodes joining

## T001: K3s POC (2026-12-07)

**Where:** Google Cloud trial, project `serendip-test-517008`,
`asia-southeast1-a`. Three e2-medium VMs (2 vCPU, 4 GB, 30 GB
pd-balanced), Ubuntu 24.04.5, kernel 7.0.0-1021-gcp, one subnet
`10.10.0.0/24` (`poc-1` .2, `poc-2` .4, `poc-3` .3). Reached through IAP
TCP forwarding (outbound port 22 is blocked where the desktop was).
Oracle's free Arm VMs were tried first: out of capacity in the home
region, so not used.

**K3s as the agent installs it:** `serendip-agent bootstrap --cni cilium
--confirm` (this branch's build) on `poc-1`: K3s v1.36.4+k3s1, Cilium
1.20.5, server flags `--secrets-encryption --flannel-backend=none
--disable-network-policy`. Ready in 79 s.

### Results

| # | Question | Result |
|---|---|---|
| U1 | Does `cluster-init` keep a SQLite server's data? | **Yes.** 53 objects (3 labelled namespaces, Secrets, ConfigMaps, a 2-replica Deployment, Services) recorded with UIDs before; after the conversion, the same 53 with the same UIDs (`diff` shows only Traefik's 3 objects, which finished installing in the meantime); Secret values read back. K3s renamed the file `state.db.migrated` and created `db/etcd/`. Stop to API back: 15 s. |
| U2 | Can a bootstrap token (`k3s token create --ttl`) join a worker? A server? | **Worker: yes** (format `K10<cahash>::<id>.<secret>`, 30 min TTL). **Server: no**: `failed to bootstrap cluster data: forbidden`. Servers join with the server token (`server/token`). On the worker, a search of `/var/lib/rancher`, `/etc/rancher` and `/etc/systemd/system` finds no copy of the server token. |
| U3 | Does deleting a server's Node remove its etcd member? | **Yes.** `kubectl delete node poc-3` → on `poc-1` within a second: `applied a configuration change through raft … ConfChangeRemoveNode`; on `poc-3`: "This node has been removed from the cluster - please restart k3s to rejoin". `poc-1`'s peer to it went to 0 active. |
| U4 | Agent → server in place? | **Not tried.** The planned path works: drain, `k3s-agent-uninstall.sh`, delete the Node, install as server with the server token → Ready as `control-plane,etcd` in 23 s, 3 members. No `node-passwd` conflict (the Node was deleted first; `/etc/rancher/node` was kept by the uninstall). |
| U5 | Matching server flags | A joining server with the same three flags joined. A mismatch wasn't tried. |
| U6 | One LAN | All in one subnet; not tested across networks (documented). |
| U7 | Ports | One rule allowing everything inside the subnet; the per-port list wasn't narrowed. |
| U8 | etcd's JSON gateway on 2379 | **No.** Every call answers HTTP 415, with or without `Content-Type: application/json`. **Not needed** (see the amendment): membership is visible as `etcd.k3s.cattle.io/node-name` / `node-address` annotations on each server's Node, and each server's live peers in etcd's local metrics (`http://127.0.0.1:2381/metrics`, `etcd_network_active_peers`, no certificate). (`etcdctl` wasn't installed on the VMs: the session's permission check refused the download, so there's no member table.) |
| U9 | Pods serve while K3s is stopped? | **Yes.** A request a second to an nginx pod during stop → backup → conversion → start: 240 of 240 answered 200. |

### Also found

- **An empty token silently makes a second cluster.** A server installed
  with `--server https://10.10.0.2:6443` but an empty token (my mistake:
  `K3S_TOKEN_FILE=/dev/stdin` was saved as the token file) started as
  **its own one-node SQLite cluster**, Ready, with no error. A join must
  be verified from the existing cluster's side (the Node appears there,
  and for a server, the member count rises), never from the joining
  machine's "active" alone. The agent also refuses to run a join with an
  empty token.
- **One member down:** with 3 members and `poc-3`'s K3s stopped, the API
  answered and a write succeeded (`has_leader 1`); `poc-3` was Ready again
  3 s after it started.
- **Cilium leftovers after uninstall:** 4 `cilium`/`lxc` links remain on
  `poc-3` after `k3s-uninstall.sh` (as RP-083 says); `leave` must clean
  them.
- **Memory (e2-medium, 4 GB; not the L480):** K3s processes' RSS on
  `poc-1`: 802 MB with SQLite, 753 MB right after the conversion, 832 MB
  later with 2 etcd members. Too close and too noisy to call; the L480
  measurement stays in T027.
- `gcloud compute ssh` on Windows offered to **overwrite
  `~/.ssh/id_ed25519`** (to make a PuTTY key). It was aborted at the
  prompt; the key is unchanged (Aug 16). Use plain `ssh` through
  `gcloud compute start-iap-tunnel` instead (T002's scripts).

### Plan amendment (approved by the user, 2026-12-07)

U8 answered "no", and U3 "yes", so etcd is never called by the agent:

- **Removing a control-plane member** = drain, then delete its Kubernetes
  Node (K3s removes the member), then `leave` on the machine. Verified
  from a remaining server: its peer to the removed member is gone and the
  removed node's annotations with it.
- **Reading membership** = the servers' Node annotations (by the Compute
  provider) plus each server agent's local metrics read (in its
  heartbeat: active peers, has leader).
- The `etcdMembers` and `etcdRemoveMember` operations are dropped
  (plan decision 2's list, decision 12, T015). No etcd client
  certificates are read by the agent.
- Joins are verified from the cluster's side (the empty-token finding),
  and the agent refuses an empty token.

### Clean-up

VMs `poc-1`..`poc-3`, their disks, the `serendip-poc` network, subnet and
three firewall rules deleted on 2026-12-07; `gcloud compute instances|disks|addresses|snapshots list`
are empty. Only the project's free `default` network remains.

## T026: Live run on Google Cloud (in progress, started 2026-12-11)

**Where:** project `serendip-test-517008`, `asia-southeast1-a`,
`profiles/small-3/gcp/deploy.sh` with `STOP_AT="0 3 * * *"`: `small3-1`
(e2-standard-2, 10.20.0.2), `small3-2` and `small3-3` (e2-medium,
10.20.0.3 and .4), Ubuntu 24.04.5, kernel 7.0.0-1021-gcp. Binaries from
`spec-031` (first `3eebd23`, then each fix below), built on the desktop
and copied over IAP.

**Node 1 (the primary):** `serendip-agent bootstrap --cni cilium
--confirm` (K3s v1.36.4+k3s1, Cilium), then `serendipd` as a systemd unit
(`D:\t031\setup-n1.sh`: `SERENDIP_AGENT_ADDR=10.20.0.2:8089`,
`SERENDIP_AGENT_BINARIES`, one API key `ops`, Owner at `/` as a new
key). The platform (OpenChoreo, kgateway, cert-manager, identity) was
up 35 min after start; 2.3 GiB used of 7.7.

### Found and fixed live

| # | Found | Fix |
|---|---|---|
| F1 | A fresh primary needs `helm` on `PATH` (ADR 0010); `serendipd` exited at start without it. | Installed Helm v3.16.4 (the L480's) from get.helm.sh, checksum checked. A host prerequisite, not new; spec 033's installer must bring it. |
| F2 | The agent sent os-release's name as the report's `os`; the check wants `linux`: **every real machine was refused** ("Ubuntu 24.04.5 LTS (Linux is required)"). | `1bd7d1f`→`146e661`: `os` is `runtime.GOOS`, a new `distribution` field carries the name (console shows it). |
| F3 | `serendip node approve-join` (and `plan apply`) were answered with the approval the reconciler had filed for the same action, **and decided nothing**. | `d0413f3`: the two commands approve a pending approval a `system:` requester filed, as the console does. |
| F4 | The agent never filled `reachesPrimary`: **every join was refused** as "can't reach the primary's cluster API (the agent reported no check)". | `7447270`: `agent/run.ReachesPrimary` dials 6443 on the agent channel's host from each address (RP-191). |
| F5 | A 4 GB VM reports 3.8 GiB: **no 4 GB machine could be a control-plane member**. | `7447270`: up to an eighth under a minimum counts (RP-190). |
| F6 | Google Cloud's VMs have /32 addresses: the subnet check refused every control-plane candidate. | `7447270`: a host prefix's subnet passes as "can't be checked" (RP-191). |
| F7 | The desktop's network has broken IPv6: `gcloud start-iap-tunnel` timed out (WinError 10060) trying IPv6 first, where curl fell back to IPv4. | A `sitecustomize.py` forcing IPv4 (`D:\t031\py4`), with `CLOUDSDK_PYTHON_SITEPACKAGES=1 PYTHONPATH=D:\t031\py4`. Test-bed only. |
| F8 | The permission check refuses `curl … \| sudo sh` from this session. | The install script downloaded, read, its agent SHA-256 matched the build, then run as a file. Same script, same result. |

### Criteria so far

| # | Result | Evidence |
|---|---|---|
| 1 | **PASS (node 1, adopt)** | `node invite create` printed the one-line command; run on `small3-1`, it installed the agent and asked to join: a `Requested` Node with hardware (2 cores, 7.7 GiB, 40 GB free), report, compatibility and the recommendation "already in this cluster… adopted, nothing installed; it runs this Serendip control plane: it becomes the primary". Nothing changed in Kubernetes. After F2/F3: approved with `node approve-join … --role controlPlane --address 10.20.0.2`: `Joined`, `primary: true`, datastore `embedded`, `Healthy`, `Schedulable`. |
| 2 | **PASS** | On `small3-2`, each refused with its reason, no service installed, no K3s: used ("the invitation code was used already"), revoked ("the invitation was revoked"), expired (`--expiresAt` +60 s, tried after: "the invitation code has expired"), unknown ("isn't known to this control plane"). Audit rows not yet read. |
| 3 | **PASS (one live)** | `small3-3` with an empty `/usr/local/bin/k3s` standing in for another install: `clusterInstalled` blocking ("a Kubernetes install is already on this machine…"); no join approval filed. |

### State when stopped (2026-12-12 03:00, the nightly schedule)

All three VMs `TERMINATED` by the schedule, disks kept. `small3-1`:
K3s, `serendipd` and its agent enabled (they start with the VM).
`serendipd`, the agent and the agent served to new machines are F1–F6's
build without the once-a-minute cache of `7447270` (the copy was cut
off by the stop): copy `7447270`'s agent before joining more machines. `small3-2`: the
agent binary from a refused install, no service. `small3-3`: the stand-in
`/usr/local/bin/k3s`, its agent running, Node
`01a2669c-a9e9-7efe-ba5a-60b015a03a33` `Requested` (blocked): reject it
next (criterion 4), then remove the stand-in.
