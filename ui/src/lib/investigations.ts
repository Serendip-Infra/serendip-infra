// Spec 029's Investigation panel and AI settings: words for the server's
// values, and the small decisions the console makes from what the API
// answers. Every rule is still the server's; these only choose what to
// show and offer.
import type {
  AIStatus,
  Confidence,
  Finding,
  HiddenEntry,
  Investigation,
  InvestigationRead,
  InvestigationState,
  InvestigationUnreadable,
  Judgement,
  IncidentMessage,
  Postmortem,
  Recommendation,
} from "../api/types";

export const investigationStateWord: Record<InvestigationState, string> = {
  pending: "Waiting for a runner",
  running: "Running",
  succeeded: "Finished",
  failed: "Failed",
  cancelled: "Cancelled",
};

export const isActive = (inv: Investigation) => inv.status.state === "pending" || inv.status.state === "running";

/** Why a run ended without a report, in the interface's words (core/resource Reason*). */
export const reasonWord: Record<string, string> = {
  noRunner: "No runner took it in time. Start a watcher, use the Claude Code plugin, or connect a model on the AI settings page.",
  planLimit: "The runner's plan limit was reached. Try again later or use another runner.",
  endpointUnreachable: "The model's endpoint couldn't be reached.",
  timeout: "It ran out of time.",
  malformedReport: "The runner's report couldn't be read, so nothing was kept.",
  cancelled: "It was cancelled.",
  runnerError: "The runner stopped with an error.",
};

export const runnerWord: Record<string, string> = {
  plugin: "the Claude Code plugin",
  watcher: "a watcher",
  builtIn: "the built-in runner",
};

export const confidenceWord: Record<Confidence, string> = { high: "High confidence", medium: "Medium confidence", low: "Low confidence" };

export const outcomeWord: Record<string, string> = {
  noAnomaly: "Nothing looked wrong in the window it read.",
  insufficientData: "There wasn't enough data to say.",
  transient: "It looks transient: it came and went.",
  externalDependency: "It looks like something outside the platform.",
};

export const judgementWord: Record<Judgement, string> = {
  accepted: "Accepted",
  rejected: "Rejected",
  applied: "Applied",
  dismissed: "Dismissed",
  suggested: "Suggested",
};

export const isHidden = (e: Finding | InvestigationRead | InvestigationUnreadable | HiddenEntry): e is HiddenEntry => "hidden" in e && e.hidden === true;

/** The words for an entry the caller can't see: only its kind, never what it holds. */
export const hiddenWord = (e: HiddenEntry) => `A read of ${e.kind ? `a ${e.kind}` : "something"} you can't see`;

/** The latest investigation of a purpose (the list is newest first). */
export function latest(list: Investigation[], purpose: Investigation["spec"]["purpose"]): Investigation | undefined {
  return list.find((i) => i.spec.purpose === purpose);
}

/** The newest postmortem draft a run produced, if any. */
export function latestDraft(list: Investigation[]): { inv: Investigation; draft: Postmortem } | undefined {
  for (const inv of list) {
    const draft = inv.spec.purpose === "postmortem" && inv.status.state === "succeeded" ? inv.status.report?.draft : undefined;
    if (draft) return { inv, draft };
  }
  return undefined;
}

/** A postmortem with the draft's text where the draft has some; the rest is kept as written. */
export function withDraft(current: Postmortem | undefined, draft: Postmortem): Postmortem {
  const pick = (d: string | undefined, c: string | undefined) => (d?.trim() ? d : c);
  const out: Postmortem = {};
  const summary = pick(draft.summary, current?.summary);
  const impact = pick(draft.impact, current?.impact);
  const rootCause = pick(draft.rootCause, current?.rootCause);
  if (summary) out.summary = summary;
  if (impact) out.impact = impact;
  if (rootCause) out.rootCause = rootCause;
  const actions = draft.actions?.length ? draft.actions : current?.actions;
  if (actions?.length) out.actions = actions;
  return out;
}

/** Cluster reads the run was refused because it reads stored data only. */
export function refusedClusterReads(inv: Investigation): InvestigationUnreadable[] {
  return (inv.status.unreadable ?? []).filter((u): u is InvestigationUnreadable => !isHidden(u) && u.reason === "needsClusterAccess");
}

/** Where raising the access is offered: marked by the server once finished, or while it's still at stored and running. */
export function offerClusterAccess(inv: Investigation): "continue" | "raise" | undefined {
  if ((inv.spec.access ?? "stored") !== "stored") return undefined;
  if (inv.status.needsClusterAccess) return "continue";
  if (isActive(inv) && refusedClusterReads(inv).length > 0) return "raise";
  return undefined;
}

/** What a prepared action's Apply (a recommendation's or a chat answer's) would send, or why there's nothing to apply. */
export function applyState(r: Pick<Recommendation, "action" | "request">): { kind: "advice" } | { kind: "refused"; why: string } | { kind: "ready" } {
  if (!r.action) return { kind: "advice" };
  if (!r.request) return { kind: "refused", why: "The server didn't say what this would send." };
  if (r.request.refused) return { kind: "refused", why: r.request.refused };
  if (!r.request.method || !r.request.path) return { kind: "refused", why: "The server didn't say what this would send." };
  return { kind: "ready" };
}

/** "Too small for a local model" or "A local model fits". */
export function tierWords(s: AIStatus): string {
  if (s.tier === "fitsUseful") return "A local model fits: a node has a GPU with at least 6 GiB free.";
  if (s.tier === "tooSmall") return "Too small for a local model: no node has a GPU with 6 GiB free.";
  return s.tier;
}

export function gib(bytes: number): string {
  return `${(bytes / 2 ** 30).toFixed(1)} GiB`;
}

// ---- The chat card (T016) ----

export const isUnderway = (m: IncidentMessage) => m.spec.role === "assistant" && (m.status.state === "pending" || m.status.state === "streaming");

/** Why an answer ended without one, in the interface's words; undefined for a finished answer. */
export function answerProblem(m: IncidentMessage): string | undefined {
  if (m.status.state === "cancelled") return "Cancelled.";
  if (m.status.state !== "failed") return undefined;
  if (m.status.reason === "noRunner") return undefined; // its own state
  return (m.status.reason && reasonWord[m.status.reason]) || m.status.message || "It stopped without an answer.";
}

/** A message with the stream's line applied: text appended, or replaced by the finished message. */
export function streamed(m: IncidentMessage, line: { delta?: string; done?: boolean; message?: IncidentMessage }): IncidentMessage {
  if (line.done && line.message) return line.message;
  if (!line.delta) return m;
  return { ...m, spec: { ...m.spec, text: m.spec.text + line.delta }, status: { ...m.status, state: "streaming" } };
}
