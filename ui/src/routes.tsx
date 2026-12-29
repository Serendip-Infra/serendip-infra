// Which page an address opens (spec 035 plan decision 1). The frame, Home
// and a Project's overview are in the first load; every other area loads on
// demand, and early when a link to it is pointed at (decision 5).
import { useEffect, type ReactNode } from "react";
import { placeOf, projectPath } from "./lib/addresses";
import { area } from "./lib/lazy";
import { modern, withQuery } from "./lib/oldAddresses";
import { parseScopeParam } from "./lib/permissions";
import { match, navigate, onPrefetch } from "./lib/router";
import { NotFound } from "./screens/common";
import { InProject } from "./screens/InProject";
import { findAccess, findApplication, findBackup, findOwner, findSecret, findVolume, Moved } from "./screens/Moved";
import { Home } from "./screens/Home";
import { ProjectList } from "./screens/Projects";
import { ProjectOverviewPage } from "./screens/project/Overview";

const access = area(() => import("./screens/AccessPage"));
const AccessPage = access.page((m) => m.AccessPage);
const activity = area(() => import("./screens/Activity"));
const ActivityPage = activity.page((m) => m.ActivityPage);
const ActivityDetail = activity.page((m) => m.ActivityDetail);
const ai = area(() => import("./screens/AISettings"));
const AISettingsPage = ai.page((m) => m.AISettingsPage);
const projectSettings = area(() => import("./screens/project/Settings"));
const ProjectSettings = projectSettings.page((m) => m.ProjectSettings);
const insights = area(() => import("./screens/Insights"));
const DeliveryReport = insights.page((m) => m.DeliveryReport);
const alerts = area(() => import("./screens/alerts/List"));
const AlertsPage = alerts.page((m) => m.AlertsPage);
const ProjectAlerts = alerts.page((m) => m.ProjectAlerts);
const alert = area(() => import("./screens/alerts/Alert"));
const AlertDetail = alert.page((m) => m.AlertDetail);
const alertRules = area(() => import("./screens/Alerts"));
const PlatformRules = alertRules.page((m) => m.PlatformRules);
const apps = area(() => import("./screens/application/pages"));
const ApplicationPage = apps.page((m) => m.ApplicationPage);
const GroupSettings = apps.page((m) => m.GroupSettings);
const ApplicationList = apps.page((m) => m.ApplicationList);
const ProjectApplications = apps.page((m) => m.ProjectApplications);
const appLogs = area(() => import("./screens/application/Logs"));
const ApplicationLogs = appLogs.page((m) => m.ApplicationLogs);
const appAlerts = area(() => import("./screens/application/Alerts"));
const ApplicationAlertsPage = appAlerts.page((m) => m.ApplicationAlertsPage);
const appDelivery = area(() => import("./screens/application/Delivery"));
const ApplicationDelivery = appDelivery.page((m) => m.ApplicationDelivery);
const appCosts = area(() => import("./screens/application/Costs"));
const ApplicationCosts = appCosts.page((m) => m.ApplicationCosts);
const approvals = area(() => import("./screens/Approvals"));
const ApprovalList = approvals.page((m) => m.ApprovalList);
const ApprovalDetail = approvals.page((m) => m.ApprovalDetail);
const comps = area(() => import("./screens/app/pages"));
const AppPage = comps.page((m) => m.AppPage);
const newApp = area(() => import("./screens/NewApp"));
const NewApp = newApp.page((m) => m.NewApp);
const PickProject = newApp.page((m) => m.PickProject);
const newProject = area(() => import("./screens/NewProject"));
const NewProject = newProject.page((m) => m.NewProject);
const costs = area(() => import("./screens/Costs"));
const CostsPage = costs.page((m) => m.CostsPage);
const ProjectCosts = costs.page((m) => m.ProjectCosts);
const https = area(() => import("./screens/HTTPSSettings"));
const HTTPSSettingsPage = https.page((m) => m.HTTPSSettingsPage);
const incidents = area(() => import("./screens/incidents/List"));
const IncidentsPage = incidents.page((m) => m.IncidentsPage);
const ProjectIncidents = incidents.page((m) => m.ProjectIncidents);
const ApplicationIncidents = incidents.page((m) => m.ApplicationIncidents);
const incident = area(() => import("./screens/Incidents"));
const IncidentDetail = incident.page((m) => m.IncidentDetail);
const nodes = area(() => import("./screens/Nodes"));
const NodesPage = nodes.page((m) => m.NodesPage);
const NodeDetail = nodes.page((m) => m.NodeDetail);
const NodeVolumes = nodes.page((m) => m.NodeVolumes);
const PlanDetail = nodes.page((m) => m.PlanDetail);
const notifications = area(() => import("./screens/Notifications"));
const NotificationsPage = notifications.page((m) => m.NotificationsPage);
const platform = area(() => import("./screens/Platform"));
const PackagesPage = platform.page((m) => m.PackagesPage);
const PlatformPage = platform.page((m) => m.PlatformPage);
const backup = area(() => import("./screens/PlatformBackup"));
const PlatformBackupPage = backup.page((m) => m.PlatformBackupPage);
const PlatformBackupDetail = backup.page((m) => m.PlatformBackupDetail);
const PlatformRestorePage = backup.page((m) => m.PlatformRestorePage);
const people = area(() => import("./screens/People"));
const PeopleList = people.page((m) => m.PeopleList);
const AddPerson = people.page((m) => m.AddPerson);
const PersonPage = people.page((m) => m.PersonPage);
const groups = area(() => import("./screens/Groups"));
const GroupList = groups.page((m) => m.GroupList);
const GroupPage = groups.page((m) => m.GroupPage);
const account = area(() => import("./screens/Account"));
const AccountPage = account.page((m) => m.AccountPage);
const secrets = area(() => import("./screens/Secrets"));
const SecretList = secrets.page((m) => m.SecretList);
const SecretPage = secrets.page((m) => m.SecretPage);
const secretsSettings = area(() => import("./screens/SecretsSettings"));
const SecretsSettingsPage = secretsSettings.page((m) => m.SecretsSettingsPage);
const protection = area(() => import("./screens/Protection"));
const ProtectionPage = protection.page((m) => m.ProtectionPage);
const finish = area(() => import("./screens/SetupFinish"));
const SetupFinishPage = finish.page((m) => m.SetupFinishPage);
const storage = area(() => import("./screens/Storage"));
const VolumesPage = storage.page((m) => m.VolumesPage);
const VolumeDetail = storage.page((m) => m.VolumeDetail);
const BackupDetail = storage.page((m) => m.BackupDetail);
const vaults = area(() => import("./screens/BackupVaults"));
const NewVault = vaults.page((m) => m.NewVault);
const VaultDetail = vaults.page((m) => m.VaultDetail);
const templates = area(() => import("./screens/Templates"));
const TemplateGallery = templates.page((m) => m.TemplateGallery);
const TemplateDetail = templates.page((m) => m.TemplateDetail);
const CreateFromTemplate = templates.page((m) => m.CreateFromTemplate);
const topology = area(() => import("./screens/Topology"));
const ApplicationTopology = topology.page((m) => m.ApplicationTopology);

type Params = Record<string, string>;
interface Route {
  at: string;
  area?: { prefetch: () => void };
  show: (p: Params, q: URLSearchParams) => ReactNode;
}

const app = "/projects/:p/applications/:a";
const comp = `${app}/components/:c`;

/** A link may fill in the add form (spec 036: a deployment's identity). */
function principalIn(q: URLSearchParams) {
  const id = q.get("principal");
  return q.get("principalType") === "workload" && id ? ({ type: "workload", id } as const) : undefined;
}

/** The pages of an Application and of its Components, at a base address: a Project's, or the old one for an Application without a Project. */
const applicationRoutes = (app: string): Route[] => [
  { at: app, area: apps, show: (p) => <ApplicationPage project={p.p} id={p.a!} /> },
  { at: `${app}/topology`, area: topology, show: (p) => <ApplicationTopology id={p.a!} /> },
  { at: `${app}/components/:c`, area: comps, show: (p, q) => <AppPage appId={p.a!} id={p.c!} env={q.get("env") ?? undefined} section={q.get("tab") === "builds" ? "builds" : ""} item={q.get("item") ?? undefined} /> },
  { at: `${app}/components/:c/deployments/:id/configure`, area: comps, show: (p) => <AppPage appId={p.a!} id={p.c!} section="configuration" deployment={p.id!} /> },
  { at: `${app}/components/:c/builds`, area: comps, show: (p, q) => <AppPage appId={p.a!} id={p.c!} section="builds" item={q.get("item") ?? undefined} /> },
  { at: `${app}/components/:c/variables`, area: comps, show: (p, q) => <AppPage appId={p.a!} id={p.c!} section="variables" env={q.get("env") ?? undefined} /> },
  { at: `${app}/components/:c/builds/:b`, area: comps, show: (p) => <AppPage appId={p.a!} id={p.c!} section="builds" page={p.b!} /> },
];

/** A Secret's pages, in its Project or the platform's own. */
function secretRoutes(at: string, wrap: (page: ReactNode, id: string, section: string, q: URLSearchParams) => ReactNode): Route[] {
  const pages = (["", "uses", "reads"] as const).map((section): Route => ({ at: section ? `${at}/${section}` : at, area: secrets, show: (p, q) => wrap(<SecretPage id={p.id!} project={p.p} section={section} />, p.id!, section, q) }));
  return [...pages, { at: `${at}/activity`, area: activity, show: (p, q) => wrap(<ActivityPage scope={{ kind: "Secret", id: p.id! }} project={p.p} />, p.id!, "activity", q) }, { at: `${at}/access`, area: access, show: (p, q) => wrap(<AccessPage scope={{ kind: "Secret", id: p.id! }} initial={principalIn(q)} />, p.id!, "access", q) }];
}

/** The form for a new app, or for the template chosen in it. */
const making = (p: Params, q: URLSearchParams) => {
  const at = { project: p.p!, application: p.a, env: q.get("env") ?? undefined };
  const template = q.get("template");
  return template ? <CreateFromTemplate key={template} id={template} {...at} /> : <NewApp {...at} />;
};

// An app can't be made in an Application without a Project: its page says so.
const withoutProject: Route[] = [
  { at: "/applications/:a/components/new", area: apps, show: (p) => <ApplicationPage project={undefined} id={p.a!} /> },
  ...applicationRoutes("/applications/:a"), { at: "/applications/:a/components/:c/edit", area: comps, show: (p) => <AppPage appId={p.a!} id={p.c!} section="configuration" /> },
];

export const routes: Route[] = [
  { at: "/", show: () => <Home /> },
  { at: "/projects", show: () => <ProjectList /> },
  { at: "/projects/new", area: newProject, show: () => <NewProject /> },
  { at: "/projects/:p", show: (p, q) => <ProjectOverviewPage id={p.p!} env={q.get("env") ?? undefined} /> },
  { at: "/projects/:p/access", area: access, show: (p, q) => <AccessPage scope={q.get("env") ? { kind: "Environment", id: q.get("env")! } : { kind: "Project", id: p.p! }} initial={principalIn(q)} /> },
  { at: "/projects/:p/activity", area: activity, show: (p) => <ActivityPage scope={{ kind: "Project", id: p.p! }} project={p.p} /> },
  { at: "/projects/:p/secrets", area: secrets, show: (p) => <SecretList project={p.p!} /> },
  ...secretRoutes("/projects/:p/secrets/:id", (page) => page),
  { at: "/projects/:p/volumes", area: storage, show: (p, q) => <VolumesPage project={p.p!} env={q.get("env") ?? undefined} tab={q.get("tab") ?? "volumes"} /> },
  { at: "/projects/:p/volumes/backups/:id", area: storage, show: (p) => <BackupDetail id={p.id!} project={p.p!} /> },
  { at: "/projects/:p/volumes/:id", area: storage, show: (p) => <VolumeDetail id={p.id!} project={p.p!} /> },
  { at: "/projects/:p/settings", area: projectSettings, show: (p) => <ProjectSettings id={p.p!} /> },
  { at: "/projects/:p/applications", area: apps, show: (p) => <ProjectApplications project={p.p!} /> },
  { at: "/projects/:p/applications/new", area: newApp, show: making },
  { at: `${app}/components/new`, area: newApp, show: making },
  { at: `${app}/logs`, area: appLogs, show: (p, q) => <ApplicationLogs project={p.p!} id={p.a!} env={q.get("env") ?? undefined} /> },
  { at: `${app}/alerts`, area: appAlerts, show: (p) => <ApplicationAlertsPage project={p.p!} id={p.a!} /> },
  { at: `${app}/incidents`, area: incidents, show: (p) => <ApplicationIncidents project={p.p!} id={p.a!} /> },
  { at: `${app}/delivery`, area: appDelivery, show: (p, q) => <ApplicationDelivery project={p.p!} id={p.a!} env={q.get("env") ?? undefined} /> },
  { at: `${app}/costs`, area: appCosts, show: (p) => <ApplicationCosts project={p.p!} id={p.a!} /> },
  { at: "/projects/:p/alerts", area: alerts, show: (p, q) => <ProjectAlerts project={p.p!} env={q.get("env") ?? undefined} /> },
  { at: "/projects/:p/incidents", area: incidents, show: (p) => <ProjectIncidents project={p.p!} /> },
  {
    at: "/projects/:p/costs",
    area: costs,
    show: (p, q) => <ProjectCosts id={p.p!} env={q.get("env") ?? undefined} />,
  },
  {
    at: "/projects/:p/delivery",
    area: insights,
    show: (p, q) => <DeliveryReport project={p.p!} env={q.get("env") ?? undefined} />,
  },
  ...applicationRoutes(app),
  { at: `${app}/settings`, area: apps, show: (p) => <GroupSettings project={p.p!} id={p.a!} /> },
  { at: `${app}/activity`, area: activity, show: (p) => <ActivityPage scope={{ kind: "Application", id: p.a! }} project={p.p} /> },
  { at: `${comp}/activity`, area: activity, show: (p) => <ActivityPage scope={{ kind: "Component", id: p.c! }} project={p.p} /> },
  { at: `${app}/access`, area: access, show: (p, q) => <AccessPage scope={{ kind: "Application", id: p.a! }} initial={principalIn(q)} /> },
  { at: `${app}/secrets`, area: secrets, show: (p) => <SecretList project={p.p!} application={p.a!} /> },
  { at: `${comp}/access`, area: access, show: (p, q) => <AccessPage scope={{ kind: "Component", id: p.c! }} initial={principalIn(q)} /> },
  ...(["deployments", "configuration", "volumes", "logs", "metrics", "traces", "network", "alerts", "costs", "terminal", "settings"] as const).map(
    (section): Route => ({ at: `${comp}/${section}`, area: comps, show: (p, q) => <AppPage appId={p.a!} id={p.c!} section={section} env={q.get("env") ?? undefined} item={q.get("item") ?? undefined} /> }),
  ),

  { at: "/applications", area: apps, show: () => <ApplicationList /> },
  { at: "/applications/new", area: newApp, show: () => <PickProject title="New app" to={(p) => projectPath(p, "applications/new")} /> },
  { at: "/templates", area: templates, show: () => <TemplateGallery /> },
  { at: "/templates/:id", area: templates, show: (p) => <TemplateDetail id={p.id!} /> },
  { at: "/templates/:id/create", area: newApp, show: (p) => <PickProject title="New app from a template" to={(project) => withQuery(projectPath(project, "applications/new"), new URLSearchParams({ template: p.id! }))} /> },
  {
    at: "/access",
    area: access,
    show: (_p, q) => {
      const scope = parseScopeParam(q.get("scope"));
      if (!scope) return <NotFound />;
      const page = <AccessPage scope={scope} initial={principalIn(q)} />;
      const moves = scope.kind && scope.id && ["Application", "Component", "Environment", "Secret"].includes(scope.kind);
      return moves ? (
        <Moved from={`/access?${q}`} find={findAccess(scope.kind!, scope.id!, q)}>
          {page}
        </Moved>
      ) : (
        page
      );
    },
  },
  {
    at: "/secrets",
    area: secrets,
    show: (_p, q) => {
      const owner = q.get("owner");
      return owner ? (
        <Moved from={`/secrets?${q}`} find={findOwner(owner)}>
          <SecretList application={owner} />
        </Moved>
      ) : (
        <SecretList />
      );
    },
  },
  ...secretRoutes("/secrets/:id", (page, id, section, q) => (
    <Moved from={`/secrets/${id}/${section}?${q}`} find={findSecret(id, section, q)}>
      {page}
    </Moved>
  )),
  { at: "/volumes", area: storage, show: (_p, q) => <VolumesPage tab={q.get("tab") ?? "volumes"} /> },
  { at: "/volumes/vaults/new", area: vaults, show: () => <NewVault /> },
  { at: "/volumes/vaults/:id", area: vaults, show: (p) => <VaultDetail id={p.id!} /> },
  {
    at: "/volumes/backups/:id",
    area: storage,
    show: (p) => (
      <Moved from={`/volumes/backups/${p.id}`} find={findBackup(p.id!)}>
        <BackupDetail id={p.id!} />
      </Moved>
    ),
  },
  {
    at: "/volumes/:id",
    area: storage,
    show: (p) => (
      <Moved from={`/volumes/${p.id}`} find={findVolume(p.id!)}>
        <VolumeDetail id={p.id!} />
      </Moved>
    ),
  },
  { at: "/costs", area: costs, show: (_p, q) => <CostsPage tab={q.get("tab") ?? "overview"} /> },
  { at: "/setup/finish", area: finish, show: () => <SetupFinishPage /> },
  { at: "/settings/platform", area: platform, show: () => <PlatformPage /> },
  { at: "/packages", area: platform, show: () => <PackagesPage /> },
  { at: "/backup", area: backup, show: () => <PlatformBackupPage /> },
  { at: "/backup/restore", area: backup, show: () => <PlatformRestorePage /> },
  { at: "/backup/:id", area: backup, show: (p) => <PlatformBackupDetail id={p.id!} /> },
  { at: "/nodes", area: nodes, show: (_p, q) => <NodesPage tab={q.get("tab") ?? "machines"} /> },
  { at: "/nodes/plans/:id", area: nodes, show: (p) => <PlanDetail id={p.id!} /> },
  { at: "/nodes/:id", area: nodes, show: (p) => <NodeDetail id={p.id!} /> },
  { at: "/nodes/:id/activity", area: activity, show: (p) => <ActivityPage scope={{ kind: "Node", id: p.id! }} /> },
  { at: "/nodes/:id/volumes", area: nodes, show: (p) => <NodeVolumes id={p.id!} /> },
  { at: "/people", area: people, show: () => <PeopleList /> },
  { at: "/people/new", area: people, show: () => <AddPerson /> },
  { at: "/people/:id", area: people, show: (p) => <PersonPage key={p.id} id={p.id!} /> },
  { at: "/groups", area: groups, show: () => <GroupList /> },
  { at: "/groups/:id", area: groups, show: (p) => <GroupPage key={p.id} id={p.id!} /> },
  { at: "/account", area: account, show: () => <AccountPage /> },
  { at: "/activity", area: activity, show: () => <ActivityPage /> },
  { at: "/activity/:id", area: activity, show: (p) => <ActivityDetail id={p.id!} /> },
  { at: "/approvals", area: approvals, show: () => <ApprovalList /> },
  { at: "/approvals/:id", area: approvals, show: (p) => <ApprovalDetail id={p.id!} /> },
  { at: "/alerts", area: alerts, show: () => <AlertsPage /> },
  { at: "/alerts/rules", area: alertRules, show: () => <PlatformRules /> },
  { at: "/alerts/:id", area: alert, show: (p) => <AlertDetail id={p.id!} /> },
  { at: "/incidents", area: incidents, show: () => <IncidentsPage /> },
  { at: "/incidents/:id", area: incident, show: (p) => <IncidentDetail id={p.id!} /> },
  { at: "/settings/notifications", area: notifications, show: () => <NotificationsPage /> },
  { at: "/settings/ai", area: ai, show: () => <AISettingsPage /> },
  { at: "/settings/secrets", area: secretsSettings, show: () => <SecretsSettingsPage /> },
  { at: "/settings/domain", area: https, show: () => <HTTPSSettingsPage /> },
  { at: "/settings/protection", area: protection, show: () => <ProtectionPage /> },
];

/** The first route that matches, written before a more general one. */
export function find(list: Route[], path: string): { route: Route; params: Params } | undefined {
  for (const route of list) {
    const params = match(route.at, path);
    if (params) return { route, params };
  }
  return undefined;
}

onPrefetch((path) => (find(routes, path) ?? find(withoutProject, path))?.route.area?.prefetch());

/** Whether an address has a page: the menus show only what does. */
export const opens = (to: string) => find(routes, to.split(/[?#]/, 1)[0]!) !== undefined;

export function Routes({ path, query }: { path: string; query: URLSearchParams }) {
  const here = withQuery(path, query);
  const now = modern(here, path);
  useEffect(() => {
    if (now !== here) navigate(now, { replace: true });
  }, [now, here]);
  if (now !== here) return null;

  const found = find(routes, path);
  if (found) {
    const page = found.route.show(found.params, query);
    const place = placeOf(path);
    return place ? (
      <InProject key={`${place.project}/${place.application ?? ""}/${place.component ?? ""}`} place={place} env={query.get("env") ?? undefined}>
        {page}
      </InProject>
    ) : (
      page
    );
  }
  const old = find(withoutProject, path);
  if (!old) return <NotFound />;
  return (
    <Moved key={here} from={here} find={findApplication(old.params.a!, path, query)}>
      {old.route.show(old.params, query)}
    </Moved>
  );
}
