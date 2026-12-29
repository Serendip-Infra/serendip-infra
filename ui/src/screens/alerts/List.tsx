// Alerts as a list with a side panel (spec 035 T012): the platform's, a
// Project's, and the ones firing on an Application's and an app's own page.
import { type ReactNode } from "react";
import { apiFetch, apiList } from "../../api/client";
import type { Alert, Component, Environment, NodeResource, Project, ProjectOverview } from "../../api/types";
import { ApiEquivalent } from "../../components/ApiEquivalent";
import { AvailabilityGate } from "../../components/Availability";
import { SelectField } from "../../components/Field";
import { RequestError } from "../../components/RequestError";
import { PageHeader } from "../../components/Shell";
import { ItemTable, narrow, openItem, SidePanel, useSorted, WithPanel } from "../../components/SidePanel";
import { EmptyState, LoadingState } from "../../components/States";
import { useOptional } from "../../hooks/useOptional";
import { useNow, usePoll } from "../../hooks/usePoll";
import { useSession } from "../../hooks/useSession";
import { severities, severityWord } from "../../lib/alerts";
import { availability } from "../../lib/health";
import { who } from "../../lib/incidents";
import { ownerOf } from "../../lib/pipeline";
import { Link, useLocation } from "../../lib/router";
import type { SortColumns } from "../../lib/sort";
import { formatAge } from "../../lib/time";
import { alertPath, AlertLook, AlertStateText } from "./Alert";

const enc = encodeURIComponent;
/** How many a list asks for; more than this is said, never left out silently. */
const most = 200;

/** Where an Alert's app is, from names already known; "" when they aren't. */
function placeWords(a: Alert, names: Map<string, string>): string {
  const comp = a.spec.componentId && names.get(a.spec.componentId);
  const env = a.spec.environmentId && names.get(a.spec.environmentId);
  if (a.spec.nodeId) return `the machine ${names.get(a.spec.nodeId) ?? a.spec.nodeId}`;
  if (!a.spec.componentId) return "the platform";
  return [comp || "an app", env && `in ${env}`].filter(Boolean).join(" ");
}

const alertColumns: SortColumns<Alert> = {
  Alert: { by: (a) => a.spec.summary },
  // Firing is what's waited on.
  State: { by: (a) => (a.status.state === "firing" ? 0 : 1) },
  Started: { by: (a) => Date.parse(a.status.startedAt), time: true },
};

/** AlertsBeside lists Alerts, and shows the chosen one beside them. children are what else is on the page. */
export function AlertsBeside({ alerts, names, caption, onChanged, children }: { alerts: Alert[]; names: Map<string, string>; caption: string; onChanged: () => void; children?: (table: ReactNode) => ReactNode }) {
  const now = useNow();
  const item = useLocation().query.get("item") ?? undefined;
  const actor = useSession().data?.actor;
  const { list, sort } = useSorted(alerts, alertColumns, { heading: "Started", desc: true });
  const at = list.findIndex((a) => a.metadata.id === item);
  const table = list.length > 0 && (
    <ItemTable
      caption={caption}
      headings={["Alert", "State", "Started"]}
      current={item}
      sort={sort}
      rows={list.map((a) => ({
        id: a.metadata.id,
        title: a.spec.summary,
        detail: `${severityWord[a.spec.severity] ?? a.spec.severity}, ${placeWords(a, names)}`,
        cells: [
          <>
            <AlertStateText alert={a} />
            {a.status.acknowledged && <span className="cell-detail">{a.status.acknowledged.by === actor ? "You're on it" : `${who(a.status.acknowledged.by)} is on it`}</span>}
          </>,
          <time dateTime={a.status.startedAt} title={new Date(a.status.startedAt).toLocaleString()}>
            {formatAge(a.status.startedAt, now)}
          </time>,
        ],
      }))}
    />
  );
  return (
    <WithPanel
      panel={
        item && (
          <SidePanel label="Alert" at={at} total={list.length} onMove={(to) => openItem(list[to]!.metadata.id)} onClose={() => openItem(undefined)} fullPage={alertPath(item)}>
            <AlertLook key={item} id={item} listed={list[at]} onChanged={onChanged} />
          </SidePanel>
        )
      }
    >
      {children ? children(table) : table}
    </WithPanel>
  );
}

/** A page of Alerts, by state and severity. scope is what the server narrows them by. */
function AlertsIn({ scope, names, actions, nothing }: { scope: Record<string, string>; names: Map<string, string>; actions?: ReactNode; nothing: ReactNode }) {
  const { query } = useLocation();
  const state = query.get("state") ?? "firing";
  const severity = query.get("severity") ?? "";
  const params = new URLSearchParams({ ...scope, ...(state !== "any" ? { state } : {}), ...(severity ? { severity } : {}), limit: String(most) });
  const path = `/v1/alerts?${params}`;
  const alerts = usePoll((s) => apiList<Alert>(path, s), 15_000, `alerts-${path}`);
  return (
    <>
      <PageHeader title="Alerts" actions={actions} />
      <AlertsBeside alerts={alerts.data ?? []} names={names} caption="Alerts" onChanged={alerts.refresh}>
        {(table) => (
          <>
            <div className="form-row filters">
              <SelectField
                id="alerts-state"
                label="State"
                value={state}
                onChange={(e) => narrow("state", e.target.value)}
                options={[
                  { value: "firing", label: "Firing" },
                  { value: "resolved", label: "Resolved" },
                  { value: "any", label: "Any" },
                ]}
              />
              <SelectField id="alerts-severity" label="Severity" value={severity} onChange={(e) => narrow("severity", e.target.value)} options={[{ value: "", label: "Any" }, ...severities.map((v) => ({ value: v, label: severityWord[v] }))]} />
            </div>
            {alerts.error ? (
              <RequestError error={alerts.error} what="alerts" />
            ) : !alerts.data ? (
              <LoadingState what="alerts" />
            ) : alerts.data.length === 0 ? (
              severity === "" && state === "firing" ? nothing : <EmptyState title="No alerts match" />
            ) : (
              table
            )}
            {alerts.data && alerts.data.length >= most && <p className="field-hint">Only the newest {most} are listed. Choose a severity to see the others.</p>}
          </>
        )}
      </AlertsBeside>
      <ApiEquivalent request={{ method: "GET", path }} />
    </>
  );
}

const nothingFiring = <EmptyState title="Nothing is firing">Alerts show up here when a rule finds a problem.</EmptyState>;

/** AlertsPage: every Alert the caller can read; the bell and Home lead here. */
export function AlertsPage() {
  // Names for the Components and Environments the caller can read.
  const names = usePoll(
    async (s) => {
      const [comps, envs, projects, machines] = await Promise.all([
        apiList<Component>("/v1/components", s),
        apiList<Environment>("/v1/environments", s),
        apiList<Project>("/v1/projects", s),
        apiList<NodeResource>("/v1/nodes", s).catch(() => []),
      ]);
      const names = new Map<string, string>([...comps, ...envs, ...projects, ...machines].map((r) => [r.metadata.id, r.metadata.name] as [string, string]));
      // Across Projects, an environment's name says little without its Project's.
      for (const e of envs) {
        const project = names.get(ownerOf(e.metadata, "Project") ?? "");
        if (project) names.set(e.metadata.id, `${e.metadata.name}, ${project}`);
      }
      return names;
    },
    60_000,
    "alerts-places",
  );
  return (
    <AlertsIn
      scope={{}}
      names={names.data ?? new Map()}
      nothing={nothingFiring}
      actions={
        <Link className="button" to="/alerts/rules">
          Platform rules
        </Link>
      }
    />
  );
}

/** ProjectAlerts: a Project's Alerts, in the environment chosen in the switch. */
export function ProjectAlerts({ project, env }: { project: string; env: string | undefined }) {
  const overview = usePoll((s) => apiFetch<ProjectOverview>("GET", `/v1/projects/${enc(project)}/overview`, undefined, s), 15_000, `project-overview-${project}`);
  const opt = useOptional("observability");
  const o = overview.data;
  // Nothing firing means little while nothing is measured.
  const blind = opt.loaded && availability(opt.readiness) !== "ready";
  return (
    <AlertsIn
      scope={{ projectId: project, ...(env ? { environmentId: env } : {}) }}
      names={new Map([...(o?.components ?? []), ...(o?.environments ?? [])].map((x) => [x.id, x.name] as [string, string]))}
      nothing={blind ? <AvailabilityGate title="Watching apps" id="alerts-package" readiness={opt.readiness} packageName={opt.packageName} what="alerts" /> : nothingFiring}
    />
  );
}
