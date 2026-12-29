// The activity log as a list that grows both ways (spec 035 T023).
import { useCallback, useEffect, useState } from "react";
import { ApiError, apiFetch, isShown, type NetworkError } from "../api/client";
import type { ActivityEntry, ActivityList } from "../api/types";
import { usePoll } from "./usePoll";

const PAGE = 50;
/** One answer looks at so much and no more (RP-352), so a filter that matches little needs many: this many in a row, then the reader is asked. */
const LOOKS = 40;

interface Held {
  path: string;
  entries: ActivityEntry[];
  next: string | undefined;
  /** How many entries are wanted. */
  goal: number;
  looks: number;
}

/** What a new first page adds to what's held. Without a common entry there may be others between them, so the list starts again. */
export function withNewest(held: Held, page: ActivityList): Held {
  const known = new Set(held.entries.map((e) => e.id));
  const added = page.entries.filter((e) => !known.has(e.id));
  if (added.length === 0) return held;
  if (added.length === page.entries.length && page.next && held.entries.length > 0) return { ...held, entries: page.entries, next: page.next, goal: PAGE, looks: 0 };
  // The goal grows too, so what's new isn't taken for older entries found.
  return { ...held, entries: [...added, ...held.entries], goal: held.goal + added.length };
}

/** The entries of path (/v1/activity?… without limit and after), newest first and kept up to date; older ones on request. */
export function useActivity(path: string) {
  const asked = `${path}${path.includes("?") ? "&" : "?"}limit=${PAGE}`;
  const first = usePoll(async (s) => ({ path, page: await apiFetch<ActivityList>("GET", asked, undefined, s) }), 15_000, asked);
  const [held, setHeld] = useState<Held>();
  const [failed, setFailed] = useState<ApiError | NetworkError>();
  const { data, refresh } = first;

  useEffect(() => setFailed(undefined), [path]);
  useEffect(() => {
    if (data?.path !== path) return;
    const { entries, next } = data.page;
    setHeld((h) => (h?.path === path ? withNewest(h, data.page) : { path, entries, next, goal: PAGE, looks: 0 }));
  }, [data, path]);

  const here = held?.path === path ? held : undefined;
  const looking = here !== undefined && here.next !== undefined && here.entries.length < here.goal && here.looks < LOOKS && !failed;
  const next = here?.next;
  useEffect(() => {
    if (!looking || !next) return;
    const ctrl = new AbortController();
    apiFetch<ActivityList>("GET", `${asked}&after=${encodeURIComponent(next)}`, undefined, ctrl.signal)
      .then((page) => {
        if (ctrl.signal.aborted) return;
        setHeld((h) => {
          if (h?.path !== path || h.next !== next) return h;
          const known = new Set(h.entries.map((e) => e.id));
          return { ...h, entries: [...h.entries, ...page.entries.filter((e) => !known.has(e.id))], next: page.next, looks: h.looks + 1 };
        });
      })
      .catch((err: unknown) => {
        if (ctrl.signal.aborted || !isShown(err)) return;
        // Serendip restarted: its older positions are gone, so start again.
        if (err instanceof ApiError && err.status === 400) {
          setHeld(undefined);
          refresh();
        } else setFailed(err);
      });
    return () => ctrl.abort();
  }, [looking, next, asked, path, refresh]);

  const older = useCallback(() => {
    setFailed(undefined);
    setHeld((h) => h && { ...h, goal: h.entries.length + PAGE, looks: 0 });
  }, []);
  return {
    entries: here?.entries,
    error: here ? undefined : first.error,
    /** Why the last older ones didn't come. */
    olderError: failed,
    looking,
    more: next !== undefined,
    older,
    pending: data?.path === path && data.page.olderPending === true,
  };
}
