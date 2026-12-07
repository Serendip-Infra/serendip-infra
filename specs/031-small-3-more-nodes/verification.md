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
