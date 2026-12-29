// An open terminal, from the console's side (spec 035 plan decision 14): a
// stream of output, and small numbered requests for what's typed and the
// screen's size. What's typed and shown is in no log, address or store.
import { ApiError, apiSend, apiStream, isShown } from "../api/client";

export interface ShellSize {
  cols: number;
  rows: number;
}
/** Where a terminal can be opened: an instance, its app's own container first. */
export interface ShellInstance {
  name: string;
  containers: string[];
}
export interface OpenedShell {
  id: string;
  instance: string;
  container: string;
}
/** Why a terminal ended: the server's reason and words, or "lost" when it couldn't say. */
export interface ShellEnd {
  reason: string;
  message: string;
}

/** The most one request types. */
const TYPED_AT_ONCE = 32 << 10;
/** The size is sent this often though it's the same: that's how a cut connection is noticed. */
const SIZE_EVERY_MS = 20_000;
/** How long a piece is sent again without an answer. The server types a piece once, however often it comes. */
const LOST_AFTER_MS = 45_000;
/** After a refusal the server ends the output, with the reason, within its 30 seconds. */
const REASON_WITHIN_MS = 45_000;
/** Opening looks for the instance and starts a shell: the server gives it 20 s. */
const OPEN_WITHIN_MS = 30_000;

const lost: ShellEnd = { reason: "lost", message: "The connection to Serendip was lost. The server ends the terminal." };

export const terminalsPath = (deployment: string) => `/v1/deployments/${encodeURIComponent(deployment)}/terminals`;

export const openShell = (deployment: string, body: { instance: string; container: string } & ShellSize) => apiSend<OpenedShell>(terminalsPath(deployment), body, undefined, OPEN_WITHIN_MS);

export const closeShell = (deployment: string, id: string) => apiSend<void>(`${terminalsPath(deployment)}/${encodeURIComponent(id)}/close`, {});

const wait = (ms: number, signal: AbortSignal) =>
  new Promise<void>((done) => {
    if (signal.aborted) return done();
    const id = setTimeout(stop, ms);
    function stop() {
      clearTimeout(id);
      signal.removeEventListener("abort", stop);
      done();
    }
    signal.addEventListener("abort", stop);
  });

function toBase64(b: Uint8Array): string {
  let s = "";
  for (const c of b) s += String.fromCharCode(c);
  return btoa(s);
}
const fromBase64 = (s: string) => Uint8Array.from(atob(s), (c) => c.charCodeAt(0));

export interface Shell {
  /** byItself: the screen answered a program, so it doesn't count as typing. */
  type: (data: Uint8Array, byItself: boolean) => void;
  /** The screen has another size now. */
  resized: () => void;
  /** Why it ended. It never fails; once left by signal, it says "lost" to nobody. */
  ended: Promise<ShellEnd>;
}

/** Joins an open terminal to a screen until either ends it. Leaving, by signal, ends it on the server too. */
export function joinShell(deployment: string, id: string, screen: { size: () => ShellSize; write: (output: Uint8Array) => Promise<void> | void }, left: AbortSignal): Shell {
  const path = `${terminalsPath(deployment)}/${encodeURIComponent(id)}`;
  const stop = new AbortController();
  const signal = AbortSignal.any([left, stop.signal]);

  /** Sends one part, again while there's no answer. False once the terminal is gone. */
  async function post(part: string, body: object): Promise<boolean> {
    let answered = Date.now();
    while (!signal.aborted) {
      try {
        await apiSend(`${path}/${part}`, body, signal);
        return true;
      } catch (err) {
        if (signal.aborted) return false;
        const status = err instanceof ApiError ? err.status : 0;
        // The program isn't taking input now. It may later, and the server
        // ends the terminal if it never does.
        if (status === 409 || status === 429) answered = Date.now();
        else if (!isShown(err) || (status > 0 && status < 500)) {
          await wait(REASON_WITHIN_MS, signal);
          break;
        } else if (Date.now() - answered > LOST_AFTER_MS) break;
      }
      await wait(1_000, signal);
    }
    stop.abort();
    return false;
  }

  // One request at a time; what comes meanwhile goes with the next.
  let queue: Array<{ data: Uint8Array; byItself: boolean }> = [];
  let sending = false;
  let typed = 0;
  async function sendTyped() {
    if (sending) return;
    sending = true;
    while (queue.length > 0) {
      const byItself = queue[0]!.byItself;
      const parts: Uint8Array[] = [];
      let size = 0;
      while (queue[0]?.byItself === byItself && size < TYPED_AT_ONCE) {
        const { data } = queue[0];
        const part = data.subarray(0, TYPED_AT_ONCE - size);
        parts.push(part);
        size += part.length;
        if (part.length < data.length) queue[0] = { data: data.subarray(part.length), byItself };
        else queue.shift();
      }
      const data = new Uint8Array(size);
      let at = 0;
      for (const p of parts) {
        data.set(p, at);
        at += p.length;
      }
      if (!(await post("input", { seq: ++typed, data: toBase64(data), ...(byItself ? { answer: true } : {}) }))) {
        queue = [];
        return; // and nothing more is sent
      }
    }
    sending = false;
  }

  let sizing = false;
  let again = false;
  let sizes = 0;
  async function sendSize() {
    again = true;
    if (sizing) return;
    sizing = true;
    while (again) {
      again = false;
      if (!(await post("size", { seq: ++sizes, ...screen.size() }))) return;
    }
    sizing = false;
  }
  const timer = setInterval(() => void sendSize(), SIZE_EVERY_MS);

  async function read(): Promise<ShellEnd> {
    let end: ShellEnd | undefined;
    try {
      await apiStream<{ output?: string; end?: string; message?: string }>(`${path}/output`, (l) => (l.output ? screen.write(fromBase64(l.output)) : undefined), signal, undefined, (l) => {
        end = { reason: l.end ?? "", message: l.message ?? "The terminal ended." };
      });
    } catch (err) {
      // It ended before it could be read: the server says why.
      if (err instanceof ApiError && !signal.aborted) end = { reason: "refused", message: err.detail ?? err.title };
    } finally {
      clearInterval(timer);
      stop.abort();
    }
    return end ?? lost;
  }
  return {
    type(data, byItself) {
      if (signal.aborted || data.length === 0) return;
      queue.push({ data, byItself });
      void sendTyped();
    },
    resized: () => void (!signal.aborted && sendSize()),
    ended: read(),
  };
}
