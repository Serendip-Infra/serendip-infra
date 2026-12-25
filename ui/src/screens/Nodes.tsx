import { useState } from "react";
import { apiFetch, apiList, apiPage } from "../api/client";
import type { Approval, AvailabilityAnswer, InvitationCreated, JoinInvitation, NodeResource, TopologyPlan, Volume } from "../api/types";
import { ActionConfirm } from "../components/ActionConfirm";
import { ApiEquivalent, type ApiRequest } from "../components/ApiEquivalent";
import { LayerAvailability } from "../components/Availability";
import { ConditionsTable, KeyValueList } from "../components/Data";
import { TextField } from "../components/Field";
import { Guarded } from "../components/Guarded";
import { RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { EmptyState, LoadingState, Notice } from "../components/States";
import { StatusText } from "../components/Status";
import { usePermissions, type Access } from "../hooks/usePermissions";
import { usePoll, useNow } from "../hooks/usePoll";
import {
  blockingFindings,
  drainRefusal,
  hardwareText,
  bundledIngressNote,
  healthWords,
  invitationWords,
  isCordoned,
  isMember,
  isPast,
  joinChoices,
  nodeActions,
  phaseWords,
  channelWords,
  planActionWord,
  planGoalWord,
  planPhaseWords,
  recommendationText,
  removeRefusal,
  restoreHeading,
  roleText,
  stepWords,
  type JoinChoice,
} from "../lib/nodes";
import { Link, navigate } from "../lib/router";
import { formatAge } from "../lib/time";
import { volumePath } from "../lib/volumes";
import { UpdatedLine } from "./common";

// Spec 031 plan decision 16: the machines of the cluster. Joins, drains,
// removes and plan applies are approval requests (or decisions on the
// ones the server filed), never direct writes; the server checks each.

const enc = encodeURIComponent;
const nodePath = (id: string) => `/nodes/${enc(id)}`;
const planPath = (id: string) => `/nodes/plans/${enc(id)}`;
const noAccess = "Your roles at the platform don't allow this.";

/** The pending approvals the server filed for targets of a kind: a join for a Node, an apply for a plan. */
function usePendingFiled(kind: "Node" | "TopologyPlan", id?: string) {
  const path = `/v1/approvals?phase=Pending&targetKind=${kind}${id ? `&targetId=${enc(id)}` : ""}&limit=100`;
  return usePoll(async (s) => (await apiPage<Approval>(path, s)).items, 10_000, `pending-${kind}-${id ?? ""}`);
}

/**
 * The request that approves a join or a plan: deciding the approval the
 * server filed when it asks for exactly this, otherwise a new request
 * (as `serendip node approve-join` and `plan apply` send).
 */
export function approveRequest(choice: JoinChoice, nodeId: string, pending: Approval[] | undefined): ApiRequest {
  const filed = (pending ?? []).find((a) => {
    const act = a.spec.action;
    if (!a.status.requestedBy.actor.startsWith("system:")) return false;
    if (choice.kind === "plan") return act.verb === "apply" && act.target.id === choice.planId;
    return act.verb === "join" && act.target.id === nodeId && act.role === choice.role && act.address === choice.address;
  });
  if (filed) return { method: "POST", path: `/v1/approvals/${filed.metadata.id}/approve` };
  if (choice.kind === "plan") return { method: "POST", path: "/v1/approvals", body: { action: { verb: "apply", target: { kind: "TopologyPlan", id: choice.planId } } } };
  return { method: "POST", path: "/v1/approvals", body: { action: { verb: "join", target: { kind: "Node", id: nodeId }, role: choice.role, address: choice.address } } };
}

/** NodesPage: availability, join requests, the machines, invitations and plans. */
export function NodesPage() {
  const now = useNow();
  const nodes = usePoll((s) => apiList<NodeResource>("/v1/nodes", s), 10_000, "nodes");
  const access = usePermissions({});
  const requests = nodes.data?.filter((n) => n.status.phase === "Requested") ?? [];
  const machines = nodes.data?.filter((n) => n.status.phase !== "Requested" && !isPast(n)) ?? [];
  const past = nodes.data?.filter(isPast) ?? [];
  const members = nodes.data?.filter(isMember).length ?? 0;

  return (
    <>
      <PageHeader crumbs={[{ label: "Platform", to: "/platform" }]} title="Nodes" meta={<UpdatedLine at={nodes.updatedAt} now={now} />} />
      <p>
        The machines in the cluster.{" "}
        {nodes.data && (members <= 1 ? "One machine: nothing protects this install from losing it." : `${members} machines. What each layer survives is below.`)}
      </p>

      <section className="section" aria-labelledby="nodes-requests">
        <h2 id="nodes-requests" className="section-title">
          Join requests
        </h2>
        {nodes.error ? (
          <RequestError error={nodes.error} what="join requests" />
        ) : !nodes.data ? (
          <LoadingState what="join requests" />
        ) : requests.length === 0 ? (
          <p className="state-body">No machine is asking to join. Create an invitation below and run its command on the new machine.</p>
        ) : (
          <JoinRequests nodes={requests} access={access} onChanged={nodes.refresh} />
        )}
      </section>

      <section className="section" aria-labelledby="nodes-machines">
        <h2 id="nodes-machines" className="section-title">
          Machines
        </h2>
        {nodes.error ? (
          <RequestError error={nodes.error} what="nodes" />
        ) : !nodes.data ? (
          <LoadingState what="nodes" />
        ) : machines.length === 0 ? (
          <EmptyState title="No machines registered">The machine Serendip runs on appears here once its agent reports.</EmptyState>
        ) : (
          <NodeTable nodes={machines} now={now} caption="Machines" />
        )}
        <ApiEquivalent request={{ method: "GET", path: "/v1/nodes" }} />
      </section>

      <AvailabilitySection now={now} />
      <Invitations access={access} nodes={nodes.data} now={now} />
      <Plans now={now} />

      {past.length > 0 && (
        <section className="section" aria-labelledby="nodes-past">
          <h2 id="nodes-past" className="section-title">
            Removed and rejected
          </h2>
          <p className="field-hint">Kept for history. Their agents' credentials are revoked.</p>
          <NodeTable nodes={past} now={now} caption="Removed and rejected machines" />
        </section>
      )}
    </>
  );
}

function NodeTable({ nodes, now, caption }: { nodes: NodeResource[]; now: Date; caption: string }) {
  return (
    <div className="table-wrap">
      <table className="table" aria-label={caption}>
        <thead>
          <tr>
            <th scope="col">Name</th>
            <th scope="col">Role</th>
            <th scope="col">State</th>
            <th scope="col">Health</th>
            <th scope="col">New pods</th>
            <th scope="col">Hardware</th>
            <th scope="col">Agent channel</th>
            <th scope="col">Last heard from</th>
          </tr>
        </thead>
        <tbody>
          {nodes.map((n) => {
            const p = phaseWords(n);
            const h = healthWords(n);
            const ch = channelWords(n);
            return (
              <tr key={n.metadata.id}>
                <td>
                  <Link to={nodePath(n.metadata.id)}>{n.metadata.name}</Link>
                  {n.status.primary && <span className="field-hint"> Primary</span>}
                </td>
                <td>{roleText(n.spec.role)}</td>
                <td>
                  <StatusText kind={p.kind}>{p.word}</StatusText>
                </td>
                <td>
                  <StatusText kind={h.kind}>{h.word}</StatusText>
                </td>
                <td>{isCordoned(n) ? "Cordoned" : "Allowed"}</td>
                <td>{hardwareText(n)}</td>
                <td>{ch ? <StatusText kind={ch.kind}>{ch.word}</StatusText> : ""}</td>
                <td>
                  {n.status.lastHeartbeat ? (
                    <time dateTime={n.status.lastHeartbeat} title={n.status.lastHeartbeat}>
                      {formatAge(n.status.lastHeartbeat, now)}
                    </time>
                  ) : (
                    "Never"
                  )}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

// ---- Join requests ----

function JoinRequests({ nodes, access, onChanged }: { nodes: NodeResource[]; access: Access; onChanged: () => void }) {
  const pendingJoins = usePendingFiled("Node");
  const pendingPlans = usePendingFiled("TopologyPlan");
  const pending = [...(pendingJoins.data ?? []), ...(pendingPlans.data ?? [])];
  return (
    <ul className="plain-list" aria-label="Join requests">
      {nodes.map((n) => (
        <li key={n.metadata.id} className="panel rows">
          <JoinRequest node={n} access={access} pending={pendingJoins.data && pendingPlans.data ? pending : undefined} onChanged={onChanged} />
        </li>
      ))}
    </ul>
  );
}

/** One machine asking to join: its report, compatibility and the recommendation, with approve and reject. */
function JoinRequest({ node, access, pending, onChanged }: { node: NodeResource; access: Access; pending: Approval[] | undefined; onChanged: () => void }) {
  const [open, setOpen] = useState<JoinChoice | "reject">();
  const [comment, setComment] = useState("");
  const blocking = blockingFindings(node);
  const choices = joinChoices(node);
  const r = node.status.report;
  const findings = node.status.compatibility ?? [];
  const canJoin = access.can(nodeActions.join);
  const canPlan = access.can(nodeActions.planApply);
  const canReject = access.can(nodeActions.rejectJoin);
  // Approving waits for the approvals the server filed, so it decides
  // one of those rather than asking a second time.
  const why = blocking.length > 0 ? `It can't join: ${blocking.join("; ")}` : choices.length === 0 ? "Waiting for the machine's report and the recommendation." : noAccess;
  const rejectPath = `/v1/nodes/${node.metadata.id}/rejectJoin`;

  return (
    <>
      <div className="pipeline-head">
        <h3 className="subsection-title">
          <Link to={nodePath(node.metadata.id)}>{node.metadata.name}</Link>
        </h3>
        <StatusText kind="progress">Asks to join</StatusText>
      </div>
      <KeyValueList
        items={[
          ["Hardware", hardwareText(node)],
          ["System", r ? [r.distribution ?? r.os, r.kernel && `kernel ${r.kernel}`, r.arch].filter(Boolean).join(", ") || "Not reported" : "Not reported"],
          ["Addresses", (r?.addresses ?? []).length > 0 ? <span className="mono">{r!.addresses!.join(", ")}</span> : "Not reported"],
          ["Recommendation", recommendationText(node)],
        ]}
      />
      {findings.length > 0 && (
        <ul className="plain-list" aria-label={`${node.metadata.name}: compatibility`}>
          {findings.map((f) => (
            <li key={f.code}>
              <StatusText kind={f.ok ? "ok" : f.blocking ? "error" : "warn"}>{f.ok ? "Passes" : f.blocking ? "Blocks the join" : "Warning"}</StatusText> {f.message}
            </li>
          ))}
        </ul>
      )}
      <div className="form-actions">
        {choices.map((c) => (
          <Guarded key={c.label} allowed={blocking.length > 0 ? false : pending === undefined ? undefined : c.kind === "plan" ? canPlan : canJoin} label={c.label} reason={why}>
            <button type="button" className={c.kind === "plan" ? "button button--primary" : "button"} onClick={() => setOpen(c)} disabled={open !== undefined}>
              {c.label}
            </button>
          </Guarded>
        ))}
        {choices.length === 0 && (
          <Guarded allowed={false} label="Approve" reason={why}>
            <span />
          </Guarded>
        )}
        <Guarded allowed={canReject} label="Reject" reason="Only an Owner at the platform rejects a join.">
          <button type="button" className="button" onClick={() => setOpen("reject")} disabled={open !== undefined}>
            Reject
          </button>
        </Guarded>
      </div>
      {open !== undefined && open !== "reject" && (
        <ActionConfirm<Approval>
          label={open.label}
          request={approveRequest(open, node.metadata.id, pending)}
          confirm={open.label}
          busyLabel="Approving…"
          refusals
          onDone={(a) => navigate(`/approvals/${enc(a.metadata.id)}`)}
          onCancel={() => setOpen(undefined)}
        >
          <p>
            {open.kind === "plan" ? (
              <>
                Approve the <Link to={planPath(open.planId)}>topology plan</Link>? Its steps run one at a time, each checked before the next; {node.metadata.name} joins the control plane as one of them.
              </>
            ) : (
              `Let ${node.metadata.name} join as ${roleText(open.role).toLowerCase()} on ${open.address}? Serendip installs the cluster on it and it takes workloads once it's ready.`
            )}
          </p>
        </ActionConfirm>
      )}
      {open === "reject" && (
        <ActionConfirm<NodeResource>
          label="Reject the join"
          request={comment.trim() ? { method: "POST", path: rejectPath, body: { comment: comment.trim() } } : { method: "POST", path: rejectPath }}
          confirm="Reject"
          busyLabel="Rejecting…"
          refusals
          onDone={() => (setOpen(undefined), onChanged())}
          onCancel={() => setOpen(undefined)}
        >
          <p>Reject {node.metadata.name}? Nothing is installed on it, and its agent's credential is refused from now on.</p>
          <TextField id={`reject-${node.metadata.id}`} label="Comment" hint="Optional. Recorded with the decision." value={comment} maxLength={1024} onChange={(e) => setComment(e.target.value)} />
        </ActionConfirm>
      )}
    </>
  );
}

// ---- Availability ----

// Each read lists the cluster's workloads with no cache (RP-188), so it's
// read when the page opens and when asked, not polled: every 10 minutes
// at most while the page stays open.
function AvailabilitySection({ now }: { now: Date }) {
  const avail = usePoll((s) => apiFetch<AvailabilityAnswer>("GET", "/v1/availability", undefined, s), 600_000, "availability");
  return (
    <section className="section" aria-labelledby="nodes-availability">
      <div className="pipeline-head">
        <h2 id="nodes-availability" className="section-title">
          Availability
        </h2>
        <button type="button" className="button" onClick={avail.refresh} disabled={avail.loading}>
          Read again
        </button>
      </div>
      {avail.updatedAt && <p className="field-hint">Read from the cluster {formatAge(avail.updatedAt.toISOString(), now)}.</p>}
      {avail.error ? <RequestError error={avail.error} what="availability" /> : !avail.data ? <LoadingState what="availability" /> : <LayerAvailability answer={avail.data} />}
      <ApiEquivalent request={{ method: "GET", path: "/v1/availability" }} />
    </section>
  );
}

// ---- Invitations ----

function Invitations({ access, nodes, now }: { access: Access; nodes: NodeResource[] | undefined; now: Date }) {
  const invitations = usePoll((s) => apiList<JoinInvitation>("/v1/joininvitations", s), 15_000, "invitations");
  const [creating, setCreating] = useState(false);
  const [created, setCreated] = useState<InvitationCreated>();
  const [revoking, setRevoking] = useState<string>();
  const canCreate = access.can(nodeActions.invitationWrite);
  const canRevoke = access.can(nodeActions.invitationRevoke);
  const nodeName = (id: string) => nodes?.find((n) => n.metadata.id === id)?.metadata.name ?? id;

  return (
    <section className="section" aria-labelledby="nodes-invitations">
      <div className="pipeline-head">
        <h2 id="nodes-invitations" className="section-title">
          Invitations
        </h2>
        <Guarded allowed={canCreate} label="Create invitation" reason={noAccess}>
          <button type="button" className="button" onClick={() => (setCreated(undefined), setCreating(true))} disabled={creating}>
            Create invitation
          </button>
        </Guarded>
      </div>
      <p className="field-hint">An invitation lets one machine ask to join. Its code works once, until it expires; the join still waits for your approval.</p>
      {creating && (
        <InvitationForm
          onCreated={(c) => {
            setCreating(false);
            setCreated(c);
            invitations.refresh();
          }}
          onCancel={() => setCreating(false)}
        />
      )}
      {created && <InvitationCode created={created} onDone={() => setCreated(undefined)} />}
      {invitations.error ? (
        <RequestError error={invitations.error} what="invitations" />
      ) : !invitations.data ? (
        <LoadingState what="invitations" />
      ) : invitations.data.length === 0 ? (
        <p className="state-body">No invitations yet.</p>
      ) : (
        <div className="table-wrap">
          <table className="table" aria-label="Invitations">
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">State</th>
                <th scope="col">Expires</th>
                <th scope="col">Note</th>
                <th scope="col">Used by</th>
                <th scope="col">
                  <span className="visually-hidden">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {invitations.data.map((i) => {
                const w = invitationWords[i.status.phase] ?? { kind: "unknown" as const, word: i.status.phase };
                return (
                  <tr key={i.metadata.id}>
                    <td>{i.metadata.name}</td>
                    <td>
                      <StatusText kind={w.kind}>{w.word}</StatusText>
                    </td>
                    <td>
                      <time dateTime={i.spec.expiresAt} title={i.spec.expiresAt}>
                        {formatAge(i.spec.expiresAt, now)}
                      </time>
                    </td>
                    <td>{i.spec.note ?? ""}</td>
                    <td>{i.status.usedBy ? <Link to={nodePath(i.status.usedBy)}>{nodeName(i.status.usedBy)}</Link> : ""}</td>
                    <td>
                      {i.status.phase === "Active" && (
                        <Guarded allowed={canRevoke} label="Revoke" reason={noAccess}>
                          <button type="button" className="button" onClick={() => setRevoking(i.metadata.id)} disabled={revoking !== undefined}>
                            Revoke
                          </button>
                        </Guarded>
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      {revoking && (
        <ActionConfirm<JoinInvitation>
          label="Revoke the invitation"
          request={{ method: "POST", path: `/v1/joininvitations/${revoking}/revoke` }}
          confirm="Revoke"
          busyLabel="Revoking…"
          refusals
          onDone={() => (setRevoking(undefined), invitations.refresh())}
          onCancel={() => setRevoking(undefined)}
        >
          <p>Revoke this invitation? Its code is refused from now on. A machine that already asked to join isn't affected.</p>
        </ActionConfirm>
      )}
      <ApiEquivalent request={{ method: "GET", path: "/v1/joininvitations" }} />
    </section>
  );
}

function InvitationForm({ onCreated, onCancel }: { onCreated: (c: InvitationCreated) => void; onCancel: () => void }) {
  const [name, setName] = useState("");
  const [hours, setHours] = useState("1");
  const [note, setNote] = useState("");
  const h = Number(hours);
  const hoursError = !Number.isInteger(h) || h < 1 || h > 24 ? "Whole hours, 1 to 24." : undefined;
  // One hour is the server's default: left out, so the request says only what was chosen.
  const spec = {
    ...(h !== 1 && !hoursError ? { expiresAt: new Date(Date.now() + h * 3_600_000).toISOString() } : {}),
    ...(note.trim() ? { note: note.trim() } : {}),
  };
  const request: ApiRequest = { method: "POST", path: "/v1/joininvitations", body: { metadata: name.trim() ? { name: name.trim() } : {}, spec } };
  return (
    <ActionConfirm<InvitationCreated> label="New invitation" request={request} confirm="Create invitation" busyLabel="Creating…" disabled={hoursError !== undefined} onDone={onCreated} onCancel={onCancel}>
      <TextField id="inv-name" label="Name" hint="Optional. Lowercase letters, digits and hyphens; the server names it otherwise." value={name} maxLength={63} onChange={(e) => setName(e.target.value)} />
      <TextField id="inv-hours" label="Valid for, hours" inputMode="numeric" value={hours} onChange={(e) => setHours(e.target.value)} {...(hoursError ? { error: hoursError } : {})} />
      <TextField id="inv-note" label="Note" hint="Optional. Which machine it's for, for example." value={note} maxLength={256} onChange={(e) => setNote(e.target.value)} />
    </ActionConfirm>
  );
}

/**
 * InvitationCode shows the new invitation's command once: the code isn't
 * kept anywhere but this component, and the server never answers it again.
 */
function InvitationCode({ created, onDone }: { created: InvitationCreated; onDone: () => void }) {
  const [copied, setCopied] = useState<boolean>();
  const text = created.command ?? created.code;
  async function copy() {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(true);
    } catch {
      setCopied(false);
    }
  }
  return (
    <div className="panel rows" role="group" aria-label="The new invitation's command">
      <Notice>
        <p>Shown only now: Serendip keeps only a hash of the code. Copy it before you close this.</p>
      </Notice>
      {created.command ? (
        <>
          <p>Run this on the new machine, as root:</p>
          <pre className="text-block mono" translate="no">
            {created.command}
          </pre>
        </>
      ) : (
        <>
          <p>{created.commandNote ? `There's no ready command: ${created.commandNote}.` : "There's no ready command."} The code:</p>
          <pre className="text-block mono" translate="no">
            {created.code}
          </pre>
        </>
      )}
      <p className="field-hint">It expires {new Date(created.invitation.spec.expiresAt).toLocaleString()}.</p>
      {copied === false && <p className="field-error">The browser didn't allow copying. Select the text and copy it.</p>}
      <div className="form-actions">
        <button type="button" className="button button--primary" onClick={copy}>
          {copied ? "Copied" : created.command ? "Copy command" : "Copy code"}
        </button>
        <button type="button" className="button" onClick={onDone}>
          Done
        </button>
      </div>
    </div>
  );
}

// ---- Plans ----

function Plans({ now }: { now: Date }) {
  const plans = usePoll((s) => apiList<TopologyPlan>("/v1/topologyplans", s), 15_000, "plans");
  const shown = (plans.data ?? []).slice().sort((a, b) => Date.parse(b.metadata.createdAt) - Date.parse(a.metadata.createdAt));
  return (
    <section className="section" aria-labelledby="nodes-plans">
      <h2 id="nodes-plans" className="section-title">
        Topology plans
      </h2>
      <p className="field-hint">Serendip proposes a plan when the machines could do better together, such as three control-plane members for high availability. Nothing changes until a person approves it.</p>
      {plans.error ? (
        <RequestError error={plans.error} what="plans" />
      ) : !plans.data ? (
        <LoadingState what="plans" />
      ) : shown.length === 0 ? (
        <p className="state-body">No plans proposed.</p>
      ) : (
        <div className="table-wrap">
          <table className="table" aria-label="Topology plans">
            <thead>
              <tr>
                <th scope="col">Goal</th>
                <th scope="col">State</th>
                <th scope="col">Steps</th>
                <th scope="col">Proposed</th>
              </tr>
            </thead>
            <tbody>
              {shown.map((p) => {
                const w = planPhaseWords(p);
                return (
                  <tr key={p.metadata.id}>
                    <td>
                      <Link to={planPath(p.metadata.id)}>{planGoalWord[p.spec.goal] ?? p.spec.goal}</Link>
                    </td>
                    <td>
                      <StatusText kind={w.kind}>{w.word}</StatusText>
                    </td>
                    <td>{p.spec.steps.length}</td>
                    <td>
                      <time dateTime={p.metadata.createdAt} title={p.metadata.createdAt}>
                        {formatAge(p.metadata.createdAt, now)}
                      </time>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      <ApiEquivalent request={{ method: "GET", path: "/v1/topologyplans" }} />
    </section>
  );
}

/** PlanDetail: a plan's steps, live progress while it runs, and where it stopped if it failed. */
export function PlanDetail({ id }: { id: string }) {
  const now = useNow();
  const plan = usePoll((s) => apiFetch<TopologyPlan>("GET", `/v1/topologyplans/${enc(id)}`, undefined, s), 3_000, `plan-${id}`);
  const nodes = usePoll((s) => apiList<NodeResource>("/v1/nodes", s), 15_000, "plan-nodes");
  const pending = usePendingFiled("TopologyPlan", id);
  const access = usePermissions({});
  const [applying, setApplying] = useState(false);
  if (plan.error) return <RequestError error={plan.error} what="plan" action={<Link to="/nodes">Back to nodes</Link>} />;
  if (!plan.data) return <LoadingState what="the plan" />;
  const p = plan.data;
  const w = planPhaseWords(p);
  const nodeName = (nid: string) => nodes.data?.find((n) => n.metadata.id === nid)?.metadata.name ?? nid;
  const choice: JoinChoice = { kind: "plan", planId: id, label: "Approve the plan" };
  const failed = p.status.phase === "Failed";

  return (
    <>
      <PageHeader
        crumbs={[{ label: "Nodes", to: "/nodes" }]}
        title={planGoalWord[p.spec.goal] ?? p.spec.goal}
        status={
          <span role="status">
            <StatusText kind={w.kind}>{w.word}</StatusText>
          </span>
        }
        actions={
          p.status.phase === "Proposed" && (
            <Guarded allowed={pending.data === undefined ? undefined : access.can(nodeActions.planApply)} label="Approve the plan" reason={noAccess}>
              <button type="button" className="button button--primary" onClick={() => setApplying(true)} disabled={applying}>
                Approve the plan
              </button>
            </Guarded>
          )
        }
        meta={<UpdatedLine at={plan.updatedAt} now={now} />}
      />
      {applying && p.status.phase === "Proposed" && (
        <ActionConfirm<Approval>
          label="Approve the plan"
          request={approveRequest(choice, "", pending.data)}
          confirm="Approve the plan"
          busyLabel="Approving…"
          refusals
          onDone={() => (setApplying(false), plan.refresh())}
          onCancel={() => setApplying(false)}
        >
          <p>Run these {p.spec.steps.length} steps? They run one at a time; each is checked before the next, and a failed check stops the plan where it is, with the cluster's state said below.</p>
        </ActionConfirm>
      )}
      {failed && (
        <Notice tone="danger">
          <p>The plan stopped{p.status.current ? ` at step ${p.status.current}` : ""}. Nothing after it ran.</p>
          {p.status.clusterState && <p>The cluster now: {p.status.clusterState}</p>}
          {p.status.backup && (
            <p>
              The datastore's backup: <span className="mono">{p.status.backup}</span>. To restore it, follow “{restoreHeading}” in the operations guide.
            </p>
          )}
        </Notice>
      )}
      {p.status.phase === "Superseded" && <Notice>The machines changed after this plan was proposed, so it was replaced. It can't be approved.</Notice>}

      <section className="section" aria-labelledby="plan-steps">
        <h2 id="plan-steps" className="section-title">
          Steps
        </h2>
        <ol className="plain-list" aria-label="Plan steps">
          {p.spec.steps.map((st) => {
            const sw = stepWords(p, st);
            return (
              <li key={st.n} className="panel rows">
                <div className="pipeline-head">
                  <h3 className="subsection-title">
                    {st.n}. {planActionWord[st.action] ?? st.action}
                    {st.nodeId && `: ${nodeName(st.nodeId)}`}
                  </h3>
                  <StatusText kind={sw.kind}>{sw.word}</StatusText>
                </div>
                <KeyValueList
                  items={[
                    ["Why", st.why],
                    ...(st.risk ? [["Risk", st.risk] as [string, string]] : []),
                    ["Checked by", st.check],
                    ...(sw.result?.startedAt ? [["Started", formatAge(sw.result.startedAt, now)] as [string, string]] : []),
                    ...(sw.result?.finishedAt ? [["Finished", formatAge(sw.result.finishedAt, now)] as [string, string]] : []),
                    ...(sw.result?.message ? [["Result", sw.result.message] as [string, string]] : []),
                  ]}
                />
              </li>
            );
          })}
        </ol>
      </section>

      <section className="section" aria-labelledby="plan-conditions">
        <h2 id="plan-conditions" className="section-title">
          Conditions
        </h2>
        <ConditionsTable conditions={p.status.conditions} now={now} />
      </section>
      <ApiEquivalent request={{ method: "GET", path: `/v1/topologyplans/${id}` }} />
    </>
  );
}

// ---- One Node ----

/** NodeAppVolumes names the apps whose only copy of their files is on the node, before a drain or remove is asked for (spec 032). */
function NodeAppVolumes({ node, verb }: { node: string | undefined; verb: "drain" | "remove" }) {
  const volumes = usePoll((s) => apiList<Volume>("/v1/volumes", s), 30_000, "node-volumes");
  if (volumes.error) return <Notice>Which apps keep files on this machine couldn't be read: {volumes.error.message}</Notice>;
  if (!volumes.data) return <p className="field-hint">Looking for apps that keep files on this machine…</p>;
  const here = node ? volumes.data.filter((v) => v.spec.component && v.status.nodes?.includes(node) && (v.status.protection?.copies ?? 1) <= 1) : [];
  if (here.length === 0) return null;
  return (
    <Notice>
      <p>{verb === "remove" ? "These apps' files are on this machine only, and removing it loses them:" : "These apps' files are on this machine only, so they can't move off it:"}</p>
      <ul>
        {here.map((v) => (
          <li key={v.metadata.id}>
            <Link to={volumePath(v.metadata.id)}>{v.metadata.name}</Link>, {v.status.lastBackup ? `last backed up ${new Date(v.status.lastBackup).toLocaleString()}` : "never backed up"}
          </li>
        ))}
      </ul>
    </Notice>
  );
}

type NodeOpen = "cordon" | "uncordon" | "drain" | "remove";

/** NodeDetail: one machine, its report and conditions, with cordon, drain and remove. */
export function NodeDetail({ id }: { id: string }) {
  const now = useNow();
  const node = usePoll((s) => apiFetch<NodeResource>("GET", `/v1/nodes/${enc(id)}`, undefined, s), 5_000, `node-${id}`);
  const access = usePermissions({});
  const [open, setOpen] = useState<NodeOpen>();
  const [reason, setReason] = useState("");
  const [volumes, setVolumes] = useState("");
  if (node.error) return <RequestError error={node.error} what="node" action={<Link to="/nodes">Back to nodes</Link>} />;
  if (!node.data) return <LoadingState what="the node" />;
  const n = node.data;
  const s = n.status;
  const r = s.report;
  const p = phaseWords(n);
  const h = healthWords(n);
  const joined = s.phase === "Joined";
  // A failed join leaves a Node only removal can clear (its message says
  // so); the server takes a Failed Node's remove like a Joined one's.
  const failed = s.phase === "Failed";
  const refuseRemove = removeRefusal(n);
  const refuseDrain = drainRefusal(n);
  const bundled = bundledIngressNote(n);
  const why = reason.trim() ? { reason: reason.trim() } : {};
  const acks = volumes.split(/[\s,]+/).filter(Boolean);
  const done = () => (setOpen(undefined), setReason(""), setVolumes(""), node.refresh());
  const toApproval = (a: Approval) => navigate(`/approvals/${enc(a.metadata.id)}`);
  const removeButton = (
    <Guarded allowed={refuseRemove ? false : access.can(nodeActions.remove)} label="Remove" reason={refuseRemove ?? noAccess}>
      <button type="button" className="button" onClick={() => setOpen("remove")} disabled={open !== undefined}>
        Remove
      </button>
    </Guarded>
  );

  return (
    <>
      <PageHeader
        crumbs={[{ label: "Nodes", to: "/nodes" }]}
        title={n.metadata.name}
        status={
          <span role="status">
            <StatusText kind={p.kind}>{p.word}</StatusText>
          </span>
        }
        actions={
          (joined && (
            <>
              {isCordoned(n) ? (
                <Guarded allowed={access.can(nodeActions.uncordon)} label="Uncordon" reason={noAccess}>
                  <button type="button" className="button" onClick={() => setOpen("uncordon")} disabled={open !== undefined}>
                    Uncordon
                  </button>
                </Guarded>
              ) : (
                <Guarded allowed={access.can(nodeActions.cordon)} label="Cordon" reason={noAccess}>
                  <button type="button" className="button" onClick={() => setOpen("cordon")} disabled={open !== undefined}>
                    Cordon
                  </button>
                </Guarded>
              )}
              <Guarded allowed={refuseDrain ? false : access.can(nodeActions.drain)} label="Drain" reason={refuseDrain ?? noAccess}>
                <button type="button" className="button" onClick={() => setOpen("drain")} disabled={open !== undefined}>
                  Drain
                </button>
              </Guarded>
              {removeButton}
            </>
          )) ||
          (failed && removeButton)
        }
        meta={<UpdatedLine at={node.updatedAt} now={now} />}
      />
      {bundled && (
        <Notice>
          <p>
            {bundled} <Link to="/nodes">See the plans</Link>
          </p>
        </Notice>
      )}

      {(open === "cordon" || open === "uncordon") && (
        <ActionConfirm<NodeResource>
          label={open === "cordon" ? "Cordon" : "Uncordon"}
          request={{ method: "POST", path: `/v1/nodes/${id}/${open}` }}
          confirm={open === "cordon" ? "Cordon" : "Uncordon"}
          busyLabel={open === "cordon" ? "Cordoning…" : "Uncordoning…"}
          refusals
          onDone={done}
          onCancel={() => setOpen(undefined)}
        >
          <p>{open === "cordon" ? `Stop new pods landing on ${n.metadata.name}? What runs there keeps running.` : `Let new pods land on ${n.metadata.name} again?`}</p>
        </ActionConfirm>
      )}
      {open === "drain" && (
        <ActionConfirm<Approval>
          label="Drain"
          request={{ method: "POST", path: "/v1/approvals", body: { action: { verb: "drain", target: { kind: "Node", id } }, ...why } }}
          confirm="Request drain"
          busyLabel="Requesting…"
          refusals
          onDone={toApproval}
          onCancel={() => setOpen(undefined)}
        >
          <NodeAppVolumes node={s.clusterName} verb="drain" />
          <p>Move every pod off {n.metadata.name} and keep it cordoned? It's recorded as an approval, with the pods it moves; your roles may approve it at once.</p>
          <TextField id="node-drain-reason" label="Reason" hint="Optional. Recorded with the approval." value={reason} maxLength={1024} onChange={(e) => setReason(e.target.value)} />
        </ActionConfirm>
      )}
      {open === "remove" && (
        <ActionConfirm<Approval>
          label="Remove"
          request={{ method: "POST", path: "/v1/approvals", body: { action: { verb: "remove", target: { kind: "Node", id }, ...(acks.length > 0 ? { acknowledgeVolumes: acks } : {}) }, ...why } }}
          confirm="Request removal"
          busyLabel="Requesting…"
          refusals
          onDone={toApproval}
          onCancel={() => setOpen(undefined)}
        >
          <p>
            Take {n.metadata.name} out of the cluster and uninstall the cluster from it? Copies of replicated volumes are made on other machines first, then its pods move. It's refused while it would lose the control plane's quorum, or data on a volume only this machine holds that you haven't named.
          </p>
          <NodeAppVolumes node={s.clusterName} verb="remove" />
          <TextField
            id="node-remove-volumes"
            label="Volumes whose data you accept losing"
            hint="Optional. Volume names, separated by spaces or commas. A refusal names any you missed."
            mono
            value={volumes}
            onChange={(e) => setVolumes(e.target.value)}
          />
          <TextField id="node-remove-reason" label="Reason" hint="Optional. Recorded with the approval." value={reason} maxLength={1024} onChange={(e) => setReason(e.target.value)} />
        </ActionConfirm>
      )}

      {s.phase === "Requested" && (
        <section className="section panel rows" aria-label="Join request">
          <JoinRequests nodes={[n]} access={access} onChanged={node.refresh} />
        </section>
      )}

      <div className="section-row">
        <section className="section" aria-labelledby="node-facts">
          <h2 id="node-facts" className="section-title">
            In the cluster
          </h2>
          <KeyValueList
            items={[
              ["Role", `${roleText(n.spec.role)}${s.primary ? " (the primary: it runs Serendip's control plane)" : ""}`],
              ["Health", h.detail ? `${h.word}: ${h.detail}` : h.word],
              ["New pods", isCordoned(n) ? "Cordoned: none land here" : "Allowed"],
              ["Address", n.spec.address ? <span className="mono">{n.spec.address}</span> : "Not set"],
              ["Cluster name", s.clusterName ? <span className="mono">{s.clusterName}</span> : "Not in the cluster"],
              ["Cluster version", s.clusterVersion ?? "Not reported"],
              ...(s.datastore ? [["Datastore", s.datastore === "replicated" ? "Replicated (shared by control-plane members)" : "Embedded (this machine's own)"] as [string, string]] : []),
              ["Agent", s.agentVersion ?? "Not reported"],
              ...(channelWords(n) ? [["Agent channel", channelWords(n)!.detail] as [string, string]] : []),
              ["Last heard from", s.lastHeartbeat ? formatAge(s.lastHeartbeat, now) : "Never"],
            ]}
          />
        </section>
        <section className="section" aria-labelledby="node-machine">
          <h2 id="node-machine" className="section-title">
            The machine
          </h2>
          <KeyValueList
            items={[
              ["Hardware", hardwareText(n)],
              ["System", r ? [r.distribution ?? r.os, r.kernel && `kernel ${r.kernel}`, r.arch].filter(Boolean).join(", ") || "Not reported" : "Not reported"],
              ["Host name", r?.hostname ?? "Not reported"],
              ["Addresses", (r?.addresses ?? []).length > 0 ? <span className="mono">{r!.addresses!.join(", ")}</span> : "Not reported"],
              ["Network", s.networkMbps ? `${s.networkMbps} Mb/s` : "Not reported"],
            ]}
          />
        </section>
      </div>

      {(s.compatibility ?? []).length > 0 && s.phase !== "Requested" && (
        <section className="section" aria-labelledby="node-compat">
          <h2 id="node-compat" className="section-title">
            Compatibility at join
          </h2>
          <ul className="plain-list">
            {s.compatibility!.map((f) => (
              <li key={f.code}>
                <StatusText kind={f.ok ? "ok" : f.blocking ? "error" : "warn"}>{f.ok ? "Passes" : f.blocking ? "Blocks" : "Warning"}</StatusText> {f.message}
              </li>
            ))}
          </ul>
        </section>
      )}

      <section className="section" aria-labelledby="node-conditions">
        <h2 id="node-conditions" className="section-title">
          Conditions
        </h2>
        <ConditionsTable conditions={s.conditions} now={now} />
      </section>
      <ApiEquivalent request={{ method: "GET", path: `/v1/nodes/${id}` }} />
    </>
  );
}
