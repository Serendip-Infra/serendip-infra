import { useState, type ReactNode } from "react";
import { apiFetch, apiPage, ApiError, isShown, type NetworkError } from "../api/client";
import type { Approval, ApprovalActor, ApprovalRef, ApprovalVolume } from "../api/types";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { ConditionsTable, KeyValueList } from "../components/Data";
import { countOf, RemovedSummary, resourcePath, useRemoved } from "../components/Delete";
import { TextField } from "../components/Field";
import { Guarded } from "../components/Guarded";
import { FormFailure, RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { ItemTable, openItem, SidePanel, WithPanel } from "../components/SidePanel";
import { Expand, Initials, say } from "../components/Small";
import { EmptyState, LoadingState, Notice } from "../components/States";
import { findCondition, StatusText, type StatusKind } from "../components/Status";
import { usePermissions } from "../hooks/usePermissions";
import { usePoll, useNow } from "../hooks/usePoll";
import { useSession } from "../hooks/useSession";
import { who } from "../lib/incidents";
import { nodeActions, roleText } from "../lib/nodes";
import { action, permissionScope } from "../lib/permissions";
import { Link, useLocation } from "../lib/router";
import { formatAge } from "../lib/time";
import { backupPath, volumePath } from "../lib/volumes";

// Approvals (spec 019): every destructive action's record. Policy approves
// what the requester's roles allow; the rest (today, agents' deletes) waits
// here for a person allowed to do it themselves. A request looks the same
// beside the list and on its own page (spec 035 T012).

const approvalPath = (id: string) => `/approvals/${encodeURIComponent(id)}`;

/** An approval's state in the status vocabulary (ui/DESIGN.md). */
export function ApprovalStatusText({ a }: { a: Approval }) {
  const verified = findCondition(a.status.conditions, "Verified");
  const [kind, word]: [StatusKind, string] =
    a.status.phase === "Pending"
      ? ["progress", "Waiting"]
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

/** "Delete app web", "Join node n2 as worker", "Apply topology plan …". */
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
      return `Delete ${t.kind === "Component" ? "app" : countOf(t.kind ?? "", 1).slice(2)} ${name}`;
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

/** What approving does, said before it's done. The server checks again as it carries it out. */
function approveWords(a: Approval): string {
  switch (a.spec.action.verb) {
    case "join":
      return `The machine${a.spec.action.address ? ` at ${a.spec.action.address}` : ""} is set up and joins at once.`;
    case "drain":
      return "Its apps move to other machines, and it takes no new ones.";
    case "remove":
      return "It's checked again first, and stays if removing it has become unsafe.";
    case "apply":
      return "Its steps run one at a time, each checked before the next.";
    case "restore":
      return "The backup replaces the volume's data. Anything written since is lost.";
    default:
      return "It's deleted at once, and can't be undone.";
  }
}

function rejectWords(a: Approval): string {
  if (a.spec.action.verb === "join") return "Nothing is installed, and the machine needs a new invitation to ask again.";
  return a.spec.action.verb === "delete" ? "Nothing is deleted. To go ahead later, it has to be asked for again." : "Nothing changes. To go ahead later, it has to be asked for again.";
}

const isAgent = (actor: ApprovalActor) => actor.actor.startsWith("agent:");

/** "am/helper, an AI agent, for pat". */
function askedBy(actor: ApprovalActor, me: string | undefined): string {
  if (actor.actor === me) return "You";
  return [who(actor.actor), isAgent(actor) && "an AI agent", actor.sponsor && `for ${actor.sponsor}`].filter(Boolean).join(", ");
}

/** A time to come or gone by, in words, with the exact one on hover. */
function Time({ at, now }: { at: string; now: Date }) {
  return (
    <time dateTime={at} title={new Date(at).toLocaleString()}>
      {formatAge(at, now)}
    </time>
  );
}

const expired = (a: Approval, now: Date) => a.status.phase === "Expired" || (a.status.phase === "Pending" && a.status.expiresAt !== undefined && Date.parse(a.status.expiresAt) <= now.getTime());

export function ApprovalList() {
  const now = useNow();
  const item = useLocation().query.get("item") ?? undefined;
  const actor = useSession().data?.actor;
  const pending = usePoll((s) => apiPage<Approval>("/v1/approvals?phase=Pending", s), 10_000, "approvals-pending");
  const recent = usePoll((s) => apiPage<Approval>("/v1/approvals?limit=50", s), 15_000, "approvals-recent");
  const [older, setOlder] = useState<{ items: Approval[]; next: string | undefined }>();
  const [loadingOlder, setLoadingOlder] = useState(false);
  const [olderError, setOlderError] = useState<ApiError | NetworkError>();
  const next = older ? older.next : recent.data?.next;
  const waiting = pending.data?.items ?? [];
  const decided = [...(recent.data?.items ?? []), ...(older?.items ?? [])].filter((a) => a.status.phase !== "Pending");
  const listed = [...waiting, ...decided];
  const at = listed.findIndex((a) => a.metadata.id === item);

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

  const table = (caption: string, items: Approval[]) => (
    <ItemTable
      caption={caption}
      headings={["Request", "State", "Asked"]}
      current={item}
      rows={items.map((a) => ({
        id: a.metadata.id,
        title: actionText(a),
        detail: `By ${askedBy(a.status.requestedBy, actor).replace(/^You$/, "you")}`,
        cells: [<ApprovalStatusText a={a} />, <Time at={a.status.requestedAt} now={now} />],
      }))}
    />
  );

  return (
    <>
      <PageHeader title="Approvals" />
      <WithPanel
        panel={
          item && (
            <SidePanel label="Request" at={at} total={listed.length} onMove={(to) => openItem(listed[to]!.metadata.id)} onClose={() => openItem(undefined)} fullPage={approvalPath(item)}>
              <ApprovalLook key={item} id={item} listed={listed[at]} onChanged={() => (pending.refresh(), recent.refresh())} />
            </SidePanel>
          )
        }
      >
        <section className="section" aria-labelledby="approvals-pending">
          <h2 id="approvals-pending" className="section-title">
            Waiting
          </h2>
          {pending.error ? (
            <RequestError error={pending.error} what="waiting requests" />
          ) : !pending.data ? (
            <LoadingState what="waiting requests" />
          ) : waiting.length === 0 ? (
            <EmptyState title="Nothing is waiting">Requests that need someone's yes show up here.</EmptyState>
          ) : (
            table("Waiting", waiting)
          )}
        </section>

        <section className="section" aria-labelledby="approvals-recent">
          <h2 id="approvals-recent" className="section-title">
            Decided
          </h2>
          <p className="field-hint">Every delete is here, also those that someone's own roles allowed at once.</p>
          {recent.error ? <RequestError error={recent.error} what="approvals" /> : !recent.data ? <LoadingState what="approvals" /> : decided.length === 0 ? <EmptyState title="None yet" /> : table("Decided", decided)}
          {olderError && <FormFailure error={olderError} />}
          {next && (
            <div className="form-actions">
              <button type="button" className="button" onClick={showOlder} disabled={loadingOlder}>
                {loadingOlder ? "Loading…" : "Show older"}
              </button>
            </div>
          )}
        </section>
      </WithPanel>

      <ApiEquivalent request={{ method: "GET", path: "/v1/approvals?phase=Pending" }} />
    </>
  );
}

/** ApprovalLook is one request beside the list, with everything needed to decide it. */
function ApprovalLook({ id, listed, onChanged }: { id: string; listed: Approval | undefined; onChanged: () => void }) {
  const approval = useApproval(id);
  const a = approval.data ?? listed;
  if (approval.error && !approval.data) return <RequestError error={approval.error} what="request" />;
  if (!a) return <LoadingState what="the request" />;
  return (
    <>
      <h2 className="section-title">{actionText(a)}</h2>
      <p role="status">
        <ApprovalStatusText a={a} />
      </p>
      <ApprovalBody a={a} onChanged={() => (approval.refresh(), onChanged())} />
    </>
  );
}

const useApproval = (id: string) => usePoll((s) => apiFetch<Approval>("GET", `/v1/approvals/${encodeURIComponent(id)}`, undefined, s), 3_000, `approval-${id}`);

export function ApprovalDetail({ id }: { id: string }) {
  const approval = useApproval(id);
  if (approval.error) return <RequestError error={approval.error} what="approval" action={<Link to="/approvals">All approvals</Link>} />;
  if (!approval.data) return <LoadingState what="the approval" />;
  const a = approval.data;
  return (
    <>
      <PageHeader
        title={actionText(a)}
        status={
          <span role="status">
            <ApprovalStatusText a={a} />
          </span>
        }
        meta={<Link to="/approvals">All approvals</Link>}
      />
      <ApprovalBody a={a} onChanged={approval.refresh} />
      <ApiEquivalent request={{ method: "GET", path: `/v1/approvals/${id}` }} />
    </>
  );
}

/** Where the target is, outermost first, by the names the reader may see. */
function usePlaceOf(a: Approval): string {
  const chain = (a.status.ownerChain ?? []).filter((o) => o.id && (o.kind === "Project" || o.kind === "Environment" || o.kind === "Application" || o.kind === "Component"));
  const names = usePoll(
    (s) =>
      Promise.all(
        chain.map((o) =>
          apiFetch<{ metadata: { name: string } }>("GET", resourcePath(o.kind as "Project", o.id!), undefined, s)
            .then((r) => r.metadata.name)
            .catch(() => ""),
        ),
      ),
    300_000,
    `approval-place-${chain.map((o) => o.id).join("-")}`,
  );
  return (names.data ?? []).filter(Boolean).reverse().join(" / ");
}

/**
 * What a waiting delete would remove now that its request didn't name. The
 * server deletes nothing when they differ, so approving it could only fail.
 */
function useGrown(a: Approval): ApprovalRef[] {
  const { target, verb } = a.spec.action;
  const known = useRemoved({ kind: target.kind ?? "", id: target.id ?? "" }, verb === "delete" && a.status.phase === "Pending").refs ?? [];
  const reviewed = new Set((a.status.blastRadius ?? []).map((r) => `${r.kind}/${r.id}`));
  return known.slice(1).filter((r) => !reviewed.has(`${r.kind}/${r.id}`));
}

function ApprovalBody({ a, onChanged }: { a: Approval; onChanged: () => void }) {
  const now = useNow();
  const actor = useSession().data?.actor;
  const act = a.spec.action;
  const target = act.target;
  const st = a.status;
  // Node verbs are decided at the platform; a delete or a restore at its target.
  const atTarget = act.verb === "delete" || act.verb === "restore";
  const allowed = usePermissions(atTarget ? permissionScope(target, st.ownerChain) : {}).can(decideAction(a));
  const place = usePlaceOf(a);
  const grown = useGrown(a);
  const [deciding, setDeciding] = useState<"approve" | "reject">();
  const [conflict, setConflict] = useState<string>();
  const late = expired(a, now);
  const waiting = st.phase === "Pending" && !late;
  const mine = actor === st.requestedBy.actor;
  // Offered only to someone who may decide: not the requester, and allowed
  // it themselves (with a cascade, the server also checks below).
  const mayDecide = actor === undefined || allowed === undefined ? undefined : !mine && allowed;
  const reason = mine ? "You asked for this, so someone else decides it." : "Only someone whose own roles allow this can decide it.";
  const executed = findCondition(st.conditions, "Executed");
  const unfinished = ["CleanedUp", "Verified"].map((t) => findCondition(st.conditions, t)).find((c) => c?.status === "False");
  const others = (st.blastRadius ?? []).filter((r) => r.kind !== target.kind || r.id !== target.id);
  const d = st.decision;
  const done = () => (setDeciding(undefined), onChanged());

  return (
    <>
      {conflict && <Notice>{st.phase === "Pending" ? conflict : "Someone else decided first."}</Notice>}
      {st.phase === "Failed" && (
        <Notice tone="danger">
          <p className="text-block">{executed?.message ? sentence(executed.message) : "It wasn't carried out."}</p>
        </Notice>
      )}
      {st.phase === "Executed" && unfinished?.message && (
        <Notice>
          <p>It's deleted, but not everything it left behind is cleaned up yet: {unfinished.message}. Serendip keeps trying.</p>
        </Notice>
      )}
      {late && <p>Nobody decided in time, so nothing was done. It can be asked for again.</p>}
      {waiting && grown.length > 0 && (
        <Notice>
          <p>It holds more now than when it was asked for, so approving would delete nothing. Reject it instead.</p>
          <RemovedSummary refs={grown} caption="New since it was asked for" />
        </Notice>
      )}
      {waiting && !deciding && (
        <div className="form-actions">
          <Guarded allowed={mayDecide} label="Approve" reason={reason}>
            <button type="button" className="button button--primary" onClick={() => setDeciding("approve")} disabled={grown.length > 0}>
              Approve
            </button>
            <button type="button" className="button" onClick={() => setDeciding("reject")}>
              Reject
            </button>
          </Guarded>
        </div>
      )}
      {deciding && waiting && (
        <Decide
          approval={a}
          verb={deciding}
          onDone={() => {
            say(deciding === "approve" ? "Approved" : "Rejected");
            done();
          }}
          onConflict={(why) => {
            setConflict(why);
            done();
          }}
          onCancel={() => setDeciding(undefined)}
        />
      )}

      <KeyValueList
        items={[
          [
            "Asked by",
            <span className="actor">
              <Initials name={who(st.requestedBy.actor)} kind={isAgent(st.requestedBy) ? "agent" : who(st.requestedBy.actor) === "Serendip" ? "serendip" : "person"} />
              {askedBy(st.requestedBy, actor)}
            </span>,
          ],
          ...(a.spec.reason ? [["Why", a.spec.reason] as [string, ReactNode]] : []),
          ...(place ? [["Where", place] as [string, ReactNode]] : []),
          ["Asked", <Time at={st.requestedAt} now={now} />],
          ...(waiting && st.expiresAt ? [["Runs out", <Time at={st.expiresAt} now={now} />] as [string, ReactNode]] : []),
          ...(d
            ? [
                [
                  "Decided",
                  <>
                    {d.byPolicy ? "At once: their own roles allow it" : `${st.phase === "Rejected" ? "Rejected" : "Approved"} by ${d.by?.actor === actor ? "you" : who(d.by?.actor)}`}
                    {!d.byPolicy && (
                      <>
                        , <Time at={decidedAt(a)} now={now} />
                      </>
                    )}
                    {d.comment && <span className="cell-detail">{d.comment}</span>}
                  </>,
                ] as [string, ReactNode],
              ]
            : []),
        ]}
      />

      {act.verb !== "delete" ? (
        <section className="section" aria-labelledby="approval-preview">
          <h3 id="approval-preview" className="subsection-title">
            What it does
          </h3>
          <PreviewView a={a} />
        </section>
      ) : others.length > 0 ? (
        <section className="section" aria-labelledby="approval-radius">
          <h3 id="approval-radius" className="subsection-title">
            {st.phase === "Executed" ? "What went with it" : "What goes with it"}
          </h3>
          <RemovedSummary refs={others} caption="What goes with it" />
        </section>
      ) : (
        <p>{st.phase === "Executed" ? "Nothing else went with it." : "Nothing else goes with it."}</p>
      )}

      <Expand title="Technical details">
        <KeyValueList
          items={[
            ["Target", <span className="mono" translate="no">{`${target.kind ?? ""} ${target.id ?? ""}`}</span>],
            ...(d?.evidence ? [["Allowed by", <span className="mono">{d.evidence}</span>] as [string, ReactNode]] : []),
          ]}
        />
        <ConditionsTable conditions={st.conditions} now={now} />
      </Expand>
    </>
  );
}

/** A server's message as a sentence: it starts small and has no full stop. */
const sentence = (s: string) => s.charAt(0).toUpperCase() + s.slice(1) + (/[.!?]$/.test(s) ? "" : ".");

/** PreviewView: a node verb's or plan apply's effect as of the request (spec 031): never a guess for what couldn't be read. */
function PreviewView({ a }: { a: Approval }) {
  const p = a.status.preview;
  const act = a.spec.action;
  const target = act.target;
  if (act.verb === "restore") return <RestorePreview a={a} />;
  const link = target.kind === "TopologyPlan" ? `/nodes/plans/${encodeURIComponent(target.id ?? "")}` : `/nodes/${encodeURIComponent(target.id ?? "")}`;
  const items: Array<[string, ReactNode]> = [[target.kind === "TopologyPlan" ? "Plan" : "Node", <Link to={link}>{st(a)}</Link>]];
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
  const items: Array<[string, ReactNode]> = [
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
function Decide({ approval, verb, onDone, onConflict, onCancel }: { approval: Approval; verb: "approve" | "reject"; onDone: () => void; /** It was decided meanwhile, or ran out. */ onConflict: (why: string) => void; onCancel: () => void }) {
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
      if (err instanceof ApiError && err.status === 409) return onConflict(sentence(err.detail ?? err.title));
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }

  return (
    <div className="panel" role="group" aria-label={verb === "approve" ? "Confirm approving" : "Confirm rejecting"}>
      <p>{verb === "approve" ? approveWords(approval) : rejectWords(approval)}</p>
      <TextField id="decision-comment" label="Comment" hint="Optional." value={comment} onChange={(e) => setComment(e.target.value)} maxLength={1024} />
      {failure && <FormFailure error={failure} />}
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
