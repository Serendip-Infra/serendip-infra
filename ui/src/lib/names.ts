// Addresses with names in them (spec 035 item 50). Inside, the console's
// addresses hold IDs (addresses.ts); the browser shows
//
//   /projects/shop/development/apps/web/logs
//   /projects/{p}/applications/{a}/components/{c}/logs?env={e}   the same, inside
//
// The names come from what pages read anyway. Names aren't unique, except an
// app's in its group, so one that two things share, or that reads as
// something else, stays an ID. An address with IDs always opens.
import { apiFetch, apiList, onRead } from "../api/client";
import type { Project, ProjectOverview } from "../api/types";
import { decode } from "./addresses";

interface App {
  id: string;
  name: string;
  group: string;
}
interface Known {
  envs: Map<string, string>;
  groups: Map<string, string>;
  apps: App[];
}

let on = false;
let projects = new Map<string, string>();
const inside = new Map<string, Known>();
/** Names something had while this tab was open: Back still leads to it once it's renamed. */
const before = new Map<string, string>();
let changed = () => {};

const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
/** What may follow a Project in an address, so no environment is shown by such a name. */
const sections = new Set(["access", "activity", "alerts", "applications", "apps", "costs", "delivery", "groups", "incidents", "new", "overview", "secrets", "settings", "volumes"]);

/** The one with this name, "several", or undefined. */
function idOf(names: Iterable<[string, string]>, name: string): string | undefined {
  const found = [...names].filter(([, n]) => n === name);
  return found.length > 1 ? "several" : found[0]?.[0];
}
/** The name to show for id: its own, when it leads back to it. */
const shown = (names: Iterable<[string, string]>, id: string) => {
  const list = [...names];
  const name = list.find(([x]) => x === id)?.[1];
  return name && !uuid.test(name) && !sections.has(name) && idOf(list, name) === id ? name : id;
};

const same = (a: Map<string, string>, b: Map<string, string>) => a.size === b.size && [...a].every(([k, v]) => b.get(k) === v);

function learnProjects(list: Project[]) {
  const now = new Map(list.map((p) => [p.metadata.id, p.metadata.name]));
  if (same(now, projects)) return;
  for (const [id, name] of projects) before.set(name, id);
  projects = now;
  changed();
}
function learnInside(o: ProjectOverview) {
  const now: Known = { envs: new Map(o.environments.map((e) => [e.id, e.name])), groups: new Map(o.applications.map((a) => [a.id, a.name])), apps: o.components.map((c) => ({ id: c.id, name: c.name, group: c.application })) };
  const was = inside.get(o.id);
  if (was && same(was.envs, now.envs) && same(was.groups, now.groups) && JSON.stringify(was.apps) === JSON.stringify(now.apps)) return;
  for (const [id, name] of [...(was?.envs ?? []), ...(was?.groups ?? [])]) before.set(`${o.id}/${name}`, id);
  inside.set(o.id, now);
  changed();
}

function heard(path: string, answer: unknown) {
  if (path === "/v1/projects" && Array.isArray(answer)) learnProjects(answer as Project[]);
  else if (/^\/v1\/projects\/[^/]+\/overview$/.test(path) && answer) learnInside(answer as ProjectOverview);
}

/** Turns names on; the router is told when an address could read better. */
export function showNames(whenChanged: () => void) {
  on = true;
  changed = whenChanged;
  onRead(heard);
}
/** For tests: as if just opened, without names. */
export function forgetNames() {
  on = false;
  projects = new Map();
  inside.clear();
  before.clear();
  changed = () => {};
  onRead(() => {});
}

const enc = encodeURIComponent;
const split = (address: string): [string[], URLSearchParams, string] => {
  const [rest, hash] = address.split("#", 2) as [string, string?];
  const [path, search] = rest.split("?", 2) as [string, string?];
  return [path.split("/").filter(Boolean).map(decode), new URLSearchParams(search ?? ""), hash ? `#${hash}` : ""];
};
const join = (s: string[], q: URLSearchParams, hash: string) => `/${s.map(enc).join("/")}${q.size > 0 ? `?${q}` : ""}${hash}`;

/** The address to show for one inside. What isn't known by name yet stays an ID. */
export function outward(address: string): string {
  const [s, q, hash] = split(address);
  if (!on || s[0] !== "projects" || !s[1] || s[1] === "new") return address;
  const known = inside.get(s[1]);
  const out = ["projects", shown(projects, s[1])];
  const env = q.get("env");
  if (env && known?.envs.has(env)) {
    out.push(shown(known.envs, env));
    q.delete("env");
  }
  let rest = s.slice(2);
  if (rest[0] === "applications") {
    const [, group, components, app, ...after] = rest;
    if (!group || group === "new") rest = ["apps", ...rest.slice(1)];
    else {
      const own = known?.apps.find((a) => a.id === app);
      const inGroup = ["groups", shown(known?.groups ?? [], group)];
      if (components !== "components" || !app) rest = [...inGroup, ...rest.slice(2)];
      else if (app === "new") rest = [...inGroup, "apps", "new"];
      else {
        const name = own && shown(known!.apps.map((a) => [a.id, a.name]), app);
        if (name && name !== app) rest = ["apps", name, ...after];
        // Another app here has its name: its group tells them apart.
        else rest = [...inGroup, "apps", own ? shown(known!.apps.filter((a) => a.group === own.group).map((a) => [a.id, a.name]), app) : app, ...after];
      }
    }
  }
  return join([...out, ...rest], q, hash);
}

/** The address inside for one shown; "unknown" while a name in it isn't known, "several" when more than one thing has it. */
export function inward(address: string): string | { missing: "unknown" | "several"; project?: string } {
  const [s, q, hash] = split(address);
  if (!on || s[0] !== "projects" || !s[1] || s[1] === "new") return address;
  const project = uuid.test(s[1]) ? s[1] : (idOf(projects, s[1]) ?? before.get(s[1]));
  if (!project) return { missing: "unknown" };
  if (project === "several") return { missing: "several" };
  let rest = s.slice(2);
  const known = inside.get(project);
  let missing: "unknown" | "several" | undefined;
  const find = (names: Iterable<[string, string]> | undefined, name: string) => {
    if (uuid.test(name)) return name;
    const id = idOf(names ?? [], name) ?? before.get(`${project}/${name}`);
    if (!id || id === "several") missing ??= id ? "several" : "unknown";
    return id ?? "";
  };
  if (rest[0] && !sections.has(rest[0])) q.set("env", find(known?.envs, rest.shift()!));
  const pairs = (list: App[] | undefined) => list?.map((a): [string, string] => [a.id, a.name]);
  if (rest[0] === "apps") {
    const name = rest[1];
    if (!name || name === "new") rest[0] = "applications";
    else {
      const app = find(pairs(known?.apps), name);
      const group = known?.apps.find((a) => a.id === app)?.group;
      if (!group) missing ??= "unknown";
      rest = ["applications", group ?? "", "components", app, ...rest.slice(2)];
    }
  } else if (rest[0] === "groups" && rest[1]) {
    const group = find(known?.groups, rest[1]);
    const app = rest[2] === "apps" ? rest[3] : undefined;
    rest = app ? ["applications", group, "components", app === "new" ? app : find(pairs(known?.apps.filter((a) => a.group === group)), app), ...rest.slice(4)] : ["applications", group, ...rest.slice(2)];
  }
  if (missing) return { missing, project };
  return join(["projects", project, ...rest], q, hash);
}

/** Reads the names address needs, then says what it opens. */
export async function lookUp(address: string, signal: AbortSignal): Promise<ReturnType<typeof inward>> {
  let to = inward(address);
  if (typeof to === "object" && !to.project) {
    learnProjects(await apiList<Project>("/v1/projects", signal));
    to = inward(address);
  }
  if (typeof to === "object" && to.project) {
    learnInside(await apiFetch<ProjectOverview>("GET", `/v1/projects/${enc(to.project)}/overview`, undefined, signal));
    to = inward(address);
  }
  return to;
}

/** What outward would still like to know about the address inside, so a page opened by its IDs gets its names. */
export function namesWanted(address: string): string[] {
  const [s] = split(address);
  if (!on || s[0] !== "projects" || !s[1] || s[1] === "new") return [];
  return [...(projects.has(s[1]) ? [] : ["/v1/projects"]), ...(inside.has(s[1]) ? [] : [`/v1/projects/${enc(s[1])}/overview`])];
}
