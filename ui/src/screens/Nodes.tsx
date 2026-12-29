import { useState, type ReactNode } from "react";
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
import { Expand, say } from "../components/Small";
import { Actions } from "../components/Menu";
import { Tabs } from "../components/Tabs";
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
  mayHaveAgent,
  nodeActions,
  phaseWords,
  channelWords,
  planActionWord,
  planGoalWord,
  planPhaseWords,
  recommendationText,
  removeRefusal,
  restoreHeading,
  revokeRefusal,
  roleText,
  stepWords,
  type JoinChoice,
} from "../lib/nodes";
import { Link, navigate } from "../lib/router";
import { formatAge } from "../lib/time";
import { nodePath } from "../lib/addresses";
import { capital, lossText, volumePath } from "../lib/volumes";
import { scrollable } from "../lib/scrollable";

// Spec 031 plan decision 16: the machines of the cluster. Joins, drains,
// removes and plan applies are approval requests (or decisions on the
// ones the server filed), never direct writes; the server checks each.

const enc = encodeURIComponent;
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

const tabs = [
  { id: "machines", label: "Machines" },
  { id: "availability", label: "If one fails" },
  { id: "invitations", label: "Invitations" },
  { id: "plans", label: "Plans" },
];

/** NodesPage: the machines, what losing one would stop, the invitations and the plans. */
export function NodesPage({ tab }: { tab: string }) {
  const now = useNow();
  const nodes = usePoll((s) => apiList<NodeResource>("/v1/nodes", s), 10_000, "nodes");
  const access = usePermissions({});
  const [creating, setCreating] = useState(false);
  const [created, setCreated] = useState<InvitationCreated>();
  const [made, setMade] = useState(0);
  const current = tabs.some((t) => t.id === tab) ? tab : "machines";

  return (
    <>
      <PageHeader
        title="Nodes"
        meta="The machines Serendip runs on."
        actions={
          <Guarded allowed={access.can(nodeActions.invitationWrite)} label="Add a machine" reason={noAccess}>
            <button type="button" className="button button--primary" onClick={() => (setCreated(undefined), setCreating(true))}>
              Add a machine
            </button>
          </Guarded>
        }
      />
      <Tabs label="Node sections" base="/nodes" current={current} tabs={tabs} />
      {creating && (
        <InvitationForm
          onCreated={(c) => {
            setCreating(false);
            setCreated(c);
            setMade(made + 1);
          }}
          onCancel={() => setCreating(false)}
        />
      )}
      {created && <InvitationCode created={created} onDone={() => setCreated(undefined)} />}
      {current === "machines" && <Machines nodes={nodes} access={access} now={now} />}
      {current === "availability" && <AvailabilitySection now={now} />}
      {current === "invitations" && <Invitations key={made} access={access} nodes={nodes.data} now={now} />}
      {current === "plans" && <Plans now={now} />}
    </>
  );
}

function Machines({ nodes, access, now }: { nodes: ReturnType<typeof usePoll<NodeResource[]>>; access: Access; now: Date }) {
  const plans = usePoll((s) => apiList<TopologyPlan>("/v1/topologyplans", s), 30_000, "plans-waiting");
  if (nodes.error) return <RequestError error={nodes.error} what="nodes" />;
  if (!nodes.data) return <LoadingState what="nodes" />;
  const requests = nodes.data.filter((n) => n.status.phase === "Requested");
  const machines = nodes.data.filter((n) => n.status.phase !== "Requested" && !isPast(n));
  const past = nodes.data.filter(isPast);
  const waiting = plans.data?.filter((p) => p.status.phase === "Proposed") ?? [];
  return (
    <>
      {nodes.data.filter(isMember).length === 1 && (
        <Notice>
          <p>You have one machine, so nothing protects this install if it fails.</p>
        </Notice>
      )}
      {waiting.map((p) => (
        <Notice key={p.metadata.id}>
          <p>
            A plan waits for your approval: <Link to={planPath(p.metadata.id)}>{planGoalWord[p.spec.goal] ?? p.spec.goal}</Link>
          </p>
        </Notice>
      ))}
      {requests.length > 0 && (
        <section className="section" aria-labelledby="nodes-requests">
          <h2 id="nodes-requests" className="section-title">
            Asking to join
          </h2>
          <JoinRequests nodes={requests} access={access} onChanged={nodes.refresh} />
        </section>
      )}
      {machines.length === 0 ? (
        <EmptyState title="No machines yet">The machine Serendip runs on appears here once its agent reports.</EmptyState>
      ) : (
        <NodeTable nodes={machines} now={now} caption="Machines" />
      )}
      {past.length > 0 && (
        <Expand title={`Removed and rejected (${past.length})`}>
          <NodeTable nodes={past} now={now} caption="Removed and rejected machines" />
        </Expand>
      )}
      <ApiEquivalent request={{ method: "GET", path: "/v1/nodes" }} />
    </>
  );
}

/** What a machine's row says first: where it is in its life when that's news, otherwise its health. */
function stateWords(n: NodeResource) {
  return n.status.phase === "Joined" ? healthWords(n) : phaseWords(n);
}

function NodeTable({ nodes, now, caption }: { nodes: NodeResource[]; now: Date; caption: string }) {
  return (
    <div className="table-wrap" ref={scrollable}>
      <table className="table" aria-label={caption}>
        <thead>
          <tr>
            <th scope="col">Machine</th>
            <th scope="col">State</th>
            <th scope="col">Hardware</th>
            <th scope="col">Last heard from</th>
          </tr>
        </thead>
        <tbody>
          {nodes.map((n) => {
            const w = stateWords(n);
            const ch = channelWords(n);
            return (
              <tr key={n.metadata.id}>
                <td>
                  <Link to={nodePath(n.metadata.id)}>{n.metadata.name}</Link>
                  <span className="cell-detail">{n.status.primary ? "Runs Serendip" : roleText(n.spec.role)}</span>
                </td>
                <td>
                  <StatusText kind={w.kind}>{w.word}</StatusText>
                  {isCordoned(n) && !isPast(n) && <span className="cell-detail">Takes no new apps</span>}
                </td>
                <td>{hardwareText(n)}</td>
                <td>
                  {n.status.lastHeartbeat ? (
                    <time dateTime={n.status.lastHeartbeat} title={n.status.lastHeartbeat}>
                      {formatAge(n.status.lastHeartbeat, now)}
                    </time>
                  ) : (
                    "Never"
                  )}
                  {ch?.kind === "warn" && <span className="cell-detail">Over plain HTTP, not encrypted</span>}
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
    <ul className="plain-list" aria-label="Asking to join">
      {nodes.map((n) => (
        <li key={n.metadata.id} className="panel rows">
          <JoinRequest node={n} access={access} pending={pendingJoins.data && pendingPlans.data ? pending : undefined} onChanged={onChanged} />
        </li>
      ))}
    </ul>
  );
}

function systemText(r: NodeResource["status"]["report"]): string {
  return (r && [r.distribution ?? r.os, r.kernel && `kernel ${r.kernel}`, r.arch].filter(Boolean).join(", ")) || "Not reported";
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
  const why = blocking.length > 0 ? `It can't join: ${blocking.join("; ")}` : choices.length === 0 ? "Serendip is still reading the machine." : noAccess;
  const passed = findings.filter((f) => f.ok);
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
          ["Address", (r?.addresses ?? []).length > 0 ? <span className="mono">{r!.addresses!.join(", ")}</span> : "Not reported"],
          ["Best role", recommendationText(node)],
        ]}
      />
      {findings.length > passed.length && (
        <ul className="plain-list" aria-label={`${node.metadata.name}: compatibility`}>
          {findings
            .filter((f) => !f.ok)
            .map((f) => (
              <li key={f.code}>
                <StatusText kind={f.blocking ? "error" : "warn"}>{f.blocking ? "Blocks the join" : "Warning"}</StatusText> {f.message}
              </li>
            ))}
        </ul>
      )}
      <div className="form-actions">
        {choices.map((c) => (
          <Guarded key={c.label} allowed={blocking.length > 0 ? false : pending === undefined ? undefined : c.kind === "plan" ? canPlan : canJoin} label={c.label} reason={why}>
            <button type="button" className={c === choices[0] ? "button button--primary" : "button"} onClick={() => setOpen(c)} disabled={open !== undefined}>
              {c.label}
            </button>
          </Guarded>
        ))}
        {choices.length === 0 && (
          <Guarded allowed={false} label="Approve" reason={why}>
            <span />
          </Guarded>
        )}
        <Guarded allowed={canReject} label="Reject" reason="Only an Owner of the whole platform can reject it.">
          <button type="button" className="button" onClick={() => setOpen("reject")} disabled={open !== undefined}>
            Reject
          </button>
        </Guarded>
      </div>
      <Expand title="Technical details">
        <KeyValueList items={[["System", systemText(r)]]} />
        {passed.length > 0 && (
          <ul className="plain-list" aria-label={`${node.metadata.name}: checks it passed`}>
            {passed.map((f) => (
              <li key={f.code}>
                <StatusText kind="ok">Passes</StatusText> {f.message}
              </li>
            ))}
          </ul>
        )}
      </Expand>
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
                {node.metadata.name} joins the control plane as part of <Link to={planPath(open.planId)}>a plan</Link>. Each step is checked before the next.
              </>
            ) : (
              `${node.metadata.name} will join as ${roleText(open.role).toLowerCase()} on ${open.address}, and run apps once it's ready.`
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
          <p>Nothing is installed on {node.metadata.name}, and it needs a new invitation to ask again.</p>
          <TextField id={`reject-${node.metadata.id}`} label="Comment" hint="Optional. Kept with the decision." value={comment} maxLength={1024} onChange={(e) => setComment(e.target.value)} />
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
    <>
      {avail.error ? <RequestError error={avail.error} what="availability" /> : !avail.data ? <LoadingState what="availability" /> : <LayerAvailability answer={avail.data} />}
      {avail.updatedAt && (
        <p className="field-hint">
          Read {formatAge(avail.updatedAt.toISOString(), now)}.{" "}
          <button type="button" className="link-button" onClick={avail.refresh} disabled={avail.loading}>
            Read again
          </button>
        </p>
      )}
      <ApiEquivalent request={{ method: "GET", path: "/v1/availability" }} />
    </>
  );
}

// ---- Invitations ----

function Invitations({ access, nodes, now }: { access: Access; nodes: NodeResource[] | undefined; now: Date }) {
  const invitations = usePoll((s) => apiList<JoinInvitation>("/v1/joininvitations", s), 15_000, "invitations");
  const [revoking, setRevoking] = useState<string>();
  const canRevoke = access.can(nodeActions.invitationRevoke);
  const nodeName = (id: string) => nodes?.find((n) => n.metadata.id === id)?.metadata.name ?? id;

  return (
    <>
      <p className="state-body">An invitation lets one machine ask to join. You still approve it.</p>
      {invitations.error ? (
        <RequestError error={invitations.error} what="invitations" />
      ) : !invitations.data ? (
        <LoadingState what="invitations" />
      ) : invitations.data.length === 0 ? (
        <EmptyState title="No invitations yet">Add a machine makes one.</EmptyState>
      ) : (
        <div className="table-wrap" ref={scrollable}>
          <table className="table" aria-label="Invitations">
            <thead>
              <tr>
                <th scope="col">Invitation</th>
                <th scope="col">State</th>
                <th scope="col">Expires</th>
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
                    <td>
                      {i.metadata.name}
                      {i.spec.note && <span className="cell-detail">{i.spec.note}</span>}
                    </td>
                    <td>
                      <StatusText kind={w.kind}>{w.word}</StatusText>
                    </td>
                    <td>
                      <time dateTime={i.spec.expiresAt} title={i.spec.expiresAt}>
                        {formatAge(i.spec.expiresAt, now)}
                      </time>
                    </td>
                    <td>{i.status.usedBy ? <Link to={nodePath(i.status.usedBy)}>{nodeName(i.status.usedBy)}</Link> : ""}</td>
                    <td>
                      {i.status.phase === "Active" && (
                        <Guarded allowed={canRevoke} label="Revoke" reason={noAccess}>
                          <button type="button" className="link-button" aria-label={`Revoke ${i.metadata.name}`} onClick={() => setRevoking(i.metadata.id)}>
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
          <p>Its code stops working. A machine that already asked to join isn't affected.</p>
        </ActionConfirm>
      )}
      <ApiEquivalent request={{ method: "GET", path: "/v1/joininvitations" }} />
    </>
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
    <ActionConfirm<InvitationCreated> label="Add a machine" request={request} confirm="Get the command" busyLabel="Creating…" disabled={hoursError !== undefined} onDone={onCreated} onCancel={onCancel}>
      <p>Run the command you get on the new machine. It asks to join, and you approve it here.</p>
      <TextField id="inv-note" label="Which machine is it for?" hint="Optional. A note for yourself." value={note} maxLength={256} onChange={(e) => setNote(e.target.value)} />
      <TextField id="inv-name" label="Invitation name" hint="Optional. Lowercase letters, digits and hyphens." value={name} maxLength={63} onChange={(e) => setName(e.target.value)} />
      <TextField id="inv-hours" label="Hours it works for" inputMode="numeric" value={hours} onChange={(e) => setHours(e.target.value)} {...(hoursError ? { error: hoursError } : {})} />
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
        <p>Shown only now. Copy it before you close this.</p>
      </Notice>
      {created.command ? (
        <>
          <p>Run this on the new machine, as root. It then appears here, asking to join.</p>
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
      <p className="field-hint">It works once, until {new Date(created.invitation.spec.expiresAt).toLocaleString()}.</p>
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
    <>
      <p className="state-body">Changes Serendip suggests to how your machines work together. Nothing happens until you approve one.</p>
      {plans.error ? (
        <RequestError error={plans.error} what="plans" />
      ) : !plans.data ? (
        <LoadingState what="plans" />
      ) : shown.length === 0 ? (
        <EmptyState title="No plans">One appears here when your machines could work better together.</EmptyState>
      ) : (
        <div className="table-wrap" ref={scrollable}>
          <table className="table" aria-label="Plans">
            <thead>
              <tr>
                <th scope="col">Plan</th>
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
    </>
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
  if (plan.error) return <RequestError error={plan.error} what="plan" action={<Link to="/nodes?tab=plans">Back to plans</Link>} />;
  if (!plan.data) return <LoadingState what="the plan" />;
  const p = plan.data;
  const w = planPhaseWords(p);
  const nodeName = (nid: string) => nodes.data?.find((n) => n.metadata.id === nid)?.metadata.name ?? nid;
  const choice: JoinChoice = { kind: "plan", planId: id, label: "Approve the plan" };
  const failed = p.status.phase === "Failed";

  return (
    <>
      <PageHeader
        crumbs={[{ label: "Nodes", to: "/nodes" }, { label: "Plans", to: "/nodes?tab=plans" }]}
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
          <p>Its {p.spec.steps.length} steps run one at a time, each checked before the next. A failed check stops the plan there.</p>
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
      {p.status.phase === "Superseded" && <Notice>Your machines changed since, so another plan replaced this one.</Notice>}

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
                <p>{st.why}</p>
                {st.risk && (
                  <Notice>
                    <p>{st.risk}</p>
                  </Notice>
                )}
                {sw.result?.message && <p>{sw.result.message}</p>}
                <p className="field-hint">
                  Checked by: {st.check}
                  {sw.result?.finishedAt ? `. Finished ${formatAge(sw.result.finishedAt, now)}` : sw.result?.startedAt ? `. Started ${formatAge(sw.result.startedAt, now)}` : ""}
                </p>
              </li>
            );
          })}
        </ol>
      </section>

      <Expand title="Technical details">
        <ConditionsTable conditions={p.status.conditions} now={now} />
      </Expand>
      <ApiEquivalent request={{ method: "GET", path: `/v1/topologyplans/${id}` }} />
    </>
  );
}

// ---- One Node ----

/** The apps' volumes with a copy of their files on a machine. */
const volumesOn = (all: Volume[], node: string | undefined) => (node ? all.filter((v) => v.spec.component && v.status.nodes?.includes(node)) : []);
const onlyHere = (v: Volume) => (v.status.protection?.copies ?? 1) <= 1;
const backedUp = (v: Volume) => (v.status.lastBackup ? `last backed up ${new Date(v.status.lastBackup).toLocaleString()}` : "never backed up");

/** NodeAppVolumes names the apps whose only copy of their files is on the node, before a drain or remove is asked for (spec 032). */
function NodeAppVolumes({ node, verb }: { node: string | undefined; verb: "drain" | "remove" }) {
  const volumes = usePoll((s) => apiList<Volume>("/v1/volumes", s), 30_000, "node-volumes");
  if (volumes.error) return <Notice>Which apps keep files on this machine couldn't be read: {volumes.error.message}</Notice>;
  if (!volumes.data) return <p className="field-hint">Looking for apps that keep files on this machine…</p>;
  const here = volumesOn(volumes.data, node).filter(onlyHere);
  if (here.length === 0) return null;
  return (
    <Notice tone={verb === "remove" ? "danger" : "warn"}>
      <p>{verb === "remove" ? "These files exist only on this machine. Removing it loses them:" : "These files exist only on this machine, so the apps using them stop:"}</p>
      <ul>
        {here.map((v) => (
          <li key={v.metadata.id}>
            <Link to={volumePath(v.metadata.id)}>{v.metadata.name}</Link>, {backedUp(v)}
          </li>
        ))}
      </ul>
    </Notice>
  );
}

/** NodeVolumes: the apps' files a machine holds, and what losing it would mean for each. */
export function NodeVolumes({ id }: { id: string }) {
  const node = usePoll((s) => apiFetch<NodeResource>("GET", `/v1/nodes/${enc(id)}`, undefined, s), 30_000, `node-${id}`);
  const volumes = usePoll((s) => apiList<Volume>("/v1/volumes", s), 30_000, "node-volumes");
  const error = node.error ?? volumes.error;
  if (error) return <RequestError error={error} what="volumes" action={<Link to="/nodes">Back to nodes</Link>} />;
  if (!node.data || !volumes.data) return <LoadingState what="volumes" />;
  const here = volumesOn(volumes.data, node.data.status.clusterName ?? node.data.metadata.name);
  return (
    <>
      <PageHeader crumbs={[{ label: "Nodes", to: "/nodes" }, { label: node.data.metadata.name, to: nodePath(id) }]} title="Volumes" meta={`App files kept on ${node.data.metadata.name}.`} />
      {here.length === 0 ? (
        <EmptyState title="No app files here">Apps that keep files on this machine are listed here.</EmptyState>
      ) : (
        <div className="table-wrap" ref={scrollable}>
          <table className="table" aria-label="Volumes on this machine">
            <thead>
              <tr>
                <th scope="col">Volume</th>
                <th scope="col">Backup</th>
                <th scope="col">If this machine is lost</th>
              </tr>
            </thead>
            <tbody>
              {here.map((v) => (
                <tr key={v.metadata.id}>
                  <td>
                    <Link to={volumePath(v.metadata.id)}>{v.metadata.name}</Link>
                  </td>
                  <td>{v.status.lastBackup ? <StatusText kind="ok">{capital(backedUp(v))}</StatusText> : <StatusText kind="warn">Never backed up</StatusText>}</td>
                  <td>{lossText(v)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <ApiEquivalent request={{ method: "GET", path: "/v1/volumes" }} />
    </>
  );
}

type NodeOpen = "cordon" | "uncordon" | "drain" | "remove" | "revoke";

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
  const w = stateWords(n);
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
  const may = (what: string) => (access.can(what) ? undefined : access.can(what) === undefined ? "Checking your access…" : noAccess);
  const system = systemText(r);
  const channel = channelWords(n);

  return (
    <>
      <PageHeader
        crumbs={[{ label: "Nodes", to: "/nodes" }]}
        title={n.metadata.name}
        status={
          <span role="status">
            <StatusText kind={w.kind}>{w.word}</StatusText>
          </span>
        }
        meta={joined && h.kind !== "ok" ? h.detail : undefined}
        actions={
          <Actions
            more={[
              ...(joined
                ? [
                    isCordoned(n)
                      ? { label: "Allow new apps", onSelect: () => setOpen("uncordon"), reason: may(nodeActions.uncordon) }
                      : { label: "Take no new apps", onSelect: () => setOpen("cordon"), reason: may(nodeActions.cordon) },
                    { label: "Move apps off", onSelect: () => setOpen("drain"), reason: refuseDrain ?? may(nodeActions.drain) },
                  ]
                : []),
              ...(mayHaveAgent(n) && s.phase !== "Requested" ? [{ label: "Revoke credential", onSelect: () => setOpen("revoke"), reason: revokeRefusal(n) ?? may(nodeActions.revokeCredential) }] : []),
              ...(joined || failed ? [{ label: "Remove machine", danger: true, onSelect: () => setOpen("remove"), reason: refuseRemove ?? may(nodeActions.remove) }] : []),
            ]}
          />
        }
      />
      {bundled && (
        <Notice>
          <p>
            {bundled} <Link to="/nodes?tab=plans">See the plans</Link>
          </p>
        </Notice>
      )}

      {(open === "cordon" || open === "uncordon") && (
        <ActionConfirm<NodeResource>
          label={open === "cordon" ? "Take no new apps" : "Allow new apps"}
          request={{ method: "POST", path: `/v1/nodes/${id}/${open}` }}
          confirm={open === "cordon" ? "Take no new apps" : "Allow new apps"}
          busyLabel="Saving…"
          refusals
          onDone={done}
          onCancel={() => setOpen(undefined)}
        >
          <p>{open === "cordon" ? `Nothing new starts on ${n.metadata.name}. What runs there keeps running.` : `Apps can start on ${n.metadata.name} again.`}</p>
        </ActionConfirm>
      )}
      {open === "revoke" && (
        <ActionConfirm<{ revoked: boolean }>
          label={`Revoke ${n.metadata.name}'s credential?`}
          request={{ method: "POST", path: `/v1/nodes/${id}/revokeCredential` }}
          confirm="Revoke credential"
          busyLabel="Revoking…"
          onDone={(a) => {
            say(a.revoked ? "Credential revoked" : "It had no credential to revoke");
            done();
          }}
          onCancel={() => setOpen(undefined)}
        >
          <p>Serendip stops listening to its agent at once. This can't be undone.</p>
          <p>It stays in the cluster and can still be given apps. If someone got in, remove it too.</p>
          <p>To manage it again: remove it, uninstall Serendip on it by hand, then join it again.</p>
        </ActionConfirm>
      )}
      {open === "drain" && (
        <ActionConfirm<Approval>
          label="Move apps off"
          request={{ method: "POST", path: "/v1/approvals", body: { action: { verb: "drain", target: { kind: "Node", id } }, ...why } }}
          confirm="Move apps off"
          busyLabel="Requesting…"
          refusals
          onDone={toApproval}
          onCancel={() => setOpen(undefined)}
        >
          <NodeAppVolumes node={s.clusterName} verb="drain" />
          <p>
            Everything on {n.metadata.name} moves to other machines, and nothing new starts there. You see what moves next.
          </p>
          <TextField id="node-drain-reason" label="Why" hint="Optional. Kept with the approval." value={reason} maxLength={1024} onChange={(e) => setReason(e.target.value)} />
        </ActionConfirm>
      )}
      {open === "remove" && (
        <ActionConfirm<Approval>
          label={`Remove ${n.metadata.name}`}
          request={{ method: "POST", path: "/v1/approvals", body: { action: { verb: "remove", target: { kind: "Node", id }, ...(acks.length > 0 ? { acknowledgeVolumes: acks } : {}) }, ...why } }}
          confirm="Remove machine"
          busyLabel="Requesting…"
          refusals
          onDone={toApproval}
          onCancel={() => setOpen(undefined)}
        >
          <p>
            Its apps move first. Serendip refuses if that would stop the platform, or lose files you haven't accepted losing.
          </p>
          <NodeAppVolumes node={s.clusterName} verb="remove" />
          <TextField
            id="node-remove-volumes"
            label="Volumes you accept losing"
            hint="Names, separated by spaces. If you miss one, you're told which."
            mono
            value={volumes}
            onChange={(e) => setVolumes(e.target.value)}
          />
          <TextField id="node-remove-reason" label="Why" hint="Optional. Kept with the approval." value={reason} maxLength={1024} onChange={(e) => setReason(e.target.value)} />
        </ActionConfirm>
      )}

      {s.phase === "Requested" && (
        <section className="section panel rows" aria-label="Join request">
          <JoinRequests nodes={[n]} access={access} onChanged={node.refresh} />
        </section>
      )}

      <KeyValueList
        items={[
          ["Role", s.primary ? "Runs Serendip, and the cluster's control plane" : roleText(n.spec.role)],
          ["New apps", isCordoned(n) ? "None start here" : "Can start here"],
          ["Hardware", hardwareText(n)],
          ["Address", n.spec.address ? <span className="mono">{n.spec.address}</span> : "Not set"],
          ["Last heard from", s.lastHeartbeat ? formatAge(s.lastHeartbeat, now) : "Never"],
          ...(channel?.kind === "warn" ? [["Connection", <StatusText kind="warn">{channel.detail}</StatusText>] as [string, ReactNode]] : []),
        ]}
      />
      {(s.compatibility ?? []).some((f) => !f.ok) && s.phase !== "Requested" && (
        <ul className="plain-list" aria-label="Problems found when it joined">
          {s.compatibility!
            .filter((f) => !f.ok)
            .map((f) => (
              <li key={f.code}>
                <StatusText kind={f.blocking ? "error" : "warn"}>{f.message}</StatusText>
              </li>
            ))}
        </ul>
      )}
      <Expand title="Technical details">
        <KeyValueList
          items={[
            ["System", system],
            ["Host name", r?.hostname ?? "Not reported"],
            ["Addresses", (r?.addresses ?? []).length > 0 ? <span className="mono">{r!.addresses!.join(", ")}</span> : "Not reported"],
            ["Network", s.networkMbps ? `${s.networkMbps} Mb/s` : "Not reported"],
            ["Cluster name", s.clusterName ? <span className="mono">{s.clusterName}</span> : "Not in the cluster"],
            ["Cluster version", s.clusterVersion ?? "Not reported"],
            ...(s.datastore ? [["Datastore", s.datastore === "replicated" ? "Replicated (shared by control-plane members)" : "Embedded (this machine's own)"] as [string, string]] : []),
            ["Agent", s.agentVersion ?? "Not reported"],
            ...(channel?.kind === "ok" ? [["Agent channel", channel.detail] as [string, string]] : []),
          ]}
        />
        {(s.compatibility ?? []).some((f) => f.ok) && s.phase !== "Requested" && (
          <ul className="plain-list" aria-label="Checks it passed when it joined">
            {s.compatibility!
              .filter((f) => f.ok)
              .map((f) => (
                <li key={f.code}>
                  <StatusText kind="ok">Passes</StatusText> {f.message}
                </li>
              ))}
          </ul>
        )}
        <ConditionsTable conditions={s.conditions} now={now} />
      </Expand>
      <ApiEquivalent request={{ method: "GET", path: `/v1/nodes/${id}` }} />
    </>
  );
}
