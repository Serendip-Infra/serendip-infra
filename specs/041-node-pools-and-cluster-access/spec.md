# Spec 041: Node pools, and cluster access from your own PC

Status: Approved by the user, 2026-12-30, with the answers at the end.

Epic: #724, tasks #725 to #740.

Order: after spec 040, before spec 039 (pre-GA tightening), so 039 also covers the new access.

Azure analogue: **AKS**: system and user node pools, `az aks get-credentials`, and Entra ID sign-in for `kubectl`
with Azure RBAC for Kubernetes.

## Problem

1. **Everything of the platform's shares one machine.** Sign-in, secrets, the application platform and Serendip itself run on
   the first machine, beside the control plane. A busy app can take memory from them, and they from it. Measured on
   staging, 2026-12-30: 40% of the first machine's memory is used, and about 15% of each other one's.
2. **Nobody can say what a machine is for.** A machine is a control-plane member or a worker. There's no "this one is for
   the platform" or "this one is for apps". `standard-5` describes it, and it was never built.
3. **Workers that already joined can't become control-plane members** (RP-198). Staging has one member and four
   workers, so it can't reach the layout below without removing machines and joining them again by hand.
4. **`kubectl` means logging in to a server.** It works on the first machine only, as root, with rights to everything. Nobody can
   see who ran what, and a person's Serendip roles don't count.

## The layout asked for (the user, 2026-12-30)

| Machine | Pool | Runs |
|---|---|---|
| 1, 2, 3 | Control plane | The Kubernetes API server, etcd, controllers |
| 4 | Platform | Serendip's infrastructure and services |
| 5 | Apps | Customers' applications |

**What it protects, honestly** (constitution 6):

- Losing one control-plane machine: Kubernetes keeps working.
- Losing machine 4: sign-in, secrets and platform changes stop until it's back. Apps that run keep running.
- Losing machine 5: every app on it stops for about 5 minutes, then starts on a machine it may borrow (item 5). With a second apps machine,
  production apps with two copies keep running.
- Serendip itself stays one instance on the first machine, and the domain's names point there (RP-171, RP-309). So this layout
  separates work; **it doesn't make the platform highly available.** That takes two machines in each pool and
  platform services that can run twice, which is a later spec.

## Scope

### In

**A. Node pools**

1. **Three built-in pools:** control plane, platform and apps. Every machine is in exactly one. *Azure:* a pool's mode, System or User.
2. **More pools for apps,** with a name, such as one for machines with a graphics card. A Component or an Environment
   can ask for one by name.
3. **Choosing the pool** when a machine joins (Serendip recommends one, the approver decides), and changing it later. A change that moves
   running work says what moves and what is interrupted, and waits for an Approval.
4. **Work goes to its pool:** platform services to platform, apps and builds to apps. Agents that every machine needs run on all.
5. **When a pool has no machine that's on,** its work either waits or borrows another machine. Set per pool: by default apps
   may borrow platform machines. Work with a volume on its machine's own disk can't: it waits, and the console says so. That's most
   platform services today, sign-in and secrets included (measured on staging: 8 volumes), so the platform pool doesn't borrow.
   When the machine is back, borrowed apps return by themselves without an interruption: a new copy starts there, and the old one stops
   once the new one answers.
   **People are told** what happens to an app when its machine fails, before it does and while it does.
   **Two copies:** with two or more apps machines, a new production app gets one copy on each by default, and can be set back to one. With one
   apps machine it's a choice. An app with a volume keeps one copy.
6. **Small installs don't change.** One machine is all three pools, with nothing to set up and no added idle cost.
7. **From workers to three control-plane members:** a plan that promotes machines which already joined, approved
   once, one at a time, each step checked before the next (closes RP-198).
8. **Moving platform services** from the first machine to the platform pool, with their data. A platform backup comes first; the
   interruption is told beforehand and measured.
9. **The Nodes page** shows machines by pool: what's on, how full each is, and what losing a machine would stop.

**B. Cluster access from your own PC**

10. **One command,** such as `serendip kubeconfig`, sets up `kubectl` on a person's own PC. Nobody logs in to a machine for it, and one
    sign-in shows the whole cluster. *Azure:* `az aks get-credentials`.
11. **As themselves.** `kubectl` signs in through the same sign-in page. No shared administrator file leaves the server.
12. **Rights follow Serendip's roles** at the whole platform: a Reader reads, without Secrets' values; an Owner may do what
    a cluster administrator may, still held by the rules that keep the platform's objects Serendip's (ADR 0035). Nobody else gets in.
13. **Blocking, signing out everywhere or taking the role away** ends it, within minutes that the spec's tests measure.
14. **On a private network only.** The address used is one the PC already reaches, by LAN, VPN or Tailscale. Serendip opens nothing to
    the internet, and says when the address can't be reached. Tailscale is one way to do it, never a requirement.
15. **Who ran what:** each change made this way is recorded with the person's name.
16. **An AI assistant gets none of this,** whoever it acts for (constitution 5).

### Out

- Two or more copies of sign-in, secrets or Serendip itself.
- Machines that are added and removed by themselves (autoscaling).
- A managed bastion, or SSH to machines through Serendip.
- `kubectl` limited to one project or environment.
- Graphics cards themselves. A named pool makes room for them; the Google trial allows none.
- Machines on different networks in one cluster.
- A role for one stage across every project, or for one app in one environment. That's a spec of its own.

## Affected resources and capabilities

- **Node:** its pool, and changing it. A new resource for pools.
- **Component, Environment:** which pool their apps ask for.
- **Compute capability:** placing work, and access to the cluster as a person.
- **Every platform service's provider:** where it runs, and moving it.
- **Identity:** signing `kubectl` in.
- **Authorization:** who may get cluster access, manage pools and move machines between them.
- **Topology planner, approvals and audit:** the promotion plan, pool changes, what was run with `kubectl`.
- **Docs:** `deployment-profiles.md`, `authorization.md`, `operations.md`, the staging guide.

## Staging

**What was measured** (2026-12-30, idle, one control-plane member): the first machine uses 3.4 GB of memory and a quarter of its 2 processors. Of
that, Kubernetes' server takes 1.7 GB. Each other machine uses 1.2 GB, nearly all of it what every machine runs.

| Machine | Pool | Size | Why |
|---|---|---|---|
| 1 | Control plane | 2 processors, 8 GB | Also runs Serendip itself and the domain's entry |
| 2, 3 | Control plane | 2 shared processors, 4 GB, to be tried; else 8 GB as now | Kubernetes' server and what every machine runs, about 3 GB. K3s asks for 2 processors, and Serendip for 4 GB |
| 4 | Platform | 2 processors, 8 GB | About 1 GB of services today, room for builds and logs |
| 5 | Apps | 2 processors, 8 GB | The apps |

**Seven machines** (the user, 2026-12-30): 3 control plane, 2 platform and 2 apps. The trial allows 12 processors, so machines 6 and 7 have
1 processor and 4 GB each, which a worker runs on (seen the same day). The second apps machine keeps production apps with two copies up when
one stops. A second platform machine doesn't do that for sign-in and secrets, whose data is on one machine's disk.

**Which machines can be off:**

| On | Machines | What works |
|---|---|---|
| 5 | All | Everything; one of 2 and 3 can fail |
| 3 | 1, 2 and 4 | Everything, apps borrowing machine 4. No control-plane machine can fail |
| 0 | None | Nothing; only the disks cost |

Seven is the normal size, and any of 5, 6 and 7 can be off with apps borrowing machine 4. One or two can't work: three members need two on, and sign-in and secrets need machine 4. An app with a volume on machine 5 waits until it's on.
The script and the scaling by use (`scripts/staging-idle.py`) learn these three states, so the least that runs becomes three machines. Going back to one member, by the plan that exists, makes one machine enough again.

## Acceptance criteria

1. On staging, the seven machines end up as in the table, starting from one member and six workers, without reinstalling Serendip.
2. After that, platform services run on machine 4 and apps on machine 5. Machines 1 to 3 run only the control plane, Serendip itself, the
   gateway and what every machine needs.
3. With one control-plane machine other than the first off, `kubectl`, the console and the apps keep working.
4. With machine 5 off, its apps start on machine 4 if borrowing is on. If it's off, or an app has a volume on machine 5, it's shown as waiting, with the reason.
5. With machine 4 off, running apps still answer, and the console says what doesn't work.
6. An app sent to a named pool runs only there.
7. Moving a machine to another pool shows what moves, waits for an Approval, and loses no volume.
8. Moving the platform services keeps people, secrets, apps and their data. The interruption is measured and close to what was announced.
9. A failed step of the promotion or the move stops, says what state the cluster is in, and how to go on.
10. A one-machine install, new or updated, behaves as before, with no measurable change of idle memory or CPU (constitution 4).
11. From a PC that never held a server's file, one command and one sign-in make `kubectl get nodes` show every machine.
12. A Reader can list pods, and is refused a Secret's value and every change. A person with no role on the whole platform is refused.
13. A blocked person's `kubectl` stops working within the time measured and documented.
14. An Owner's `kubectl` change to a platform object is refused, as today.
15. An assistant is refused cluster access through the API, the CLI and MCP.
16. Activity shows who changed what with `kubectl`.
17. Pools and cluster access can be managed in the console, the CLI and the API alike (constitution 7).
18. The console never calls this layout highly available, and names what a lost machine stops.
19. A borrowed app under steady requests goes back to its machine, and no request fails. If the new copy doesn't start, the old one goes on.
20. With two apps machines, a production app with two copies answers every request while either machine is stopped in an orderly way, and
    what a sudden loss costs is measured.
21. An app's page says what happens if its machine fails, and while it's down says why and when it should be back.
22. The user has walked through the Nodes page and `kubectl` on their own PC, and accepts them.

## Answered by the user, 2026-12-30

1. **Borrowing (item 5):** on by default for apps.
2. **Owners and `kubectl` (item 12):** they can change things, not only read; the platform's own objects stay protected.
3. **Order:** before spec 039.
4. **Going back after borrowing:** automatic, without an interruption. Long-lived connections may drop once.
5. **When a machine fails:** about 5 minutes down is the default, and people are told. Two copies by default once there are two apps machines.
6. **Deleting with `kubectl`:** an Owner can't delete volumes, namespaces or machines with it.
   The plan's check found that the constitution asks more: no deleting at all but of pods that come back by themselves, and no scaling to zero.
7. **Staging:** seven machines, scaled down when nobody uses them.
