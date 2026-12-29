// The console's addresses (spec 035 plan decision 1). A Project is the root:
// what belongs to it is under /projects/{project}, and the environment looked
// at is ?env=, kept by every link inside the same Project.

const enc = encodeURIComponent;
const under = (base: string, section: string) => (section ? `${base}/${section}` : base);

export const projectPath = (project: string, section = "") => under(`/projects/${enc(project)}`, section);
export const applicationPath = (project: string, application: string, section = "") => under(`${projectPath(project)}/applications/${enc(application)}`, section);
export const componentPath = (project: string, application: string, component: string, section = "") => under(`${applicationPath(project, application)}/components/${enc(component)}`, section);

const lists = { secret: "secrets", node: "nodes" } as const;

/** Something with a menu of its own that a Project's list, or the platform's, leads to (spec 035 item 29). */
export interface Thing {
  kind: keyof typeof lists;
  id: string;
  /** Its own address, and the list's it's in. */
  base: string;
  list: string;
  /** Which of its pages: "" is the overview. */
  section: string;
}

/** A Secret's address: in its Project, or the platform's when it's in none. */
export const secretPath = (id: string, project?: string, section = "") => under(`${project ? projectPath(project) : ""}/secrets/${enc(id)}`, section);

/** A machine's address. */
export const nodePath = (id: string, section = "") => under(`/nodes/${enc(id)}`, section);

/** The Secret or machine an address opens, or undefined for any other page. */
export function thingOf(path: string): Thing | undefined {
  const at = /^((?:\/projects\/[^/]+)?\/([a-z]+))\/([^/]+)(?:\/(.+))?$/.exec(path);
  const kind = (Object.keys(lists) as Array<Thing["kind"]>).find((k) => lists[k] === at?.[2]);
  // A plan is about several machines, so it isn't one.
  return at && kind && !(kind === "node" && at[3] === "plans") ? { kind, id: decode(at[3]!), base: `${at[1]}/${at[3]}`, list: at[1]!, section: at[4] ?? "" } : undefined;
}

/** Where an address inside a Project is: its Project, and the Application and Component when it has them. */
export interface Place {
  project: string;
  application?: string;
  component?: string;
  /** What's after them: "" is the overview. */
  section: string;
}

/** The Project's place an address names, or undefined outside a Project. */
export function placeOf(path: string): Place | undefined {
  const s = path.split("/").filter(Boolean).map(decode);
  if (s[0] !== "projects" || !s[1] || s[1] === "new") return undefined;
  const place: Place = { project: s[1], section: "" };
  let at = 2;
  if (s[2] === "applications" && s[3] && s[3] !== "new") {
    place.application = s[3];
    at = 4;
    if (s[4] === "components" && s[5] && s[5] !== "new") {
      place.component = s[5];
      at = 6;
    }
  }
  place.section = s.slice(at).join("/");
  return place;
}

/** A path segment as text. A malformed one stays as written, so it's simply not found. */
export function decode(segment: string): string {
  try {
    return decodeURIComponent(segment);
  } catch {
    return segment;
  }
}

/**
 * Keeps the environment looked at while moving around one Project. An address
 * that names one keeps its own; "?env=" with nothing means all environments.
 */
export function keepEnvironment(to: string, here: { path: string; query: URLSearchParams }): string {
  const [rest, hash = ""] = splitOnce(to, "#");
  const [path, search = ""] = splitOnce(rest, "?");
  const target = placeOf(path);
  if (!target) return to;
  const q = new URLSearchParams(search);
  if (q.has("env")) {
    if (q.get("env") !== "") return to;
    q.delete("env");
  } else {
    const env = here.query.get("env");
    if (!env || placeOf(here.path)?.project !== target.project) return to;
    q.set("env", env);
  }
  const s = q.toString();
  return path + (s ? `?${s}` : "") + (hash ? `#${hash}` : "");
}

function splitOnce(s: string, sep: string): [string, string?] {
  const i = s.indexOf(sep);
  return i < 0 ? [s] : [s.slice(0, i), s.slice(i + 1)];
}
