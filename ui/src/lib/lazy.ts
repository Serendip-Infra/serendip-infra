// Screens people open rarely load on demand, in their own chunk, so the
// console's first load stays inside its budget (RP-164, spec 036 T013).
// The production CSP allows 'self' scripts, which these chunks are.
import { lazy, type ComponentType } from "react";

/** A part of the console the server didn't give. */
export class MissingChunkError extends Error {}

/** The build this page runs: the file name of its entry script, which changes with every build. */
const entryOf = (doc: Document) => doc.querySelector('script[type="module"][src]')?.getAttribute("src") ?? undefined;

const reloadedFor = "serendip.reloaded";

/**
 * An open tab asks for files of the build it was loaded with. After an
 * upgrade those are gone, and a reload is all it takes. So: reload when the
 * server now has another build, and at most once for each build it has. When
 * it's the same build, or the server can't be reached, reloading would only
 * lose the page.
 */
export async function reloadAfterUpgrade(reload = () => window.location.reload()): Promise<boolean> {
  try {
    const res = await fetch("/", { cache: "no-store", credentials: "same-origin" });
    if (!res.ok) return false;
    const served = entryOf(new DOMParser().parseFromString(await res.text(), "text/html"));
    if (!served || served === entryOf(document) || sessionStorage.getItem(reloadedFor) === served) return false;
    sessionStorage.setItem(reloadedFor, served);
    reload();
    return true;
  } catch {
    return false;
  }
}

/**
 * An area of the console: the pages of one file, loaded together on demand.
 * prefetch loads it early; a failure there is met again, and handled, when
 * the page opens.
 */
export function area<M>(load: () => Promise<M>) {
  return {
    page: <P extends object>(pick: (m: M) => ComponentType<P>) => lazyNamed(() => load().then(pick)),
    prefetch: () => void load().catch(() => undefined),
  };
}

/** A named export as a lazily loaded component: lazyNamed(() => import("./x").then((m) => m.Page)). */
export function lazyNamed<P extends object>(load: () => Promise<ComponentType<P>>, reload?: () => void) {
  return lazy(async () => {
    try {
      return { default: await load() };
    } catch (err) {
      if (await reloadAfterUpgrade(reload)) return new Promise<never>(() => undefined); // the page is going away
      throw new MissingChunkError(err instanceof Error ? err.message : String(err));
    }
  });
}
