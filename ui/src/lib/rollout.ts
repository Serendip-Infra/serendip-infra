// What an app is doing in one environment, in words (spec 035 items 32 and
// 37): from the version that runs, the one asked for, and what the platform
// says about its instances. What isn't known isn't guessed.
import type { Condition, OverviewDeployment, ReleaseRef, RuntimeObject } from "../api/types";
import { cellState } from "./attention";

/** "version 12", or "a new version" for one that hasn't run anywhere yet. */
export const versionWords = (r: { version?: number } | undefined) => (r?.version ? `version ${r.version}` : "a new version");
export const capital = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

/** The version that runs, or ran last while another is on its way. */
export const runningRef = (d: OverviewDeployment | undefined): ReleaseRef | undefined =>
  d?.release ? { release: d.release, ...(d.version ? { version: d.version } : {}) } : undefined;

/** What it may go back to, the best choice first: the last version that ran, when a newer one is failing. */
export function goBackTo(d: OverviewDeployment): ReleaseRef[] {
  const running = runningRef(d);
  return [...(d.rollingOut && running ? [running] : []), ...(d.history ?? [])].filter((r) => r.release !== d.rollingOut?.release);
}

/** The platform names a pod after its version's group, so pods sharing one are the same version. */
const group = (pod: string) => pod.slice(0, pod.lastIndexOf("-"));

export interface Problem {
  /** One sentence. */
  what: string;
  /** What the app answers with meanwhile, when that's known. */
  meanwhile?: string;
  /** It starts and stops, so its last output says why. */
  crashed: boolean;
  /** Its image can't be had, which waiting won't change. */
  image?: true;
  /** No machine has room for it: it waits, and starts once one has. */
  noRoom?: true;
  /** It runs, but nothing listens on its open port. */
  port?: true;
}

/** Reasons whose message Serendip wrote itself, for a person. */
const platformReasons = new Set(["DeployFailed", "Progressing", "Deployed", ""]);

/** What's wrong with it, or undefined when nothing is. */
export function problemOf(d: OverviewDeployment, objects: RuntimeObject[] | undefined): Problem | undefined {
  const { kind } = cellState(d);
  if (kind !== "error" && kind !== "warn" && kind !== "progress") return undefined;
  if (kind === "error" && d.ready?.status === "True" && d.answering) return { what: d.answering.message ?? "Nothing answers on its port.", crashed: false, port: true };
  const pods = (objects ?? []).filter((o) => o.kind === "Pod");
  const bad = pods.filter((p) => p.health !== "Healthy");
  // The pod that says the most is the one that explains it.
  const said = bad.map((p) => explain(p.message ?? "", !d.rollingOut && bad.length < pods.length)).find(Boolean);
  // On its way is no problem, unless its image will never come or there's no room for it.
  if (kind === "progress" && !said?.image && !said?.noRoom) return undefined;
  const own = kind !== "progress" && !platformReasons.has(d.ready?.reason ?? "") && d.ready?.message;
  const what = own ? sentence(own) : (said?.what ?? (bad.length > 0 ? "It starts, but isn't ready to answer." : fallback(d.ready)));
  const failedGroups = new Set(bad.map((p) => group(p.name)));
  const serving = pods.some((p) => p.health === "Healthy" && !failedGroups.has(group(p.name)));
  const before = runningRef(d);
  let meanwhile: string | undefined;
  if (d.rollingOut && before && bad.length > 0) meanwhile = serving ? `${capital(versionWords(before))} is still running.` : "Nothing is running meanwhile.";
  return { what, ...(meanwhile ? { meanwhile } : {}), crashed: said?.crashed ?? false, ...(said?.image ? { image: true as const } : {}), ...(said?.noRoom ? { noRoom: true as const } : {}) };
}

function explain(message: string, another: boolean): { what: string; crashed: boolean; image?: true; noRoom?: true } | undefined {
  if (message.startsWith("Unschedulable")) {
    const short = [/Insufficient cpu/.test(message) && "processor", /Insufficient memory/.test(message) && "memory", /Too many pods/.test(message) && "app places"].filter(Boolean).join(" or ");
    return { what: short ? `There's no room for ${another ? "another instance" : "it"}: no machine has enough ${short} free. It starts once there is.` : "No machine can take it now. It starts once one can.", crashed: false, noRoom: true };
  }
  const restarts = Number(/restarts: (\d+)/.exec(message)?.[1] ?? 0);
  const times = restarts > 1 ? ` It has restarted ${restarts.toLocaleString("en")} times.` : "";
  if (/OOMKilled/.test(message)) return { what: `It runs out of memory and is stopped.${times}`, crashed: true };
  if (/^(CrashLoopBackOff|RunContainerError|Error)\b/.test(message)) {
    const code = /\(exit (\d+)\)/.exec(message)?.[1];
    return { what: `It stops right after starting${code ? `, with code ${code}` : ""}.${times}`, crashed: true };
  }
  if (/^(ImagePullBackOff|ErrImagePull|InvalidImageName)\b/.test(message)) {
    const image = /image \\?"([^"\\]+)\\?"/.exec(message)?.[1];
    const named = image ? `The image ${image}` : "Its image";
    if (/not found|NotFound|manifest unknown/.test(message)) return { what: `${named} doesn't exist.`, crashed: false, image: true };
    if (/unauthorized|denied|authentication required/i.test(message)) return { what: `${named} can't be downloaded without signing in to its registry.`, crashed: false, image: true };
    return { what: `${named} can't be downloaded.`, crashed: false, image: true };
  }
  if (/^CreateContainer(Config)?Error\b/.test(message)) return { what: "It can't start with its current configuration.", crashed: false };
  return undefined;
}

const fallback = (ready: Condition | null) => (ready?.reason === "DeployFailed" ? "It didn't start." : "It isn't ready.");
const sentence = (s: string) => capital(/[.!?]$/.test(s) ? s : `${s}.`);
