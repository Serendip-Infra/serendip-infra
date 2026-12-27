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

/** The pipeline's paths for an order. Paths about environments not in it (that the person can't see) are kept. */
export function pathsOf(order: Order, before: PromotionPath[] | undefined): PromotionPath[] {
  const out = new Map<string, string[]>();
  for (const p of before ?? []) out.set(p.from, p.to.filter((to) => !(to in order)));
  for (const [to, froms] of Object.entries(order)) for (const from of froms) out.set(from, [...(out.get(from) ?? []), to]);
  return [...out].filter(([, to]) => to.length > 0).map(([from, to]) => ({ from, to }));
}

/** Each way a version moves through an order, first to last: dev, test, prod. Only for an order without a problem. */
export function routesOf(order: Order): string[][] {
  const after = (id: string) => Object.keys(order).filter((to) => order[to]!.includes(id));
  const walk = (id: string): string[][] => {
    const next = after(id);
    return next.length === 0 ? [[id]] : next.flatMap(walk).map((rest) => [id, ...rest]);
  };
  return Object.keys(order)
    .filter((id) => order[id]!.length === 0 && after(id).length > 0)
    .flatMap(walk);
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
