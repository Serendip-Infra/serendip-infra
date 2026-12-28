// What Incidents look like wherever they appear, and opening one (spec 028,
// spec 035 T012). Kept apart from an Incident's own page, so an Alert that
// names one doesn't load the investigation and the chat.
import { useState, type FormEvent } from "react";
import { apiFetch, apiList } from "../../api/client";
import type { Alert, Application, Component, Deployment, Environment, Incident, IncidentSeverity, IncidentState, Project, Scope } from "../../api/types";
import { ApiEquivalent } from "../../components/ApiEquivalent";
import { SelectField, TextAreaField, TextField } from "../../components/Field";
import { Guarded } from "../../components/Guarded";
import { RequestError } from "../../components/RequestError";
import { LoadingState } from "../../components/States";
import { StatusText, type StatusKind } from "../../components/Status";
import { usePermissions, type Access } from "../../hooks/usePermissions";
import { usePoll } from "../../hooks/usePoll";
import { incidentActions, incidentName, incidentSeverities, incidentSeverityWord, incidentStateWord, maxPostmortemText } from "../../lib/incidents";
import { projectPath } from "../../lib/addresses";
import { ownerOf } from "../../lib/pipeline";
import { Link, navigate } from "../../lib/router";
import { formatAge } from "../../lib/time";
import { compPath } from "../app/data";
import { Failure, useWrite } from "../common";

const enc = encodeURIComponent;
export const incidentPath = (id: string) => `/incidents/${enc(id)}`;

const severityKind: Record<IncidentSeverity, StatusKind> = { high: "error", medium: "warn", low: "unknown", informational: "unknown" };
const stateKind: Record<IncidentState, StatusKind> = { new: "warn", active: "progress", resolved: "ok", closed: "unknown" };

export function IncidentSeverityText({ severity }: { severity: IncidentSeverity }) {
  return <StatusText kind={severityKind[severity] ?? "unknown"}>{`${incidentSeverityWord[severity] ?? severity} severity`}</StatusText>;
}

export function IncidentStateText({ state }: { state: IncidentState }) {
  return <StatusText kind={stateKind[state] ?? "unknown"}>{incidentStateWord[state] ?? state}</StatusText>;
}

/** Names for the IDs Incidents carry: the Components, Applications and Environments the caller can read. */
export function usePlaces() {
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
export type Places = NonNullable<ReturnType<typeof usePlaces>["data"]>;

/** A Project by its name, leading to it; its ID for someone who may not read it. */
export function ProjectName({ id }: { id: string }) {
  const project = usePoll((s) => apiFetch<Project>("GET", `/v1/projects/${enc(id)}`, undefined, s), 60_000, `project-${id}`);
  if (project.data) return <Link to={projectPath(id)}>{project.data.metadata.name}</Link>;
  return <>{project.error ? "One you can't open" : "…"}</>;
}

/** A resource as a link where the console has a page for it, else its kind and name or ID. */
export function ResourceLink({ scope, places }: { scope: Scope; places: Places | undefined }) {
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

export function When({ at, now }: { at: string; now: Date }) {
  return (
    <time dateTime={at} title={new Date(at).toLocaleString()}>
      {formatAge(at, now)}
    </time>
  );
}

/**
 * NewIncidentForm opens an Incident by hand (spec 028 scope 3): in a
 * Project, or a platform Incident at "/", optionally from an Alert. A
 * projectId given, "" for the platform, is where it goes: it isn't asked.
 */
export function NewIncidentForm({ rootAccess, alert, projectId, onCancel }: { rootAccess?: Access; alert?: Alert; projectId?: string | undefined; onCancel: () => void }) {
  const projects = usePoll((s) => apiList<Project>("/v1/projects", s), 60_000, "incident-projects");
  const [title, setTitle] = useState(alert?.spec.summary ?? "");
  const [severity, setSeverity] = useState<IncidentSeverity>(alert ? ({ critical: "high", warning: "medium", info: "low" } as const)[alert.spec.severity] : "medium");
  const [description, setDescription] = useState("");
  const [chosen, setChosen] = useState<string>();
  const [submitted, setSubmitted] = useState(false);
  const w = useWrite();
  // A platform Incident (no Project) is decided at "/": offered only to those who can write there.
  const platformOk = rootAccess?.can(incidentActions.write) === true;
  // From an Alert, or inside a Project, where it goes is known already.
  const fixed = alert !== undefined || projectId !== undefined;
  const owner = fixed ? (projectId ?? "") : (chosen ?? projects.data?.[0]?.metadata.id ?? "");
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
      {alert && <p className="field-hint">From then on, the incident sends the notifications.</p>}
      {!fixed &&
        (projects.error ? (
          <RequestError error={projects.error} what="projects" />
        ) : !projects.data ? (
          <LoadingState what="projects" />
        ) : projectOptions.length === 0 ? (
          <p className="field-hint">There's no Project you can open one in.</p>
        ) : (
          <SelectField id="incident-project" label="Project" hint="Its roles decide who sees it." value={owner} onChange={(e) => setChosen(e.target.value)} options={projectOptions} />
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

/**
 * AlertIncident: the Incident an Alert is in, or opening one from it. Where
 * its app is, projectId, is "" for the platform and undefined until known.
 */
export function AlertIncident({ alert, projectId }: { alert: Alert; projectId: string | undefined }) {
  const id = alert.status.incidentId;
  const incident = usePoll((s) => (id ? apiFetch<Incident>("GET", `/v1/incidents/${enc(id)}`, undefined, s) : Promise.resolve(undefined)), 30_000, `alert-incident-${id ?? ""}`);
  const access = usePermissions(projectId ? { kind: "Project", id: projectId } : {});
  const [opening, setOpening] = useState(false);
  if (id) {
    if (incident.error) return <p className="field-hint">It's in an incident you can't open.</p>;
    if (!incident.data) return <LoadingState what="its incident" />;
    return (
      <p>
        Part of{" "}
        <Link to={incidentPath(id)}>
          {incidentName(incident.data)}: {incident.data.spec.title}
        </Link>{" "}
        <IncidentStateText state={incident.data.spec.status} />
      </p>
    );
  }
  if (projectId === undefined) return null;
  if (opening) return <NewIncidentForm alert={alert} projectId={projectId} onCancel={() => setOpening(false)} />;
  return (
    <p>
      <Guarded allowed={access.can(incidentActions.write)} label="Open an incident" reason="Your roles here don't allow opening incidents.">
        <button type="button" className="button" onClick={() => setOpening(true)}>
          Open an incident
        </button>
      </Guarded>
    </p>
  );
}
