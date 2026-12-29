import { ApiError, apiFetch, apiList } from "../../api/client";
import type { Application, Component, Environment } from "../../api/types";
import { RequestError } from "../../components/RequestError";
import { LoadingState } from "../../components/States";
import { Tabs } from "../../components/Tabs";
import { usePoll } from "../../hooks/usePoll";
import { ownerOf } from "../../lib/pipeline";
import { Link } from "../../lib/router";
import { ComponentAlerts } from "../Alerts";
import { CostReport } from "../costs/Report";
import { AppBuilds } from "./Builds";
import { AppConfiguration, AppVolumes } from "./Configuration";
import { appPath } from "./data";
import { AppDeployments } from "./Deployments";
import { LogsPage } from "./Logs";
import { MetricsPage, NeedsPackage, NetworkPage, TracesPage } from "./Observed";
import { AppOverview } from "./Overview";
import { AppSettings } from "./Settings";
import { TerminalPage } from "./Terminal";
import { AppVariables } from "./Variables";

const enc = encodeURIComponent;

export type Section = "" | "deployments" | "builds" | "configuration" | "variables" | "volumes" | "logs" | "metrics" | "traces" | "network" | "alerts" | "costs" | "terminal" | "settings";

/** An app's pages: they share the app itself, and each shows one thing. */
export function AppPage({ appId, id, section = "", env, item, page, deployment }: { appId: string; id: string; section?: Section; env?: string | undefined; item?: string | undefined; page?: string; deployment?: string }) {
  const comp = usePoll((s) => apiFetch<Component>("GET", `/v1/components/${enc(id)}`, undefined, s), 5_000, `comp-${id}`);
  const app = usePoll((s) => apiFetch<Application>("GET", `/v1/applications/${enc(appId)}`, undefined, s), 30_000, `comp-app-${appId}`);
  // What was read stays through a passing error: an open terminal or a half-filled form would go with it.
  const over = (p: typeof comp | typeof app) => (p.data === undefined || (p.error instanceof ApiError && [403, 404].includes(p.error.status)) ? p.error : undefined);
  const error = over(comp) ?? over(app);
  if (error) return <RequestError error={error} what="app" action={<Link to="/projects">All projects</Link>} />;
  if (!comp.data || !app.data) return <LoadingState what="the app" />;
  const c = comp.data;
  const a = app.data;
  const project = ownerOf(a.metadata, "Project");
  const common = { project, appId, comp: c };
  // Without a Project it can't run anywhere, so there's no more to it than this.
  const tabs = !project && (
    <Tabs
      label="App sections"
      base={appPath(undefined, appId, id)}
      current={section === "" || section === "builds" || section === "configuration" || section === "variables" ? section || "overview" : "overview"}
      tabs={[
        { id: "overview", label: "Overview" },
        { id: "builds", label: "Builds" },
        { id: "configuration", label: "Configuration", to: appPath(undefined, appId, id, "edit") },
        { id: "variables", label: "Variables" },
      ]}
    />
  );
  const shown = () => {
    if (section === "builds") return <AppBuilds {...common} item={item} page={page} />;
    if (section === "configuration") return <AppConfiguration {...common} deployment={deployment} />;
    if (project && section === "deployments") return <AppDeployments project={project} app={a} comp={c} />;
    if (section === "variables") return <AppVariables {...common} env={env} />;
    if (project && section === "volumes") return <AppVolumes comp={c} />;
    if (project && section === "settings") return <AppSettings project={project} app={a} comp={c} onSaved={comp.refresh} />;
    if (project) {
      const at = { project, app: a, comp: c, env, item };
      if (section === "logs") return <LogsPage {...at} />;
      if (section === "metrics") return <MetricsPage {...at} />;
      if (section === "traces") return <TracesPage {...at} />;
      if (section === "network") return <NetworkPage {...at} />;
      if (section === "terminal") return <TerminalPage {...at} />;
      if (section === "costs") return <CostReport place={{ project, application: appId, component: id, environment: env }} />;
      if (section === "alerts") return <AlertsPage project={project} comp={c} />;
    }
    return <AppOverview project={project} app={a} comp={c} env={env} updatedAt={comp.updatedAt} />;
  };
  return (
    <>
      {tabs}
      {shown()}
    </>
  );
}

/** An app's alerts. Its rules read stored metrics and logs, so they need the same package. */
function AlertsPage({ project, comp }: { project: string; comp: Component }) {
  const envs = usePoll((s) => apiList<Environment>(`/v1/environments?ownerId=${enc(project)}`, s), 60_000, `app-alert-envs-${project}`);
  return (
    <NeedsPackage title="Alerts" what="alerts">
      <ComponentAlerts comp={comp} envs={envs.data ?? []} />
    </NeedsPackage>
  );
}
