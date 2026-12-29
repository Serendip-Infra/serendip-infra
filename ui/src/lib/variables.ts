// An app's variables as one list (spec 035 T053): plain and secret ones,
// for everywhere (the Component) or for one environment (its Deployment's
// overrides). They're changed one at a time, each on what's stored at that
// moment, so a change made meanwhile elsewhere in the app isn't undone. The
// rules mirror core/resource/secretenv.go.
import { ApiError, apiFetch } from "../api/client";
import type { Component, ComponentSecretEnv, Deployment } from "../api/types";
import { envNameRE, maxSecretEnv } from "./secretEnv";

/** A place an app runs, and so can have values of its own. */
export interface VariablePlace {
  /** The Deployment. */
  id: string;
  env: { id: string; name: string; production?: boolean | undefined };
  /** It runs the newest version by itself; otherwise a version gets there by promotion. */
  follows: boolean;
  release?: string | undefined;
}

/** What a variable holds: a plain value, or a key of a Secret. */
export type Held = { plain: string } | { secret: string; key: string };
export interface Variable {
  name: string;
  /** The Deployment it's for; absent for everywhere. */
  at?: string | undefined;
  /** Absent for a dependency's address, which Serendip sets. */
  held?: Held;
  /** The Component whose address it is. */
  addressOf?: string;
}
interface Holder {
  env?: Record<string, string>;
  secretEnv?: ComponentSecretEnv[];
}

const isSecret = (h: Held | undefined) => h !== undefined && "secret" in h;
const byName = (a: Variable, b: Variable) => (a.name < b.name ? -1 : a.name > b.name ? 1 : (a.at ? 1 : 0) - (b.at ? 1 : 0));

const heldBy = (x: Holder | undefined, at?: string): Variable[] => [
  ...Object.entries(x?.env ?? {}).map(([name, plain]) => ({ name, at, held: { plain } })),
  ...(x?.secretEnv ?? []).map((e) => ({ name: e.env, at, held: { secret: e.secret, key: e.key } })),
];

/** Every variable, by name, the one for everywhere before those of one environment. */
export function variablesOf(comp: Component, deployments: Deployment[]): Variable[] {
  const addresses = (comp.spec.dependencies ?? []).map((d): Variable => ({ name: d.env, addressOf: d.component }));
  return [...heldBy(comp.spec), ...addresses, ...deployments.flatMap((d) => heldBy(d.spec.overrides, d.metadata.id))].sort(byName);
}

/** What the Deployment at gets: its own value before the one for everywhere. */
export function gotBy(list: Variable[], at: string | undefined): Variable[] {
  return list.filter((v) => (v.at ? v.at === at : !list.some((own) => own.at !== undefined && own.at === at && own.name === v.name)));
}

/** Why name can't be used for a value of this kind there; was is the one being edited. */
export function nameProblem(name: string, secret: boolean, at: string | undefined, list: Variable[], was?: Variable): string | undefined {
  if (!envNameRE.test(name)) return "Use letters, digits and underscores, not starting with a digit.";
  // By name and place: the list is read again while a dialog is open.
  const rest = list.filter((v) => !(was && v.name === was.name && v.at === was.at && !v.addressOf));
  const others = rest.filter((v) => v.name === name);
  if (others.some((v) => v.at === at)) return others.some((v) => v.addressOf) ? "Serendip sets this one, to another app's address." : "It's in the list already. Edit it there.";
  // Everywhere and one environment can't differ in kind; two environments may.
  const clash = others.find((v) => (at === undefined || v.at === undefined) && (v.addressOf ? secret : isSecret(v.held) !== secret));
  if (clash) return clash.addressOf ? "Serendip sets this one, to another app's address." : `It's ${secret ? "a plain value" : "a secret"} ${clash.at ? "in one environment" : "everywhere"}, so it has to be one here too.`;
  if (secret && rest.filter((v) => v.at === at && isSecret(v.held)).length >= maxSecretEnv) return `At most ${maxSecretEnv} secrets.`;
  return undefined;
}

/** The variables of x with was gone and next there. Everything else in x stays. */
export function withVariable<T extends Holder>(x: T, was: Variable | undefined, next: { name: string; held: Held } | undefined): T {
  const { env: oldEnv = {}, secretEnv: oldSecret = [], ...rest } = x;
  const env = { ...oldEnv };
  const at = oldSecret.findIndex((e) => e.env === was?.name);
  const secretEnv = oldSecret.filter((_, i) => i !== at);
  if (was) delete env[was.name];
  if (next && "secret" in next.held) secretEnv.splice(at < 0 ? secretEnv.length : at, 0, { env: next.name, secret: next.held.secret, key: next.held.key });
  else if (next && "plain" in next.held) env[next.name] = next.held.plain;
  return { ...rest, ...(Object.keys(env).length > 0 ? { env } : {}), ...(secretEnv.length > 0 ? { secretEnv } : {}) } as T;
}

/** The Component or Deployment with the change in it. */
export function changed<T extends Component | Deployment>(r: T, at: string | undefined, was: Variable | undefined, next: { name: string; held: Held } | undefined): T {
  if (!at) return { ...r, spec: withVariable((r as Component).spec, was, next) } as T;
  const spec = (r as Deployment).spec;
  return { ...r, spec: { ...spec, overrides: withVariable(spec.overrides ?? {}, was, next) } } as T;
}

/** The variable isn't what the person was shown any more. */
export class ChangedMeanwhile extends Error {}

export const holderPath = (compId: string, at: string | undefined) => (at ? `/v1/deployments/${encodeURIComponent(at)}` : `/v1/components/${encodeURIComponent(compId)}`);

/** Adds (no was), changes, or removes (no next) one variable. */
export async function saveVariable(compId: string, at: string | undefined, was: Variable | undefined, next: { name: string; held: Held } | undefined): Promise<void> {
  const path = holderPath(compId, at);
  const once = async () => {
    const now = await apiFetch<Component | Deployment>("GET", path);
    const list = heldBy(at ? (now as Deployment).spec.overrides : (now as Component).spec, at);
    const find = (name: string) => list.find((v) => v.name === name)?.held;
    if (was && JSON.stringify(find(was.name)) !== JSON.stringify(was.held)) throw new ChangedMeanwhile();
    if (next && next.name !== was?.name && find(next.name)) throw new ChangedMeanwhile();
    await apiFetch("PUT", path, changed(now, at, was, next));
  };
  // A status write during a rollout can come in between: once more then. A refusal answers the same again.
  await once().catch((err) => (err instanceof ApiError && err.status === 409 ? once() : Promise.reject(err)));
}

/** When a change there reaches what runs, in one sentence. */
export function reaches(at: string | undefined, places: VariablePlace[]): string {
  const one = places.find((p) => p.id === at);
  if (one) return `Restarts it in ${one.env.name}.`;
  const names = (list: VariablePlace[]) => list.map((p) => p.env.name).join(", ");
  const now = places.filter((p) => p.follows);
  const later = places.filter((p) => !p.follows);
  if (places.length === 0) return "It gets this when it's first deployed.";
  return [now.length > 0 && `Restarts it in ${names(now)}.`, later.length > 0 && `Reaches ${names(later)} when you promote a version there.`].filter(Boolean).join(" ");
}

/** Whether p may run an older version than the newest, so what's listed for everywhere may not be there yet. */
export function mayBeBehind(p: VariablePlace, places: VariablePlace[]): boolean {
  if (p.follows) return false;
  const newest = places.find((x) => x.follows)?.release;
  return !newest || newest !== p.release;
}
