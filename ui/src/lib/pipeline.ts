// A Project's pipeline (spec 020): the order releases move through its
// Environments. This only arranges what the API returned; the server
// enforces the pipeline on every deploy and promotion.
import type { Environment, Pipeline } from "../api/types";

const paths = (p: Pipeline | undefined) => p?.paths ?? [];

/** The Environment new releases enter: the one no path promotes into. */
export function entryEnvironment(p: Pipeline | undefined): string | undefined {
  const targets = new Set(paths(p).flatMap((x) => x.to));
  return paths(p).find((x) => !targets.has(x.from))?.from;
}

/** Where a release in envId may be promoted to directly. */
export function promotionTargets(p: Pipeline | undefined, envId: string): string[] {
  return paths(p).find((x) => x.from === envId)?.to ?? [];
}

/** Where what runs in envId may be promoted: along the order, or, without one, to any other of all. */
export function mayPromoteTo(p: Pipeline | undefined, envId: string, all: string[]): string[] {
  return paths(p).length === 0 ? all.filter((id) => id !== envId) : promotionTargets(p, envId);
}

/** Where new versions go once envId is deleted: the server joins the order up around it. */
export type AfterDelete = "same" | "no order" | "split" | { first: string } | { next: string[]; from: string[] };

export function afterDelete(p: Pipeline | undefined, envId: string): AfterDelete {
  const next = promotionTargets(p, envId);
  const from = paths(p).filter((x) => x.to.includes(envId)).map((x) => x.from);
  if (next.length === 0 && from.length === 0) return "same";
  const left = paths(p).filter((x) => x.from !== envId);
  if (from.length > 0) {
    if (next.length > 0) return { next, from };
    return left.some((x) => x.to.some((t) => t !== envId)) ? "same" : "no order";
  }
  const firsts = next.filter((t) => !left.some((x) => x.to.includes(t)));
  if (firsts.length > 1) return "split";
  return left.length === 0 ? "no order" : { first: firsts[0]! };
}

/**
 * Whether a new release (the Component's latest) may be deployed to envId:
 * anywhere without a pipeline, otherwise only where releases enter.
 */
export function acceptsNewRelease(p: Pipeline | undefined, envId: string): boolean {
  return paths(p).length === 0 || entryEnvironment(p) === envId;
}

/**
 * The Environments in the order versions move, as the server lists them
 * (Pipeline.Environments): the first, then each with what it leads to right
 * after it, and none before all that lead to it. Then any the pipeline
 * doesn't name, by name. inPipeline is false for those.
 */
export function orderEnvironments(p: Pipeline | undefined, envs: Environment[]): Array<{ env: Environment; inPipeline: boolean }> {
  const byId = new Map(envs.map((e) => [e.metadata.id, e]));
  const order: string[] = [];
  const visit = (id: string) => {
    if (order.includes(id) || paths(p).some((x) => x.to.includes(id) && !order.includes(x.from))) return;
    order.push(id);
    promotionTargets(p, id).forEach(visit);
  };
  const first = entryEnvironment(p);
  if (first) visit(first);
  const out = order.flatMap((id) => (byId.has(id) ? [{ env: byId.get(id)!, inPipeline: true }] : []));
  const rest = envs.filter((e) => !order.includes(e.metadata.id)).sort((a, b) => a.metadata.name.localeCompare(b.metadata.name));
  return [...out, ...rest.map((env) => ({ env, inPipeline: paths(p).length === 0 }))];
}

/** The owner of that kind a resource has, from its owner references. */
export function ownerOf(m: { ownerRefs?: Array<{ kind: string; id: string }> }, kind: string): string | undefined {
  return m.ownerRefs?.find((o) => o.kind === kind)?.id;
}
