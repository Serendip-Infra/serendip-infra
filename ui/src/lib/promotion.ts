// Editing a Project's promotion order (spec 020's pipeline): each
// environment comes after another one, or versions start there.
import { apiFetch } from "../api/client";
import type { Environment, Pipeline, Project, PromotionPath } from "../api/types";
import { putSpec } from "./specWrite";

/** Environment ID to the ones it comes after. Several is possible through the API. */
export type Order = Record<string, string[]>;

export function orderOf(p: Pipeline | undefined, envs: Environment[]): Order {
  return Object.fromEntries(envs.map((e) => [e.metadata.id, (p?.paths ?? []).filter((x) => x.to.includes(e.metadata.id)).map((x) => x.from)]));
}

/** The pipeline's paths for an order, those after the same one as they're listed in rows. Paths about environments not in it (that the person can't see) are kept. */
export function pathsOf(order: Order, before: PromotionPath[] | undefined, rows = Object.keys(order)): PromotionPath[] {
  const out = new Map<string, string[]>();
  for (const p of before ?? []) out.set(p.from, p.to.filter((to) => !(to in order)));
  for (const to of rows) for (const from of order[to] ?? []) out.set(from, [...(out.get(from) ?? []), to]);
  return [...out].filter(([, to]) => to.length > 0).map(([from, to]) => ({ from, to }));
}

/** Each environment after the one before it. */
export const inARow = (ids: string[]): Order => Object.fromEntries(ids.map((id, i) => [id, i === 0 ? [] : [ids[i - 1]!]]));

const after = (order: Order, id: string) => Object.keys(order).filter((to) => order[to]!.includes(id));

/** The environments as a list: each below what it comes after, and those outside the order last. ids settles what the order leaves open. */
export function rowsOf(order: Order, ids: string[]): string[] {
  const rows: string[] = [];
  const add = (id: string) => {
    // Not before everything it comes after: the last of those comes back here.
    if (rows.includes(id) || order[id]?.some((f) => ids.includes(f) && !rows.includes(f))) return;
    rows.push(id);
    ids.filter((x) => order[x]?.includes(id)).forEach(add);
  };
  ids.filter((id) => !order[id]?.length && after(order, id).length > 0).forEach(add);
  return [...rows, ...ids.filter((id) => !rows.includes(id))];
}

/** An order without id: what came after it now comes after what it came after. */
function without(order: Order, rows: string[], id: string): Order {
  const from = order[id] ?? [];
  const next: Order = { ...order, [id]: [] };
  const children = rows.filter((x) => x !== id && order[x]?.includes(id));
  // The first one was taken out: the next one down is first now.
  const first = from.length > 0 ? undefined : children.find((x) => order[x]!.length === 1);
  for (const x of children) next[x] = x === first ? [] : [...new Set(order[x]!.flatMap((f) => (f === id ? (first ? [first] : from) : [f])))];
  return next;
}

/**
 * Moves id to a place in the list, as dragging it does: it comes after the
 * one above it, and the one it's put in front of comes after it.
 */
export function moveTo(order: Order, rows: string[], id: string, index: number): { order: Order; rows: string[] } {
  if (rows.indexOf(id) === index) return { order, rows };
  const rest = rows.filter((x) => x !== id);
  const next = without(order, rows, id);
  const above = rest[index - 1];
  const below = rest[index];
  if (above !== undefined) next[id] = [above];
  if (below !== undefined && (above === undefined ? next[below]!.length === 0 : next[below]!.includes(above))) next[below] = [...next[below]!.filter((f) => f !== above), id];
  return { order: next, rows: [...rest.slice(0, index), id, ...rest.slice(index)] };
}

/** Makes id come after another one. When that one came after id, id is taken out of its way first. */
export function takeFrom(order: Order, rows: string[], id: string, from: string): { order: Order; rows: string[] } {
  const below = new Set([id]);
  for (const x of rowsOf(order, rows)) if (order[x]?.some((f) => below.has(f))) below.add(x);
  const next = { ...(below.has(from) ? without(order, rows, id) : order), [id]: [from] };
  return { order: next, rows: rowsOf(next, rows) };
}

/** What's wrong with an order, or undefined. The server checks it again. */
export function orderProblem(order: Order, nameOf: (id: string) => string): string | undefined {
  const used = Object.keys(order).filter((id) => order[id]!.length > 0 || Object.values(order).some((f) => f.includes(id)));
  if (used.length === 0) return undefined;
  const firsts = used.filter((id) => order[id]!.length === 0);
  if (firsts.length === 0) return "Every environment comes after another. One has to be first.";
  if (firsts.length > 1) return `Only one can be first, not ${firsts.map(nameOf).join(" and ")}.`;
  const reached = new Set(firsts);
  for (let grew = true; grew; ) {
    grew = false;
    for (const id of used)
      if (!reached.has(id) && order[id]!.some((f) => reached.has(f))) {
        reached.add(id);
        grew = true;
      }
  }
  const lost = used.filter((id) => !reached.has(id));
  return lost.length > 0 ? `Versions can't reach ${lost.map(nameOf).join(" or ")}.` : undefined;
}

/**
 * Reads the Project afresh and saves its promotion order. A Project just
 * made is still getting its status, which mustn't refuse this (specWrite).
 */
export async function saveOrder(id: string, change: (paths: PromotionPath[] | undefined) => PromotionPath[]) {
  const current = await apiFetch<Project>("GET", `/v1/projects/${encodeURIComponent(id)}`);
  await putSpec<Project["spec"], Project>(`/v1/projects/${encodeURIComponent(id)}`, current, { ...current.spec, pipeline: { paths: change(current.spec.pipeline?.paths) } });
}
