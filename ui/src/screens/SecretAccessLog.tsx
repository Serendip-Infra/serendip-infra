import { useEffect, useRef, useState } from "react";
import { apiFetch, apiList, ApiError, isShown, type NetworkError } from "../api/client";
import type { Deployment, Environment, SecretAccessEntry, SecretAccessPage } from "../api/types";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { RequestError } from "../components/RequestError";
import { LoadingState, Notice } from "../components/States";
import { StatusText, type StatusKind } from "../components/Status";
import { usePermissions } from "../hooks/usePermissions";
import { useNow, usePoll } from "../hooks/usePoll";
import { readLogs } from "../lib/permissions";
import { Link } from "../lib/router";
import { formatAge } from "../lib/time";
import { QUERY_TIMEOUT_MS, RangeField, rangeEnding } from "./Observability";

// A Secret's access log (spec 036 plan decision 15, as amended by T011):
// the secrets store's opt-in audit entries about the Secret's value, read
// from the logs package. Azure: Key Vault's diagnostic logs in Log
// Analytics. It needs Log Reader at the Secret. An entry never holds a
// value; a workload's Deployment is named only to a caller who may read it.

/** A page can be empty with more behind it: at most this many are read in a row before "older" is offered. */
const EMPTY_HOPS = 4;

const outcomeKind: Record<SecretAccessEntry["outcome"], StatusKind> = { allowed: "ok", denied: "error", failed: "warn" };
const operationWord: Record<SecretAccessEntry["operation"], string> = { read: "Read", write: "Write", delete: "Delete", other: "Other" };

/** Deployments by ID as "<name> in <environment>", for the entries that name one. */
function useDeploymentNames(wanted: boolean) {
  const deps = usePoll((s) => (wanted ? apiList<Deployment>("/v1/deployments", s) : Promise.resolve(undefined)), 60_000, `accesslog-deps-${wanted}`);
  const envs = usePoll((s) => (wanted ? apiList<Environment>("/v1/environments", s) : Promise.resolve(undefined)), 60_000, `accesslog-envs-${wanted}`);
  return (id: string) => {
    const d = deps.data?.find((x) => x.metadata.id === id);
    if (!d) return undefined;
    const envId = d.metadata.ownerRefs?.find((o) => o.kind === "Environment")?.id;
    const env = envs.data?.find((e) => e.metadata.id === envId)?.metadata.name;
    return env ? `${d.metadata.name} in ${env}` : d.metadata.name;
  };
}

function Who({ by, deploymentName }: { by: SecretAccessEntry["by"]; deploymentName: (id: string) => string | undefined }) {
  if (by.type === "serendip") return <>Serendip</>;
  if (by.type === "other") return <>Someone else with access to the secrets store</>;
  if (by.deployment) {
    return (
      <>
        Workload {deploymentName(by.deployment) ?? <span className="mono">{`Deployment ${by.deployment}`}</span>}
      </>
    );
  }
  return (
    <>
      Workload{" "}
      <span className="mono" translate="no">
        {by.principalId ?? "unknown"}
      </span>
    </>
  );
}

/** What the audit's state means for an empty or short list (constitution 6). */
function AuditState({ audit, now }: { audit: SecretAccessPage["audit"] | undefined; now: Date }) {
  if (!audit) return null;
  if (audit.state === "on") {
    return (
      <p className="field-hint">
        <StatusText kind="ok">Audit on</StatusText> Accesses are recorded{audit.since ? <> since <time dateTime={audit.since}>{formatAge(audit.since, now)}</time></> : null}.
      </p>
    );
  }
  if (audit.state === "off") {
    return (
      <Notice>
        The workload audit is off, so accesses aren't recorded now, and an empty list doesn't mean nobody read the value. An Owner of the whole platform turns it on
        in <Link to="/settings/secrets">Settings › Secrets</Link>. Entries from while it was on stay for as long as logs are kept.
      </Notice>
    );
  }
  return (
    <Notice>
      The workload audit is being turned on or off, or couldn't be, so it isn't known whether accesses are recorded now. <Link to="/settings/secrets">Settings › Secrets</Link> says
      which.
    </Notice>
  );
}

/**
 * Reads one page, refusing an answer of another shape (as apiDocument
 * does) so the page shows its error state rather than reading fields that
 * aren't there. A search takes longer than a plain read.
 */
async function readPage(path: string, signal: AbortSignal): Promise<SecretAccessPage> {
  const v = await apiFetch<unknown>("GET", path, undefined, signal, QUERY_TIMEOUT_MS);
  const ok = typeof v === "object" && v !== null && !Array.isArray(v) && "audit" in v && (!("entries" in v) || v.entries === null || Array.isArray(v.entries));
  if (!ok) throw new ApiError(502, "unexpected answer", `${path.split("?")[0]} didn't answer an access log.`);
  return v as SecretAccessPage;
}

/** Refusals the page explains in its own words, rather than as a failure. */
function explain(err: ApiError | NetworkError): string | undefined {
  if (!(err instanceof ApiError)) return undefined;
  if (err.status === 503 || err.status === 409) return err.detail ?? err.title;
  return undefined;
}

export function SecretAccessLog({ id }: { id: string }) {
  const now = useNow();
  const allowed = usePermissions({ kind: "Secret", id }).can(readLogs);
  const [range, setRange] = useState("24h");
  const [tick, setTick] = useState(0);
  const [entries, setEntries] = useState<SecretAccessEntry[]>();
  const [audit, setAudit] = useState<SecretAccessPage["audit"]>();
  const [next, setNext] = useState<string>();
  const [truncated, setTruncated] = useState(false);
  const [window_, setWindow] = useState<{ from: string; to: string }>();
  const [error, setError] = useState<ApiError | NetworkError>();
  const [busy, setBusy] = useState(false);
  const [lastQuery, setLastQuery] = useState<string>();
  const ctrl = useRef<AbortController | undefined>(undefined);
  const base = `/v1/secrets/${encodeURIComponent(id)}/accesslog`;
  const deploymentName = useDeploymentNames((entries ?? []).some((e) => e.by.deployment));

  async function read(w: { from: string; to: string }, before: string | undefined) {
    ctrl.current?.abort();
    const c = new AbortController();
    ctrl.current = c;
    const fresh = before === undefined;
    setBusy(true);
    setError(undefined);
    if (fresh) {
      setEntries(undefined);
      setNext(undefined);
      setTruncated(false);
    }
    try {
      let cursor = before;
      let got: SecretAccessEntry[] = [];
      let page: SecretAccessPage;
      let hops = 0;
      for (;;) {
        const p = new URLSearchParams({ from: w.from, to: w.to });
        if (cursor) p.set("before", cursor);
        setLastQuery(p.toString());
        page = await readPage(`${base}?${p}`, c.signal);
        got = got.concat(page.entries ?? []);
        cursor = page.next || undefined;
        if (got.length > 0 || !cursor || ++hops >= EMPTY_HOPS) break;
      }
      setEntries((prev) => (fresh ? got : [...(prev ?? []), ...got]));
      setNext(cursor);
      setAudit(page.audit);
      if (page.truncated) setTruncated(true);
    } catch (err) {
      if (!c.signal.aborted && isShown(err)) setError(err);
    } finally {
      if (ctrl.current === c) setBusy(false);
    }
  }

  useEffect(() => {
    if (allowed !== true) return;
    const w = rangeEnding(range);
    setWindow(w);
    void read(w, undefined);
    return () => ctrl.current?.abort();
    // read is recreated each render: the range, the permission and Refresh decide a new read.
  }, [range, allowed, id, tick]);

  const explained = error ? explain(error) : undefined;
  return (
    <section className="section" aria-labelledby="secret-accesslog">
      <h2 id="secret-accesslog" className="section-title">
        Access log
      </h2>
      <p className="field-hint">
        Who read or wrote this Secret's value in the secrets store, from its opt-in audit (Azure: Key Vault's diagnostic logs). Entries never hold a value.
      </p>
      {allowed === false ? (
        <p className="state-body">Your roles here don't include reading logs. Log Reader at this Secret, or above it, does.</p>
      ) : allowed === undefined ? (
        <LoadingState what="your permissions" />
      ) : (
        <>
          <div className="row">
            <RangeField id="accesslog-range" value={range} onChange={setRange} />
            <button type="button" className="button" disabled={busy} onClick={() => setTick((t) => t + 1)}>
              Refresh
            </button>
          </div>
          {!explained && <AuditState audit={audit} now={now} />}
          {explained ? (
            <p className="state-body">{explained}</p>
          ) : error ? (
            <RequestError error={error} what="the access log" />
          ) : !entries ? (
            <LoadingState what="the access log" />
          ) : entries.length === 0 ? (
            <p className="state-body">No recorded access in this range.</p>
          ) : (
            <div className="table-wrap">
              <table className="table">
                <caption className="visually-hidden">Access log</caption>
                <thead>
                  <tr>
                    <th scope="col">Time</th>
                    <th scope="col">Operation</th>
                    <th scope="col">Outcome</th>
                    <th scope="col">By</th>
                  </tr>
                </thead>
                <tbody>
                  {entries.map((e, i) => (
                    <tr key={`${e.time}-${i}`}>
                      <td>
                        <time dateTime={e.time} title={e.time}>
                          {formatAge(e.time, now)}
                        </time>
                      </td>
                      <td>{operationWord[e.operation] ?? e.operation}</td>
                      <td>
                        <StatusText kind={outcomeKind[e.outcome] ?? "unknown"}>{e.outcome.charAt(0).toUpperCase() + e.outcome.slice(1)}</StatusText>
                      </td>
                      <td>
                        <Who by={e.by} deploymentName={deploymentName} />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {truncated && <Notice>Some lines were cut short, or a limit on the search was reached.</Notice>}
          {next && !error && window_ && (
            <div className="form-actions">
              <button type="button" className="button" disabled={busy} onClick={() => void read(window_, next)}>
                Show older entries
              </button>
            </div>
          )}
        </>
      )}
      <ApiEquivalent request={{ method: "GET", path: lastQuery ? `${base}?${lastQuery}` : base }} />
    </section>
  );
}
