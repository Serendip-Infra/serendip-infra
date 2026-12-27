// A minimal history router (ADR 0012: no routing library). Routes are
// matched by the app from the current path; links are real <a href>s, so
// middle-click and Ctrl/Cmd-click open new tabs as usual.
import { useEffect, useState, useSyncExternalStore, type AnchorHTMLAttributes, type MouseEvent } from "react";
import { apiFetch } from "../api/client";
import { decode, keepEnvironment } from "./addresses";
import { inward, lookUp, namesWanted, outward, showNames } from "./names";
import { modern } from "./oldAddresses";

const listeners = new Set<() => void>();

function subscribe(fn: () => void) {
  listeners.add(fn);
  window.addEventListener("popstate", fn);
  return () => {
    listeners.delete(fn);
    window.removeEventListener("popstate", fn);
  };
}

const bar = () => window.location.pathname + window.location.search;

/** The last address read, and where it is inside: names may change while it's open, and it's still the same page. */
let last: { bar: string; at: string } | undefined;

/** Where the browser is, with IDs in place of names (lib/names.ts); undefined while the names aren't known. */
function snapshot(): string | undefined {
  const shown = bar();
  if (last?.bar === shown) return last.at;
  const at = inward(shown);
  if (typeof at !== "string") return undefined;
  last = { bar: shown, at };
  return at;
}

const parse = (loc: string) => {
  const [path, search = ""] = loc.split("?", 2) as [string, string?];
  return { path, query: new URLSearchParams(search) };
};

/** Where the browser is, for code that isn't a component. */
export const currentLocation = () => parse(snapshot() ?? bar());

/** The current path plus query, re-rendering on navigation. */
export function useLocation(): { path: string; query: URLSearchParams } {
  return parse(useSyncExternalStore(subscribe, snapshot) ?? bar());
}

/**
 * Whether the address says where it leads: "ready" when it does, "looking"
 * while its names are read, else why not. A page opened by IDs is ready at
 * once, and its address gets the names as they come.
 */
export function useNames(signedIn: boolean): "ready" | "looking" | "unknown" | "several" | { error: unknown } {
  const at = useSyncExternalStore(subscribe, snapshot);
  const shown = bar();
  const [failed, setFailed] = useState<{ shown: string; why: "unknown" | "several" | { error: unknown } }>();
  useEffect(() => {
    if (!signedIn) return;
    const ctrl = new AbortController();
    if (at === undefined)
      lookUp(shown, ctrl.signal)
        .then((to) => (typeof to === "string" ? listeners.forEach((fn) => fn()) : setFailed({ shown, why: to.missing })))
        .catch((error: unknown) => !ctrl.signal.aborted && setFailed({ shown, why: { error } }));
    else for (const path of namesWanted(at)) apiFetch("GET", path, undefined, ctrl.signal).catch(() => undefined);
    return () => ctrl.abort();
  }, [at, shown, signedIn]);
  if (at !== undefined) return "ready";
  return failed?.shown === shown ? failed.why : "looking";
}

/** Shows names in addresses from now on (main.tsx). */
export function nameAddresses() {
  showNames(() => {
    const at = snapshot();
    if (at === undefined) return;
    const better = outward(at) + window.location.hash;
    if (better === bar() + window.location.hash) return;
    window.history.replaceState(window.history.state, "", better);
    last = { bar: bar(), at };
    // Links on the page say names too, once it's drawn again.
    listeners.forEach((fn) => fn());
  });
}

/** The address a link really leads to: today's, with the environment kept inside a Project. */
export function href(to: string): string {
  const here = currentLocation();
  return keepEnvironment(modern(to, here.path), here);
}

/** Navigates within the console. Only same-origin paths are accepted. */
export function navigate(to: string, { replace = false } = {}) {
  if (!to.startsWith("/") || to.startsWith("//")) return;
  to = href(to);
  const from = currentLocation().path;
  const shown = outward(to);
  if (replace) window.history.replaceState(null, "", shown);
  else window.history.pushState(null, "", shown);
  // An address given with names is looked up; one with IDs is where it says.
  const at = inward(to);
  last = typeof at === "string" ? { bar: bar(), at: at.split("#", 1)[0]! } : undefined;
  listeners.forEach((fn) => fn());
  // A new page starts at its top; the same page, looked at differently, stays put.
  const main = document.getElementById("main");
  if (main && currentLocation().path !== from) main.scrollTop = 0;
}

type LinkProps = Omit<AnchorHTMLAttributes<HTMLAnchorElement>, "href"> & { to: string };

let prefetch: (path: string) => void = () => undefined;
/** Says how to load a page's code early; the route table does (routes.tsx). */
export const onPrefetch = (fn: typeof prefetch) => void (prefetch = fn);

/** Link loads its page's code as soon as it's pointed at or focused, so opening it is instant. */
export function Link({ to, onClick, onPointerEnter, onFocus, ...rest }: LinkProps) {
  const target = href(to);
  const early = () => prefetch(target.split(/[?#]/, 1)[0]!);
  function handle(e: MouseEvent<HTMLAnchorElement>) {
    onClick?.(e);
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    navigate(to);
  }
  return (
    <a
      href={outward(target)}
      onClick={handle}
      onPointerEnter={(e) => {
        onPointerEnter?.(e);
        early();
      }}
      onFocus={(e) => {
        onFocus?.(e);
        early();
      }}
      {...rest}
    />
  );
}

/** Matches "/applications/:id" style patterns; returns params or null. */
export function match(pattern: string, path: string): Record<string, string> | null {
  const p = pattern.split("/").filter(Boolean);
  const s = path.split("/").filter(Boolean);
  if (p.length !== s.length) return null;
  const params: Record<string, string> = {};
  for (let i = 0; i < p.length; i++) {
    const seg = p[i]!;
    const val = s[i]!;
    if (seg.startsWith(":")) params[seg.slice(1)] = decode(val);
    else if (seg !== val) return null;
  }
  return params;
}
