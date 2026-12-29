// Reads the console's polls share (spec 035 item 45, P2). One page often
// polls the same list in several places: they share one request, by its
// path. Only polls opt in (usePoll, through their abort signal): a form or a
// one-off read always asks the server itself.

interface Sharing {
  /** The oldest answer this poll accepts instead of asking again; 0 joins only a request still on its way. */
  maxAgeMs: number;
  /** When the oldest answer it got was given: what "Updated … ago" means. */
  at?: number;
}

/** What a shared request answered, its body read once. */
interface Answer {
  status: number;
  statusText: string;
  headers: Headers;
  text: string;
}

interface Entry {
  answer: Promise<Answer>;
  /** Undefined while it's still on its way. */
  at?: number;
  users: number;
  stop: AbortController;
}

const sharing = new WeakMap<AbortSignal, Sharing>();
const entries = new Map<string, Entry>();
const KEEP_MS = 30_000;

/** Lets requests made with signal share answers up to maxAgeMs old. The result says how old the answer was. */
export function share(signal: AbortSignal, maxAgeMs: number): Sharing {
  const s: Sharing = { maxAgeMs: Math.min(maxAgeMs, KEEP_MS) };
  sharing.set(signal, s);
  return s;
}

/** Forgets every shared answer: a write may have changed any of them, and a session's end all of them. */
export function forgetShared() {
  entries.clear(); // those still waiting keep their request; nobody new joins it
}

const writers = new Set<() => void>();

/** Calls then after each write the console makes, until the returned function is called. */
export function onWritten(then: () => void): () => void {
  writers.add(then);
  return () => void writers.delete(then);
}

export function written() {
  for (const then of [...writers]) then();
}

/** Runs send, or joins the same request already made, when signal shares. Undefined when it doesn't. */
export function sharedRequest(path: string, signal: AbortSignal | undefined, send: (signal: AbortSignal) => Promise<Response>): Promise<Response> | undefined {
  const s = signal && sharing.get(signal);
  if (!s) return undefined;
  for (const [k, e] of entries) if (e.at !== undefined && Date.now() - e.at > KEEP_MS) entries.delete(k);
  let e = entries.get(path);
  if (!e || (e.at !== undefined && Date.now() - e.at >= s.maxAgeMs)) {
    const stop = new AbortController();
    const made: Entry = { users: 0, stop, answer: send(stop.signal).then(async (r) => ({ status: r.status, statusText: r.statusText, headers: r.headers, text: await r.text() })) };
    const drop = () => entries.get(path) === made && entries.delete(path);
    made.answer.then(
      (a) => (a.status < 400 ? (made.at = Date.now()) : drop()), // a refusal is shared only with those already waiting
      drop,
    );
    entries.set(path, made);
    e = made;
  }
  return use(path, e, s, signal);
}

async function use(path: string, e: Entry, s: Sharing, signal: AbortSignal): Promise<Response> {
  e.users++;
  let leave: (() => void) | undefined;
  const left = new Promise<never>((_, reject) => {
    leave = () => reject(signal.reason);
    if (signal.aborted) leave();
    else signal.addEventListener("abort", leave, { once: true });
  });
  try {
    const a = await Promise.race([e.answer, left]);
    s.at = Math.min(s.at ?? Infinity, e.at ?? Date.now());
    // Its own copy, so no two screens hold the same objects.
    return new Response(a.text === "" ? null : a.text, { status: a.status, statusText: a.statusText, headers: a.headers });
  } finally {
    if (leave) signal.removeEventListener("abort", leave);
    if (--e.users === 0 && e.at === undefined && signal.aborted) {
      // The last one left before it answered: stop it.
      if (entries.get(path) === e) entries.delete(path);
      e.stop.abort();
    }
  }
}
