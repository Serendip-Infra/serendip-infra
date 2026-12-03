import { useState, type FormEvent, type ReactNode } from "react";
import { ApiError, apiFetch, apiList, type NetworkError } from "../api/client";
import type {
  Alert,
  Application,
  ChannelListItem,
  Classification,
  Component,
  Deployment,
  Environment,
  Incident,
  IncidentComment,
  IncidentSeverity,
  IncidentSpec,
  IncidentState,
  IncidentStatusRequest,
  IncidentTimeline,
  Postmortem,
  PostmortemAction,
  Project,
  Scope,
  SessionInfo,
  TimelineEntry,
} from "../api/types";
import { ActionConfirm } from "../components/ActionConfirm";
import { ApiEquivalent, type ApiRequest } from "../components/ApiEquivalent";
import { KeyValueList } from "../components/Data";
import { DeleteConfirm } from "../components/Delete";
import { SelectField, TextAreaField, TextField } from "../components/Field";
import { Guarded } from "../components/Guarded";
import { RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { EmptyState, LoadingState, Notice } from "../components/States";
import { StatusText, type StatusKind } from "../components/Status";
import { usePermissions, type Access } from "../hooks/usePermissions";
import { useNow, usePoll } from "../hooks/usePoll";
import { deliveryWords } from "../lib/alerts";
import {
  classificationHint,
  classifications,
  classificationWord,
  closeRequest,
  closesWithoutResolving,
  countByStatus,
  firingAlerts,
  incidentActions,
  incidentName,
  incidentsOf,
  incidentSeverities,
  incidentSeverityWord,
  incidentStates,
  incidentStateWord,
  isOpen,
  matchesStatus,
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
import { ownerOf } from "../lib/pipeline";
import { Link, navigate } from "../lib/router";
import { formatAge } from "../lib/time";
import { alertPath, SeverityText } from "./Alerts";
import { compPath } from "./Deploy";
import { Failure, UpdatedLine, useWrite } from "./common";
import { IncidentChat } from "./IncidentChat";
import { InvestigationPanel, useInvestigations } from "./Investigations";
import { latestDraft, withDraft } from "../lib/investigations";
import { investigationActions } from "../lib/permissions";
import type { Investigation } from "../api/types";

// Spec 028's console (plan decision 12): the Incidents page, an Incident's
// page (status, owner, take/resolve/close/reopen, Alerts, affected and
// related resources, the timeline, comments, the postmortem), and the
// sections Alerts and Components link from. Every rule is the server's
// (core/resource.ValidateIncidentTransition); these screens only offer what
// it would allow and show its answer when it refuses. Comments and the
// postmortem are people's text: rendered as text, never as HTML.

const enc = encodeURIComponent;
export const incidentPath = (id: string) => `/incidents/${enc(id)}`;

const severityKind: Record<IncidentSeverity, StatusKind> = { high: "error", medium: "warn", low: "unknown", informational: "unknown" };
const stateKind: Record<IncidentState, StatusKind> = { new: "warn", active: "progress", resolved: "ok", closed: "unknown" };

export function IncidentSeverityText({ severity }: { severity: IncidentSeverity }) {
  return <StatusText kind={severityKind[severity] ?? "unknown"}>{incidentSeverityWord[severity] ?? severity}</StatusText>;
}

export function IncidentStateText({ state }: { state: IncidentState }) {
  return <StatusText kind={stateKind[state] ?? "unknown"}>{incidentStateWord[state] ?? state}</StatusText>;
}

function useSession() {
  return usePoll((s) => apiFetch<SessionInfo>("GET", "/v1/session", undefined, s), 300_000, "incident-session");
}

/** Names for the IDs Incidents carry: the Components, Applications and Environments the caller can read. */
function usePlaces() {
  return usePoll(
    async (s) => {
      const [comps, apps, envs, deps] = await Promise.all([
        apiList<Component>("/v1/components", s),
        apiList<Application>("/v1/applications", s),
        apiList<Environment>("/v1/environments", s),
        apiList<Deployment>("/v1/deployments", s),
      ]);
      return { comps, apps, envs, names: new Map<string, string>([...comps, ...apps, ...envs, ...deps].map((r) => [r.metadata.id, r.metadata.name] as [string, string])) };
    },
    60_000,
    "incident-places",
  );
}
type Places = NonNullable<ReturnType<typeof usePlaces>["data"]>;

/** A resource as a link where the console has a page for it, else its kind and name or ID. */
function ResourceLink({ scope, places }: { scope: Scope; places: Places | undefined }) {
  const id = scope.id ?? "";
  const name = places?.names.get(id);
  const label = `${scope.kind ?? "Resource"} ${name ?? id}`;
  if (!name) return <span>{label}</span>;
  if (scope.kind === "Application") return <Link to={`/applications/${enc(id)}`}>{label}</Link>;
  if (scope.kind === "Component") {
    const c = places?.comps.find((x) => x.metadata.id === id);
    const app = c && ownerOf(c.metadata, "Application");
    return app ? <Link to={compPath(app, id)}>{label}</Link> : <span>{label}</span>;
  }
  return <span>{label}</span>;
}

function When({ at, now }: { at: string; now: Date }) {
  return (
    <time dateTime={at} title={new Date(at).toLocaleString()}>
      {formatAge(at, now)}
    </time>
  );
}

// ---- Lists ----

/** IncidentTable lists Incidents with their status, severity, owner and Alerts. */
export function IncidentTable({ incidents, now, caption }: { incidents: Incident[]; now: Date; caption: string }) {
  return (
    <div className="table-wrap">
      <table className="table">
        <caption className="visually-hidden">{caption}</caption>
        <thead>
          <tr>
            <th scope="col">Incident</th>
            <th scope="col">Severity</th>
            <th scope="col">Status</th>
            <th scope="col">Owner</th>
            <th scope="col">Alerts</th>
            <th scope="col">Opened</th>
          </tr>
        </thead>
        <tbody>
          {incidents.map((i) => {
            const alerts = i.status.alerts ?? [];
            const firing = firingAlerts(i).length;
            return (
              <tr key={i.metadata.id}>
                <td>
                  <Link to={incidentPath(i.metadata.id)}>
                    {incidentName(i)}: {i.spec.title}
                  </Link>
                </td>
                <td>
                  <IncidentSeverityText severity={i.spec.severity} />
                </td>
                <td>
                  <IncidentStateText state={i.spec.status} />
                </td>
                <td>{i.spec.owner ? who(i.spec.owner) : "Nobody yet"}</td>
                <td>{alerts.length === 0 ? "None" : firing > 0 ? `${alerts.length} (${firing} firing)` : String(alerts.length)}</td>
                <td>
                  <When at={i.status.openedAt} now={now} />
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

/** The Incidents page reads at most this many, newest first (the API's most). */
const pageLimit = 500;

/**
 * IncidentsPage: the Incidents the caller can read, filtered by status
 * (here, with counts), severity and owner (by the server).
 */
export function IncidentsPage({ query }: { query: URLSearchParams }) {
  const status = query.get("status") ?? "open";
  const severity = query.get("severity") ?? "";
  const mine = query.get("owner") === "me";
  const session = useSession();
  const actor = session.data?.actor;
  const params = new URLSearchParams();
  if (severity) params.set("severity", severity);
  if (mine && actor) params.set("owner", actor);
  params.set("limit", String(pageLimit));
  const path = `/v1/incidents?${params}`;
  const ready = !mine || actor !== undefined;
  const list = usePoll((s) => (ready ? apiList<Incident>(path, s) : Promise.resolve(undefined)), 15_000, `incidents-${path}-${ready}`);
  const rootAccess = usePermissions({});
  const [creating, setCreating] = useState(false);
  const now = useNow();
  const counts = list.data ? countByStatus(list.data) : undefined;
  const shown = list.data?.filter((i) => matchesStatus(i, status === "any" ? "" : status));

  function setFilter(k: string, v: string) {
    const q = new URLSearchParams(query);
    if (v === "") q.delete(k);
    else q.set(k, v);
    navigate(`/incidents?${q}`, { replace: true });
  }
  const count = (s: IncidentState) => (counts ? ` (${counts[s]})` : "");

  return (
    <>
      <PageHeader
        title="Incidents"
        actions={
          <button type="button" className="button button--primary" onClick={() => setCreating(true)} disabled={creating}>
            New incident
          </button>
        }
        meta={<UpdatedLine at={list.updatedAt} now={now} />}
      />
      {creating && <NewIncidentForm rootAccess={rootAccess} onCancel={() => setCreating(false)} />}
      <div className="form-row">
        <SelectField
          id="incidents-status"
          label="Status"
          value={status}
          onChange={(e) => setFilter("status", e.target.value === "open" ? "" : e.target.value || "any")}
          options={[
            { value: "open", label: `Open${counts ? ` (${counts.new + counts.active})` : ""}` },
            ...incidentStates.map((s) => ({ value: s, label: `${incidentStateWord[s]}${count(s)}` })),
            { value: "any", label: `Any${list.data ? ` (${list.data.length})` : ""}` },
          ]}
        />
        <SelectField id="incidents-severity" label="Severity" value={severity} onChange={(e) => setFilter("severity", e.target.value)} options={[{ value: "", label: "Any" }, ...incidentSeverities.map((v) => ({ value: v, label: incidentSeverityWord[v] }))]} />
        <SelectField
          id="incidents-owner"
          label="Owner"
          value={mine ? "me" : ""}
          onChange={(e) => setFilter("owner", e.target.value)}
          options={[
            { value: "", label: "Anyone" },
            { value: "me", label: "Me" },
          ]}
        />
      </div>
      {list.error ? (
        <RequestError error={list.error} what="incidents" />
      ) : !shown ? (
        <LoadingState what="incidents" />
      ) : shown.length === 0 ? (
        <EmptyState title={status === "open" ? "No open incidents" : "No incidents"}>Incidents you can read appear here: opened by alert rules (critical ones by default), or by hand.</EmptyState>
      ) : (
        <IncidentTable incidents={shown} now={now} caption="Incidents" />
      )}
      {list.data && list.data.length >= pageLimit && <p className="field-hint">Only the newest {pageLimit} are read; the counts are of those.</p>}
      <ApiEquivalent request={{ method: "GET", path }} />
    </>
  );
}

/**
 * NewIncidentForm opens an Incident by hand (spec scope 3): in a Project,
 * or a platform Incident at "/", optionally from Alerts.
 */
export function NewIncidentForm({ rootAccess, alert, projectId, onCancel }: { rootAccess: Access; alert?: Alert; projectId?: string | undefined; onCancel: () => void }) {
  const projects = usePoll((s) => apiList<Project>("/v1/projects", s), 60_000, "incident-projects");
  const [title, setTitle] = useState(alert?.spec.summary ?? "");
  const [severity, setSeverity] = useState<IncidentSeverity>(alert ? ({ critical: "high", warning: "medium", info: "low" } as const)[alert.spec.severity] : "medium");
  const [description, setDescription] = useState("");
  const [chosen, setChosen] = useState<string>();
  const [submitted, setSubmitted] = useState(false);
  const w = useWrite();
  // A platform Incident (no Project) is decided at "/": offered only to those who can write there.
  const platformOk = rootAccess.can(incidentActions.write) === true;
  const fixed = alert !== undefined;
  const owner = fixed ? (projectId ?? "") : (chosen ?? projectId ?? projects.data?.[0]?.metadata.id ?? "");
  const titleError = submitted && title.trim() === "" ? "Enter a title." : undefined;
  const body = {
    metadata: owner ? { ownerRefs: [{ kind: "Project", id: owner }] } : {},
    spec: { title: title.trim(), severity, ...(description.trim() ? { description: description.trim() } : {}) },
    ...(alert ? { alertIds: [alert.metadata.id] } : {}),
  };
  function submit(e: FormEvent) {
    e.preventDefault();
    setSubmitted(true);
    if (title.trim() === "") return;
    void w.run<Incident>("POST", "/v1/incidents", body, (got) => navigate(incidentPath(got.metadata.id)));
  }
  const projectOptions = [...(projects.data ?? []).map((p) => ({ value: p.metadata.id, label: p.metadata.name })), ...(platformOk ? [{ value: "", label: "The platform (no Project)" }] : [])];
  return (
    <form className="panel form" onSubmit={submit} noValidate aria-label="New incident">
      {alert && <p>From the Alert “{alert.spec.summary}”. It stops notifying by itself: the Incident notifies.</p>}
      {!fixed &&
        (projects.error ? (
          <RequestError error={projects.error} what="projects" />
        ) : !projects.data ? (
          <LoadingState what="projects" />
        ) : projectOptions.length === 0 ? (
          <p className="field-hint">There's no Project you can read, and you can't open platform incidents.</p>
        ) : (
          <SelectField id="incident-project" label="Project" hint="Who can see and work it follows the Project's roles." value={owner} onChange={(e) => setChosen(e.target.value)} options={projectOptions} />
        ))}
      <TextField id="incident-title" label="Title" value={title} maxLength={200} onChange={(e) => setTitle(e.target.value)} {...(titleError ? { error: titleError } : {})} />
      <SelectField id="incident-severity" label="Severity" value={severity} onChange={(e) => setSeverity(e.target.value as IncidentSeverity)} options={incidentSeverities.map((v) => ({ value: v, label: incidentSeverityWord[v] }))} />
      <TextAreaField id="incident-description" label="Description" hint="Optional. Plain text." prose value={description} maxLength={maxPostmortemText} onChange={(e) => setDescription(e.target.value)} />
      {w.failure && <Failure error={w.failure} what="The incident wasn't opened." />}
      <div className="form-actions">
        <button type="submit" className="button button--primary" disabled={w.busy}>
          {w.busy ? "Opening…" : "Open incident"}
        </button>
        <button type="button" className="button" onClick={onCancel} disabled={w.busy}>
          Cancel
        </button>
      </div>
      <ApiEquivalent request={{ method: "POST", path: "/v1/incidents", body }} />
    </form>
  );
}

// ---- Sections other pages show ----

/**
 * AlertIncident: on an Alert's page, the Incident it's in, or opening one
 * from it (by hand) when it isn't in one.
 */
export function AlertIncident({ alert }: { alert: Alert }) {
  const incidentId = alert.status.incidentId;
  const incident = usePoll((s) => (incidentId ? apiFetch<Incident>("GET", `/v1/incidents/${enc(incidentId)}`, undefined, s) : Promise.resolve(undefined)), 30_000, `alert-incident-${incidentId ?? ""}`);
  const projectId = useAlertProject(alert);
  const access = usePermissions(projectId.data ? { kind: "Project", id: projectId.data } : {});
  const rootAccess = usePermissions({});
  const [opening, setOpening] = useState(false);
  return (
    <section className="section" aria-labelledby="alert-incident">
      <h2 id="alert-incident" className="section-title">
        Incident
      </h2>
      {incidentId ? (
        incident.error ? (
          <p className="state-body">
            In incident <span className="mono">{incidentId}</span>, which you can't read.
          </p>
        ) : !incident.data ? (
          <LoadingState what="the incident" />
        ) : (
          <p className="state-body">
            In <Link to={incidentPath(incidentId)}>{incidentName(incident.data)}: {incident.data.spec.title}</Link>, which is <IncidentStateText state={incident.data.spec.status} />. Its notifications come from the incident.
          </p>
        )
      ) : (
        <>
          <p className="state-body">Not in an incident. Its rule's own setting decides whether its Alerts open one; you can open one by hand.</p>
          {projectId.data !== undefined && (
            <Guarded allowed={access.can(incidentActions.write)} label="Open an incident" reason="Your roles here don't allow opening incidents.">
              <button type="button" className="button" onClick={() => setOpening(true)} disabled={opening}>
                Open an incident
              </button>
            </Guarded>
          )}
          {opening && <NewIncidentForm rootAccess={rootAccess} alert={alert} projectId={projectId.data || undefined} onCancel={() => setOpening(false)} />}
        </>
      )}
    </section>
  );
}

/** The Project an Alert's Component is in: its Component's Application's owner; "" for a platform Alert. */
function useAlertProject(alert: Alert) {
  const compId = alert.spec.componentId;
  return usePoll(
    async (s) => {
      if (!compId) return "";
      const comp = await apiFetch<Component>("GET", `/v1/components/${enc(compId)}`, undefined, s);
      const appId = ownerOf(comp.metadata, "Application");
      if (!appId) return "";
      const app = await apiFetch<Application>("GET", `/v1/applications/${enc(appId)}`, undefined, s);
      return ownerOf(app.metadata, "Project") ?? "";
    },
    300_000,
    `alert-project-${compId ?? ""}`,
  );
}

/** ComponentIncidents: a Component's open Incidents, on its Overview tab, linking to all of them. */
export function ComponentIncidents({ comp, projectId }: { comp: Component; projectId: string | undefined }) {
  const id = comp.metadata.id;
  const path = `/v1/incidents?${projectId ? `ownerId=${enc(projectId)}&` : ""}limit=${pageLimit}`;
  const list = usePoll((s) => apiList<Incident>(path, s), 30_000, `comp-incidents-${path}`);
  const now = useNow();
  const mine = list.data ? incidentsOf(list.data, "Component", id) : undefined;
  const open = mine?.filter((i) => isOpen(i.spec.status) || i.spec.status === "resolved");
  return (
    <section className="section" aria-labelledby="comp-incidents">
      <h2 id="comp-incidents" className="section-title">
        Incidents
      </h2>
      {list.error ? (
        <RequestError error={list.error} what="incidents" />
      ) : !open || !mine ? (
        <LoadingState what="incidents" />
      ) : open.length === 0 ? (
        <p className="state-body">{mine.length === 0 ? "None affecting this component." : `None open. ${mine.length} closed.`}</p>
      ) : (
        <IncidentTable incidents={open} now={now} caption={`Incidents affecting ${comp.metadata.name}`} />
      )}
      {mine && mine.length > (open?.length ?? 0) && <p className="field-hint">Closed ones are on the incident list.</p>}
      <p className="field-hint">
        <Link to="/incidents?status=any">All incidents</Link>
      </p>
    </section>
  );
}

// ---- An Incident's page ----

type Open = "resolve" | "close" | "reopen" | "edit" | "delete" | undefined;

export function IncidentDetail({ id }: { id: string }) {
  const now = useNow();
  const inc = usePoll((s) => apiFetch<Incident>("GET", `/v1/incidents/${enc(id)}`, undefined, s), 10_000, `incident-${id}`);
  if (inc.error) return <RequestError error={inc.error} what="incident" action={<Link to="/incidents">Back to incidents</Link>} />;
  if (!inc.data) return <LoadingState what="the incident" />;
  return <IncidentView i={inc.data} updatedAt={inc.updatedAt} refresh={inc.refresh} now={now} />;
}

function IncidentView({ i, updatedAt, refresh, now }: { i: Incident; updatedAt: Date | undefined; refresh: () => void; now: Date }) {
  const id = i.metadata.id;
  const access = usePermissions({ kind: "Incident", id });
  const session = useSession();
  const actor = session.data?.actor;
  const places = usePlaces();
  const timeline = usePoll((s) => apiFetch<IncidentTimeline>("GET", `/v1/incidents/${enc(id)}/timeline`, undefined, s), 30_000, `incident-timeline-${id}`);
  const comments = usePoll((s) => apiList<IncidentComment>(`/v1/incidents/${enc(id)}/comments`, s), 15_000, `incident-comments-${id}`);
  const invs = useInvestigations(id);
  const [open, setOpen] = useState<Open>();
  const take = useWrite();
  const canWrite = access.can(incidentActions.write);
  const steps = nextSteps(i, actor);
  const firing = firingAlerts(i);
  const all = () => (refresh(), timeline.refresh(), comments.refresh());
  const done = () => (setOpen(undefined), all());
  const noWrite = "Your roles here don't allow working this incident.";

  return (
    <>
      <PageHeader
        crumbs={[{ label: "Incidents", to: "/incidents" }]}
        title={`${incidentName(i)}: ${i.spec.title}`}
        status={
          <span role="status">
            <IncidentStateText state={i.spec.status} /> <IncidentSeverityText severity={i.spec.severity} />
          </span>
        }
        actions={
          <>
            {steps.includes("take") && (
              <Guarded allowed={canWrite} label="Take" reason={noWrite}>
                <button type="button" className="button" disabled={take.busy} onClick={() => void take.run("POST", `/v1/incidents/${enc(id)}/status`, { take: true }, all)}>
                  {take.busy ? "Taking…" : "Take"}
                </button>
              </Guarded>
            )}
            {steps.includes("resolve") && (
              <Guarded allowed={canWrite} label="Resolve" reason={noWrite}>
                <button type="button" className="button" disabled={open === "resolve"} onClick={() => setOpen("resolve")}>
                  Resolve
                </button>
              </Guarded>
            )}
            {steps.includes("close") && (
              <Guarded allowed={canWrite} label="Close" reason={noWrite}>
                <button type="button" className={i.spec.status === "resolved" ? "button button--primary" : "button"} disabled={open === "close"} onClick={() => setOpen("close")}>
                  Close
                </button>
              </Guarded>
            )}
            {steps.includes("reopen") && (
              <Guarded allowed={canWrite} label="Reopen" reason={noWrite}>
                <button type="button" className="button" disabled={open === "reopen"} onClick={() => setOpen("reopen")}>
                  Reopen
                </button>
              </Guarded>
            )}
            {i.spec.status !== "closed" && (
              <Guarded allowed={canWrite} label="Edit" reason={noWrite}>
                <button type="button" className="button" disabled={open === "edit"} onClick={() => setOpen("edit")}>
                  Edit
                </button>
              </Guarded>
            )}
            <Guarded allowed={access.can(incidentActions.delete)} label="Delete" reason="Your roles here don't allow deleting incidents.">
              <button type="button" className="button" disabled={open === "delete"} onClick={() => setOpen("delete")}>
                Delete
              </button>
            </Guarded>
          </>
        }
        meta={<UpdatedLine at={updatedAt} now={now} />}
      />
      {take.failure && <Failure error={take.failure} what="You didn't take it." />}
      {open === "resolve" && <ResolveForm i={i} firing={firing.length} onDone={done} onCancel={() => setOpen(undefined)} />}
      {open === "close" && <CloseForm i={i} onDone={done} onCancel={() => setOpen(undefined)} />}
      {open === "reopen" && <StatusForm i={i} label="Reopen" body={{ status: "active" }} note="It goes back to active, and can take Alerts again." onDone={done} onCancel={() => setOpen(undefined)} />}
      {open === "edit" && <EditForm i={i} onDone={done} onCancel={() => setOpen(undefined)} />}
      {open === "delete" && (
        <DeleteConfirm
          target={{ kind: "Incident", id, name: incidentName(i) }}
          cascade
          noun="incident"
          note="Its comments go with it. Its Alerts stay, no longer in an incident."
          onDeleted={(approval) => navigate(approval ? `/approvals/${enc(approval)}` : "/incidents")}
          onCancel={() => setOpen(undefined)}
        />
      )}

      <section className="section" aria-labelledby="incident-facts">
        <h2 id="incident-facts" className="section-title">
          Summary
        </h2>
        {i.spec.description && <p className="text-block">{i.spec.description}</p>}
        <KeyValueList items={facts(i, now)} />
      </section>

      <IncidentAlerts i={i} access={access} places={places.data} now={now} onChanged={all} />
      <Affected i={i} related={timeline.data?.related} places={places.data} />
      <InvestigationPanel i={i} invs={invs} access={access} target={(s) => <ResourceLink scope={s} places={places.data} />} now={now} onChanged={all} />
      <IncidentChat i={i} access={access} target={(s) => <ResourceLink scope={s} places={places.data} />} now={now} />
      <PostmortemSection i={i} canWrite={canWrite} canDraft={access.can(investigationActions.write)} invs={invs.data} onSaved={() => (all(), invs.refresh())} />
      <Comments incidentId={id} comments={comments} access={access} actor={actor} now={now} onChanged={all} />
      <Timeline timeline={timeline} places={places.data} now={now} />
      <Deliveries i={i} now={now} />
      <ApiEquivalent request={{ method: "GET", path: `/v1/incidents/${id}` }} />
    </>
  );
}

/** Who opened it: an alert rule ("rule:<id>") or a principal. */
const openedBy = (s: string) => (s.startsWith("rule:") ? "an alert rule, from its Alert" : who(s));

function facts(i: Incident, now: Date): Array<[string, ReactNode]> {
  const at = (t: string) => `${new Date(t).toLocaleString()} (${formatAge(t, now)})`;
  const out: Array<[string, ReactNode]> = [
    ["Severity", <>{incidentSeverityWord[i.spec.severity]}{i.status.severityPinned ? " (set by a person: joining Alerts don't change it)" : " (from its Alerts until a person sets it)"}</>],
    ["Status", incidentStateWord[i.spec.status]],
    ["Owner", i.spec.owner ? who(i.spec.owner) : "Nobody yet"],
    ["Opened", `${at(i.status.openedAt)}${i.status.openedBy ? `, by ${openedBy(i.status.openedBy)}` : ""}`],
  ];
  if (i.status.resolvedAt) out.push(["Resolved", at(i.status.resolvedAt)]);
  if (i.spec.resolution?.summary) out.push(["Resolution", <span className="text-block">{i.spec.resolution.summary}</span>]);
  if (i.spec.resolution?.overrideReason) out.push(["Resolved while firing, because", <span className="text-block">{i.spec.resolution.overrideReason}</span>]);
  if (i.status.closedAt) out.push(["Closed", at(i.status.closedAt)]);
  if (i.spec.classification) out.push(["Classification", `${classificationWord[i.spec.classification]}${i.spec.classificationComment ? `: ${i.spec.classificationComment}` : ""}`]);
  out.push(["Where", ownerOf(i.metadata, "Project") ? "A Project's incident" : "A platform incident"]);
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
  const overrideError = submitted && firing > 0 && override.trim() === "" ? "An Alert is still firing: say why it's resolved anyway, or wait until it clears." : undefined;
  return (
    <StatusForm
      i={i}
      label="Resolve"
      body={resolveRequest(summary, override, firing > 0)}
      note={firing > 0 ? `${firing === 1 ? "An Alert is" : `${firing} Alerts are`} still firing. Resolving now needs a reason; the usual way is to wait until the symptom is gone.` : "Resolve once the symptom is gone. Closing comes after, with a classification."}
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
      note={resolved ? "Closing records what it was. It can be reopened later." : "Not resolved yet, so it closes only as a false or benign positive: there's nothing to fix. Otherwise resolve it first."}
      invalid={() => blocked}
      onDone={onDone}
      onCancel={onCancel}
    >
      <SelectField id="close-classification" label="Classification" hint={classificationHint[c]} value={c} onChange={(e) => setC(e.target.value as Classification)} options={offered.map((v) => ({ value: v, label: classificationWord[v] }))} />
      <TextField id="close-comment" label="Comment" hint="Optional." value={comment} maxLength={maxPostmortemText} onChange={(e) => setComment(e.target.value)} />
      {blocked && <Notice>A high-severity true positive closes only with a postmortem that has a summary and a root cause. Write it below first.</Notice>}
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
        hint="Once you set it, Alerts that join don't change it."
        value={severity}
        onChange={(e) => setSeverity(e.target.value as IncidentSeverity)}
        options={incidentSeverities.map((v) => ({ value: v, label: incidentSeverityWord[v] }))}
      />
      <TextField id="edit-owner" label="Owner" hint="A principal subject, such as person:pat. Take it yourself with Take." value={owner} maxLength={256} onChange={(e) => setOwner(e.target.value)} />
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
    [a.componentId && (places?.names.get(a.componentId) ?? a.componentId), a.environmentId && (places?.names.get(a.environmentId) ?? a.environmentId)].filter(Boolean).join(" · ") || "Platform";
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
        <p className="state-body">No Alerts. {isOpen(i.spec.status) ? "Add the ones it's about." : ""}</p>
      ) : (
        <div className="table-wrap">
          <table className="table">
            <caption className="visually-hidden">The incident's Alerts</caption>
            <thead>
              <tr>
                <th scope="col">Alert</th>
                <th scope="col">Severity</th>
                <th scope="col">State</th>
                <th scope="col">Where</th>
                <th scope="col">Started</th>
                <th scope="col">Joined</th>
                {canEdit && <th scope="col">Remove</th>}
              </tr>
            </thead>
            <tbody>
              {alerts.map((a) => (
                <tr key={a.alertId}>
                  <td>
                    <Link to={alertPath(a.alertId)}>{a.summary}</Link>
                  </td>
                  <td>
                    <SeverityText severity={a.severity} />
                  </td>
                  <td>{a.state === "firing" ? <StatusText kind="error">Firing</StatusText> : <StatusText kind="ok">Resolved</StatusText>}</td>
                  <td>{where(a)}</td>
                  <td>
                    <When at={a.startedAt} now={now} />
                  </td>
                  <td>
                    <When at={a.joinedAt} now={now} />
                    {a.byHand ? " (by hand)" : ""}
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
      {w.failure && <Failure error={w.failure} what="The Alert wasn't removed." />}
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
        <p className="field-hint">No other firing Alerts you can read.</p>
      ) : (
        <fieldset>
          <legend>Firing Alerts</legend>
          <div className="rows">
            {free.map((a) => (
              <label key={a.metadata.id} className="checkbox">
                <input type="checkbox" checked={picked.includes(a.metadata.id)} onChange={(e) => setPicked(e.target.checked ? [...picked, a.metadata.id] : picked.filter((x) => x !== a.metadata.id))} />
                {a.spec.summary} ({a.spec.componentId ? (places?.names.get(a.spec.componentId) ?? a.spec.componentId) : "Platform"}){a.status.incidentId ? ", in another incident" : ""}
              </label>
            ))}
          </div>
        </fieldset>
      )}
      {w.failure && <Failure error={w.failure} what="No Alert was added." />}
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

function Affected({ i, related, places }: { i: Incident; related: Scope[] | undefined; places: Places | undefined }) {
  const affected = i.status.affected ?? [];
  return (
    <section className="section" aria-labelledby="incident-affected">
      <h2 id="incident-affected" className="section-title">
        Affected resources
      </h2>
      {affected.length === 0 ? (
        <p className="state-body">None yet: they come from its Alerts, or are added by hand.</p>
      ) : (
        <ul className="plain-list" aria-label="Affected resources">
          {affected.map((s) => (
            <li key={`${s.kind}/${s.id}`}>
              <ResourceLink scope={s} places={places} />
            </li>
          ))}
        </ul>
      )}
      {related && related.length > 0 && (
        <>
          <h3 className="subsection-title">Related</h3>
          <p className="field-hint">What the affected components depend on, and what depends on them. Their changes are on the timeline too.</p>
          <ul className="plain-list" aria-label="Related resources">
            {related.map((s) => (
              <li key={`${s.kind}/${s.id}`}>
                <ResourceLink scope={s} places={places} />
              </li>
            ))}
          </ul>
        </>
      )}
    </section>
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
          <p>A runner drafts it from the timeline, the causes people accepted and the recommendations applied. Nothing is written to the incident until you save it in the editor.</p>
        </ActionConfirm>
      )}
      {drafting && !editing && <p className="field-hint">A draft is being written by AI. It shows here when it's ready.</p>}
      {draft && writable && !editing && (
        <Notice>
          <p>An AI draft from {new Date(draft.inv.status.finishedAt ?? draft.inv.status.requestedAt).toLocaleString()} is ready. It opens in the editor for you to check; nothing is saved until you save.</p>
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
        <p className="state-body">{writable ? "Not written yet. The timeline below is part of it." : "Written once the incident is resolved."}</p>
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
          <p className="field-hint">The timeline below is part of it.</p>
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
      {i.spec.severity === "high" && <p className="field-hint">A high-severity true positive closes only with a summary and a root cause.</p>}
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
        <p className="state-body">No comments yet.</p>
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
          <TextAreaField id="comment-new" label="Add a comment" hint="Plain text, shown as written." prose value={text} maxLength={maxCommentLength} onChange={(e) => setText(e.target.value)} />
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

/** The timeline, as the server builds it: Alerts, the Incident's changes, comments, and changes to what it affects. */
function Timeline({ timeline, places, now }: { timeline: Poll<IncidentTimeline>; places: Places | undefined; now: Date }) {
  const t = timeline.data;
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
          <p className="field-hint">
            From {new Date(t.from).toLocaleString()} (a day before it opened) to {new Date(t.to).toLocaleString()}. Changes to resources you can't read show only their kind and time.
          </p>
          {t.truncated && <Notice>More happened than one timeline reads; the latest entries are missing.</Notice>}
          {(t.omittedResources ?? 0) > 0 && <p className="field-hint">{t.omittedResources} more resources' changes weren't read: a timeline reads at most 50.</p>}
          {t.entries.length === 0 ? (
            <p className="state-body">Nothing yet.</p>
          ) : (
            <div className="table-wrap">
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
                  {t.entries.map((e, n) => (
                    <TimelineRow key={n} e={e} places={places} now={now} />
                  ))}
                </tbody>
              </table>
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
      <td>{e.actor ? `${who(e.actor)}${e.interface ? ` (${e.interface})` : ""}` : ""}</td>
    </tr>
  );
}

// ---- Notifications ----

function Deliveries({ i, now }: { i: Incident; now: Date }) {
  const channels = usePoll((s) => apiList<ChannelListItem>("/v1/notificationchannels", s), 60_000, "alert-channels");
  const ds = i.status.deliveries ?? [];
  const eventWord: Record<string, string> = { opened: "Opened", severityRaised: "Severity raised", reopened: "Reopened", resolved: "Resolved" };
  return (
    <section className="section" aria-labelledby="incident-deliveries">
      <h2 id="incident-deliveries" className="section-title">
        Notifications
      </h2>
      {ds.length === 0 ? (
        <p className="state-body">Nothing sent about it.</p>
      ) : (
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th scope="col">Channel</th>
                <th scope="col">Event</th>
                <th scope="col">State</th>
                <th scope="col">Last error</th>
                <th scope="col">When</th>
              </tr>
            </thead>
            <tbody>
              {ds.map((d, n) => {
                const w = deliveryWords({ ...d, event: "firing" });
                return (
                  <tr key={`${d.channelId}-${d.event}-${n}`}>
                    <td>{channels.data?.find((c) => c.metadata.id === d.channelId)?.metadata.name ?? d.channelId}</td>
                    <td>{eventWord[d.event] ?? d.event}</td>
                    <td>
                      <StatusText kind={w.kind}>{w.word}</StatusText>
                    </td>
                    <td>{d.lastError ?? ""}</td>
                    <td>
                      <When at={d.at} now={now} />
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}
