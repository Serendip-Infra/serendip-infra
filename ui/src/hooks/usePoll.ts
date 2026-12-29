// Live-enough status without a watch API (spec 016 plan.md decision 12):
// poll on an interval, pause while the tab is hidden, back off on errors,
// and cancel the in-flight request when the screen goes away.
import { useCallback, useEffect, useRef, useState } from "react";
import { ApiError, isShown, NetworkError } from "../api/client";
import { connectionLost, onConnection } from "../api/connection";
import { onWritten, share } from "../api/shared";

const MAX_BACKOFF_MS = 60_000;
// What one page's parts ask for as it opens is asked once.
const TOGETHER_MS = 2_000;

export interface Poll<T> {
  data: T | undefined;
  /** Undefined while Serendip can't be reached and there's data: the frame says it, and the last known data stays. */
  error: ApiError | NetworkError | undefined;
  loading: boolean;
  updatedAt: Date | undefined;
  refresh: () => void;
}

export function usePoll<T>(load: (signal: AbortSignal) => Promise<T>, intervalMs: number, key: string): Poll<T> {
  const [data, setData] = useState<T>();
  const [error, setError] = useState<ApiError | NetworkError>();
  const [updatedAt, setUpdatedAt] = useState<Date>();
  const [tick, setTick] = useState(0);
  const loadRef = useRef(load);
  loadRef.current = load;
  const askAgain = useRef(false);

  // A new key is a different resource: start clean.
  useEffect(() => {
    setData(undefined);
    setError(undefined);
    setUpdatedAt(undefined);
  }, [key]);

  useEffect(() => {
    const ctrl = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    let failures = 0;
    let stopped = false;
    // How old an answer may be: from the page's other parts as it opens, and
    // none at all when a person asked again or came back to the tab.
    let accept = askAgain.current ? 0 : TOGETHER_MS;
    askAgain.current = false;

    async function run() {
      timer = undefined;
      if (stopped) return;
      if (document.hidden) return; // resumed by the visibilitychange handler
      // Another part of the page may have just asked the same: share its
      // answer, at most half an interval old, and say its real age.
      const shared = share(ctrl.signal, accept);
      try {
        const value = await loadRef.current(ctrl.signal);
        if (stopped) return;
        accept = intervalMs / 2;
        failures = 0;
        setData(value);
        setError(undefined);
        setUpdatedAt(new Date(shared.at ?? Date.now()));
      } catch (err) {
        if (stopped || ctrl.signal.aborted) return;
        if (!isShown(err)) throw err;
        failures++;
        setError(err);
        if (err instanceof ApiError && err.status === 401) return; // the session gate takes over
      }
      schedule();
    }

    function schedule() {
      if (stopped) return;
      let delay = intervalMs;
      if (failures > 0) delay = Math.min(MAX_BACKOFF_MS, intervalMs * 2 ** failures);
      timer = setTimeout(run, delay);
    }

    function onVisibility() {
      if (!document.hidden && timer === undefined && !stopped) {
        accept = 0;
        void run();
      }
      if (document.hidden && timer !== undefined) {
        clearTimeout(timer);
        timer = undefined;
      }
    }

    // Back after a lost connection: don't sit out the back-off.
    const offConnection = onConnection(() => {
      if (connectionLost() || failures === 0 || timer === undefined) return;
      clearTimeout(timer);
      accept = 0;
      void run();
    });
    document.addEventListener("visibilitychange", onVisibility);
    void run();
    return () => {
      stopped = true;
      offConnection();
      ctrl.abort();
      if (timer !== undefined) clearTimeout(timer);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [intervalMs, key, tick]);

  const refresh = useCallback(() => {
    askAgain.current = true;
    setTick((t) => t + 1);
  }, []);
  const kept = data !== undefined && error instanceof NetworkError && error.unreachable;
  return { data, error: kept ? undefined : error, loading: data === undefined && error === undefined, updatedAt, refresh };
}

/** Asks a slow poll again after each write: what a person just made shows at once in the frame around it. */
export function useAfterWrites(...polls: Array<{ refresh: () => void }>) {
  const latest = useRef(polls);
  latest.current = polls;
  useEffect(() => onWritten(() => latest.current.forEach((p) => p.refresh())), []);
}

/** Re-renders every few seconds so relative times ("12 s ago") stay true. */
export function useNow(everyMs = 5_000): Date {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const id = setInterval(() => setNow(new Date()), everyMs);
    return () => clearInterval(id);
  }, [everyMs]);
  return now;
}
