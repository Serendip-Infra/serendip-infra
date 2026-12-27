// A build in stages, and where it went (spec 035 plan decision 29). What
// isn't known is left out, never guessed.
import type { Build, BuildPhase, BuildStep, DeliveryRecord, Deployment, LogLine } from "../../api/types";
import type { StatusKind } from "../../components/Status";

export const finished = (b: Build) => b.status.phase === "Succeeded" || b.status.phase === "Failed" || b.status.phase === "Cancelled";

export interface Stage {
  id: string;
  title: string;
  kind: StatusKind;
  word: string;
  lines: LogLine[];
  startedAt?: string | undefined;
  finishedAt?: string | undefined;
}

const phases: Record<BuildPhase, [StatusKind, string]> = { Queued: ["unknown", "Waiting"], Running: ["progress", "Running"], Succeeded: ["ok", "Done"], Failed: ["error", "Failed"], Cancelled: ["unknown", "Cancelled"] };

/** The build's own lines around its push (providers/build), and the last one of fetching. */
const storing = "storing the image";
const fetched = /^checked out [0-9a-f]{40,64}$/;

/** Each step's lines. Stored ones don't name their step, so what the step says last divides them. */
function byStep(b: Build, lines: LogLine[]): { checkout: LogLine[]; build: LogLine[] } {
  const named = lines.some((l) => l.instance === "checkout" || l.instance === "build-push");
  if (named) return { checkout: lines.filter((l) => l.instance === "checkout"), build: lines.filter((l) => l.instance !== "checkout") };
  const at = lines.findIndex((l) => fetched.test(l.line));
  if (at >= 0) return { checkout: lines.slice(0, at + 1), build: lines.slice(at + 1) };
  // Its lines start later than that, or fetching never ended.
  const reached = b.status.steps?.some((s) => s.name === "build-push" && s.phase !== "Queued");
  return reached ? { checkout: [], build: lines } : { checkout: lines, build: [] };
}

/**
 * The build's stages, with their lines. Building and storing are one step on
 * the platform: only its lines tell them apart, so without them it's one stage.
 */
export function stagesOf(b: Build, lines: LogLine[] | undefined): Stage[] {
  const over = finished(b);
  const steps = b.status.steps ?? [];
  const stage = (id: string, title: string, step: BuildStep | undefined, own: LogLine[]): Stage => {
    const [kind, word] = step ? (phases[step.phase] ?? phases.Queued) : over ? (["unknown", b.status.phase === "Succeeded" ? "Not known" : "Not reached"] as const) : phases.Queued;
    return { id, title, kind, word, lines: own, startedAt: step?.startedAt, finishedAt: step?.finishedAt };
  };
  const of = byStep(b, lines ?? []);
  const step = steps.find((s) => s.name === "build-push");
  const out = [stage("fetch", "Fetch the code", steps.find((s) => s.name === "checkout"), of.checkout)];
  const at = of.build.map((l) => l.line).lastIndexOf(storing);
  if (step && at >= 0) {
    const then = of.build[at]!.time;
    out.push(stage("build", "Build the image", { ...step, phase: "Succeeded", finishedAt: then }, of.build.slice(0, at)), stage("store", "Store the image", { ...step, startedAt: then }, of.build.slice(at + 1)));
  } else if (step && (!lines || step.phase === "Succeeded" || step.phase === "Cancelled")) {
    out.push(stage("build", "Build and store the image", step, of.build));
  } else {
    out.push(stage("build", "Build the image", step, of.build), stage("store", "Store the image", undefined, []));
  }
  return out;
}

export interface Place {
  id: string;
  name: string;
}

/** Newest record of a build in each Environment, in the order of envs. */
export function deploysOf(id: string, records: DeliveryRecord[], envs: Place[]): Array<{ env: Place; record: DeliveryRecord }> {
  const mine = records.filter((r) => r.build?.id === id).sort((a, b) => b.requestedAt.localeCompare(a.requestedAt));
  return envs.flatMap((env) => {
    const record = mine.find((r) => r.environment === env.id);
    return record ? [{ env, record }] : [];
  });
}

/** Where an app's new versions go: the Environments that run the newest, not one chosen version. */
export const takesNew = (deployments: Deployment[], envs: Place[], envOf: (d: Deployment) => string): Place[] => envs.filter((e) => deployments.some((d) => envOf(d) === e.id && !d.spec.release));

/** Soon after a build, its deploy may not be on record yet. */
const SOON = 5 * 60_000;
export const justFinished = (b: Build, now: Date) => b.status.phase === "Succeeded" && !!b.status.finishedAt && now.getTime() - Date.parse(b.status.finishedAt) < SOON;

/** A build's place in the list: where it went, or where it's going. */
export function whereWords(b: Build, went: Array<{ env: Place; record: DeliveryRecord }>, goes: Place[], now: Date): string {
  const how: Record<string, string> = { progressing: " (starting)", failed: " (failed)", timedOut: " (took too long)", superseded: " (replaced)" };
  if (went.length > 0) return went.map(({ env, record }) => env.name + (how[record.outcome] ?? "")).join(", ");
  if (b.status.phase === "Failed" || b.status.phase === "Cancelled") return "Not deployed";
  if ((!finished(b) || justFinished(b, now)) && goes.length > 0) return `To ${goes.map((e) => e.name).join(", ")}`;
  return finished(b) ? "No deploy recorded" : "No environment yet";
}

const outcomes: Record<string, [StatusKind, string]> = {
  progressing: ["progress", "Starting"],
  ready: ["ok", "Done"],
  lateReady: ["ok", "Done, late"],
  failed: ["error", "Failed"],
  timedOut: ["error", "Took too long"],
  superseded: ["unknown", "Replaced by a newer one"],
};
export const outcomeOf = (r: DeliveryRecord): [StatusKind, string] => outcomes[r.outcome] ?? ["unknown", r.outcome];

/** The deploys as one stage: the worst of them says how it went. */
export function deployStage(b: Build, went: Array<{ record: DeliveryRecord }>, goes: Place[], now: Date): Pick<Stage, "kind" | "word"> {
  const kinds = went.map((w) => outcomeOf(w.record));
  const worst = (["error", "progress", "ok", "unknown"] as const).map((k) => kinds.find(([kind]) => kind === k)).find(Boolean);
  if (worst) return { kind: worst[0], word: worst[1] };
  if (b.status.phase === "Failed" || b.status.phase === "Cancelled") return { kind: "unknown", word: "Not reached" };
  if (goes.length === 0 && !finished(b)) return { kind: "unknown", word: "No environment yet" };
  if (!finished(b) || justFinished(b, now)) return { kind: "unknown", word: "Waiting" };
  return { kind: "unknown", word: "No deploy recorded" };
}

/** "main@7e870ea": the branch, and the commit once it's known. */
export function codeOf(b: Build): string {
  const commit = (b.status.commit ?? b.spec.commit)?.slice(0, 7);
  const branch = b.status.source && (b.status.source.branch || "main");
  return branch ? `${branch}@${commit ?? "newest"}` : (commit ?? "Newest commit");
}

const clock = new Intl.DateTimeFormat(undefined, { hour: "numeric", minute: "2-digit" });
const dated = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "short", hour: "numeric", minute: "2-digit" });
/** "4:06 PM" today, "26 Dec, 4:06 PM" before. */
export function whenWords(iso: string, now: Date): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return (d.toDateString() === now.toDateString() ? clock : dated).format(d);
}
