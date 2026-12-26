// Words for spec 028's Incidents: severities, statuses, classifications,
// what a person can do next, and the timeline's lines, as the console says
// them. Pure functions, tested in lib.test.ts; the server decides every
// rule they describe (core/resource.ValidateIncidentTransition).
import type { Classification, Incident, IncidentSeverity, IncidentState, IncidentStatusRequest, Severity, TimelineEntry, TimelineFieldChange } from "../api/types";

export const incidentSeverities: IncidentSeverity[] = ["high", "medium", "low", "informational"];
export const incidentSeverityWord: Record<IncidentSeverity, string> = { high: "High", medium: "Medium", low: "Low", informational: "Informational" };

export const incidentStates: IncidentState[] = ["new", "active", "resolved", "closed"];
export const incidentStateWord: Record<IncidentState, string> = { new: "New", active: "Active", resolved: "Resolved", closed: "Closed" };

export const classifications: Classification[] = ["truePositive", "benignPositive", "falsePositive", "undetermined"];
export const classificationWord: Record<Classification, string> = {
  truePositive: "True positive",
  benignPositive: "Benign positive",
  falsePositive: "False positive",
  undetermined: "Undetermined",
};
export const classificationHint: Record<Classification, string> = {
  truePositive: "Something really went wrong.",
  benignPositive: "Real, but expected or harmless, such as a planned restart.",
  falsePositive: "The rule fired when nothing was wrong.",
  undetermined: "It couldn't be told.",
};

/** Actions the console checks ahead of time (core/policy). */
export const incidentActions = {
  write: "serendip/incidents/write",
  delete: "serendip/incidents/delete",
  commentWrite: "serendip/incidents/comments/write",
  commentDelete: "serendip/incidents/comments/delete",
  alertRead: "serendip/alerts/read",
};

/** "INC-12". */
export const incidentName = (i: Incident): string => (i.status.number > 0 ? `INC-${i.status.number}` : i.metadata.name);

/** An open Incident takes Alerts and is still being worked. */
export const isOpen = (s: IncidentState): boolean => s === "new" || s === "active";

export const firingAlerts = (i: Incident) => (i.status.alerts ?? []).filter((a) => a.state === "firing");

/** A subject for reading: a person's or an agent's without its type, and Serendip's own parts as Serendip. */
export const who = (subject: string | undefined): string => (/^(serendipd$|system:)/.test(subject ?? "") ? "Serendip" : (subject ?? "").replace(/^(person|agent):/, ""));

/** The highest Incident severity an Alert severity maps to (plan decision 2). */
export const severityOfAlert: Record<Severity, IncidentSeverity> = { critical: "high", warning: "medium", info: "low" };

/**
 * What a person can do next from a status, mirroring the server's rules:
 * take (new or active, not already the caller's), resolve (new or
 * active), close (resolved; or new/active for a false or benign
 * positive), reopen (closed).
 */
export function nextSteps(i: Incident, actor: string | undefined): Array<"take" | "resolve" | "close" | "reopen"> {
  const s = i.spec.status;
  const out: Array<"take" | "resolve" | "close" | "reopen"> = [];
  if (isOpen(s) && (!actor || i.spec.owner !== actor)) out.push("take");
  if (isOpen(s)) out.push("resolve", "close");
  if (s === "resolved") out.push("close");
  if (s === "closed") out.push("reopen");
  return out;
}

/** Whether closing straight from new or active is allowed: only a false or benign positive (nothing to fix). */
export const closesWithoutResolving = (c: Classification | ""): boolean => c === "falsePositive" || c === "benignPositive";

/** A high true positive needs a postmortem with a summary and a root cause to close. */
export function needsPostmortem(i: Incident, c: Classification | ""): boolean {
  if (i.spec.severity !== "high" || c !== "truePositive") return false;
  const p = i.spec.postmortem;
  return !(p?.summary?.trim() && p?.rootCause?.trim());
}

/** The status route's body for resolving. overrideReason only while an Alert fires. */
export function resolveRequest(summary: string, overrideReason: string, firing: boolean): IncidentStatusRequest {
  return { status: "resolved", resolution: { summary: summary.trim(), ...(firing && overrideReason.trim() ? { overrideReason: overrideReason.trim() } : {}) } };
}

export function closeRequest(c: Classification, comment: string): IncidentStatusRequest {
  return { status: "closed", classification: c, ...(comment.trim() ? { classificationComment: comment.trim() } : {}) };
}

/** Counts by status, for the Incidents page's filter. */
export function countByStatus(list: Incident[]): Record<IncidentState, number> {
  const c: Record<IncidentState, number> = { new: 0, active: 0, resolved: 0, closed: 0 };
  for (const i of list) c[i.spec.status] = (c[i.spec.status] ?? 0) + 1;
  return c;
}

/** The status filter: one status, "open" (new and active), or "" for any. */
export function matchesStatus(i: Incident, filter: string): boolean {
  if (filter === "") return true;
  if (filter === "open") return isOpen(i.spec.status);
  return i.spec.status === filter;
}

/** The Incidents a resource is in: affected by it, or holding one of its Alerts. */
export function incidentsOf(list: Incident[], kind: string, id: string): Incident[] {
  return list.filter((i) => (i.status.affected ?? []).some((a) => a.kind === kind && a.id === id) || (kind === "Component" && (i.status.alerts ?? []).some((a) => a.componentId === id)));
}

/** A field change's value, as text: strings plain, others as JSON; absent as "nothing". */
function valueText(v: unknown): string {
  if (v === undefined || v === null || v === "") return "nothing";
  if (typeof v === "string") return v;
  return JSON.stringify(v);
}

const fieldWords: Record<string, string> = {
  status: "Status",
  severity: "Severity",
  owner: "Owner",
  title: "Title",
  description: "Description",
  classification: "Classification",
  classificationComment: "Classification comment",
  resolution: "Resolution",
  postmortem: "Postmortem",
  affected: "Affected resources",
};

/** "Status: active → resolved"; a nested field (no values given) is named only. */
export function fieldChangeText(f: TimelineFieldChange): string {
  const name = fieldWords[f.field] ?? f.field;
  if (f.from === undefined && f.to === undefined) return `${name} changed`;
  const words: Record<string, Record<string, string>> = { status: incidentStateWord, severity: incidentSeverityWord, classification: classificationWord };
  const say = (v: unknown) => (typeof v === "string" && words[f.field]?.[v]) || (f.field === "owner" && typeof v === "string" ? who(v) : valueText(v));
  return `${name}: ${say(f.from)} → ${say(f.to)}`;
}

const changeWords: Record<string, string> = { created: "created", updated: "changed", deleted: "deleted", valueWritten: "value written" };

/**
 * One timeline line in words, without its time and actor. names maps
 * resource IDs to names the caller can read. A hidden change says only
 * its kind and what happened (criterion 9).
 */
export function timelineText(e: TimelineEntry, names: Map<string, string> = new Map()): string {
  const res = e.resource;
  const resName = e.name || (res?.id ? names.get(res.id) : undefined) || res?.id || "";
  switch (e.type) {
    case "opened":
      return "Incident opened";
    case "changed":
      return e.fields && e.fields.length > 0 ? e.fields.map(fieldChangeText).join("; ") : "Incident changed";
    case "alertFired":
      return `Alert fired: ${e.summary ?? e.alertId ?? ""}`;
    case "alertJoined":
      return `Alert joined: ${e.summary ?? e.alertId ?? ""}`;
    case "alertAdded":
      return `Alert added: ${e.summary ?? e.alertId ?? ""}`;
    case "alertRemoved":
      return `Alert removed: ${e.summary ?? e.alertId ?? ""}`;
    case "alertFiredAgain":
      return `Alert fired again: ${e.summary ?? e.alertId ?? ""}`;
    case "alertResolved":
      return `Alert resolved: ${e.summary ?? e.alertId ?? ""}`;
    case "comment":
      return e.text ?? "";
    case "full":
      return e.detail ?? "This Incident holds the most Alerts it can.";
    case "change": {
      const kind = res?.kind ?? "Resource";
      const what = changeWords[e.change ?? ""] ?? e.change ?? "changed";
      if (e.hidden) return `${kind} ${what}: ${e.detail ?? "a resource you can't read"}`;
      const fields = e.fields && e.fields.length > 0 ? ` (${e.fields.map((f) => f.field).join(", ")})` : "";
      return `${kind} ${resName} ${what}${fields}`;
    }
    default:
      return e.detail ?? e.type;
  }
}

/** The relation tag a change carries: affected, the rule, or related. */
export const relationWord: Record<string, string> = { affected: "affected", rule: "alert rule", related: "related" };

/** Postmortem limits (core/resource): 8 000 characters a field, 20 actions. */
export const maxPostmortemText = 8000;
export const maxPostmortemActions = 20;
export const maxCommentLength = 30000;
