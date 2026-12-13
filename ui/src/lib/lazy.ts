// Screens people open rarely load on demand, in their own chunk, so the
// console's first load stays inside its budget (RP-164, spec 036 T013).
// The production CSP allows 'self' scripts, which these chunks are.
import { lazy, type ComponentType } from "react";

/** A named export as a lazily loaded component: lazyNamed(() => import("./x").then((m) => m.Page)). */
export function lazyNamed<P extends object>(load: () => Promise<ComponentType<P>>) {
  return lazy(async () => ({ default: await load() }));
}
