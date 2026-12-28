import { useState, type FormEvent, type ReactNode } from "react";
import { ApiError, apiFetch, apiList, type NetworkError } from "../api/client";
import type {
  Alert,
  ChannelListItem,
  Classification,
  Incident,
  IncidentComment,
  IncidentSeverity,
  IncidentSpec,
  IncidentStatusRequest,
  IncidentTimeline,
  Postmortem,
  PostmortemAction,
  Scope,
  TimelineEntry,
} from "../api/types";
import { ActionConfirm } from "../components/ActionConfirm";
import { ApiEquivalent, type ApiRequest } from "../components/ApiEquivalent";
import { KeyValueList } from "../components/Data";
import { DeleteConfirm } from "../components/Delete";
import { SelectField, TextAreaField, TextField } from "../components/Field";
import { Guarded } from "../components/Guarded";
import { RequestError } from "../components/RequestError";
import { Actions } from "../components/Menu";
import { PageHeader } from "../components/Shell";
import { Expand } from "../components/Small";
import { LoadingState, Notice } from "../components/States";
import { StatusText } from "../components/Status";
import { usePermissions, type Access } from "../hooks/usePermissions";
import { useNow, usePoll } from "../hooks/usePoll";
import { useSession } from "../hooks/useSession";
import { deliveryWords, severityWord } from "../lib/alerts";
import {
  classificationHint,
  classifications,
  classificationWord,
  closeRequest,
  closesWithoutResolving,
  firingAlerts,
  incidentActions,
  incidentName,
  incidentSeverities,
  incidentSeverityWord,
  incidentStateWord,
  isOpen,
  maxCommentLength,
  maxPostmortemActions,
  maxPostmortemText,
  needsPostmortem,
  nextSteps,
  relationWord,
  resolveRequest,
  timelineText,
  who,
} from "../lib/incidents";
import { projectPath } from "../lib/addresses";
import { ownerOf } from "../lib/pipeline";
import { Link, navigate } from "../lib/router";
import { formatAge } from "../lib/time";
import { alertPath, Notifications } from "./alerts/Alert";
import { compPath, inEnv } from "./app/data";
import { Failure, useWrite } from "./common";
import { IncidentSeverityText, IncidentStateText, ProjectName, ResourceLink, usePlaces, When, type Places } from "./incidents/shared";
import { IncidentChat } from "./IncidentChat";
import { InvestigationPanel, useInvestigations } from "./Investigations";
import { latestDraft, withDraft } from "../lib/investigations";
import { investigationActions } from "../lib/permissions";
import type { Investigation } from "../api/types";
import { scrollable } from "../lib/scrollable";

// Spec 028's console (plan decision 12): an Incident's page, with its next
// step, its Alerts, the investigation, the timeline, comments and the
// postmortem. Lists are in incidents/. Every rule is the server's
// (core/resource.ValidateIncidentTransition); this only offers what it would
// allow and shows its answer when it refuses. Comments and the postmortem
// are people's text: rendered as text, never as HTML.

const enc = encodeURIComponent;

type Open = "resolve" | "close" | "reopen" | "edit" | "delete" | undefined;

export function IncidentDetail({ id }: { id: string }) {
  const now = useNow();
  const inc = usePoll((s) => apiFetch<Incident>("GET", `/v1/incidents/${enc(id)}`, undefined, s), 10_000, `incident-${id}`);
  if (inc.error) return <RequestError error={inc.error} what="incident" action={<Link to="/incidents">All incidents</Link>} />;
  if (!inc.data) return <LoadingState what="the incident" />;
  return <IncidentView i={inc.data} refresh={inc.refresh} now={now} />;
}

function IncidentView({ i, refresh, now }: { i: Incident; refresh: () => void; now: Date }) {
  const id = i.metadata.id;
  const access = usePermissions({ kind: "Incident", id });
  const actor = useSession().data?.actor;
  const places = usePlaces();
  const timeline = usePoll((s) => apiFetch<IncidentTimeline>("GET", `/v1/incidents/${enc(id)}/timeline`, undefined, s), 30_000, `incident-timeline-${id}`);
  const comments = usePoll((s) => apiList<IncidentComment>(`/v1/incidents/${enc(id)}/comments`, s), 15_000, `incident-comments-${id}`);
  const invs = useInvestigations(id);
  const [open, setOpen] = useState<Open>();
  const take = useWrite();
  const canWrite = access.can(incidentActions.write);
  const steps = nextSteps(i, actor);
  const all = () => (refresh(), timeline.refresh(), comments.refresh());
  const done = () => (setOpen(undefined), all());
  const noWrite = "Your roles here don't allow working this incident.";
  const project = ownerOf(i.metadata, "Project");
  // Until the roles are known an action isn't refused, nor offered.
  const why = (allowed: boolean | undefined, reason: string) => (allowed ? undefined : allowed === undefined ? "Checking your access…" : reason);
  const working = isOpen(i.spec.status);

  /** One of the actions in view: the next step stands out. */
  const step = (label: string, onClick: () => void, main: boolean, busy = false) => (
    <Guarded allowed={canWrite} label={label} reason={noWrite}>
      <button type="button" className={main ? "button button--primary" : "button"} disabled={busy} onClick={onClick}>
        {label}
      </button>
    </Guarded>
  );
  const first = steps[0];

  return (
    <>
      <PageHeader
        title={`${incidentName(i)}: ${i.spec.title}`}
        status={
          <span role="status" className="states">
            <IncidentStateText state={i.spec.status} /> <IncidentSeverityText severity={i.spec.severity} />
          </span>
        }
        actions={
          <Actions
            main={
              first === "take"
                ? step("Take it", () => void take.run("POST", `/v1/incidents/${enc(id)}/status`, { take: true }, all), true, take.busy)
                : first === "resolve"
                  ? step("Resolve", () => setOpen("resolve"), true, open === "resolve")
                  : first === "close"
                    ? step("Close", () => setOpen("close"), true, open === "close")
                    : first === "reopen" && step("Reopen", () => setOpen("reopen"), false, open === "reopen")
            }
            others={first === "take" && step("Resolve", () => setOpen("resolve"), false, open === "resolve")}
            more={[
              ...(working ? [{ label: "Close without resolving", onSelect: () => setOpen("close"), reason: why(canWrite, noWrite) }] : []),
              ...(i.spec.status !== "closed" ? [{ label: "Edit", onSelect: () => setOpen("edit"), reason: why(canWrite, noWrite) }] : []),
              { label: "Delete incident", danger: true, onSelect: () => setOpen("delete"), reason: why(access.can(incidentActions.delete), "Your roles here don't allow deleting incidents.") },
            ]}
          />
        }
        meta={
          <>
            {i.spec.owner ? `${i.spec.owner === actor ? "You're" : `${who(i.spec.owner)} is`} on it` : "Nobody is on it yet"}. Opened <When at={i.status.openedAt} now={now} />. <Link to={project ? projectPath(project, "incidents") : "/incidents"}>All incidents</Link>
          </>
        }
      />
      {take.failure && <Failure error={take.failure} what="You didn't take it." />}
      {open === "resolve" && <ResolveForm i={i} firing={firingAlerts(i).length} onDone={done} onCancel={() => setOpen(undefined)} />}
      {open === "close" && <CloseForm i={i} onDone={done} onCancel={() => setOpen(undefined)} />}
      {open === "reopen" && <StatusForm i={i} label="Reopen" body={{ status: "active" }} note="It goes back to active, and can take alerts again." onDone={done} onCancel={() => setOpen(undefined)} />}
      {open === "edit" && <EditForm i={i} onDone={done} onCancel={() => setOpen(undefined)} />}
      {open === "delete" && (
        <DeleteConfirm
          target={{ kind: "Incident", id, name: incidentName(i) }}
          cascade
          noun="incident"
          note="Its comments go with it. Its alerts stay."
          onDeleted={(approval) => navigate(approval ? `/approvals/${enc(approval)}` : "/incidents")}
          onCancel={() => setOpen(undefined)}
        />
      )}
      {i.spec.description && <p className="text-block">{i.spec.description}</p>}
      {i.spec.resolution?.summary && (
        <p className="text-block">
          <strong>What stopped it:</strong> {i.spec.resolution.summary}
        </p>
      )}

      <IncidentAlerts i={i} access={access} places={places.data} now={now} onChanged={all} />
      <InvestigationPanel i={i} invs={invs} access={access} target={(s) => <ResourceLink scope={s} places={places.data} />} now={now} onChanged={all} />
      <IncidentChat i={i} access={access} target={(s) => <ResourceLink scope={s} places={places.data} />} now={now} />
      {(!working || i.spec.postmortem) && <PostmortemSection i={i} canWrite={canWrite} canDraft={access.can(investigationActions.write)} invs={invs.data} onSaved={() => (all(), invs.refresh())} />}
      <Timeline timeline={timeline} places={places.data} now={now} />
      <Comments incidentId={id} comments={comments} access={access} actor={actor} now={now} onChanged={all} />
      <section className="section" aria-label="More about it">
        <Affected i={i} related={timeline.data?.related} places={places.data} />
        <Deliveries i={i} now={now} />
        <Expand title="Details">
          <KeyValueList items={facts(i, now)} />
        </Expand>
      </section>
      <ApiEquivalent request={{ method: "GET", path: `/v1/incidents/${id}` }} />
    </>
  );
}

/** Who opened it: an alert rule ("rule:<id>") or a principal. */
const openedBy = (s: string) => (s.startsWith("rule:") ? "an alert rule, from its Alert" : who(s));

function facts(i: Incident, now: Date): Array<[string, ReactNode]> {
  const at = (t: string) => `${new Date(t).toLocaleString()} (${formatAge(t, now)})`;
  const out: Array<[string, ReactNode]> = [
    ["Severity", <>{incidentSeverityWord[i.spec.severity]}{i.status.severityPinned ? " (set by a person)" : " (from its alerts)"}</>],
    ["Status", incidentStateWord[i.spec.status]],
    ["Owner", i.spec.owner ? who(i.spec.owner) : "Nobody yet"],
    ["Opened", `${at(i.status.openedAt)}${i.status.openedBy ? `, by ${openedBy(i.status.openedBy)}` : ""}`],
  ];
  if (i.status.resolvedAt) out.push(["Resolved", at(i.status.resolvedAt)]);
  if (i.spec.resolution?.summary) out.push(["Resolution", <span className="text-block">{i.spec.resolution.summary}</span>]);
  if (i.spec.resolution?.overrideReason) out.push(["Resolved while firing, because", <span className="text-block">{i.spec.resolution.overrideReason}</span>]);
  if (i.status.closedAt) out.push(["Closed", at(i.status.closedAt)]);
  if (i.spec.classification) out.push(["Classification", `${classificationWord[i.spec.classification]}${i.spec.classificationComment ? `: ${i.spec.classificationComment}` : ""}`]);
  const project = ownerOf(i.metadata, "Project");
  out.push(project ? ["Project", <ProjectName id={project} />] : ["Where", "The platform"]);
  return out;
}

// ---- Status forms ----

function StatusForm({ i, label, body, note, children, invalid, onDone, onCancel }: {
  i: Incident;
  label: string;
  body: IncidentStatusRequest;
  note?: ReactNode;
  children?: ReactNode;
  /** Set when the form's own fields need attention: nothing is sent. */
  invalid?: () => boolean;
  onDone: () => void;
  onCancel: () => void;
}) {
  const w = useWrite();
  const path = `/v1/incidents/${i.metadata.id}/status`;
  function submit(e: FormEvent) {
    e.preventDefault();
    if (invalid?.()) return;
    void w.run("POST", `/v1/incidents/${enc(i.metadata.id)}/status`, body, onDone);
  }
  return (
    <form className="panel form" onSubmit={submit} noValidate aria-label={`${label} ${incidentName(i)}`}>
      {note && <p>{note}</p>}
      {children}
      {w.failure && <Failure error={w.failure} what={`It wasn't ${label === "Reopen" ? "reopened" : label === "Close" ? "closed" : "resolved"}.`} />}
      <div className="form-actions">
        <button type="submit" className="button button--primary" disabled={w.busy}>
          {w.busy ? "Saving…" : label}
        </button>
        <button type="button" className="button" onClick={onCancel} disabled={w.busy}>
          Cancel
        </button>
      </div>
      <ApiEquivalent request={{ method: "POST", path, body }} />
    </form>
  );
}

/** Resolving says the impact has stopped; while an Alert fires, it needs the reason (operations.md's Verification). */
function ResolveForm({ i, firing, onDone, onCancel }: { i: Incident; firing: number; onDone: () => void; onCancel: () => void }) {
  const [summary, setSummary] = useState(i.spec.resolution?.summary ?? "");
  const [override, setOverride] = useState("");
  const [submitted, setSubmitted] = useState(false);
  const summaryError = submitted && summary.trim() === "" ? "Say what stopped the impact." : undefined;
  const overrideError = submitted && firing > 0 && override.trim() === "" ? "Say why it's resolved anyway, or wait until the alert clears." : undefined;
  return (
    <StatusForm
      i={i}
      label="Resolve"
      body={resolveRequest(summary, override, firing > 0)}
      note={firing > 0 ? `${firing === 1 ? "An alert is" : `${firing} alerts are`} still firing, so resolving now needs a reason.` : "Resolve it once the symptom is gone. You close it afterwards."}
      invalid={() => (setSubmitted(true), summary.trim() === "" || (firing > 0 && override.trim() === ""))}
      onDone={onDone}
      onCancel={onCancel}
    >
      <TextAreaField id="resolve-summary" label="What stopped the impact" prose value={summary} maxLength={maxPostmortemText} onChange={(e) => setSummary(e.target.value)} {...(summaryError ? { error: summaryError } : {})} />
      {firing > 0 && <TextAreaField id="resolve-override" label="Why resolve while it fires" prose value={override} maxLength={maxPostmortemText} onChange={(e) => setOverride(e.target.value)} {...(overrideError ? { error: overrideError } : {})} />}
    </StatusForm>
  );
}

/**
 * Closing needs a classification. From new or active only a false or
 * benign positive closes (nothing to fix); a high true positive needs its
 * postmortem first.
 */
function CloseForm({ i, onDone, onCancel }: { i: Incident; onDone: () => void; onCancel: () => void }) {
  const resolved = i.spec.status === "resolved";
  const offered = resolved ? classifications : classifications.filter((c) => closesWithoutResolving(c));
  const [c, setC] = useState<Classification>(offered[0]!);
  const [comment, setComment] = useState("");
  const blocked = needsPostmortem(i, c);
  return (
    <StatusForm
      i={i}
      label="Close"
      body={closeRequest(c, comment)}
      note={resolved ? "Say what it was. You can reopen it later." : "Only when there was nothing to fix. Otherwise resolve it first."}
      invalid={() => blocked}
      onDone={onDone}
      onCancel={onCancel}
    >
      <SelectField id="close-classification" label="Classification" hint={classificationHint[c]} value={c} onChange={(e) => setC(e.target.value as Classification)} options={offered.map((v) => ({ value: v, label: classificationWord[v] }))} />
      <TextField id="close-comment" label="Comment" hint="Optional." value={comment} maxLength={maxPostmortemText} onChange={(e) => setComment(e.target.value)} />
      {blocked && <Notice>It closes only with a postmortem that has a summary and a root cause. Write it below first.</Notice>}
    </StatusForm>
  );
}

/** Title, severity (pinned from then on), description and owner; status changes go through the status route. */
function EditForm({ i, onDone, onCancel }: { i: Incident; onDone: () => void; onCancel: () => void }) {
  const [title, setTitle] = useState(i.spec.title);
  const [severity, setSeverity] = useState(i.spec.severity);
  const [description, setDescription] = useState(i.spec.description ?? "");
  const [owner, setOwner] = useState(i.spec.owner ?? "");
  const [submitted, setSubmitted] = useState(false);
  const w = useWrite();
  const spec: IncidentSpec = { ...i.spec, title: title.trim(), severity, description: description.trim(), owner: owner.trim() };
  if (!spec.description) delete spec.description;
  if (!spec.owner) delete spec.owner;
  const request: ApiRequest = { method: "PUT", path: `/v1/incidents/${i.metadata.id}`, body: { metadata: i.metadata, spec } };
  const titleError = submitted && title.trim() === "" ? "Enter a title." : undefined;
  function submit(e: FormEvent) {
    e.preventDefault();
    setSubmitted(true);
    if (title.trim() === "") return;
    void w.run("PUT", `/v1/incidents/${enc(i.metadata.id)}`, request.body, onDone);
  }
  return (
    <form className="panel form" onSubmit={submit} noValidate aria-label={`Edit ${incidentName(i)}`}>
      <TextField id="edit-title" label="Title" value={title} maxLength={200} onChange={(e) => setTitle(e.target.value)} {...(titleError ? { error: titleError } : {})} />
      <SelectField
        id="edit-severity"
        label="Severity"
        hint="Once you set it, new alerts don't change it."
        value={severity}
        onChange={(e) => setSeverity(e.target.value as IncidentSeverity)}
        options={incidentSeverities.map((v) => ({ value: v, label: incidentSeverityWord[v] }))}
      />
      <TextField id="edit-owner" label="Owner" hint="Such as person:pat." value={owner} maxLength={256} onChange={(e) => setOwner(e.target.value)} />
      <TextAreaField id="edit-description" label="Description" prose value={description} maxLength={maxPostmortemText} onChange={(e) => setDescription(e.target.value)} />
      {w.failure && <Failure error={w.failure} what="It wasn't saved." />}
      <div className="form-actions">
        <button type="submit" className="button button--primary" disabled={w.busy}>
          {w.busy ? "Saving…" : "Save"}
        </button>
        <button type="button" className="button" onClick={onCancel} disabled={w.busy}>
          Cancel
        </button>
      </div>
      <ApiEquivalent request={request} />
    </form>
  );
}

// ---- Alerts ----

function IncidentAlerts({ i, access, places, now, onChanged }: { i: Incident; access: Access; places: Places | undefined; now: Date; onChanged: () => void }) {
  const alerts = i.status.alerts ?? [];
  const canEdit = access.can(incidentActions.write) && isOpen(i.spec.status);
  const w = useWrite();
  const [adding, setAdding] = useState(false);
  const path = `/v1/incidents/${enc(i.metadata.id)}/alerts`;
  const where = (a: { componentId?: string; environmentId?: string }) =>
    [a.componentId && (places?.names.get(a.componentId) ?? "an app"), a.environmentId && places?.names.get(a.environmentId)].filter(Boolean).join(" in ") || "the platform";
  /** The app in the environment it happened in, for someone who can open it. */
  const appLink = (a: { componentId?: string; environmentId?: string }) => {
    const c = places?.comps.find((x) => x.metadata.id === a.componentId);
    const app = c && ownerOf(c.metadata, "Application");
    return app ? inEnv(compPath(app, a.componentId!), a.environmentId ?? "") : undefined;
  };
  return (
    <section className="section" aria-labelledby="incident-alerts">
      <div className="pipeline-head">
        <h2 id="incident-alerts" className="section-title">
          Alerts
        </h2>
        {isOpen(i.spec.status) && (
          <Guarded allowed={access.can(incidentActions.write)} label="Add alerts" reason="Your roles here don't allow changing this incident.">
            <button type="button" className="button" onClick={() => setAdding(true)} disabled={adding}>
              Add alerts
            </button>
          </Guarded>
        )}
      </div>
      {adding && <AddAlerts i={i} places={places} onDone={() => (setAdding(false), onChanged())} onCancel={() => setAdding(false)} />}
      {alerts.length === 0 ? (
        <p className="state-body">No alerts.</p>
      ) : (
        <div className="table-wrap" ref={scrollable}>
          <table className="table">
            <caption className="visually-hidden">The incident's alerts</caption>
            <thead>
              <tr>
                <th scope="col">Alert</th>
                <th scope="col">State</th>
                <th scope="col">Where</th>
                <th scope="col">Started</th>
                {canEdit && (
                  <th scope="col">
                    <span className="visually-hidden">Remove</span>
                  </th>
                )}
              </tr>
            </thead>
            <tbody>
              {alerts.map((a) => (
                <tr key={a.alertId}>
                  <td>
                    <Link to={alertPath(a.alertId)}>{a.summary}</Link>
                    <span className="cell-detail">{severityWord[a.severity] ?? a.severity}</span>
                  </td>
                  <td>{a.state === "firing" ? <StatusText kind="error">Firing</StatusText> : <StatusText kind="ok">Resolved</StatusText>}</td>
                  <td>{appLink(a) ? <Link to={appLink(a)!}>{where(a)}</Link> : where(a)}</td>
                  <td>
                    <When at={a.startedAt} now={now} />
                  </td>
                  {canEdit && (
                    <td>
                      <button type="button" className="button" disabled={w.busy} onClick={() => void w.run("POST", path, { remove: [a.alertId] }, onChanged)} aria-label={`Remove ${a.summary}`}>
                        Remove
                      </button>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {w.failure && <Failure error={w.failure} what="The alert wasn't removed." />}
    </section>
  );
}

/** Adds firing Alerts that aren't in an incident yet; the server refuses one already in another open one (409, naming it). */
function AddAlerts({ i, places, onDone, onCancel }: { i: Incident; places: Places | undefined; onDone: () => void; onCancel: () => void }) {
  const candidates = usePoll((s) => apiList<Alert>("/v1/alerts?state=firing", s), 30_000, "incident-add-alerts");
  const [picked, setPicked] = useState<string[]>([]);
  const w = useWrite();
  const have = new Set((i.status.alerts ?? []).map((a) => a.alertId));
  const free = (candidates.data ?? []).filter((a) => !have.has(a.metadata.id));
  const body = { add: picked };
  function submit(e: FormEvent) {
    e.preventDefault();
    if (picked.length === 0) return;
    void w.run("POST", `/v1/incidents/${enc(i.metadata.id)}/alerts`, body, onDone);
  }
  return (
    <form className="panel form" onSubmit={submit} noValidate aria-label="Add alerts">
      {candidates.error ? (
        <RequestError error={candidates.error} what="alerts" />
      ) : !candidates.data ? (
        <LoadingState what="firing alerts" />
      ) : free.length === 0 ? (
        <p className="field-hint">No other alerts are firing.</p>
      ) : (
        <fieldset>
          <legend>Firing alerts</legend>
          <div className="rows">
            {free.map((a) => (
              <label key={a.metadata.id} className="checkbox">
                <input type="checkbox" checked={picked.includes(a.metadata.id)} onChange={(e) => setPicked(e.target.checked ? [...picked, a.metadata.id] : picked.filter((x) => x !== a.metadata.id))} />
                {a.spec.summary} ({a.spec.componentId ? (places?.names.get(a.spec.componentId) ?? "an app") : "the platform"}){a.status.incidentId ? ", in another incident" : ""}
              </label>
            ))}
          </div>
        </fieldset>
      )}
      {w.failure && <Failure error={w.failure} what="No alert was added." />}
      <div className="form-actions">
        <button type="submit" className="button button--primary" disabled={w.busy || picked.length === 0}>
          {w.busy ? "Adding…" : "Add"}
        </button>
        <button type="button" className="button" onClick={onCancel} disabled={w.busy}>
          Cancel
        </button>
      </div>
      <ApiEquivalent request={{ method: "POST", path: `/v1/incidents/${i.metadata.id}/alerts`, body }} />
    </form>
  );
}

// ---- Affected and related ----

function Affected({ i, related = [], places }: { i: Incident; related: Scope[] | undefined; places: Places | undefined }) {
  const affected = i.status.affected ?? [];
  const list = (label: string, all: Scope[]) => (
    <ul className="plain-list" aria-label={label}>
      {all.map((s) => (
        <li key={`${s.kind}/${s.id}`}>
          <ResourceLink scope={s} places={places} />
        </li>
      ))}
    </ul>
  );
  if (affected.length === 0) return null;
  return (
    <Expand title={`What it affects (${affected.length})`}>
      {list("What it affects", affected)}
      {related.length > 0 && (
        <>
          <h3 className="subsection-title">Connected to them</h3>
          {list("Connected to them", related)}
        </>
      )}
    </Expand>
  );
}

// ---- The postmortem ----

/** The postmortem is written from resolved on, and stays editable after closing (plan decision 7). */
function PostmortemSection({ i, canWrite, canDraft, invs, onSaved }: { i: Incident; canWrite: boolean | undefined; canDraft: boolean | undefined; invs: Investigation[] | undefined; onSaved: () => void }) {
  const [editing, setEditing] = useState<"own" | "draft">();
  const [asking, setAsking] = useState(false);
  const p = i.spec.postmortem;
  const writable = i.spec.status === "resolved" || i.spec.status === "closed";
  const draft = invs && latestDraft(invs);
  const drafting = invs?.find((x) => x.spec.purpose === "postmortem" && (x.status.state === "pending" || x.status.state === "running"));
  const anyActive = invs?.some((x) => x.status.state === "pending" || x.status.state === "running");
  return (
    <section className="section" aria-labelledby="incident-postmortem">
      <div className="pipeline-head">
        <h2 id="incident-postmortem" className="section-title">
          Postmortem
        </h2>
        {writable && !editing && (
          <span className="form-actions">
            {invs && !anyActive && !asking && (
              <Guarded allowed={canDraft} label="Draft with AI" reason="Your roles here don't allow starting investigations.">
                <button type="button" className="button" onClick={() => setAsking(true)}>
                  Draft with AI
                </button>
              </Guarded>
            )}
            <Guarded allowed={canWrite} label={p ? "Edit postmortem" : "Write postmortem"} reason="Your roles here don't allow changing this incident.">
              <button type="button" className="button" onClick={() => setEditing("own")}>
                {p ? "Edit postmortem" : "Write postmortem"}
              </button>
            </Guarded>
          </span>
        )}
      </div>
      {asking && (
        <ActionConfirm<Investigation>
          label="Draft the postmortem with AI"
          request={{ method: "POST", path: `/v1/incidents/${i.metadata.id}/postmortem/draft` }}
          confirm="Draft with AI"
          busyLabel="Asking…"
          onDone={() => (setAsking(false), onSaved())}
          onCancel={() => setAsking(false)}
        >
          <p>It drafts from the timeline and the causes people accepted. Nothing is kept until you save it.</p>
        </ActionConfirm>
      )}
      {drafting && !editing && <p className="field-hint">A draft is being written by AI. It shows here when it's ready.</p>}
      {draft && writable && !editing && (
        <Notice>
          <p>An AI draft from {new Date(draft.inv.status.finishedAt ?? draft.inv.status.requestedAt).toLocaleString()} is ready to check.</p>
          <Guarded allowed={canWrite} label="Edit with the AI draft" reason="Your roles here don't allow changing this incident.">
            <button type="button" className="button" onClick={() => setEditing("draft")}>
              Edit with the AI draft
            </button>
          </Guarded>
        </Notice>
      )}
      {editing ? (
        <PostmortemForm
          i={i}
          start={editing === "draft" && draft ? withDraft(p, draft.draft) : p}
          note={editing === "draft" ? "The AI draft's text is filled in. Check it against the timeline before saving." : undefined}
          onDone={() => (setEditing(undefined), onSaved())}
          onCancel={() => setEditing(undefined)}
        />
      ) : !p ? (
        <p className="state-body">Not written yet.</p>
      ) : (
        <>
          <KeyValueList
            items={[
              ["Summary", <span className="text-block">{p.summary ?? ""}</span>],
              ["Impact", <span className="text-block">{p.impact ?? ""}</span>],
              ["Root cause", <span className="text-block">{p.rootCause ?? ""}</span>],
            ]}
          />
          {(p.actions ?? []).length > 0 && (
            <>
              <h3 className="subsection-title">Actions</h3>
              <ul className="plain-list" aria-label="Postmortem actions">
                {(p.actions ?? []).map((a, n) => (
                  <li key={n}>
                    {a.done ? "Done: " : "To do: "}
                    {a.text}
                    {a.owner ? ` (${who(a.owner)})` : ""}
                  </li>
                ))}
              </ul>
            </>
          )}
        </>
      )}
    </section>
  );
}

function PostmortemForm({ i, start, note, onDone, onCancel }: { i: Incident; start: Postmortem | undefined; note?: string | undefined; onDone: () => void; onCancel: () => void }) {
  const p = start;
  const [summary, setSummary] = useState(p?.summary ?? "");
  const [impact, setImpact] = useState(p?.impact ?? "");
  const [rootCause, setRootCause] = useState(p?.rootCause ?? "");
  const [actions, setActions] = useState<PostmortemAction[]>(p?.actions ?? []);
  const w = useWrite();
  const pm: Postmortem = {
    ...(summary.trim() ? { summary: summary.trim() } : {}),
    ...(impact.trim() ? { impact: impact.trim() } : {}),
    ...(rootCause.trim() ? { rootCause: rootCause.trim() } : {}),
    ...(actions.some((a) => a.text.trim())
      ? { actions: actions.filter((a) => a.text.trim()).map((a) => ({ text: a.text.trim(), ...(a.owner?.trim() ? { owner: a.owner.trim() } : {}), ...(a.done ? { done: true } : {}) })) }
      : {}),
  };
  const spec: IncidentSpec = { ...i.spec, postmortem: pm };
  const body = { metadata: i.metadata, spec };
  const setAction = (n: number, patch: Partial<PostmortemAction>) => setActions(actions.map((a, k) => (k === n ? { ...a, ...patch } : a)));
  function submit(e: FormEvent) {
    e.preventDefault();
    void w.run("PUT", `/v1/incidents/${enc(i.metadata.id)}`, body, onDone);
  }
  return (
    <form className="panel form" onSubmit={submit} noValidate aria-label="Postmortem">
      {note && <Notice>{note}</Notice>}
      {i.spec.severity === "high" && <p className="field-hint">To close it, a summary and a root cause are needed.</p>}
      <TextAreaField id="pm-summary" label="Summary" prose value={summary} maxLength={maxPostmortemText} onChange={(e) => setSummary(e.target.value)} />
      <TextAreaField id="pm-impact" label="Impact" hint="Who or what was affected, and for how long." prose value={impact} maxLength={maxPostmortemText} onChange={(e) => setImpact(e.target.value)} />
      <TextAreaField id="pm-root-cause" label="Root cause" prose value={rootCause} maxLength={maxPostmortemText} onChange={(e) => setRootCause(e.target.value)} />
      <fieldset>
        <legend>Actions</legend>
        {actions.map((a, n) => (
          <div key={n} className="form-row">
            <TextField id={`pm-action-${n}`} label={`Action ${n + 1}`} value={a.text} maxLength={1000} onChange={(e) => setAction(n, { text: e.target.value })} />
            <TextField id={`pm-action-${n}-owner`} label="Owner" hint="Optional." value={a.owner ?? ""} maxLength={256} onChange={(e) => setAction(n, { owner: e.target.value })} />
            <label className="checkbox">
              <input type="checkbox" checked={a.done === true} onChange={(e) => setAction(n, { done: e.target.checked })} />
              Done
            </label>
            <button type="button" className="button" onClick={() => setActions(actions.filter((_, k) => k !== n))} aria-label={`Remove action ${n + 1}`}>
              Remove
            </button>
          </div>
        ))}
        <button type="button" className="button" disabled={actions.length >= maxPostmortemActions} onClick={() => setActions([...actions, { text: "" }])}>
          Add action
        </button>
      </fieldset>
      {w.failure && <Failure error={w.failure} what="The postmortem wasn't saved." />}
      <div className="form-actions">
        <button type="submit" className="button button--primary" disabled={w.busy}>
          {w.busy ? "Saving…" : "Save postmortem"}
        </button>
        <button type="button" className="button" onClick={onCancel} disabled={w.busy}>
          Cancel
        </button>
      </div>
      <ApiEquivalent request={{ method: "PUT", path: `/v1/incidents/${i.metadata.id}`, body }} />
    </form>
  );
}

// ---- Comments ----

type Poll<T> = { data?: T | undefined; error?: ApiError | NetworkError | undefined; refresh: () => void };

/**
 * Comments: plain text people and agents wrote, never instructions and
 * never HTML. Edited only by their author; deleted with an Approval by
 * those who hold comments/delete (not Incident Responder).
 */
function Comments({ incidentId, comments, access, actor, now, onChanged }: { incidentId: string; comments: Poll<IncidentComment[]>; access: Access; actor: string | undefined; now: Date; onChanged: () => void }) {
  const [text, setText] = useState("");
  const [editing, setEditing] = useState<string>();
  const [deleting, setDeleting] = useState<IncidentComment>();
  const w = useWrite();
  const path = `/v1/incidents/${incidentId}/comments`;
  function submit(e: FormEvent) {
    e.preventDefault();
    if (text.trim() === "") return;
    void w.run("POST", `/v1/incidents/${enc(incidentId)}/comments`, { text }, () => (setText(""), onChanged()));
  }
  return (
    <section className="section" aria-labelledby="incident-comments">
      <h2 id="incident-comments" className="section-title">
        Comments
      </h2>
      {comments.error ? (
        <RequestError error={comments.error} what="comments" />
      ) : !comments.data ? (
        <LoadingState what="comments" />
      ) : comments.data.length === 0 ? (
        <p className="state-body">None yet.</p>
      ) : (
        <ul className="plain-list" aria-label="Comments">
          {comments.data.map((c) => (
            <li key={c.metadata.id} className="panel">
              <p className="field-hint">
                {who(c.status.author)}, <When at={c.metadata.createdAt} now={now} />
                {c.status.editedAt ? " (edited)" : ""}
              </p>
              {editing === c.metadata.id ? (
                <CommentEdit incidentId={incidentId} c={c} onDone={() => (setEditing(undefined), onChanged())} onCancel={() => setEditing(undefined)} />
              ) : (
                <p className="text-block">{c.spec.text}</p>
              )}
              <div className="form-actions">
                {actor && c.status.author === actor && editing !== c.metadata.id && (
                  <button type="button" className="button" onClick={() => setEditing(c.metadata.id)}>
                    Edit
                  </button>
                )}
                <Guarded allowed={access.can(incidentActions.commentDelete)} label="Delete" reason="Your roles here don't allow deleting comments.">
                  <button type="button" className="button" onClick={() => setDeleting(c)} disabled={deleting?.metadata.id === c.metadata.id}>
                    Delete
                  </button>
                </Guarded>
              </div>
              {deleting?.metadata.id === c.metadata.id && (
                <DeleteConfirm
                  target={{ kind: "IncidentComment", id: c.metadata.id, name: `the comment by ${who(c.status.author)}` }}
                  cascade={false}
                  noun="comment"
                  path={`/v1/incidents/${enc(incidentId)}/comments/${enc(c.metadata.id)}`}
                  onDeleted={(approval) => (approval ? navigate(`/approvals/${enc(approval)}`) : (setDeleting(undefined), onChanged()))}
                  onCancel={() => setDeleting(undefined)}
                />
              )}
            </li>
          ))}
        </ul>
      )}
      <Guarded allowed={access.can(incidentActions.commentWrite)} label="Comment" reason="Your roles here don't allow commenting.">
        <form className="form" onSubmit={submit} noValidate aria-label="New comment">
          <TextAreaField id="comment-new" label="Add a comment" prose value={text} maxLength={maxCommentLength} onChange={(e) => setText(e.target.value)} />
          {w.failure && <Failure error={w.failure} what="The comment wasn't added." />}
          <div className="form-actions">
            <button type="submit" className="button button--primary" disabled={w.busy || text.trim() === ""}>
              {w.busy ? "Adding…" : "Comment"}
            </button>
          </div>
          <ApiEquivalent request={{ method: "POST", path, body: { text } }} />
        </form>
      </Guarded>
    </section>
  );
}

function CommentEdit({ incidentId, c, onDone, onCancel }: { incidentId: string; c: IncidentComment; onDone: () => void; onCancel: () => void }) {
  const [text, setText] = useState(c.spec.text);
  const w = useWrite();
  function submit(e: FormEvent) {
    e.preventDefault();
    if (text.trim() === "") return;
    void w.run("PUT", `/v1/incidents/${enc(incidentId)}/comments/${enc(c.metadata.id)}`, { text }, onDone);
  }
  return (
    <form className="form" onSubmit={submit} noValidate aria-label="Edit comment">
      <TextAreaField id={`comment-edit-${c.metadata.id}`} label="Comment" prose value={text} maxLength={maxCommentLength} onChange={(e) => setText(e.target.value)} />
      {w.failure && <Failure error={w.failure} what="The comment wasn't saved." />}
      <div className="form-actions">
        <button type="submit" className="button button--primary" disabled={w.busy || text.trim() === ""}>
          {w.busy ? "Saving…" : "Save"}
        </button>
        <button type="button" className="button" onClick={onCancel} disabled={w.busy}>
          Cancel
        </button>
      </div>
      <ApiEquivalent request={{ method: "PUT", path: `/v1/incidents/${incidentId}/comments/${c.metadata.id}`, body: { text } }} />
    </form>
  );
}

// ---- The timeline ----

const firstShown = 10;

/** The timeline, newest first: Alerts, the Incident's changes, comments, and changes to what it affects, from a day before it opened. */
function Timeline({ timeline, places, now }: { timeline: Poll<IncidentTimeline>; places: Places | undefined; now: Date }) {
  const t = timeline.data;
  const [all, setAll] = useState(false);
  const entries = [...(t?.entries ?? [])].reverse();
  return (
    <section className="section" aria-labelledby="incident-timeline">
      <h2 id="incident-timeline" className="section-title">
        Timeline
      </h2>
      {timeline.error ? (
        <RequestError error={timeline.error} what="the timeline" />
      ) : !t ? (
        <LoadingState what="the timeline" />
      ) : (
        <>
          {t.truncated && <Notice>More happened than one timeline reads; the latest entries are missing.</Notice>}
          {(t.omittedResources ?? 0) > 0 && <p className="field-hint">{t.omittedResources} more resources' changes aren't here.</p>}
          {entries.length === 0 ? (
            <p className="state-body">Nothing yet.</p>
          ) : (
            <div className="table-wrap" ref={scrollable}>
              <table className="table">
                <caption className="visually-hidden">Timeline</caption>
                <thead>
                  <tr>
                    <th scope="col">When</th>
                    <th scope="col">What</th>
                    <th scope="col">Who</th>
                  </tr>
                </thead>
                <tbody>
                  {(all ? entries : entries.slice(0, firstShown)).map((e, n) => (
                    <TimelineRow key={n} e={e} places={places} now={now} />
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {!all && entries.length > firstShown && (
            <div className="form-actions">
              <button type="button" className="button" onClick={() => setAll(true)}>
                Show all {entries.length}
              </button>
            </div>
          )}
        </>
      )}
    </section>
  );
}

function TimelineRow({ e, places, now }: { e: TimelineEntry; places: Places | undefined; now: Date }) {
  const tag = e.type === "change" && e.relation ? ` (${relationWord[e.relation] ?? e.relation})` : "";
  return (
    <tr>
      <td>
        <When at={e.at} now={now} />
      </td>
      <td>
        {e.type === "comment" ? (
          <>
            Comment: <span className="text-block">{e.text ?? ""}</span>
          </>
        ) : e.alertId && e.type.startsWith("alert") ? (
          <Link to={alertPath(e.alertId)}>{timelineText(e, places?.names)}</Link>
        ) : (
          timelineText(e, places?.names)
        )}
        {tag && <span className="field-hint">{tag}</span>}
      </td>
      <td>{e.actor ? `${who(e.actor)}${e.interface && who(e.actor) !== "Serendip" ? ` (${e.interface})` : ""}` : ""}</td>
    </tr>
  );
}

// ---- Notifications ----

function Deliveries({ i, now }: { i: Incident; now: Date }) {
  const channels = usePoll((s) => apiList<ChannelListItem>("/v1/notificationchannels", s), 60_000, "alert-channels");
  const ds = i.status.deliveries ?? [];
  const eventWord: Record<string, string> = { opened: "Opened", severityRaised: "Severity raised", reopened: "Reopened", resolved: "Resolved" };
  return (
    <Notifications
      sent={ds.map((d) => ({ ...d, words: deliveryWords({ ...d, event: "firing" }), when: eventWord[d.event] ?? d.event }))}
      channels={channels.data}
      now={now}
    />
  );
}
