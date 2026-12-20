import { useState } from "react";
import { apiFetch, apiPage, ApiError, isShown, type NetworkError } from "../api/client";
import type { Approval, ApprovalActor, ApprovalVolume, SessionInfo } from "../api/types";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { ConditionsTable, KeyValueList } from "../components/Data";
import { BlastRadius } from "../components/Delete";
import { TextField } from "../components/Field";
import { Guarded } from "../components/Guarded";
import { RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { EmptyState, LoadingState, Notice } from "../components/States";
import { findCondition, StatusText, type StatusKind } from "../components/Status";
import { usePermissions } from "../hooks/usePermissions";
import { usePoll, useNow } from "../hooks/usePoll";
import { nodeActions, roleText } from "../lib/nodes";
import { action, permissionScope } from "../lib/permissions";
import { Link } from "../lib/router";
import { formatAge } from "../lib/time";
import { backupPath, volumePath } from "../lib/volumes";
import { FormFailure } from "../components/RequestError";
import { UpdatedLine } from "./common";

// Approvals (spec 019): every destructive action's record. Policy approves
// what the requester's roles allow; the rest (today, agents' deletes) waits
// here for a person allowed to do it themselves.

const approvalPath = (id: string) => `/approvals/${encodeURIComponent(id)}`;

/** An approval's state in the status vocabulary (ui/DESIGN.md). */
export function ApprovalStatusText({ a }: { a: Approval }) {
  const verified = findCondition(a.status.conditions, "Verified");
  const [kind, word]: [StatusKind, string] =
    a.status.phase === "Pending"
      ? ["progress", "Waiting for a decision"]
      : a.status.phase === "Approved"
        ? ["progress", "Approved, running"]
        : a.status.phase === "Executed"
          ? verified?.status === "True"
            ? ["ok", "Done"]
            : verified?.status === "False"
              ? ["warn", "Done, not verified"]
              : ["progress", "Done, cleaning up"]
          : a.status.phase === "Failed"
            ? ["error", "Failed"]
            : a.status.phase === "Rejected"
              ? ["unknown", "Rejected"]
              : ["unknown", "Expired"];
  return <StatusText kind={kind}>{word}</StatusText>;
}

/** "Delete component web" ("and everything it owns" for a cascade), "Join node n2 as worker", "Apply topology plan …". */
export function actionText(a: Approval): string {
  const act = a.spec.action;
  const t = act.target;
  const name = a.status.targetName ?? t.id ?? "";
  switch (act.verb) {
    case "join":
      return `Join node ${name}${act.role ? ` as ${roleText(act.role).toLowerCase()}` : ""}`;
    case "drain":
      return `Drain node ${name}`;
    case "remove":
      return `Remove node ${name}`;
    case "apply":
      return `Apply topology plan ${name}`;
    case "restore":
      return `Restore a backup over volume ${name}`;
    default:
      return `Delete ${(t.kind ?? "").toLowerCase()} ${name}${act.cascade ? " and everything it owns" : ""}`;
  }
}

/** The action a person needs, themselves, to decide an approval (core/policy). */
export function decideAction(a: Approval): string {
  const act = a.spec.action;
  switch (act.verb) {
    case "join":
    case "drain":
    case "remove":
      return nodeActions[act.verb];
    case "apply":
      return nodeActions.planApply;
    case "restore":
      return "serendip/volumes/restore/action";
    default:
      return action(act.target.kind ?? "", "delete");
  }
}

/** What approving does, said before it's done. */
function approveWords(a: Approval): string {
  switch (a.spec.action.verb) {
    case "join":
      return `${actionText(a)}${a.spec.action.address ? ` on ${a.spec.action.address}` : ""}? Serendip installs the cluster on the machine once you approve.`;
    case "drain":
      return `${actionText(a)}? Its pods move to other machines, and it stays cordoned.`;
    case "remove":
      return `${actionText(a)}? It's checked again first; if anything changed that makes it unsafe, it fails and nothing is removed.`;
    case "apply":
      return `${actionText(a)}? Its steps run one at a time, each checked before the next.`;
    case "restore":
      return `${actionText(a)}? The backup is copied first, and only a complete copy replaces the volume's data. Anything written since the backup is lost.`;
    default:
      return `${actionText(a)}? Serendip carries it out at once if nothing changed since the request; if anything did, it fails and nothing is deleted.`;
  }
}

/** An actor as people read it: "agent:am/a1" stays; "person:" is dropped. */
const who = (actor: ApprovalActor | undefined) => (actor ? actor.actor.replace(/^person:/, "") : "");

function ApprovalRows({ items, now }: { items: Approval[]; now: Date }) {
  return (
    <div className="table-wrap">
      <table className="table">
        <thead>
          <tr>
            <th scope="col">Action</th>
            <th scope="col">Requested by</th>
            <th scope="col">Reason</th>
            <th scope="col">Status</th>
            <th scope="col">Requested</th>
          </tr>
        </thead>
        <tbody>
          {items.map((a) => (
            <tr key={a.metadata.id}>
              <td>
                <Link to={approvalPath(a.metadata.id)}>{actionText(a)}</Link>
              </td>
              <td>
                {who(a.status.requestedBy)}
                {a.status.requestedBy.sponsor && <span className="field-hint"> Sponsor: {a.status.requestedBy.sponsor}</span>}
              </td>
              <td>{a.spec.reason ?? ""}</td>
              <td>
                <ApprovalStatusText a={a} />
              </td>
              <td>
                <time dateTime={a.status.requestedAt} title={a.status.requestedAt}>
                  {formatAge(a.status.requestedAt, now)}
                </time>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function ApprovalList() {
  const now = useNow();
  const pending = usePoll((s) => apiPage<Approval>("/v1/approvals?phase=Pending", s), 10_000, "approvals-pending");
  const recent = usePoll((s) => apiPage<Approval>("/v1/approvals?limit=50", s), 15_000, "approvals-recent");
  const [older, setOlder] = useState<{ items: Approval[]; next: string | undefined }>();
  const [loadingOlder, setLoadingOlder] = useState(false);
  const [olderError, setOlderError] = useState<ApiError | NetworkError>();
  const next = older ? older.next : recent.data?.next;
  const decided = [...(recent.data?.items ?? []), ...(older?.items ?? [])].filter((a) => a.status.phase !== "Pending");

  async function showOlder() {
    if (!next) return;
    setLoadingOlder(true);
    setOlderError(undefined);
    try {
      const page = await apiPage<Approval>(`/v1/approvals?limit=50&after=${encodeURIComponent(next)}`);
      setOlder((o) => ({ items: [...(o?.items ?? []), ...page.items], next: page.next }));
    } catch (err) {
      if (isShown(err)) setOlderError(err);
    }
    setLoadingOlder(false);
  }

  return (
    <>
      <PageHeader title="Approvals" meta={<UpdatedLine at={pending.updatedAt} now={now} />} />
      <p className="state-body">Every delete, and every machine's join, drain or removal and every topology plan run, is recorded here. Your roles approve what they allow at once; requests that need a person wait below.</p>

      <section className="section" aria-labelledby="approvals-pending">
        <h2 id="approvals-pending" className="section-title">
          Waiting for a decision
        </h2>
        {pending.error ? (
          <RequestError error={pending.error} what="pending approvals" />
        ) : !pending.data ? (
          <LoadingState what="pending approvals" />
        ) : pending.data.items.length === 0 ? (
          <EmptyState title="Nothing is waiting">Requests that need a person to approve them appear here.</EmptyState>
        ) : (
          <ApprovalRows items={pending.data.items} now={now} />
        )}
      </section>

      <section className="section" aria-labelledby="approvals-recent">
        <h2 id="approvals-recent" className="section-title">
          Decided
        </h2>
        {recent.error ? (
          <RequestError error={recent.error} what="approvals" />
        ) : !recent.data ? (
          <LoadingState what="approvals" />
        ) : decided.length === 0 ? (
          <EmptyState title="No decided approvals you can see" />
        ) : (
          <ApprovalRows items={decided} now={now} />
        )}
        {olderError && <FormFailure error={olderError} />}
        {next && (
          <div className="form-actions">
            <button type="button" className="button" onClick={showOlder} disabled={loadingOlder}>
              {loadingOlder ? "Loading…" : "Show older"}
            </button>
          </div>
        )}
      </section>

      <ApiEquivalent request={{ method: "GET", path: "/v1/approvals?phase=Pending" }} />
    </>
  );
}

export function ApprovalDetail({ id }: { id: string }) {
  const now = useNow();
  const approval = usePoll((s) => apiFetch<Approval>("GET", `/v1/approvals/${encodeURIComponent(id)}`, undefined, s), 3_000, `approval-${id}`);
  const session = usePoll((s) => apiFetch<SessionInfo>("GET", "/v1/session", undefined, s), 300_000, "approval-session");
  const target = approval.data?.spec.action.target ?? {};
  const nodeVerb = approval.data !== undefined && approval.data.spec.action.verb !== "delete";
  // Node verbs are decided at the platform; a delete or a restore at its target.
  const canDelete = usePermissions(nodeVerb && approval.data?.spec.action.verb !== "restore" ? {} : permissionScope(target, approval.data?.status.ownerChain)).can(approval.data ? decideAction(approval.data) : action(target.kind ?? "", "delete"));
  const [deciding, setDeciding] = useState<"approve" | "reject">();

  if (approval.error) return <RequestError error={approval.error} what="approval" action={<Link to="/approvals">Back to approvals</Link>} />;
  if (!approval.data) return <LoadingState what="the approval" />;
  const a = approval.data;
  const st = a.status;
  const isRequester = session.data !== undefined && session.data.actor === st.requestedBy.actor;
  // Offered only to someone who may decide: not the requester, and allowed
  // the delete themselves (with a cascade, the server also checks below).
  const mayDecide = session.data === undefined || canDelete === undefined ? undefined : !isRequester && canDelete;
  const reason = isRequester ? "You asked for this, so someone else decides it." : nodeVerb ? "Deciding needs your roles to allow this yourself." : "Deciding needs your roles to allow this delete yourself.";
  const d = st.decision;

  return (
    <>
      <PageHeader
        crumbs={[{ label: "Approvals", to: "/approvals" }]}
        title={actionText(a)}
        status={
          <span role="status">
            <ApprovalStatusText a={a} />
          </span>
        }
        actions={
          st.phase === "Pending" && (
            <>
              <Guarded allowed={mayDecide} label="Approve" reason={reason}>
                <button type="button" className="button button--primary" onClick={() => setDeciding("approve")} disabled={deciding !== undefined}>
                  Approve
                </button>
              </Guarded>
              <Guarded allowed={mayDecide} label="Reject" reason={reason}>
                <button type="button" className="button" onClick={() => setDeciding("reject")} disabled={deciding !== undefined}>
                  Reject
                </button>
              </Guarded>
            </>
          )
        }
        meta={<UpdatedLine at={approval.updatedAt} now={now} />}
      />

      {deciding && st.phase === "Pending" && (
        <Decide
          approval={a}
          verb={deciding}
          onDone={() => {
            setDeciding(undefined);
            approval.refresh();
          }}
          onCancel={() => setDeciding(undefined)}
        />
      )}

      <div className="section-row">
        <section className="section" aria-labelledby="approval-request">
          <h2 id="approval-request" className="section-title">
            Request
          </h2>
          <KeyValueList
            items={[
              ["Requested by", who(st.requestedBy)],
              ...(st.requestedBy.sponsor ? [["Sponsor", st.requestedBy.sponsor] as [string, React.ReactNode]] : []),
              ["Reason", a.spec.reason || "None given"],
              [
                "Requested",
                <time dateTime={st.requestedAt} title={st.requestedAt}>
                  {formatAge(st.requestedAt, now)}
                </time>,
              ],
              ...(st.expiresAt
                ? [
                    [
                      "Expires",
                      <time dateTime={st.expiresAt} title={st.expiresAt}>
                        {st.expiresAt}
                      </time>,
                    ] as [string, React.ReactNode],
                  ]
                : []),
              [
                "Target",
                <span className="mono" translate="no">
                  {`${target.kind ?? ""} ${target.id ?? ""}`}
                </span>,
              ],
            ]}
          />
        </section>
        <section className="section" aria-labelledby="approval-decision">
          <h2 id="approval-decision" className="section-title">
            Decision
          </h2>
          {!d ? (
            <p className="state-body">Not decided yet.</p>
          ) : (
            <KeyValueList
              items={[
                ["Decided by", d.byPolicy ? "Policy: the requester's roles allow it" : who(d.by)],
                [
                  "When",
                  <time dateTime={decidedAt(a)} title={decidedAt(a)}>
                    {formatAge(decidedAt(a), now)}
                  </time>,
                ],
                ...(d.comment ? [["Comment", d.comment] as [string, React.ReactNode]] : []),
                ...(d.evidence ? [["Evidence", <span className="mono">{d.evidence}</span>] as [string, React.ReactNode]] : []),
              ]}
            />
          )}
        </section>
      </div>

      {nodeVerb ? (
        <section className="section" aria-labelledby="approval-preview">
          <h2 id="approval-preview" className="section-title">
            What it does
          </h2>
          <PreviewView a={a} />
        </section>
      ) : (
        <section className="section" aria-labelledby="approval-radius">
          <h2 id="approval-radius" className="section-title">
            {st.phase === "Executed" ? "What it removed" : "What it removes"}
          </h2>
          {(st.blastRadius?.length ?? 0) === 0 ? <p className="state-body">Nothing recorded.</p> : <BlastRadius refs={st.blastRadius ?? []} caption="Resources this approval removes" />}
        </section>
      )}

      <section className="section" aria-labelledby="approval-conditions">
        <h2 id="approval-conditions" className="section-title">
          Conditions
        </h2>
        <ConditionsTable conditions={st.conditions} now={now} />
      </section>

      <ApiEquivalent request={{ method: "GET", path: `/v1/approvals/${id}` }} />
    </>
  );
}

/** PreviewView: a node verb's or plan apply's effect as of the request (spec 031): never a guess for what couldn't be read. */
function PreviewView({ a }: { a: Approval }) {
  const p = a.status.preview;
  const act = a.spec.action;
  const target = act.target;
  if (act.verb === "restore") return <RestorePreview a={a} />;
  const link = target.kind === "TopologyPlan" ? `/nodes/plans/${encodeURIComponent(target.id ?? "")}` : `/nodes/${encodeURIComponent(target.id ?? "")}`;
  const items: Array<[string, React.ReactNode]> = [[target.kind === "TopologyPlan" ? "Plan" : "Node", <Link to={link}>{st(a)}</Link>]];
  if (act.role) items.push(["Role", roleText(act.role)]);
  if (act.address) items.push(["Address", <span className="mono">{act.address}</span>]);
  if (p?.consequence) items.push(["Control plane", p.consequence]);
  if (p?.controlPlaneMembers !== undefined) items.push(["Control-plane members after", `${p.controlPlaneMembers}${p.faultTolerance !== undefined ? `, surviving the loss of ${p.faultTolerance}` : ""}`]);
  if (p?.steps) items.push(["Steps", String(p.steps)]);
  if (act.verb === "drain" || act.verb === "remove") items.push(["Pods it moves", p?.unknown?.includes("pods") ? "Couldn't be read" : (p?.pods?.length ?? 0) === 0 ? "None" : p!.pods!.join(", ")]);
  if ((p?.appVolumes?.length ?? 0) > 0) {
    items.push([
      act.verb === "remove" ? "Apps' data on this node only" : "Apps it can't move: their data is on this node only",
      <ul className="plain-list">
        {p!.appVolumes!.map((v) => (
          <li key={v.volume}>
            <AppVolume v={v} />
          </li>
        ))}
      </ul>,
    ]);
  }
  if (act.verb === "remove") {
    items.push(["Volumes whose data is lost", (p?.volumes?.length ?? 0) === 0 ? "None" : p!.volumes!.join(", ")]);
    if ((act.acknowledgeVolumes?.length ?? 0) > 0) items.push(["Acknowledged by the requester", act.acknowledgeVolumes!.join(", ")]);
  }
  const unknown = (p?.unknown ?? []).filter((u) => u !== "pods");
  if (unknown.length > 0) items.push(["Couldn't be read", unknown.join(", ")]);
  return <KeyValueList items={items} />;
}

/** AppVolume says whose data a node's volume holds, and when it was last backed up. */
function AppVolume({ v }: { v: ApprovalVolume }) {
  const cluster = (
    <span className="mono" translate="no">
      {v.volume}
    </span>
  );
  if (!v.id) return <>An app's volume you may not read ({cluster})</>;
  return (
    <>
      <Link to={volumePath(v.id)}>{v.name ?? v.id}</Link> of {v.component?.name ?? v.component?.id ?? "a component"} in {v.environment?.name ?? v.environment?.id ?? "an environment"},{" "}
      {v.lastBackup ? (
        <>
          last backed up <time dateTime={v.lastBackup}>{new Date(v.lastBackup).toLocaleString()}</time>
        </>
      ) : (
        "never backed up"
      )}{" "}
      ({cluster})
    </>
  );
}

/** RestorePreview: the backup a restore uses, and what's lost with the data it replaces (spec 032). */
function RestorePreview({ a }: { a: Approval }) {
  const r = a.status.preview?.restore;
  const items: Array<[string, React.ReactNode]> = [
    ["Volume", <Link to={volumePath(a.spec.action.target.id ?? "")}>{st(a)}</Link>],
    ["Backup", <Link to={backupPath(a.spec.action.recoveryPoint ?? "")}>{r?.recoveryPoint.name ?? a.spec.action.recoveryPoint ?? ""}</Link>],
  ];
  if (r?.takenAt) items.push(["Taken", `${new Date(r.takenAt).toLocaleString()}. Anything written since is lost`]);
  if (r?.consistent === false) items.push(["Consistency", "The app ran during the backup, so it may hold files caught half-written"]);
  if (r?.otherVolume) items.push(["From", "Another volume"]);
  if (r) {
    items.push(["App", r.restartsApp ? "Restarts with the backup's files" : "None uses the volume now"]);
    items.push(["Data being replaced", r.lastBackup ? `Last backed up ${new Date(r.lastBackup).toLocaleString()}` : "Never backed up"]);
  }
  return <KeyValueList items={items} />;
}

const st = (a: Approval) => a.status.targetName ?? a.spec.action.target.id ?? "";

/** Decide confirms an approve or reject, with an optional comment, and shows the request. */
function Decide({ approval, verb, onDone, onCancel }: { approval: Approval; verb: "approve" | "reject"; onDone: () => void; onCancel: () => void }) {
  const [comment, setComment] = useState("");
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const path = `/v1/approvals/${encodeURIComponent(approval.metadata.id)}/${verb}`;
  const body = comment.trim() ? { comment: comment.trim() } : undefined;

  async function submit() {
    setBusy(true);
    setFailure(undefined);
    try {
      await apiFetch<Approval>("POST", path, body);
      onDone();
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }

  return (
    <div className="panel" role="group" aria-label={verb === "approve" ? "Confirm approving" : "Confirm rejecting"}>
      <p>
        {verb === "approve"
          ? approveWords(approval)
          : approval.spec.action.verb === "join"
            ? "Reject this request? Nothing is installed on the machine, and its agent's credential is refused from now on."
            : `Reject this request? Nothing ${approval.spec.action.verb === "delete" ? "is deleted" : "changes"}, and it can't be approved later.`}
      </p>
      <TextField id="decision-comment" label="Comment" hint="Optional. Recorded with your decision." value={comment} onChange={(e) => setComment(e.target.value)} maxLength={1024} />
      {failure &&
        (failure instanceof ApiError && failure.status === 409 ? (
          <Notice tone="danger">
            <p>{failure.detail ?? failure.title}</p>
          </Notice>
        ) : (
          <FormFailure error={failure} />
        ))}
      <div className="form-actions">
        <button type="button" className="button button--primary" onClick={submit} disabled={busy}>
          {busy ? (verb === "approve" ? "Approving…" : "Rejecting…") : verb === "approve" ? "Approve" : "Reject"}
        </button>
        <button type="button" className="button" onClick={onCancel} disabled={busy}>
          Cancel
        </button>
      </div>
      <ApiEquivalent request={body ? { method: "POST", path, body } : { method: "POST", path }} />
    </div>
  );
}

/**
 * decidedAt is when a's decision was made. A policy's decision is made
 * with the request, and approvals recorded before spec 023 T013 stored
 * it with no time (year 1), so the request's time stands in.
 */
export function decidedAt(a: Approval): string {
  const at = a.status.decision?.at;
  if (!at || new Date(at).getUTCFullYear() < 2000) return a.status.requestedAt;
  return at;
}
