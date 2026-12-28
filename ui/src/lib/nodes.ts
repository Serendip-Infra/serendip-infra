// Words for spec 031's machines: Nodes, join requests, invitations,
// topology plans and availability, as the console says them. Pure
// functions, tested in nodes.test.ts; the server decides everything they
// describe (constitution 7).
import type { AvailabilityLevel, InvitationPhase, NodeResource, NodeRole, PlanAction, PlanStep, StepResult, TopologyPlan } from "../api/types";
import type { StatusKind } from "../components/Status";

/** Actions the console checks ahead of time (core/policy). */
export const nodeActions = {
  join: "serendip/nodes/join/action",
  cordon: "serendip/nodes/cordon/action",
  uncordon: "serendip/nodes/uncordon/action",
  drain: "serendip/nodes/drain/action",
  remove: "serendip/nodes/remove/action",
  rejectJoin: "serendip/nodes/rejectJoin/action",
  revokeCredential: "serendip/nodes/revokeCredential/action",
  invitationWrite: "serendip/joininvitations/write",
  invitationRevoke: "serendip/joininvitations/revoke/action",
  planApply: "serendip/topologyplans/apply/action",
};

export const roleWord: Record<NodeRole, string> = { controlPlane: "Control plane", worker: "Worker" };

/** "Control plane" / "Worker", or "Not decided" before a join. */
export function roleText(role: NodeRole | undefined): string {
  return role ? (roleWord[role] ?? role) : "Not decided";
}

/** Where a Node is in its life, in the status vocabulary. */
export function phaseWords(n: NodeResource): { kind: StatusKind; word: string } {
  switch (n.status.phase) {
    case "Requested":
      return { kind: "progress", word: "Asks to join" };
    case "Rejected":
      return { kind: "unknown", word: "Rejected" };
    case "Joining":
      return { kind: "progress", word: "Joining" };
    case "Joined":
      return { kind: "ok", word: "Joined" };
    case "Draining":
      return { kind: "progress", word: "Draining" };
    case "Removing":
      return { kind: "progress", word: "Removing" };
    case "Removed":
      return { kind: "unknown", word: "Removed" };
    case "Failed":
      return { kind: "error", word: "Failed" };
    default:
      return { kind: "unknown", word: "Not reported" };
  }
}

/** The Healthy condition in words; Unknown is said as such, never as healthy. */
export function healthWords(n: NodeResource): { kind: StatusKind; word: string; detail?: string } {
  const c = n.status.conditions?.find((x) => x.type === "Healthy");
  if (!c) return { kind: "unknown", word: "Not reported" };
  const detail = c.message || undefined;
  if (c.status === "True") return { kind: "ok", word: "Healthy", ...(detail ? { detail } : {}) };
  if (c.status === "False") return { kind: "error", word: "Unhealthy", ...(detail ? { detail } : {}) };
  return { kind: "unknown", word: "Unknown", ...(detail ? { detail } : {}) };
}

/** Whether the cluster lets new pods land on it. */
export function isCordoned(n: NodeResource): boolean {
  return n.spec.schedulable === false;
}

/** Bytes as people read machine sizes: "7.5 GiB", "128 GiB", "512 MiB". */
export function formatBytes(b: number | undefined): string {
  if (b === undefined || b <= 0) return "Not reported";
  const gib = b / 1024 ** 3;
  if (gib >= 1) return `${gib >= 10 ? Math.round(gib) : Math.round(gib * 10) / 10} GiB`;
  return `${Math.round(b / 1024 ** 2)} MiB`;
}

/** "4 cores, 7.5 GiB memory, 128 GiB nvme". */
export function hardwareText(n: NodeResource): string {
  const s = n.status;
  const parts: string[] = [];
  if (s.cpuCores) parts.push(s.cpuCores === 1 ? "1 core" : `${s.cpuCores} cores`);
  if (s.memoryBytes) parts.push(`${formatBytes(s.memoryBytes)} memory`);
  if (s.diskBytes) parts.push(`${formatBytes(s.diskBytes)}${s.diskType ? ` ${s.diskType}` : ""} disk`);
  return parts.length > 0 ? parts.join(", ") : "Not reported";
}

/**
 * channelWords: how a Node's agent reaches the agent channel (spec 034 T014),
 * as the CLI says it: TLS once it has used TLS, plain HTTP while it speaks
 * plain HTTP (served until every Node has moved). A Rejected or Removed
 * Node's agent reaches nothing.
 */
export function channelWords(n: NodeResource): { kind: StatusKind; word: string; detail: string } | undefined {
  if (n.status.phase === "Rejected" || n.status.phase === "Removed") return undefined;
  if (n.status.agentTlsSince) return { kind: "ok", word: "TLS", detail: `TLS, since ${new Date(n.status.agentTlsSince).toLocaleString()}` };
  return { kind: "warn", word: "Plain HTTP", detail: "Plain HTTP, not encrypted: its agent hasn't switched to TLS yet" };
}

/**
 * Whether a Node counts as one of the cluster's machines: joined, or on
 * its way out. A request, a rejection, a removed record or a join that
 * never got in doesn't. A record with no phase (made before spec 031)
 * counts, as it always did.
 */
export function isMember(n: NodeResource): boolean {
  switch (n.status.phase) {
    case undefined:
    case "Joined":
    case "Draining":
    case "Removing":
      return true;
    case "Failed":
      // A failed removal is still in the cluster; a failed join never was.
      return n.status.conditions?.some((c) => c.type === "Removed") ?? false;
    default:
      return false;
  }
}

/** The machines that once were in the cluster or never got in: the history. */
export function isPast(n: NodeResource): boolean {
  return n.status.phase === "Removed" || n.status.phase === "Rejected";
}

/** Why the console doesn't offer removing a Node, or undefined when it may be asked for. The server checks again. */
export function removeRefusal(n: NodeResource): string | undefined {
  if (n.status.primary) return "It runs Serendip's control plane (the primary), so it can't be removed.";
  switch (n.status.phase) {
    case "Joined":
    case "Draining":
    case "Failed":
      return undefined;
    case "Removing":
      return "It's being removed.";
    default:
      return "Only a machine in the cluster is removed.";
  }
}

/** Why the console doesn't offer draining a Node, or undefined. */
export function drainRefusal(n: NodeResource): string | undefined {
  if (n.status.phase === "Draining") return "It's being drained.";
  if (n.status.phase !== "Joined") return "Only a joined machine is drained.";
  return undefined;
}

/** Why a Node's credential can't be revoked, or undefined. The server refuses the same. */
export const revokeRefusal = (n: NodeResource) => (n.status.primary ? "It runs Serendip's control plane (the primary), so it couldn't join again." : undefined);

/** Whether a Node may have an agent that calls Serendip, so a credential to revoke. A rejected or removed one's is revoked already. */
export function mayHaveAgent(n: NodeResource): boolean {
  return !isPast(n) && n.status.phase !== undefined;
}

/** Blocking compatibility findings: while any is there, the join can't be approved. */
export function blockingFindings(n: NodeResource): string[] {
  return (n.status.compatibility ?? []).filter((f) => !f.ok && f.blocking).map((f) => f.message);
}

/** What a join request offers: one choice per way it can be let in. */
export type JoinChoice = { kind: "join"; role: NodeRole; address: string; label: string } | { kind: "plan"; planId: string; label: string };

/**
 * The ways a join request can be approved (plan decision 16): adopting a
 * machine already in the cluster, in the role it has; or joining as a
 * worker; or, when the recommendation is a plan, approving the plan. A new
 * control-plane member only ever joins through a plan.
 */
export function joinChoices(n: NodeResource): JoinChoice[] {
  const rec = n.status.recommendation;
  const address = rec?.address ?? n.spec.address ?? n.status.report?.addresses?.[0] ?? "";
  if (!address) return [];
  if (rec?.adopt) return [{ kind: "join", role: rec.role, address, label: `Approve as ${roleText(rec.role).toLowerCase()}` }];
  const out: JoinChoice[] = [];
  if (rec?.planId) out.push({ kind: "plan", planId: rec.planId, label: "Approve the plan" });
  out.push({ kind: "join", role: "worker", address, label: "Approve as worker" });
  return out;
}

/** The recommendation in one line: "Worker (reason; reason)". */
export function recommendationText(n: NodeResource): string {
  const rec = n.status.recommendation;
  if (!rec) return "None yet: Serendip is still reading the machine.";
  const how = rec.adopt ? `${roleText(rec.role).toLowerCase()}, as it already is in the cluster` : rec.planId ? `${roleText(rec.role).toLowerCase()}, through a topology plan` : roleText(rec.role).toLowerCase();
  return `${how.charAt(0).toUpperCase()}${how.slice(1)}${rec.reasons && rec.reasons.length > 0 ? ` (${rec.reasons.join("; ")})` : ""}.`;
}

export const invitationWords: Record<InvitationPhase, { kind: StatusKind; word: string }> = {
  Active: { kind: "ok", word: "Active" },
  Used: { kind: "unknown", word: "Used" },
  Expired: { kind: "unknown", word: "Expired" },
  Revoked: { kind: "unknown", word: "Revoked" },
};

export const planActionWord: Record<PlanAction, string> = {
  snapshotObjects: "Record the cluster's objects",
  backupDatastore: "Back up the datastore",
  convertDatastore: "Convert the datastore to the replicated one",
  compareObjects: "Check every object is still there",
  refreshWatchers: "Restart what ran through the conversion",
  joinControlPlane: "Join as a control-plane member",
  promote: "Promote to the control plane",
  demote: "Demote to a worker",
  remove: "Remove from the cluster",
  finalCheck: "Final check",
  claimDefinitions: "Keep the gateway definitions as Serendip's own",
  disableBundledIngress: "Turn the bundled ingress controller off",
  prepareReplicatedStorage: "Set the machine up for replicated storage",
};

export const planGoalWord: Record<string, string> = {
  ha: "Survive losing a machine: three control-plane members",
  oddMembers: "An odd number of control-plane members",
  removeBundledIngress: "Remove the cluster's bundled ingress controller",
  prepareReplicatedStorage: "Set every machine up for replicated storage",
};

/**
 * Spec 037: on the primary, the server's BundledIngress condition True
 * means the cluster still runs the ingress controller K3s bundles, which
 * Serendip doesn't use; the plan that removes it waits for a person.
 */
export function bundledIngressNote(n: NodeResource): string | undefined {
  if (!n.status.primary) return undefined;
  const c = n.status.conditions?.find((x) => x.type === "BundledIngress");
  if (c?.status !== "True") return undefined;
  return "The cluster runs an ingress controller Serendip doesn't use. A plan to remove it waits for your approval.";
}

export function planPhaseWords(p: TopologyPlan): { kind: StatusKind; word: string } {
  switch (p.status.phase) {
    case "Proposed":
      return { kind: "progress", word: "Waiting for approval" };
    case "Approved":
      return { kind: "progress", word: "Approved, starting" };
    case "Running":
      return { kind: "progress", word: `Running step ${p.status.current ?? 1} of ${p.spec.steps.length}` };
    case "Succeeded":
      return { kind: "ok", word: "Done" };
    case "Failed":
      return { kind: "error", word: "Failed" };
    case "Superseded":
      return { kind: "unknown", word: "Superseded" };
    default:
      return { kind: "unknown", word: String(p.status.phase) };
  }
}

/** One step's state: its result, or waiting when the plan hasn't reached it. */
export function stepWords(p: TopologyPlan, step: PlanStep): { kind: StatusKind; word: string; result?: StepResult } {
  const result = p.status.steps?.find((r) => r.n === step.n);
  if (!result) {
    if (p.status.phase === "Failed" || p.status.phase === "Superseded") return { kind: "unknown", word: "Not run" };
    return { kind: "unknown", word: "Waiting" };
  }
  if (result.phase === "Succeeded") return { kind: "ok", word: "Done", result };
  if (result.phase === "Failed") return { kind: "error", word: "Failed", result };
  return { kind: "progress", word: "Running", result };
}

/** The operations guide's section a failed plan's datastore conversion points at. */
export const restoreHeading = "Restore after a failed datastore conversion";

export const layerWord: Record<string, string> = {
  clusterControlPlane: "Cluster control plane",
  serendipControlPlane: "Serendip's control plane",
  platformServices: "Platform services",
  workloads: "Apps",
  storage: "Storage",
};

/** A level as the console says it: high availability is claimed only when the server says ha. */
export function levelWords(level: AvailabilityLevel): { kind: StatusKind; word: string } {
  return level === "ha" ? { kind: "ok", word: "Survives losing a machine" } : { kind: "warn", word: "Stops if its machine fails" };
}

/** "Survives losing 1 more machine", or that it survives none. */
export function toleranceText(n: number): string {
  if (n <= 0) return "Losing one machine can stop it.";
  return n === 1 ? "Survives losing 1 machine." : `Survives losing ${n} machines.`;
}
