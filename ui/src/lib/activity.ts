// Activity in words (spec 035 T023): what an entry of GET /v1/activity did,
// who did it, through what, and what changed. Nothing here decides who may see
// an entry or a value: the server left out what this person may not.
import type { ActivityChange, ActivityEntry, ProjectOverview } from "../api/types";
import { applicationPath, componentPath, nodePath, projectPath, secretPath } from "./addresses";
import { bytesText, volumePath } from "./volumes";

/** What's known by name on the page, to say instead of IDs. */
export interface Known {
  names: Map<string, string>;
  /** A Deployment's environment and app. */
  runs: Map<string, { environment: string; component: string }>;
  /** An app's group. */
  groups: Map<string, string>;
  /** A release's number in its app's history. */
  versions: Map<string, number>;
}

export function knownFrom(entries: ActivityEntry[], inside?: ProjectOverview, others: Array<{ metadata: { id: string; name: string } }> = []): Known {
  const k: Known = { names: new Map(), runs: new Map(), groups: new Map(), versions: new Map() };
  for (const e of entries) if (e.resource?.id && e.resource.name) k.names.set(e.resource.id, e.resource.name);
  for (const o of others) k.names.set(o.metadata.id, o.metadata.name);
  if (!inside) return k;
  if (inside.name) k.names.set(inside.id, inside.name);
  for (const x of [...inside.environments, ...inside.applications, ...inside.components]) k.names.set(x.id, x.name);
  for (const c of inside.components) k.groups.set(c.id, c.application);
  for (const d of inside.deployments) {
    k.runs.set(d.id, { environment: d.environment, component: d.component });
    for (const r of [{ release: d.release, version: d.version }, d.rollingOut, ...(d.history ?? [])]) if (r?.release && r.version) k.versions.set(r.release, r.version);
  }
  return k;
}

const kindWords: Record<string, string> = {
  Component: "app",
  Application: "group",
  RoleAssignment: "access",
  RoleDefinition: "role",
  ProviderInstance: "provider settings",
  RecoveryPoint: "backup",
  PlatformRecoveryPoint: "platform backup",
  PlatformBackupPolicy: "platform backup schedule",
  BackupPolicy: "backup schedule",
  InsightsSettings: "cost settings",
  SecretsSettings: "secrets settings",
  AISettings: "AI settings",
  AIConnection: "AI connection",
  SMTPServer: "mail server",
  HTTPS: "domain and certificates",
  Setup: "setup",
  JoinInvitation: "invitation",
  TopologyPlan: "node plan",
  NodeCredential: "credential of node",
  PlatformProtection: "the cluster's protection",
  ClusterCredential: "Serendip's certificate in the cluster",
  SignInPage: "the sign-in page",
  IdentityCredential: "Serendip's credential at the identity provider",
  IdentitySetup: "what Serendip set up at the identity provider",
};

/** "AlertRule" is "alert rule"; a Component is an app, as everywhere in the console. */
export const kindWord = (kind: string) => kindWords[kind] ?? kind.replace(/([a-z])([A-Z])/g, "$1 $2").toLowerCase();

const uuid = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i;
const capital = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
/** Its kind and name, without a name that says nothing. */
const thing = (kind: string, name: string | undefined) => (name && !uuid.test(name) && name !== kindWord(kind) ? `${kindWord(kind)} ${name}` : kindWord(kind));

const nameOf = (e: ActivityEntry, k: Known) => e.resource?.name ?? (e.resource?.id ? k.names.get(e.resource.id) : undefined);
const change = (e: ActivityEntry, field: string) => e.changes?.find((c) => c.field === field);

/** What an Approval's name asks for: "delete Project/<name or ID>". */
function asked(e: ActivityEntry, k: Known): string {
  const m = /^(\w+) (\w+)\/(.+)$/.exec(e.resource?.name ?? "");
  return m ? `${m[1]} ${thing(m[2]!, k.names.get(m[3]!) ?? m[3])}` : "do something";
}

function approvalTitle(e: ActivityEntry, k: Known): string {
  if (e.verb === "create") return e.result === "needsApproval" ? `Asked to ${asked(e, k)}` : e.result === "refused" ? "Tried to ask for an approval" : `Recorded the approval to ${asked(e, k)}`;
  const to = change(e, "status.phase")?.to;
  return e.result === "done" && (to === "Approved" || to === "Rejected") ? `${to} the request to ${asked(e, k)}` : `${e.result === "refused" ? "Tried to change" : "Changed"} the request to ${asked(e, k)}`;
}

/** An entry in a few words, without who and when: "Changed app web". */
export function titleOf(e: ActivityEntry, k: Known): string {
  const kind = e.resource?.kind;
  if (kind === "Approval") return approvalTitle(e, k);
  const what = kind ? thing(kind, nameOf(e, k)) : "the platform's settings";
  if (kind === "RoleAssignment" && e.result === "refused") return e.verb === "delete" ? "Tried to take access away" : "Tried to give access";
  if (e.result === "refused") return e.verb === "action" ? `Tried something with ${what}` : `Tried to ${{ create: "create", update: "change", delete: "delete", read: "read", session: "open a terminal in" }[e.verb]} ${what}`;
  if (e.result === "needsApproval") return `Asked to change ${what}`;
  const name = nameOf(e, k);
  if (kind === "Deployment" && name && !uuid.test(name)) {
    if (e.verb === "create") return `Deployed app ${name}`;
    if (e.verb === "delete") return `Removed app ${name} from where it ran`;
    if (change(e, "spec.release")) return `Changed the version of app ${name}`;
  }
  if (onlyOrder(e)) return `${orderText(e.changes!, k)[0]?.[0] === "The order before" ? "Removed" : "Changed"} the promotion order of ${what}`;
  if (kind === "RoleAssignment" && e.verb === "create") return "Gave access";
  if (kind === "RoleAssignment" && e.verb === "delete") return "Took access away";
  if (kind === "Secret" && e.verb === "read") return `Read the value of ${what}`;
  if (kind === "Secret" && e.verb === "update" && change(e, "status.valueVersion")) return `Set the value of ${what}`;
  if (e.verb === "session") return `${change(e, "terminal.endedBecause") ? "Closed" : "Opened"} a terminal in ${what}`;
  return `${{ create: "Created", update: "Changed", delete: "Deleted", action: "Updated", read: "Read" }[e.verb]} ${what}`;
}

/** Where it happened, when the entry's own name doesn't say: a Deployment's environment. */
export function placeText(e: ActivityEntry, k: Known): string {
  const run = e.resource?.kind === "Deployment" ? k.runs.get(e.resource.id ?? "") : undefined;
  const env = run?.environment ?? owner(e, "Environment");
  const name = env && k.names.get(env);
  return name ? `In ${name}` : "";
}
function owner(e: ActivityEntry, kind: string): string | undefined {
  for (const c of e.changes ?? []) {
    if (c.field !== "owners") continue;
    const v = c.to ?? c.from;
    if (typeof v === "string" && v.startsWith(`${kind}/`)) return v.slice(kind.length + 1);
  }
  return undefined;
}

/** A name for an actor: "alex", "claude-code", "Serendip". An agent's own long ID is left out; the details have it. */
export function actorName(actor: string, me?: string): string {
  if (me && actor === me) return "You";
  if (actor === "serendipd" || actor.startsWith("system:")) return "Serendip";
  if (actor.startsWith("node:")) return `Serendip on ${actor.slice(5)}`;
  if (actor.startsWith("agent:")) return actor.slice(6).split("/")[0]!;
  return actor.replace(/^person:/, "");
}

/** What the actor is, and for whom an agent acted: "AI agent, for sam". */
export function actorDetail(e: ActivityEntry, me?: string): string {
  if (e.actorType === "agent") {
    const sponsor = e.sponsor && !uuid.test(e.sponsor) ? actorName(e.sponsor, me) : "";
    return sponsor ? `AI agent, for ${sponsor === "You" ? "you" : sponsor}` : "AI agent";
  }
  return e.actorType === "other" ? "API key or tool" : "";
}

const interfaces: Record<string, string> = { console: "Console", cli: "Command line", mcp: "AI assistant (MCP)", http: "API" };
export const interfaceOptions = Object.entries(interfaces).map(([value, label]) => ({ value, label }));
export function interfaceText(e: ActivityEntry): string {
  const name = e.interface.replace(/ \(declared\)$/, "");
  return interfaces[name] ?? (e.actorType === "serendip" || name === "core" ? "Serendip itself" : name);
}

const scopeText = (s: string, k: Known): string => {
  if (s === "/") return "the platform";
  const [kind, id] = s.split("/") as [string, string?];
  const name = k.names.get(id ?? "");
  return name ? thing(kind, name) : `${/^[aeiou]/i.test(kindWord(kind)) ? "an" : "a"} ${kindWord(kind)}`;
};

export interface DecisionWords {
  text: string;
  /** The permission that was missing. */
  missing?: string;
  /** The Approval behind it. */
  approval?: string;
}

/** The decision behind an entry in words (core/policy's Decision.Describe). Undefined for one this doesn't know: the details show it as it is. */
export function decisionWords(e: ActivityEntry, k: Known): DecisionWords | undefined {
  const d = e.decision ?? "";
  let m = /^deny: missing (\S+) at ([^\s,;:]+)/.exec(d);
  if (m) return { text: `No role that allows it on ${scopeText(m[2]!, k)}`, missing: m[1]! };
  const approval = e.resource?.kind === "Approval" && e.resource.id ? { approval: e.resource.id } : {};
  if (d.startsWith("needsApproval:")) return { text: "It needs a person's approval", ...approval };
  m = /^approved: (\S+) by (\S+)/.exec(d);
  if (m) return { text: m[2] === "policy" ? "Own roles, recorded as an approval" : `Approved by ${actorName(m[2]!.replace(/;$/, ""))}`, approval: m[1]! };
  m = /^allow: (.+?) \([^)]*\) at ([^\s,;:]+)/.exec(d);
  if (m) return { text: `${m[1]} on ${scopeText(m[2]!, k)}`, ...approval };
  return undefined;
}

const fieldWords: Record<string, string> = {
  name: "Name",
  owners: "Belongs to",
  "spec.image": "Image",
  "spec.source.repository": "Repository",
  "spec.source.branch": "Branch",
  "spec.source.path": "Folder",
  "spec.source.dockerfile": "Dockerfile",
  "spec.source.homePage": "Home page",
  "spec.source.autoBuild": "Builds by itself",
  "spec.release": "Version",
  "status.release": "Running version",
  "spec.component": "App",
  "spec.production": "Production",
  "spec.terminals": "Terminals allowed",
  "terminal.session": "Terminal",
  "terminal.instance": "Instance",
  "terminal.container": "Container",
  "terminal.endedBecause": "Ended because",
  "terminal.seconds": "Open for, in seconds",
  "terminal.processesMayRemain": "What it started may still run",
  "status.phase": "State",
  "status.valueVersion": "Value, version",
  "spec.principal.id": "Who",
  "spec.principal.type": "Who, type",
  "spec.roleDefinitionId": "Role",
  "spec.scope": "Where",
  "spec.action.verb": "Asked for",
  "spec.action.target": "Of",
  "spec.action.cascade": "With what's in it",
  "spec.reason": "Reason",
  "status.decision.byPolicy": "Allowed by own roles",
  "spec.sizeBytes": "Size",
  "spec.schedule.at": "Schedule: time",
  "spec.workloadAudit": "Recording apps' secret reads",
  "spec.mask.emails": "Hide email addresses from AI",
  "spec.mask.publicIPs": "Hide public IP addresses from AI",
  "spec.mask.tokens": "Hide tokens from AI",
  "spec.keep": "Backups kept",
  "spec.enabled": "On",
  "spec.identity.type": "Identity",
  mode: "Setting",
  inCluster: "In the cluster",
};

/** One of a list, by what it is: "spec.secretFiles.files[db]" is "Secret file db". */
const oneOf: Record<string, string> = {
  ports: "Port",
  volumes: "Volume",
  "secretFiles.files": "Secret file",
  secretEnv: "Variable",
  dependencies: "Connection",
  thresholds: "Threshold",
  nodeLinks: "Machine",
};
const plain = (s: string) => s.replace(/(Secret)?Ids?$/, "").replace(/([a-z])([A-Z])/g, "$1 $2").toLowerCase();

/** What a field belongs to and which part of it: "Port http" and "number", or "Image" and nothing. */
function fieldParts(field: string): [string, string | undefined] {
  const known = fieldWords[field];
  if (known) return [known, undefined];
  const f = field.replace(/^(spec|status)\./, "").replace(/^overrides\./, "");
  const named = /^(env|labels|config|settings|traits)\.(.+)$/.exec(f);
  if (named) return [`${{ env: "Variable", labels: "Label", config: "Setting", settings: "Setting", traits: "Feature" }[named[1]!]} ${named[2]}`, undefined];
  const one = /^([\w.]+)\[([^\]]+)\](?:\.(.+))?$/.exec(f);
  if (one) return [`${oneOf[one[1]!] ?? capital(plain(one[1]!).replace(/\./g, " "))} ${one[2]}`, one[3] && (partWords[one[3]] ?? plain(one[3]).replace(/\./g, " "))];
  const [first, ...rest] = f.split(".");
  return [capital(plain(first!)), rest.length > 0 ? plain(rest.join(" ")) : undefined];
}
const partWords: Record<string, string> = { port: "number", expose: "open to your network", sizeBytes: "size", mountPath: "folder", nodeName: "name" };

/** A field's path as words: "spec.ports[http].port" is "Port http: number". */
export function fieldText(field: string): string {
  const [what, part] = fieldParts(field);
  return part ? `${what}: ${part}` : what;
}

const isOrder = (c: ActivityChange) => c.field.startsWith("spec.pipeline");
/** Whether all an entry did was change a Project's promotion order. */
const onlyOrder = (e: ActivityEntry) => e.resource?.kind === "Project" && e.verb === "update" && e.result === "done" && (e.changes ?? []).some(isOrder) && e.changes!.every((c) => isOrder(c) || c.field.startsWith("status."));

/**
 * The promotion order's changes as one thing. An order that's new, or gone,
 * is said whole: "development → staging → production". Otherwise the API
 * gives only what differs, so each step says what it leads to now.
 */
export function orderText(changes: ActivityChange[], k: Known): Array<[string, string]> {
  const steps = new Map<string, ActivityChange[]>();
  for (const c of changes.filter(isOrder)) {
    const at = /\.paths\[(\w+)\]\.(?:from|to)$/.exec(c.field)?.[1];
    if (!at || c.hidden) return [["Promotion order", "Changed, not shown"]];
    steps.set(at, [...(steps.get(at) ?? []), c]);
  }
  const env = (v: unknown) => (typeof v === "string" && k.names.get(v)) || "another environment";
  const parts = [...steps.values()].map((list) => ({ from: list.filter((c) => c.field.endsWith(".from")), to: list.filter((c) => c.field.endsWith(".to")) }));
  for (const side of ["to", "from"] as const) {
    const other = side === "to" ? "from" : "to";
    if (!parts.every((p) => p.from.length === 1 && p.to.length > 0 && [...p.from, ...p.to].every((c) => c[side] !== undefined && c[other] === undefined))) continue;
    const chains: unknown[][] = [];
    for (const p of parts) {
      const start = p.from[0]![side];
      const goesOn = p.to.length === 1 && chains.find((c) => c.at(-1) === start);
      if (goesOn) goesOn.push(p.to[0]![side]);
      else chains.push(...p.to.map((c) => [start, c[side]]));
    }
    return [[side === "to" ? "Promotion order" : "The order before", chains.map((c) => c.map(env).join(" → ")).join(", ")]];
  }
  const now = (list: ActivityChange[]) => {
    const [added, gone] = [list.filter((c) => c.to !== undefined).map((c) => env(c.to)), list.filter((c) => c.from !== undefined).map((c) => env(c.from))];
    return [added.length > 0 && `now ${added.join(" and ")}`, gone.length > 0 && `no longer ${gone.join(" or ")}`].filter(Boolean).join(", ");
  };
  return [...steps.keys()].flatMap((at, i): Array<[string, string]> => {
    const p = parts[i]!;
    return [...(p.from.length > 0 ? [[`Step ${at} starts from`, now(p.from)] as [string, string]] : []), ...(p.to.length > 0 ? [[`Step ${at} leads to`, now(p.to)] as [string, string]] : [])];
  });
}

/** A port's or file's name, where the rows beside it already begin with it. */
function saysItsName(c: ActivityChange, all: ActivityChange[]): boolean {
  const m = /^(.+\[(.+)\]\.)(?:name|env)$/.exec(c.field);
  return m !== null && [c.from, c.to].every((v) => v === undefined || v === m[2]) && all.some((o) => o !== c && o.field.startsWith(m[1]!));
}

/** An entry's changes to list, each with its words. */
export function changeRows(changes: ActivityChange[], verb: ActivityEntry["verb"], k: Known): Array<[string, string]> {
  return [...(changes.some(isOrder) ? orderText(changes, k) : []), ...changes.filter((c) => !isOrder(c) && !saysItsName(c, changes)).map((c): [string, string] => [fieldText(c.field), changeText(c, verb, k)])];
}

/** What an update changed, in a line, each thing once: "Image, Port http and 2 more". Its title says the rest. */
export function changedText(e: ActivityEntry, k: Known): string {
  if (e.verb !== "update" || e.result !== "done") return "";
  if (e.statusOnly) return "Status only";
  if (onlyOrder(e)) {
    // A whole order fits; single steps are for the entry itself.
    const [[label, text] = ["", ""]] = orderText(e.changes!, k);
    return label === "Promotion order" && !/another environment|not shown/.test(text) ? text : "";
  }
  const fields = (e.changes ?? []).filter((c) => (!c.field.startsWith("status.") && c.field !== "spec.release")).map((c) => (isOrder(c) ? "Promotion order" : fieldParts(c.field)[0]));
  const once = [...new Set(fields)];
  const more = once.length - 2;
  // How many more things the changes left out are about isn't known.
  return once.slice(0, 2).join(", ") + (e.moreChanges ? " and more" : more > 0 ? ` and ${more} more` : "");
}

/** A value as text. An ID is its name where that's known. */
export function valueText(field: string, v: unknown, k: Known): string {
  if (v === undefined || v === null || v === "") return "nothing";
  if (typeof v === "boolean") return v ? "yes" : "no";
  if (typeof v === "number") return /Bytes$/.test(field) ? bytesText(v) : String(v);
  if (typeof v !== "string") return JSON.stringify(v);
  if (field === "terminal.endedBecause") return endWords[v] ?? v;
  if (field === "spec.identity.type") return v === "None" ? "none" : v === "SystemAssigned" ? "its own" : v;
  const version = /release$/i.test(field) ? k.versions.get(v) : undefined;
  if (version) return `version ${version}`;
  const ref = /^([A-Z]\w+)\/([^/]+)$/.exec(v);
  if (ref) return k.names.has(ref[2]!) ? thing(ref[1]!, k.names.get(ref[2]!)) : `${kindWord(ref[1]!)} ${ref[2]}`;
  return uuid.test(v) ? (k.names.get(v) ?? v) : v;
}

/** Why a terminal ended (core/terminal's reasons). */
const endWords: Record<string, string> = {
  exited: "the shell ended",
  closed: "closed by the person",
  idle: "nothing was typed for 10 minutes",
  tooLong: "open for 60 minutes, the most",
  signedOut: "signed out",
  notPermitted: "no longer permitted",
  notAllowedHere: "no longer allowed in the environment",
  instanceGone: "the instance stopped",
  disconnected: "the page or the CLI went away",
  connectionLost: "the connection to the container was lost",
  noShell: "the image has no shell",
  notOpened: "it couldn't be opened",
  checkFailed: "the permission couldn't be checked",
  serverStopped: "Serendip stopped",
};

/** What to say about a change: its new value, or both sides of it. */
export function changeText(c: ActivityChange, verb: ActivityEntry["verb"], k: Known): string {
  if (c.hidden) return verb === "update" ? "Changed, not shown" : "Not shown";
  if (verb === "create" || verb === "session") return valueText(c.field, c.to, k);
  if (verb === "delete") return valueText(c.field, c.from, k);
  // A switch that isn't there is off.
  if (typeof (c.from ?? c.to) === "boolean") return `${c.from ? "yes" : "no"} → ${c.to ? "yes" : "no"}`;
  const none = (v: unknown) => v === undefined || v === null || v === "";
  if (none(c.from)) return `Set to ${valueText(c.field, c.to, k)}`;
  if (none(c.to)) return `Removed, was ${valueText(c.field, c.from, k)}`;
  return `${valueText(c.field, c.from, k)} → ${valueText(c.field, c.to, k)}`;
}

/** Where the resource is now, for what has a page and wasn't deleted by this entry. */
export function resourceAddress(e: ActivityEntry, k: Known, project: string | undefined): string | undefined {
  const r = e.resource;
  if (!r?.id || (e.verb === "delete" && e.result === "done")) return undefined;
  const app = (id: string) => {
    const group = k.groups.get(id);
    return project && group ? componentPath(project, group, id) : undefined;
  };
  switch (r.kind) {
    case "Project":
      return projectPath(r.id);
    case "Environment":
      return project && k.names.has(r.id) ? `${projectPath(project)}?env=${encodeURIComponent(r.id)}` : undefined;
    case "Application":
      return project ? applicationPath(project, r.id) : `/applications/${encodeURIComponent(r.id)}`;
    case "Component":
      return app(r.id);
    case "Deployment": {
      const run = k.runs.get(r.id);
      const at = run && app(run.component);
      return at && `${at}?env=${encodeURIComponent(run.environment)}`;
    }
    case "Secret":
      return secretPath(r.id, project);
    case "Volume":
      return volumePath(r.id, project);
    case "Node":
      return nodePath(r.id);
    case "Incident":
    case "Alert":
    case "Approval":
      return `/${r.kind.toLowerCase()}s/${encodeURIComponent(r.id)}`;
  }
  return undefined;
}

export type Range = "" | "day" | "week" | "month" | "days";
const hours: Partial<Record<Range, number>> = { day: 24, week: 7 * 24, month: 30 * 24 };

/** The bounds of a range for the API. Chosen days are the reader's own, not UTC's; the last one is included. */
export function rangeBounds(range: Range, from: string, to: string, now: Date): { from?: string; to?: string } {
  if (range !== "days") return hours[range] ? { from: new Date(now.getTime() - hours[range]! * 3_600_000).toISOString() } : {};
  const day = (s: string, plus: number) => {
    const [y, m, d] = s.split("-").map(Number);
    const at = new Date(y!, m! - 1, d! + plus);
    return Number.isNaN(at.getTime()) ? undefined : at.toISOString();
  };
  const start = from ? day(from, 0) : undefined;
  const end = to ? day(to, 1) : undefined;
  return { ...(start ? { from: start } : {}), ...(end ? { to: end } : {}) };
}
