// Where the Logs page's lines come from (spec 035 plan decision 26): the
// live stream, and the stored ones when the observability package is ready.
import { useCallback, useEffect, useRef, useState } from "react";
import { ApiError, apiFetch, apiStream, isShown, type NetworkError } from "../../api/client";
import type { LogLine, LogSearchPage } from "../../api/types";
import { QUERY_TIMEOUT_MS } from "../Observability";

/** Kept from a stream while it's watched. */
const MAX_LIVE = 5_000;
/** Stored lines read at a time, in pages of the server's largest. */
const PAGE = 500;
const PAGES = 4;
/** A page can be empty with more behind it: how many of those in one go. */
const HOPS = 10;

const wait = (ms: number, signal: AbortSignal) =>
  new Promise<void>((done) => {
    const id = setTimeout(done, ms);
    signal.addEventListener("abort", () => (clearTimeout(id), done()), { once: true });
  });
const visible = (signal: AbortSignal) =>
  new Promise<void>((done) => {
    if (!document.hidden) return done();
    const look = () => document.hidden || (document.removeEventListener("visibilitychange", look), done());
    document.addEventListener("visibilitychange", look);
    signal.addEventListener("abort", () => (document.removeEventListener("visibilitychange", look), done()), { once: true });
  });
const keyOf = (l: LogLine) => `${l.time}\n${l.instance}\n${l.line}`;

export interface Running {
  lines: LogLine[] | undefined;
  /** Older ones were left out (a read that isn't live). */
  truncated?: boolean | undefined;
  /** Why it stopped by itself, or what's missing. */
  note?: string | undefined;
  error?: ApiError | NetworkError | undefined;
}

/**
 * The lines of the instances running now: the newest, and while live each
 * new one. It connects again by itself, asking only for what came since;
 * onStop says it gave up. from is when to start, in ms; skip reads nothing.
 */
export function useRunningLines(base: string, { allowed, live, from, tail, skip, ended = false, onStop }: { allowed: boolean; live: boolean; from: number; tail: number; skip: boolean; /** Nothing more will be written: one last read gets what the stream didn't. */ ended?: boolean; onStop: () => void }): Running {
  const [state, setState] = useState<Running>({ lines: undefined });
  const newest = useRef(0);
  const known = useRef(new Set<string>());
  const stop = useRef(onStop);
  stop.current = onStop;

  useEffect(() => {
    newest.current = 0;
    known.current = new Set();
    setState({ lines: undefined });
  }, [base, from, tail, skip]);

  useEffect(() => {
    if (!allowed) return;
    if (skip) return setState({ lines: [] });
    if (!live && !ended && newest.current > 0) return; // paused: what's there stays
    const ctrl = new AbortController();
    let waiting: LogLine[] = [];
    let timer: ReturnType<typeof setTimeout> | undefined;
    const show = () => {
      clearTimeout(timer);
      timer = undefined;
      const add = waiting;
      waiting = [];
      if (!ctrl.signal.aborted) setState((s) => ({ lines: [...(s.lines ?? []), ...add].slice(-MAX_LIVE), truncated: s.truncated }));
    };
    const take = (l: LogLine) => {
      const key = keyOf(l);
      if (known.current.has(key)) return;
      known.current.add(key);
      if (known.current.size > 2 * MAX_LIVE) known.current = new Set([...known.current].slice(-MAX_LIVE));
      newest.current = Math.max(newest.current, Date.parse(l.time));
      waiting.push(l);
      // Shown together ten times a second, however fast they come.
      timer ??= setTimeout(show, 100);
    };
    const query = () => {
      const since = Math.max(1, Math.ceil((Date.now() - (newest.current > 0 ? newest.current - 5_000 : from)) / 1000));
      return `tailLines=${tail}&sinceSeconds=${since}`;
    };
    async function run() {
      if (!live) {
        const r = await apiFetch<{ lines: LogLine[] | null; truncated?: boolean }>("GET", `${base}?${query()}`, undefined, ctrl.signal);
        (r.lines ?? []).forEach(take);
        show();
        if (r.truncated && !ctrl.signal.aborted) setState((s) => ({ ...s, truncated: true }));
        return;
      }
      for (let quiet = 0; !ctrl.signal.aborted; ) {
        const before = newest.current;
        // An app that says nothing has no first line to wait for.
        const first = setTimeout(show, 1_500);
        const end = await apiStream<LogLine>(`${base}?follow=true&${query()}`, take, ctrl.signal).finally(() => clearTimeout(first));
        show();
        quiet = newest.current > before ? 0 : quiet + 1;
        if (end === "error" && quiet >= 3) {
          setState((s) => ({ ...s, note: "The platform can't give new lines now." }));
          return stop.current();
        }
        // Between two runs of an app that keeps stopping, and for one that's quiet or gone.
        if (end !== "maxDuration" && end !== "idle") await wait(Math.min(30_000, 3_000 * 2 ** quiet), ctrl.signal);
        await visible(ctrl.signal);
      }
    }
    run().catch((err: unknown) => {
      if (ctrl.signal.aborted) return;
      if (!isShown(err)) throw err;
      show();
      setState((s) => (err instanceof ApiError && err.status === 429 ? { ...s, lines: s.lines ?? [], note: "You have logs open live in several places. Close one to go on." } : { ...s, error: err }));
      if (live) stop.current();
    });
    return () => {
      show();
      clearTimeout(timer);
      ctrl.abort();
    };
  }, [base, allowed, live, from, tail, skip, ended]);
  return state;
}

export interface Stored {
  /** Oldest first. */
  lines: LogLine[];
  /** There are older ones that weren't read. */
  more: boolean;
  readMore: () => void;
  busy: boolean;
  /** The first page came, or failed. */
  read: boolean;
  error: ApiError | NetworkError | undefined;
}
const nothing = { lines: [] as LogLine[], next: undefined as string | undefined, read: false, error: undefined as ApiError | NetworkError | undefined };

/** Stored lines of a time, newest pages first: up to 2,000, and more on request. to absent is now. */
export function useStoredLines(base: string, { on, from, to, q }: { on: boolean; from: number; to: number | undefined; q: string }): Stored {
  const [state, setState] = useState(nothing);
  const [busy, setBusy] = useState(false);
  const ctrl = useRef<AbortController | undefined>(undefined);
  const range = useRef("");

  const read = useCallback(
    async (before: string | undefined) => {
      ctrl.current?.abort();
      const c = new AbortController();
      ctrl.current = c;
      setBusy(true);
      let cursor = before;
      try {
        for (let page = 0, hops = 0; page < PAGES && hops < HOPS; hops++) {
          const p = new URLSearchParams(range.current);
          if (cursor) p.set("before", cursor);
          const got = await apiFetch<LogSearchPage>("GET", `${base}/search?${p}`, undefined, c.signal, QUERY_TIMEOUT_MS);
          if (c.signal.aborted) return;
          const lines = (got.lines ?? []).map((l) => ({ time: l.time, instance: l.instance, line: l.line })).reverse();
          cursor = got.next || undefined;
          if (lines.length > 0) page++;
          setState((s) => ({ lines: [...lines, ...s.lines], next: cursor, read: true, error: undefined }));
          if (!cursor) break;
        }
      } catch (err) {
        if (c.signal.aborted) return;
        if (!isShown(err)) throw err;
        setState((s) => ({ ...s, next: cursor, read: true, error: err }));
      }
      if (ctrl.current === c) setBusy(false);
    },
    [base],
  );

  useEffect(() => {
    setState(nothing);
    if (!on) return;
    range.current = new URLSearchParams({ ...(q ? { q } : {}), from: new Date(from).toISOString(), to: new Date(to ?? Date.now()).toISOString(), limit: String(PAGE) }).toString();
    void read(undefined);
    return () => ctrl.current?.abort();
  }, [read, on, from, to, q]);

  return { lines: state.lines, more: state.next !== undefined, readMore: () => void (state.next && read(state.next)), busy: on && busy, read: state.read, error: state.error };
}
