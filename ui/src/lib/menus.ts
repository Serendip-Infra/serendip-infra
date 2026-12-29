// One menu per kind of resource (spec 035 items 29 and 30), as data: the
// same order everywhere, Overview and Activity first, then what belongs to
// it, then what watches it, then settings. What's set up once and rarely
// changed is under Settings, as tabs (item 55). The frame draws it, and
// shows an entry once its page exists.
import type { IconName } from "../components/Icon";
import { applicationPath, componentPath, projectPath, type Place, type Thing } from "./addresses";

export type MenuKind = "platform" | "project" | "application" | "component" | "node" | "secret";

export interface Entry {
  label: string;
  icon: IconName;
  /** An address for the platform's menu; for a resource, what comes after its own. */
  to: string;
  /** The page shows only the environment chosen in the switch. Without it the page covers all of them, and says so. */
  follows?: true;
}

const start: Entry[] = [
  { label: "Overview", icon: "overview", to: "" },
  { label: "Activity", icon: "activity", to: "activity" },
  { label: "Access control", icon: "person", to: "access" },
];
const secrets: Entry = { label: "Secrets", icon: "secret", to: "secrets" };
const volumes: Entry = { label: "Volumes", icon: "disk", to: "volumes" };
const alerts: Entry = { label: "Alerts", icon: "bell", to: "alerts" };
const incidents: Entry = { label: "Incidents", icon: "alert", to: "incidents" };
const delivery: Entry = { label: "Delivery", icon: "delivery", to: "delivery", follows: true };
const costs: Entry = { label: "Costs", icon: "cost", to: "costs" };
const settings: Entry = { label: "Settings", icon: "settings", to: "settings" };
const general: Entry = { ...settings, label: "General" };

export const menus: Record<MenuKind, Entry[][]> = {
  platform: [
    [
      { label: "Home", icon: "home", to: "/" },
      { label: "Projects", icon: "overview", to: "/projects" },
    ],
    [
      { label: "Alerts", icon: "bell", to: "/alerts" },
      { label: "Incidents", icon: "alert", to: "/incidents" },
      { label: "Approvals", icon: "approve", to: "/approvals" },
      { label: "Activity", icon: "activity", to: "/activity" },
    ],
    [
      { label: "People", icon: "person", to: "/people" },
      { label: "Groups", icon: "people", to: "/groups" },
    ],
    [
      { label: "Nodes", icon: "node", to: "/nodes" },
      { label: "Packages", icon: "app", to: "/packages" },
      { label: "Backup", icon: "disk", to: "/backup" },
      { label: "Costs", icon: "cost", to: "/costs" },
      { label: "Templates", icon: "template", to: "/templates" },
    ],
    [{ label: "Settings", icon: "settings", to: "/settings/notifications" }],
  ],
  project: [
    [{ ...start[0]!, follows: true }, start[1]!],
    [{ label: "Apps", icon: "app", to: "applications" }, secrets, { ...volumes, follows: true }],
    [{ ...alerts, follows: true }, incidents, delivery, { ...costs, follows: true }],
    [settings],
  ],
  application: [start.slice(0, 2), [{ label: "Topology", icon: "network", to: "topology" }, secrets], [{ label: "Logs", icon: "list", to: "logs", follows: true }, alerts, incidents, delivery, costs], [settings]],
  component: [
    [{ ...start[0]!, follows: true }, start[1]!],
    [
      { label: "Deployments", icon: "delivery", to: "deployments" },
      { label: "Builds", icon: "build", to: "builds" },
    ],
    [{ label: "Logs", icon: "list", to: "logs", follows: true }, { label: "Metrics", icon: "chart", to: "metrics", follows: true }, { label: "Traces", icon: "activity", to: "traces", follows: true }, { label: "Network", icon: "network", to: "network", follows: true }, alerts, { ...costs, follows: true }],
    [{ label: "Terminal", icon: "terminal", to: "terminal", follows: true }, settings],
  ],
  node: [start.slice(0, 2), [volumes], [alerts], [settings]],
  secret: [start, [{ label: "Used by", icon: "app", to: "uses" }], [{ label: "Reads", icon: "list", to: "reads" }], [settings]],
};

/** The tabs of Settings, for each kind that has them. Their addresses are their own. */
export const settingsTabs: Partial<Record<MenuKind, Entry[]>> = {
  project: [general, { ...start[2]!, follows: true }],
  application: [general, start[2]!],
  component: [general, { label: "Configuration", icon: "list", to: "configuration" }, { label: "Variables", icon: "secret", to: "variables", follows: true }, volumes, start[2]!],
};

export const kindOf = (p: Place): "project" | "application" | "component" => (p.component ? "component" : p.application ? "application" : "project");

/** An entry's address. */
export function entryPath(e: Entry, p: Place | undefined, thing?: Thing): string {
  if (thing) return e.to ? `${thing.base}/${e.to}` : thing.base;
  if (!p) return e.to;
  if (p.component) return componentPath(p.project, p.application!, p.component, e.to);
  return p.application ? applicationPath(p.project, p.application, e.to) : projectPath(p.project, e.to);
}

/** An environment's own settings are part of Configuration. */
const sectionOf = (p: Place) => (p.section.endsWith("/configure") ? "configuration" : p.section.split("/")[0]);

/** The tab of Settings a page is, if it's one of them. One Secret or Volume of a Project is a page of its own. */
export const tabOf = (p: Place) => settingsTabs[kindOf(p)]?.find((t) => t.to === sectionOf(p));

/** Whether path is entry's page, or one below it. */
export function isCurrent(e: Entry, path: string, p: Place | undefined, thing?: Thing): boolean {
  if (thing) return thing.section.split("/")[0] === e.to;
  if (p) return sectionOf(p) === e.to || (e === settings && tabOf(p) !== undefined);
  return e.to === "/" ? path === "/" : path.split("/")[1] === e.to.split("/")[1];
}
