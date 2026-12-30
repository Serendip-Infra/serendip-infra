# Plan: spec 041, Node pools and cluster access

Status: Approved by the user, 2026-12-30.

## Approach in one paragraph

Each Node gets a pool, kept as a label in Kubernetes. A Kubernetes admission policy adds the pool to every pod as it's made, so nothing
installed needs changing. The topology planner learns to promote workers and to move platform services. `kubectl` talks to Serendip's own
address; Serendip checks the person on each request and passes it on under their name. No new dependency.

## Decisions

1. **Three pools and named ones.** `NodePool` is a resource; the control-plane, platform and apps pools are built in. A Node names exactly
   one. On an update, existing workers become apps machines. One machine alone is in all three, and nothing is written for it.
2. **Placement by a MutatingAdmissionPolicy** (stable in the Kubernetes we install, 1.36). ThunderID's chart has no setting for it, so chart
   values alone can't do it. It sets a preference and tolerations by namespace, never on DaemonSets. If the policy fails, pods still start
   (`failurePolicy: Ignore`). Not chosen: a scheduler of our own, or editing each release.
   Control-plane machines get a `NoSchedule` taint once a cluster has machines in the other pools, so apps never land there; what must run there
   tolerates it. A cluster of one machine gets no taint. The policy itself is one of the platform's protected objects.
3. **Borrowing is a preference, waiting is a requirement.** A pool that may borrow gives its pods a preference for its machines; one that
   may not gives a requirement. Pods with a volume are bound to its machine by the volume.
4. **Going back overlaps.** A reconciler sees a pool's machine well for 10 minutes and restarts its borrowed apps, one at a time, with one
   copy more and none fewer. If the new copy isn't ready in time, the old one stays and the app says so. A machine that failed
   three times in an hour waits until it has been well for an hour.
5. **Ready means the port answers.** Serendip adds a readiness check to each app's port, and a short wait before a copy stops, so requests
   end first. An app can name a health path. An app already running gets both at its next deploy, never by a restart of ours.
6. **Two copies.** `replicas` exists on a Deployment; what's new is the default (2 for a production app made while two apps machines are
   ready, without a volume) and spreading over machines. Apps that exist keep theirs; the console suggests it. The form says that an app keeping
   sign-ins in memory or running timed jobs should stay at one.
7. **What a failure does is said** on the app's page, when making a production app, on Home and in the alert. One function in `core`
   works it out, so the console, the CLI and assistants say the same.
8. **Promotion.** The topology plan can already promote a joined worker, by draining and reinstalling it. What's missing is proposing it without
   a new machine at the door (RP-198), and promoting two. The steps: backup, datastore, machine 2, then 3, each checked. One Approval for all.
   It stops at the first failure and says how to go on. A worker with a volume on its own disk isn't promoted: the plan names the volume.
9. **Moving platform services** to the platform pool: a platform backup, then one at a time stop, copy the volume, start, check. The old
   volume is kept until the user confirms. Serendip and the gateway stay on machine 1. A person asks for it on the platform pool; it's a plan
   like the promotion, with one Approval that lists every service and its interruption. Deleting the old volumes is a second Approval.
10. **`kubectl` through Serendip.** `serendip kubeconfig` writes a context whose address is Serendip's and whose credential is
    `serendip` itself. Serendip checks the token, the block list and the role on each request, then forwards with impersonation. Chosen over OIDC at the
    API server, which would skip Approvals, Activity and a prompt block. It costs this: no Serendip, no such `kubectl`. This is an API handler
    that changes the cluster, which the constitution keeps for reconcilers: ADR 0039 states the exception, as ADR 0036 did for terminals. The
    record in Activity is written first; no record, no write. Open watches and shells are checked again every 30 s, and end when the person is
    blocked or loses the role.
11. **Rights.** Reader at `/`: read, without Secrets. Owner at `/`: create and change, still under ADR 0035's protection, which must be on
    `enforce`: an updated install still on `report` gets reading only, and is told why. Refused for everyone, because the constitution asks for an
    Approval even from people: deleting anything but a pod that its controller replaces, scaling to zero by any verb, evicting, draining, and
    impersonation. The refusal names where to do it in Serendip. Restarting a
    Deployment, scaling to one or more, editing, applying, logs and rolling back all work (the user asked, 2026-12-30). A shell or a port-forward needs a password from the last 5 minutes. Assistants
    and Workload Identities: nothing.

## Interfaces and types

- `core/resource/nodepool.go`: `NodePool` (`role`, `borrows`), and `NodeSpec.Pool`.
- `core/topology`: promotion and move steps; what a lost machine stops.
- `core/reconcile/poolreturn.go`: decision 4.
- `core/reconcile`, beside `NodeCluster`: `Placement` (apply the policy, label and taint Nodes, read where work runs) and `ClusterAccess`
  (forward one request as a person). `core/` imports no provider package.
- `providers/compute/kubernetes`: both of them. `providers/application/openchoreo`: readiness, spreading, copies.
- `api/cluster_access.go`: the proxy. `cmd/serendip/kubeconfig.go`: the command and the credential helper.
- One migration for pools, one for the app settings.

## Risks

- **The preference is only that:** the scheduler may still place a pod elsewhere on a full machine. The Nodes page shows it.
- **OpenChoreo owns the Deployments.** Readiness, spreading and restarts must go through what it renders, or it puts them back. T001 tries this first.
  Seen on staging, 2026-12-30: a restart by `kubectl` isn't refused or undone, and one request in 40 failed (503) while it ran, with no readiness check.
- **Two members for some minutes** during promotion: losing either then stops Kubernetes. Said before the Approval.
- **An Owner can make a Kubernetes credential** that outlives their role. In the risk register, and seen in Activity.
- **Long watches** through Serendip cost memory for each open `kubectl`. Measured in T001 and limited.
- **One processor and 4 GB** on staging's machines 6 and 7: fine for test apps.

## Not done here

Two copies of sign-in, secrets or Serendip; replicated storage for them; autoscaling as a feature of Serendip (staging's is a script);
OIDC at the API server; `kubectl` for one project.
