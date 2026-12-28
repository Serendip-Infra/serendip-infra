// Addresses the console had before spec 035. They're in messages already sent
// and in bookmarks, so they lead to the new ones for good. Most say enough by
// themselves; one that names an Application but no Project has its owner
// looked up first (screens/Moved.tsx).
import { applicationPath, componentPath, decode, placeOf, projectPath } from "./addresses";

/** The Projects of Applications met so far, so a link to one is right at once. */
const projects = new Map<string, string>();
export const rememberProject = (application: string, project: string) => void projects.set(application, project);
export const forgetProjects = () => projects.clear();

/** A Component's old tabs. "runtime" held its logs, "observability" its metrics. */
const componentTabs: Record<string, string> = { deploy: "deployments", runtime: "logs", builds: "builds", observability: "metrics" };
const projectTabs: Record<string, string> = { costs: "costs", insights: "delivery" };

/** The new address of an old path under /applications/{application}, in project. */
export function inProject(project: string, path: string, query = new URLSearchParams()): string {
  const [, app = "", ...rest] = path.split("/").filter(Boolean).map(decode);
  const q = new URLSearchParams(query);
  if (rest[0] !== "components") return withQuery(applicationPath(project, app, rest.map(encodeURIComponent).join("/")), q);
  if (!rest[1] || rest[1] === "new") return withQuery(applicationPath(project, app, rest.join("/")), q);
  const [, comp, ...after] = rest;
  let section = after.map(encodeURIComponent).join("/");
  if (section === "edit") section = "configuration";
  if (section === "secrets") section = "variables";
  if (section === "") {
    section = componentTabs[q.get("tab") ?? ""] ?? "";
    q.delete("tab");
  }
  return withQuery(componentPath(project, app, comp!, section), q);
}

/** The new address for to, or to itself when it's current or needs its Project looked up. */
export function modern(to: string, herePath = ""): string {
  const i = to.indexOf("?");
  const path = i < 0 ? to : to.slice(0, i);
  const q = new URLSearchParams(i < 0 ? "" : to.slice(i + 1));
  const s = path.split("/").filter(Boolean).map(decode);
  const rest = (n: number) => s.slice(n).map((x) => "/" + encodeURIComponent(x)).join("");

  if (s[0] === "applications" && s[1] === "templates") return withQuery("/templates" + rest(2), q);
  if (s[0] === "applications" && s[1] && s[1] !== "new") {
    const here = placeOf(herePath);
    const project = here?.application === s[1] ? here.project : projects.get(s[1]);
    return project ? inProject(project, path, q) : to;
  }
  // An app's Secrets page is part of its Variables since spec 035 T053.
  if (s[0] === "projects" && s[2] === "applications" && s[4] === "components" && s[6] === "secrets" && s.length === 7) return withQuery(componentPath(s[1]!, s[3]!, s[5]!, "variables"), q);
  if (s[0] === "projects" && s.length === 2 && projectTabs[q.get("tab") ?? ""]) {
    const section = projectTabs[q.get("tab")!]!;
    q.delete("tab");
    return withQuery(projectPath(s[1]!, section), q);
  }
  if (path === "/platform") return withQuery("/settings/platform", q);
  if (path === "/platform/restore") return withQuery("/backup/restore", q);
  if (s[0] === "platform" && s[1] === "backup") return withQuery("/backup" + rest(2), q);
  if (path === "/access") {
    const [kind, id] = (q.get("scope") ?? "").split("/");
    q.delete("scope");
    if (kind === "Project" && id) return withQuery(projectPath(id, "access"), q);
    if (kind === "Application" && id && projects.has(id)) return withQuery(applicationPath(projects.get(id)!, id, "access"), q);
  }
  return to;
}

export function withQuery(path: string, q: URLSearchParams): string {
  const s = q.toString();
  return s ? `${path}?${s}` : path;
}
