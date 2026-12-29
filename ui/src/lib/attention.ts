// What needs a person, worst first (spec 035 item 37): put together from
// lists the server already filtered to what the caller may read. Nothing
// is guessed: a list that couldn't be read is named, never taken as good.
import type { CertificatesView } from "../api/https";
import type { Alert, Application, Approval, AvailabilityAnswer, Component, Condition, Deployment, Environment, Incident, NodeResource, OverviewDeployment, Project, ProjectOverview, Readiness } from "../api/types";
import { conditionKind, findCondition, type StatusKind } from "../components/Status";
import { componentPath, projectPath } from "./addresses";
import { certificateTrouble, troubleSentence } from "./certificateBanner";
import { availability } from "./health";
import { incidentName, isOpen } from "./incidents";
import { healthWords, isMember } from "./nodes";
import { ownerOf } from "./pipeline";

export interface Need {
  key: string;
  kind: StatusKind;
  title: string;
  detail?: string;
  /** Since when. */
  at?: string | undefined;
  to: string;
  /** 0 is the worst. */
  rank: number;
}

export interface Lists {
  projects?: Project[] | undefined;
  envs?: Environment[] | undefined;
  apps?: Application[] | undefined;
  comps?: Component[] | undefined;
  deployments?: Deployment[] | undefined;
  incidents?: Incident[] | undefined;
  /** The firing ones. */
  alerts?: Alert[] | undefined;
  certificates?: CertificatesView | undefined;
  approvals?: { items: Approval[]; next?: string | undefined } | undefined;
  nodes?: NodeResource[] | undefined;
  readiness?: Readiness | undefined;
  availability?: AvailabilityAnswer | undefined;
}

/** How many incidents, or alerts, get a line of their own. */
const eachUpTo = 3;
/** How many Incidents and Alerts Home asks for: that many may not be all. */
export const listPage = 100;

const byId = <T extends { metadata: { id: string } }>(list: T[] | undefined) => new Map((list ?? []).map((x) => [x.metadata.id, x]));
const words = (capability: string) => capability.replaceAll("-", " ");

export function needs(l: Lists): Need[] {
  const out: Need[] = [];
  const projects = byId(l.projects);
  const envs = byId(l.envs);
  const apps = byId(l.apps);
  const comps = byId(l.comps);
  /** "Alert in shop": which Project's it is, when its name is known. */
  const inProject = (what: string, of: Pick<Environment, "metadata"> | "" | undefined) => {
    const name = of && projects.get(ownerOf(of.metadata, "Project") ?? "")?.metadata.name;
    return name ? `${what} in ${name}` : what;
  };

  for (const n of l.nodes ?? []) {
    const name = n.metadata.name;
    if (n.status.phase === "Requested") out.push({ key: `join-${n.metadata.id}`, kind: "progress", title: `${name} asks to join`, detail: "A machine waits for your approval", at: n.metadata.createdAt, to: "/nodes", rank: 3 });
    else if (isMember(n) && healthWords(n).kind === "error") out.push({ key: `node-${n.metadata.id}`, kind: "error", title: `The machine ${name} is unhealthy`, detail: healthWords(n).detail ?? "", to: `/nodes/${encodeURIComponent(n.metadata.id)}`, rank: 0 });
  }

  if (l.readiness && Object.keys(l.readiness).length === 0)
    out.push({ key: "no-cluster", kind: "warn", title: "Serendip has no cluster", detail: "Only the API works. Set SERENDIP_KUBECONFIG to run apps.", to: "/settings/platform", rank: 1 });
  for (const [name, r] of Object.entries(l.readiness ?? {})) {
    if (r.ready || ["notInstalled", "notSetUp", "installing", "removing", "unavailable"].includes(availability(r))) continue;
    out.push({ key: `cap-${name}`, kind: r.reason === "SetupFailed" || r.reason === "InstallFailed" ? "error" : "warn", title: `The ${words(name)} service isn't ready`, detail: r.message ?? "", at: r.since, to: "/settings/platform", rank: 1 });
  }

  const backup = l.availability?.platformBackup;
  if (backup?.status === "False") out.push({ key: "backup", kind: "warn", title: "Serendip's own backup needs you", detail: backup.message, to: "/backup", rank: 1 });
  // Before it says False there may be no schedule at all: nothing would bring the platform back.
  else if (backup && !backup.lastGood) out.push({ key: "backup", kind: "warn", title: "Serendip has never been backed up", detail: "If this machine fails, Serendip can't be brought back.", to: "/backup", rank: 2 });

  const trouble = certificateTrouble(l.certificates);
  if (trouble) out.push({ key: "certificates", kind: trouble.worst === "expiring" ? "warn" : "error", title: trouble.worst === "expired" ? "A certificate expired" : "A certificate is about to end", detail: troubleSentence(trouble), to: "/settings/domain", rank: trouble.worst === "expiring" ? 1 : 0 });

  // Many open incidents are one thing to look at: they mustn't push
  // everything else off the page.
  const open = (l.incidents ?? []).filter((i) => isOpen(i.spec.status)).sort((a, b) => b.status.openedAt.localeCompare(a.status.openedAt));
  const high = open.some((i) => i.spec.severity === "high");
  if (open.length > eachUpTo)
    out.push({ key: "incidents", kind: high ? "error" : "warn", title: `${open.length}${open.length >= listPage ? "+" : ""} open incidents`, detail: `Newest: ${open[0]!.spec.title}`, at: open[0]!.status.openedAt, to: "/incidents", rank: high ? 0 : 2 });
  else
    for (const i of open)
      out.push({ key: `inc-${i.metadata.id}`, kind: i.spec.severity === "high" ? "error" : "warn", title: i.spec.title, detail: inProject(incidentName(i), i), at: i.status.openedAt, to: `/incidents/${encodeURIComponent(i.metadata.id)}`, rank: i.spec.severity === "high" ? 0 : 2 });

  // An alert in an incident above is that incident's.
  const listed = new Set(open.map((i) => i.metadata.id));
  const alone = (l.alerts ?? []).filter((a) => !listed.has(a.status.incidentId ?? "")).sort((a, b) => b.status.startedAt.localeCompare(a.status.startedAt));
  const critical = alone.some((a) => a.spec.severity === "critical");
  if (alone.length > eachUpTo)
    out.push({ key: "alerts", kind: critical ? "error" : "warn", title: `${alone.length}${alone.length >= listPage ? "+" : ""} firing alerts`, detail: `Newest: ${alone[0]!.spec.summary}`, at: alone[0]!.status.startedAt, to: "/alerts?state=firing", rank: critical ? 0 : 2 });
  else
    for (const a of alone)
      out.push({ key: `alert-${a.metadata.id}`, kind: a.spec.severity === "critical" ? "error" : "warn", title: a.spec.summary, detail: inProject("Alert", a.spec.environmentId && envs.get(a.spec.environmentId)), at: a.status.startedAt, to: `/alerts/${encodeURIComponent(a.metadata.id)}`, rank: a.spec.severity === "critical" ? 0 : 2 });

  for (const d of l.deployments ?? []) {
    const ready = findCondition(d.status.conditions, "Ready");
    const kind = conditionKind(ready);
    if (kind !== "error" && kind !== "warn") continue;
    const comp = comps.get(d.spec.component);
    const app = comp && apps.get(ownerOf(comp.metadata, "Application") ?? "");
    const envId = ownerOf(d.metadata, "Environment") ?? "";
    const env = envs.get(envId);
    const project = (env && ownerOf(env.metadata, "Project")) ?? "";
    const where = comp && app ? componentPath(project, app.metadata.id, comp.metadata.id) : projectPath(project);
    out.push({
      key: `dep-${d.metadata.id}`,
      kind,
      title: `${comp?.metadata.name ?? d.metadata.name} ${kind === "error" ? "is failing" : "isn't ready"}${env ? ` in ${env.metadata.name}` : ""}`,
      detail: projects.get(project)?.metadata.name ?? "",
      at: ready?.lastTransitionTime,
      to: project ? `${where}?env=${encodeURIComponent(envId)}` : "/projects",
      rank: kind === "error" ? 0 : 2,
    });
  }

  const waiting = l.approvals?.items.length ?? 0;
  if (waiting > 0) out.push({ key: "approvals", kind: "progress", title: `${l.approvals?.next ? `${waiting}+` : waiting} ${waiting === 1 ? "request waits" : "requests wait"} for a decision`, to: "/approvals", rank: 3 });

  return worstFirst(out);
}

/** What an app is doing, from its Ready condition, in the console's words. */
export function runState(ready: Condition | null | undefined): { kind: StatusKind; word: string } {
  const kind = conditionKind(ready ?? undefined);
  if (ready?.reason === "StoppedForBackup") return { kind, word: "stopped for a backup" };
  if (ready?.reason === "RestoredFrom") return { kind, word: "restored, not running yet" };
  return { kind, word: { ok: "running", error: "failing", warn: "not ready", progress: "in progress", unknown: "not reported yet" }[kind] };
}

/**
 * An app's state in one environment. A version just asked for is "in
 * progress" even while the one before it still answers.
 */
const notAnswering = { kind: "error" as const, word: "not answering" };

export function cellState(d: OverviewDeployment): { kind: StatusKind; word: string } {
  if (d.ready === null) return { kind: "progress", word: "requested" };
  const s = runState(d.ready);
  if (s.kind === "ok" && !d.rollingOut && d.answering?.status === "False") return notAnswering;
  return d.rollingOut && s.kind === "ok" ? { kind: "progress", word: "in progress" } : s;
}

/** One environment's state in a word: the worst of what's deployed there. */
export function environmentState(envId: string, deployments: Deployment[]): { kind: StatusKind; word: string } {
  const all = deployments.filter((d) => ownerOf(d.metadata, "Environment") === envId).map((d) => {
    const s = runState(findCondition(d.status.conditions, "Ready"));
    return s.kind === "ok" && findCondition(d.status.conditions, "Answering")?.status === "False" ? notAnswering : s;
  });
  for (const kind of ["error", "warn", "progress", "ok"] as const) {
    const found = all.find((s) => s.kind === kind);
    if (found) return found;
  }
  return all[0] ?? { kind: "unknown", word: "nothing deployed" };
}

/** What needs a person in one Project, or in one of its environments. */
export function projectNeeds(o: ProjectOverview, env?: string): Need[] {
  const out: Need[] = [];
  const envName = new Map(o.environments.map((e) => [e.id, e.name]));
  const comp = new Map(o.components.map((c) => [c.id, c]));
  for (const d of o.deployments) {
    if (env && d.environment !== env) continue;
    const { kind, word } = cellState(d);
    const c = comp.get(d.component);
    if (!c || (kind !== "error" && kind !== "warn")) continue;
    out.push({
      key: `dep-${d.id}`,
      kind,
      title: `${c.name} is ${word}${env ? "" : ` in ${envName.get(d.environment)}`}`,
      ...(word === notAnswering.word && d.answering ? { detail: d.answering.message ?? "", at: d.answering.lastTransitionTime } : { at: d.ready?.lastTransitionTime }),
      to: `${componentPath(o.id, c.application, c.id)}?env=${encodeURIComponent(d.environment)}`,
      rank: kind === "error" ? 0 : 2,
    });
  }
  const { firingAlerts, openIncidents, alerts, incidents } = o.attention;
  // An Incident is about apps, not one environment: it shows with all of them.
  if (!env) {
    const high = incidents.some((i) => i.severity === "high");
    if (openIncidents > eachUpTo)
      out.push({ key: "incidents", kind: high ? "error" : "warn", title: `${openIncidents} open incidents`, detail: `Worst: ${incidents[0]!.title}`, at: incidents[0]!.openedAt, to: projectPath(o.id, "incidents"), rank: high ? 0 : 2 });
    else
      for (const i of incidents)
        out.push({ key: `inc-${i.id}`, kind: i.severity === "high" ? "error" : "warn", title: i.title, detail: `INC-${i.number}`, at: i.openedAt, to: `/incidents/${encodeURIComponent(i.id)}`, rank: i.severity === "high" ? 0 : 2 });
  }
  const alone = alerts.filter((a) => (env ? a.environment === env : !a.incident));
  // The list stops at 20, so beyond it the count is of all that fire.
  const count = !env && firingAlerts > alerts.length ? firingAlerts : alone.length;
  const critical = alone.some((a) => a.severity === "critical");
  if (count > eachUpTo && alone[0])
    out.push({ key: "alerts", kind: critical ? "error" : "warn", title: `${count} firing alerts`, detail: `Worst: ${alone[0].summary}`, at: alone[0].startedAt, to: projectPath(o.id, "alerts"), rank: critical ? 0 : 2 });
  else
    for (const a of alone)
      out.push({ key: `alert-${a.id}`, kind: a.severity === "critical" ? "error" : "warn", title: a.summary, detail: "Alert", at: a.startedAt, to: `/alerts/${encodeURIComponent(a.id)}`, rank: a.severity === "critical" ? 0 : 2 });
  return worstFirst(out);
}

const worstFirst = (list: Need[]) => list.sort((a, b) => a.rank - b.rank || (b.at ?? "").localeCompare(a.at ?? ""));
