// Incidents as a list with a side panel (spec 028; spec 035 T012): the
// platform's, a Project's, and the ones that affect an Application.
import { useState } from "react";
import { apiFetch, apiList } from "../../api/client";
import type { Incident, IncidentState, Project } from "../../api/types";
import { ApiEquivalent } from "../../components/ApiEquivalent";
import { KeyValueList } from "../../components/Data";
import { SelectField } from "../../components/Field";
import { Guarded } from "../../components/Guarded";
import { RequestError } from "../../components/RequestError";
import { PageHeader } from "../../components/Shell";
import { ItemTable, narrow, openItem, SidePanel, useSorted, WithPanel } from "../../components/SidePanel";
import { EmptyState, LoadingState } from "../../components/States";
import { StatusText } from "../../components/Status";
import { usePermissions } from "../../hooks/usePermissions";
import { useNow, usePoll } from "../../hooks/usePoll";
import { useSession } from "../../hooks/useSession";
import { countByStatus, firingAlerts, incidentActions, incidentName, incidentSeverities, incidentSeverityWord, incidentsOf, incidentStates, incidentStateWord, matchesStatus, nextSteps, who } from "../../lib/incidents";
import { ownerOf } from "../../lib/pipeline";
import { Link, useLocation } from "../../lib/router";
import { alertPath } from "../alerts/Alert";
import { Failure, useWrite } from "../common";
import { incidentPath, IncidentSeverityText, IncidentStateText, NewIncidentForm, When } from "./shared";

const enc = encodeURIComponent;
/** A page reads at most this many, newest first (the API's most). */
const most = 500;

/** Who's on it, in the reader's own terms. */
const onIt = (i: Incident, actor: string | undefined) => (!i.spec.owner ? "Nobody yet" : i.spec.owner === actor ? "You" : who(i.spec.owner));

export const IncidentsPage = () => <IncidentsIn />;
export const ProjectIncidents = ({ project }: { project: string }) => <IncidentsIn project={project} />;
export const ApplicationIncidents = ({ project, id }: { project: string; id: string }) => <IncidentsIn project={project} application={id} />;

/** Incidents by status (here, with counts), severity and owner (by the server). */
function IncidentsIn({ project, application }: { project?: string; application?: string }) {
  const { query } = useLocation();
  const status = query.get("status") ?? "open";
  const severity = query.get("severity") ?? "";
  const mine = query.get("owner") === "me";
  const item = query.get("item") ?? undefined;
  const actor = useSession().data?.actor;
  const params = new URLSearchParams();
  if (project) params.set("ownerId", project);
  if (severity) params.set("severity", severity);
  if (mine && actor) params.set("owner", actor);
  params.set("limit", String(most));
  const path = `/v1/incidents?${params}`;
  const known = !mine || actor !== undefined;
  const list = usePoll((s) => (known ? apiList<Incident>(path, s) : Promise.resolve(undefined)), 15_000, `incidents-${path}-${known}`);
  const access = usePermissions(project ? { kind: "Project", id: project } : {});
  // Across Projects, each says which one it's in.
  const projects = usePoll((s) => (project ? Promise.resolve([]) : apiList<Project>("/v1/projects", s)), 60_000, `incidents-projects-${project ? "one" : "all"}`).data;
  const inProject = (i: Incident) => {
    const name = projects?.find((p) => p.metadata.id === ownerOf(i.metadata, "Project"))?.metadata.name;
    return name ? `, ${name}` : "";
  };
  const [creating, setCreating] = useState(false);
  const now = useNow();
  const all = list.data && (application ? incidentsOf(list.data, "Application", application) : list.data);
  const counts = all && countByStatus(all);
  const { list: found, sort } = useSorted(
    all?.filter((i) => matchesStatus(i, status === "any" ? "" : status)) ?? [],
    {
      Incident: { by: (i) => i.spec.title },
      Status: { by: (i) => incidentStates.indexOf(i.spec.status) },
      "Who's on it": { by: (i) => onIt(i, actor) },
      Opened: { by: (i) => Date.parse(i.status.openedAt), time: true },
    },
    { heading: "Opened", desc: true },
  );
  const shown = all && found;
  const at = shown?.findIndex((i) => i.metadata.id === item) ?? -1;
  const count = (n: number | undefined) => (n === undefined ? "" : ` (${n})`);
  const openOne = (
    <button type="button" className="button button--primary" onClick={() => setCreating(true)} disabled={creating}>
      New incident
    </button>
  );
  return (
    <>
      <PageHeader
        title="Incidents"
        actions={
          project ? (
            <Guarded allowed={access.can(incidentActions.write)} label="New incident" reason="Your roles here don't allow opening incidents.">
              {openOne}
            </Guarded>
          ) : (
            openOne
          )
        }
      />
      {creating && <NewIncidentForm rootAccess={access} projectId={project} onCancel={() => setCreating(false)} />}
      <WithPanel
        panel={
          item && (
            <SidePanel label="Incident" at={at} total={shown?.length ?? 0} onMove={(to) => openItem(shown![to]!.metadata.id)} onClose={() => openItem(undefined)} fullPage={incidentPath(item)}>
              <IncidentLook key={item} id={item} listed={shown?.[at]} actor={actor} onChanged={list.refresh} />
            </SidePanel>
          )
        }
      >
        <div className="form-row filters">
          <SelectField
            id="incidents-status"
            label="Status"
            value={status}
            onChange={(e) => narrow("status", e.target.value === "open" ? "" : e.target.value)}
            options={[
              { value: "open", label: `Open${count(counts && counts.new + counts.active)}` },
              ...incidentStates.map((s: IncidentState) => ({ value: s, label: `${incidentStateWord[s]}${count(counts?.[s])}` })),
              { value: "any", label: `Any${count(all?.length)}` },
            ]}
          />
          <SelectField id="incidents-severity" label="Severity" value={severity} onChange={(e) => narrow("severity", e.target.value)} options={[{ value: "", label: "Any" }, ...incidentSeverities.map((v) => ({ value: v, label: incidentSeverityWord[v] }))]} />
          <SelectField
            id="incidents-owner"
            label="Who's on it"
            value={mine ? "me" : ""}
            onChange={(e) => narrow("owner", e.target.value)}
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
          <EmptyState title={status === "open" ? "No open incidents" : "No incidents match"}>{status === "open" && "A critical alert opens one, or you can."}</EmptyState>
        ) : (
          <ItemTable
            caption="Incidents"
            headings={["Incident", "Status", "Who's on it", "Opened"]}
            current={item}
            sort={sort}
            rows={shown.map((i) => ({
              id: i.metadata.id,
              title: i.spec.title,
              detail: `${incidentName(i)}, ${incidentSeverityWord[i.spec.severity].toLowerCase()} severity${inProject(i)}`,
              cells: [<IncidentStateText state={i.spec.status} />, onIt(i, actor), <When at={i.status.openedAt} now={now} />],
            }))}
          />
        )}
        {list.data && list.data.length >= most && <p className="field-hint">Only the newest {most} are read, and counted.</p>}
      </WithPanel>
      <ApiEquivalent request={{ method: "GET", path }} />
    </>
  );
}

/** The Incident beside its list. It's read by itself, so it stays right when the list no longer holds it. */
function IncidentLook({ id, listed, actor, onChanged }: { id: string; listed: Incident | undefined; actor: string | undefined; onChanged: () => void }) {
  const inc = usePoll((s) => apiFetch<Incident>("GET", `/v1/incidents/${enc(id)}`, undefined, s), 15_000, `incident-${id}`);
  const access = usePermissions({ kind: "Incident", id });
  const take = useWrite();
  const now = useNow();
  const i = inc.data ?? listed;
  if (inc.error && !inc.data) return <RequestError error={inc.error} what="incident" />;
  if (!i) return <LoadingState what="the incident" />;
  const alerts = i.status.alerts ?? [];
  const firing = firingAlerts(i).length;
  return (
    <>
      <h2 className="section-title">{i.spec.title}</h2>
      <p role="status" className="states">
        <IncidentStateText state={i.spec.status} /> <IncidentSeverityText severity={i.spec.severity} />
      </p>
      <div className="form-actions">
        <Link className="button button--primary" to={incidentPath(id)}>
          Open incident
        </Link>
        {nextSteps(i, actor).includes("take") && (
          <Guarded allowed={access.can(incidentActions.write)} label="Take it" reason="Your roles here don't allow working this incident.">
            <button type="button" className="button" disabled={take.busy} onClick={() => void take.run("POST", `/v1/incidents/${enc(id)}/status`, { take: true }, () => (inc.refresh(), onChanged()))}>
              Take it
            </button>
          </Guarded>
        )}
      </div>
      {take.failure && <Failure error={take.failure} what="You didn't take it." />}
      {i.spec.description && <p className="text-block">{i.spec.description}</p>}
      <KeyValueList
        items={[
          ["Number", incidentName(i)],
          ["Who's on it", onIt(i, actor)],
          ["Opened", <When at={i.status.openedAt} now={now} />],
          ...(i.spec.resolution?.summary ? ([["What stopped it", <span className="text-block">{i.spec.resolution.summary}</span>]] as Array<[string, React.ReactNode]>) : []),
        ]}
      />
      {alerts.length > 0 && (
        <>
          <h3 className="subsection-title">{firing > 0 ? `Alerts, ${firing} firing` : "Alerts"}</h3>
          <ul className="plain-list" aria-label="Its alerts">
            {alerts.slice(0, 5).map((a) => (
              <li key={a.alertId}>
                <StatusText kind={a.state === "firing" ? "error" : "ok"}>{a.state === "firing" ? "Firing" : "Resolved"}</StatusText> <Link to={alertPath(a.alertId)}>{a.summary}</Link>
              </li>
            ))}
          </ul>
          {alerts.length > 5 && <p className="field-hint">And {alerts.length - 5} more on its page.</p>}
        </>
      )}
    </>
  );
}
