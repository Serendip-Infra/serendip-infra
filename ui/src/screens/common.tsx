import { useState } from "react";
import { ApiError, apiFetch, isShown, type NetworkError } from "../api/client";
import { Notice } from "../components/States";
import { Link } from "../lib/router";
import { formatAge } from "../lib/time";

/** "Updated 12 seconds ago", the honest freshness of polled data. */
export function UpdatedLine({ at, now }: { at: Date | undefined; now: Date }) {
  if (!at) return null;
  const iso = at.toISOString();
  return (
    <>
      Updated <time dateTime={iso}>{formatAge(iso, now)}</time>
    </>
  );
}

export function NotFound() {
  return (
    <div className="state">
      <h1 className="state-title">Page not found</h1>
      <p className="state-body">It may have been removed, or you may not have access to it.</p>
      <Link to="/">Go to Home</Link>
    </div>
  );
}

/** DNS label: what Serendip resource and port names must be. */
export const dnsLabel = /^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$/;

export function dnsLabelError(value: string, what: string): string | undefined {
  if (value === "") return `Enter a ${what}.`;
  if (!dnsLabel.test(value)) return `Use lowercase letters, digits and hyphens, starting and ending with a letter or digit (at most 63).`;
  return undefined;
}

/** An inline failure: what the server said, each field problem on its own line, and the request ID. */
export function Failure({ error, what }: { error: ApiError | NetworkError; what: string }) {
  const fields = error instanceof ApiError ? error.fieldErrors : [];
  return (
    <Notice tone="danger">
      <p>
        {error.message} {what}
      </p>
      {fields.length > 0 && (
        <ul>
          {fields.map((f, i) => (
            <li key={`${f.field}-${i}`}>
              <span className="mono">{f.field}</span>: {f.detail}
            </li>
          ))}
        </ul>
      )}
      {"requestId" in error && error.requestId && (
        <p className="request-id">
          Request ID <span className="mono">{error.requestId}</span>
        </p>
      )}
    </Notice>
  );
}

/** One write whose answer the caller may keep. */
export function useWrite() {
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  async function run<T>(method: "POST" | "PUT", path: string, body: unknown, done: (got: T) => void) {
    setBusy(true);
    setFailure(undefined);
    try {
      done(await apiFetch<T>(method, path, body));
    } catch (err) {
      if (isShown(err)) setFailure(err);
    } finally {
      setBusy(false);
    }
  }
  return { busy, failure, run, clear: () => setFailure(undefined) };
}
