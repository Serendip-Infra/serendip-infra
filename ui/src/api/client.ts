// The console's only way to talk to Serendip (constitution 7): same-origin
// fetches to /v1 with the session cookie and the CSRF header. No token ever
// passes through here; the browser holds only the HttpOnly cookie. The one
// exception is spec 033's setup code, before anyone can sign in (setupFetch).
import { setConnectionLost } from "./connection";
import { forgetShared, sharedRequest, written } from "./shared";
import type { FieldError, Problem } from "./types";

const TIMEOUT_MS = 15_000;

export class ApiError extends Error {
  readonly status: number;
  readonly title: string;
  readonly detail: string | undefined;
  readonly requestId: string | undefined;
  readonly retryAfterSeconds: number | undefined;
  /** The problem's field-by-field list, when it gave one (spec 027). */
  readonly fieldErrors: FieldError[];
  /** The problem's type, when it has a name of its own. */
  readonly type: string | undefined;

  constructor(status: number, title: string, detail?: string, requestId?: string, retryAfterSeconds?: number, fieldErrors: FieldError[] = [], type?: string) {
    super(detail ? `${title}: ${detail}` : title);
    this.status = status;
    this.title = title;
    this.detail = detail;
    this.requestId = requestId;
    this.retryAfterSeconds = retryAfterSeconds;
    this.fieldErrors = fieldErrors;
    this.type = type;
  }
}

/** Thrown when the network or the timeout, not the server, failed. */
export class NetworkError extends Error {
  /** The request never got through, as opposed to an answer that took too long. */
  readonly unreachable: boolean;
  constructor(message: string, unreachable = false) {
    super(message);
    this.unreachable = unreachable;
  }
}

type SessionEndedListener = () => void;
const sessionEnded = new Set<SessionEndedListener>();

/** Called whenever any request learns the session is over (a 401). */
export function onSessionEnded(fn: SessionEndedListener): () => void {
  sessionEnded.add(fn);
  return () => sessionEnded.delete(fn);
}

/** timeoutMs is how long to wait for the answer: longer for a stored-log or metrics query, which the server gives 20 s. */
export async function apiFetch<T>(method: "GET" | "POST" | "PUT" | "DELETE", path: string, body?: unknown, signal?: AbortSignal, timeoutMs = TIMEOUT_MS): Promise<T> {
  const res = await request(method, path, body, signal, false, timeoutMs);
  if (res.status === 204) return undefined as T;
  const answer = (await res.json()) as T;
  if (method === "GET") read(path, answer);
  return answer;
}

/**
 * A POST that changes nothing a page shows (a key typed in a terminal), so
 * no poll asks again because of it, as each does after apiFetch.
 */
export async function apiSend<T>(path: string, body: unknown, signal?: AbortSignal, timeoutMs = TIMEOUT_MS): Promise<T> {
  const res = await send("POST", path, body, signal, false, timeoutMs);
  return res.status === 204 ? (undefined as T) : ((await res.json()) as T);
}

let read: (path: string, answer: unknown) => void = () => {};
/** Says who else learns from what's read: the names in addresses (lib/names.ts). */
export const onRead = (fn: typeof read) => void (read = fn);

/**
 * GETs a document that must be an object holding `key`. Anything else
 * (a list, or another route's shape) becomes an ApiError, so a screen shows
 * its error state rather than reading fields that aren't there.
 */
export async function apiDocument<T extends object>(path: string, key: keyof T & string, signal?: AbortSignal): Promise<T> {
  const v = await apiFetch<unknown>("GET", path, undefined, signal);
  if (typeof v !== "object" || v === null || Array.isArray(v) || !(key in v)) {
    throw new ApiError(502, "unexpected answer", `${path} didn't answer a document with "${key}".`);
  }
  return v as T;
}

/**
 * apiFetch with the setup code (spec 033): "Authorization: Setup <code>",
 * which the setup routes take in place of a session. The code is the
 * caller's to keep; it never goes into a URL or the request shown.
 */
export async function setupFetch<T>(method: "GET" | "POST", path: string, code: string, body?: unknown, signal?: AbortSignal, timeoutMs = TIMEOUT_MS): Promise<T> {
  const res = await request(method, path, body, signal, false, timeoutMs, { Authorization: `Setup ${code}` });
  if (res.status === 204) return undefined as T;
  return (await res.json()) as T;
}

/** Sends one request, or shares a poll's (shared.ts); a non-2xx answer becomes an ApiError. */
async function request(...args: Parameters<typeof send>): Promise<Response> {
  const [method, path, , signal, stream] = args;
  if (method === "GET") {
    const shared = stream ? undefined : sharedRequest(path, signal, (own) => send(method, path, undefined, own, false, args[5], args[6]));
    return await (shared ?? send(...args));
  }
  // Whatever was read before a write may no longer be true, and so may
  // anything read while it ran.
  forgetShared();
  let done = false;
  try {
    const answer = await send(...args);
    done = true;
    return answer;
  } finally {
    forgetShared();
    if (done) written();
  }
}

async function send(
  method: "GET" | "POST" | "PUT" | "DELETE",
  path: string,
  body?: unknown,
  signal?: AbortSignal,
  stream = false,
  timeoutMs = TIMEOUT_MS,
  extra: Record<string, string> = {},
): Promise<Response> {
  // A stream's body may last minutes: its timeout covers only the wait
  // for the answer's headers.
  const timer = new AbortController();
  const id = stream ? setTimeout(() => timer.abort(), timeoutMs) : undefined;
  const timeout = stream ? timer.signal : AbortSignal.timeout(timeoutMs);
  const combined = signal ? AbortSignal.any([signal, timeout]) : timeout;
  const headers: Record<string, string> = { Accept: stream ? "application/x-ndjson" : "application/json", "X-Serendip-Csrf": "1", ...extra };
  if (body !== undefined) headers["Content-Type"] = "application/json";

  let res: Response;
  try {
    res = await fetch(path, {
      method,
      headers,
      credentials: "same-origin",
      cache: "no-store",
      redirect: "error",
      signal: combined,
      ...(body !== undefined ? { body: JSON.stringify(body) } : {}),
    });
  } catch (err) {
    clearTimeout(id);
    if (signal?.aborted) throw err; // the caller cancelled: not an error to show
    if (timeout.aborted) throw new NetworkError(`Serendip didn't answer within ${Math.round(timeoutMs / 1000)} seconds.`);
    setConnectionLost(true);
    throw new NetworkError("Can't reach Serendip.", true);
  }
  setConnectionLost(false);
  clearTimeout(id);

  if (res.ok) return res;

  let problem: Partial<Problem> = {};
  try {
    problem = (await res.json()) as Partial<Problem>;
  } catch {
    // Not problem+json: fall back to the status line.
  }
  if (res.status === 401 && !("Authorization" in extra)) {
    forgetShared();
    sessionEnded.forEach((fn) => fn());
  }
  const retry = Number(res.headers.get("Retry-After"));
  throw new ApiError(
    res.status,
    typeof problem.title === "string" ? problem.title : res.statusText || `HTTP ${res.status}`,
    typeof problem.detail === "string" ? problem.detail : undefined,
    typeof problem.instance === "string" ? problem.instance : (res.headers.get("X-Request-Id") ?? undefined),
    Number.isFinite(retry) && retry > 0 ? retry : undefined,
    Array.isArray(problem.errors) ? problem.errors.filter((e): e is FieldError => typeof e?.field === "string" && typeof e?.detail === "string") : [],
    typeof problem.type === "string" ? problem.type : undefined,
  );
}

/**
 * DELETE records an Approval with every delete (spec 019): the server names
 * it in Serendip-Approval-Id. Returns that ID, or undefined if absent.
 */
export async function apiDelete(path: string): Promise<string | undefined> {
  return (await request("DELETE", path, undefined, undefined, false, 45_000)).headers.get("Serendip-Approval-Id") ?? undefined;
}

/** One page of a paged list (GET /v1/approvals) and the cursor for the next. */
export async function apiPage<T>(path: string, signal?: AbortSignal): Promise<{ items: T[]; next: string | undefined }> {
  const res = await request("GET", path, undefined, signal);
  const items = ((await res.json()) as T[] | null) ?? [];
  return { items, next: res.headers.get("Serendip-Next-After") ?? undefined };
}

/** A list endpoint answers a JSON array, or null when empty. */
export async function apiList<T>(path: string, signal?: AbortSignal): Promise<T[]> {
  return (await apiFetch<T[] | null>("GET", path, undefined, signal)) ?? [];
}

/**
 * Reads an NDJSON stream (GET .../logs?follow=true), calling onItem for
 * each object until the server ends it with {"end": reason}, which is
 * returned. Undefined means the connection closed without saying why, so
 * lines may be missing. Cancel with signal. When onItem answers a promise,
 * nothing more is read until it's done. onEnd gets the whole last object.
 */
export async function apiStream<T>(path: string, onItem: (item: T) => Promise<void> | void, signal: AbortSignal, cutOff = "The log stream was cut off.", onEnd?: (item: T) => void): Promise<string | undefined> {
  const res = await request("GET", path, undefined, signal, true);
  if (!res.body) return undefined;
  const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
  let buf = "";
  try {
    for (;;) {
      const { value, done } = await reader.read();
      if (done) return undefined;
      buf += value;
      let nl: number;
      while ((nl = buf.indexOf("\n")) >= 0) {
        const text = buf.slice(0, nl).trim();
        buf = buf.slice(nl + 1);
        if (text === "") continue;
        const item = JSON.parse(text) as T & { end?: unknown };
        if (typeof item.end === "string") {
          onEnd?.(item);
          return item.end;
        }
        const busy = onItem(item);
        if (busy) await busy;
      }
    }
  } catch (err) {
    if (signal.aborted) throw err;
    throw new NetworkError(cutOff);
  } finally {
    reader.releaseLock();
  }
}

/** Ends the console session and returns where the browser should go next. */
export async function signOut(): Promise<string> {
  const res = await fetch("/auth/logout", {
    method: "POST",
    headers: { "X-Serendip-Csrf": "1" },
    credentials: "same-origin",
    redirect: "error",
  });
  const out = (await res.json().catch(() => ({}))) as { location?: unknown };
  return typeof out.location === "string" ? out.location : "/";
}

/** True for errors the user should see (not a cancelled request). */
export function isShown(err: unknown): err is ApiError | NetworkError {
  return err instanceof ApiError || err instanceof NetworkError;
}
