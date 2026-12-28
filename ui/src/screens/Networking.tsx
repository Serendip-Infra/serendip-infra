import { useEffect, useRef, useState, type ReactNode } from "react";
import { apiFetch, apiList, isShown, type ApiError, type NetworkError } from "../api/client";
import type { Component, Environment, Flow, FlowPage, Metrics, MetricPoint, Span, TracePage, TraceSummary, TraceView } from "../api/types";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { AvailabilityGate } from "../components/Availability";
import { KeyValueList } from "../components/Data";
import { SelectField } from "../components/Field";
import { MetricChart } from "../components/charts/MetricChart";
import { RequestError } from "../components/RequestError";
import { Expand } from "../components/Small";
import { LoadingState, Notice } from "../components/States";
import { StatusText } from "../components/Status";
import { useOptional } from "../hooks/useOptional";
import { usePoll } from "../hooks/usePoll";
import { availability } from "../lib/health";
import { droppedFirst, durationText, flowEndText, milliseconds, notAvailableReason, perSecond, verdictWords, waterfall } from "../lib/networking";
import { QUERY_TIMEOUT_MS, rangeEnding, splitUnavailable } from "./Observability";
import { scrollable } from "../lib/scrollable";

// Spec 025's console: a Deployment's HTTP requests, its connection
// records and its traces. Every "not available" says the server's reason.

const enc = encodeURIComponent;

/** Said plainly, never drawn (constitution 6). */
export function NotAvailable({ why }: { why: string }) {
  return (
    <p className="state-body">
      <StatusText kind="unknown">Not available</StatusText> {why}
    </p>
  );
}

/** The latency series a chart shows: one series per chart (ui/DESIGN.md). */
const percentiles = [
  { value: "latencyP50", label: "p50 (median)" },
  { value: "latencyP95", label: "p95" },
  { value: "latencyP99", label: "p99" },
] as const;
type Percentile = (typeof percentiles)[number]["value"];

/**
 * RequestsBlock: a Deployment's HTTP requests from the metrics answer
 * (spec 025 criterion 4): rate, 5xx answers and a latency percentile, or
 * the reason they can't be read.
 */
export function RequestsBlock({ m, stale }: { m: Metrics; stale: boolean }) {
  const [p, setP] = useState<Percentile>("latencyP95");
  const r = m.requests;
  const why = m.unavailable?.map(splitUnavailable).find((u) => u.what === "Requests")?.why;
  return (
    <>
      <div className="pipeline-head">
        <h2 id="obs-requests" className="section-title">
          Requests
        </h2>
        {r && <SelectField id="obs-percentile" label="Latency" value={p} onChange={(e) => setP(e.target.value as Percentile)} options={percentiles.map(({ value, label }) => ({ value, label }))} />}
      </div>
      {!r ? (
        <NotAvailable why={why ?? "no request metrics were returned"} />
      ) : (
        <>
          <div className={stale ? "chart-grid-2 chart-grid-2--stale" : "chart-grid-2"}>
            <MetricChart id="obs-rate" title="Requests per second" points={r.rate ?? []} from={m.from} to={m.to} format={perSecond} />
            <MetricChart id="obs-errors" title="Server errors (5xx) per second" points={r.errorRate ?? []} from={m.from} to={m.to} format={perSecond} />
            <MetricChart id="obs-latency" title={`Latency ${percentiles.find((x) => x.value === p)!.label}, milliseconds`} points={(r[p] as MetricPoint[] | undefined) ?? []} from={m.from} to={m.to} format={milliseconds} />
          </div>
        </>
      )}
    </>
  );
}

/** The names a flow's ends are shown with: Components and Environments the caller can read. */
function useNames() {
  const comps = usePoll((s) => apiList<Component>("/v1/components", s), 60_000, "names-components");
  const envs = usePoll((s) => apiList<Environment>("/v1/environments", s), 60_000, "names-environments");
  return {
    comps: new Map((comps.data ?? []).map((c) => [c.metadata.id, c.metadata.name])),
    envs: new Map((envs.data ?? []).map((e) => [e.metadata.id, e.metadata.name])),
  };
}

/**
 * FlowsSection: a Deployment's connection records, newest first, refused
 * ones first with the policy's reason (spec 025 criteria 3 and 6). An end
 * the caller can't read is said to be hidden, never named.
 */
export function FlowsSection({ id, envId, range, allowed, filters }: { id: string; envId: string; range: string; allowed: boolean | undefined; filters: ReactNode }) {
  const names = useNames();
  const [verdict, setVerdict] = useState("all");
  const [win, setWin] = useState(() => rangeEnding(range));
  const [flows, setFlows] = useState<Flow[]>();
  const [next, setNext] = useState<string>();
  const [truncated, setTruncated] = useState(false);
  const [error, setError] = useState<ApiError | NetworkError>();
  const [busy, setBusy] = useState(false);
  const ctrl = useRef<AbortController | undefined>(undefined);

  const query = (w: { from: string; to: string }, before?: string) => {
    const q = new URLSearchParams({ from: w.from, to: w.to, verdict, limit: "50" });
    if (before) q.set("before", before);
    return q.toString();
  };

  async function read(w: { from: string; to: string }, before: string | undefined) {
    ctrl.current?.abort();
    const c = new AbortController();
    ctrl.current = c;
    setBusy(true);
    setError(undefined);
    if (!before) {
      setFlows(undefined);
      setNext(undefined);
      setTruncated(false);
    }
    try {
      const page = await apiFetch<FlowPage>("GET", `/v1/deployments/${enc(id)}/flows?${query(w, before)}`, undefined, c.signal, QUERY_TIMEOUT_MS);
      setFlows((prev) => [...(before ? (prev ?? []) : []), ...(page.flows ?? [])]);
      setNext(page.next || undefined);
      if (page.truncated) setTruncated(true);
    } catch (err) {
      if (!c.signal.aborted && isShown(err)) setError(err);
    } finally {
      if (ctrl.current === c) setBusy(false);
    }
  }

  useEffect(() => {
    if (!allowed) return;
    const w = rangeEnding(range);
    setWin(w);
    void read(w, undefined);
    return () => ctrl.current?.abort();
  }, [id, range, verdict, allowed]);

  const why = notAvailableReason(error);
  return (
    <section className="section" aria-label="Connections" aria-busy={busy}>
      {allowed === false ? (
        <p className="state-body">Your roles here don't allow reading connections.</p>
      ) : allowed === undefined ? (
        <LoadingState what="your access" />
      ) : why ? (
        <NotAvailable why={why} />
      ) : (
        <>
          <div className="form-row">
            {filters}
            <SelectField
              id="obs-verdict"
              label="Show"
              value={verdict}
              onChange={(e) => setVerdict(e.target.value)}
              options={[
                { value: "all", label: "All connections" },
                { value: "dropped", label: "Refused only" },
              ]}
            />
            <button type="button" className="button" disabled={busy} onClick={() => (setWin(rangeEnding(range)), void read(rangeEnding(range), undefined))}>
              {busy ? "Reading…" : "Refresh"}
            </button>
          </div>
          <p className="field-hint">Refused ones first, then newest. One row a minute for each pair.</p>
          {error ? (
            <RequestError error={error} what="connections" />
          ) : !flows ? (
            <LoadingState what="connections" />
          ) : flows.length === 0 ? (
            <p className="state-body">{verdict === "dropped" ? "No refused connections in this range." : "No connections in this range."}</p>
          ) : (
            <div className="table-wrap" ref={scrollable}>
              <table className="table">
                <thead>
                  <tr>
                    <th scope="col">Time</th>
                    <th scope="col">From</th>
                    <th scope="col">To</th>
                    <th scope="col">Port</th>
                    <th scope="col">Result</th>
                    <th scope="col">Count</th>
                  </tr>
                </thead>
                <tbody>
                  {droppedFirst(flows).map((f, i) => {
                    const v = verdictWords(f);
                    return (
                      <tr key={`${f.time}-${i}`}>
                        <td>{new Date(f.time).toLocaleString()}</td>
                        <td>{flowEndText(f.source, names.comps, names.envs, envId)}</td>
                        <td>{flowEndText(f.destination, names.comps, names.envs, envId)}</td>
                        <td className="mono">
                          {f.port ? `${f.port}/` : ""}
                          {f.protocol}
                        </td>
                        <td>
                          <StatusText kind={v.kind}>{v.word}</StatusText>
                          {f.reason && <span className="field-hint"> {f.reason}</span>}
                        </td>
                        <td>{f.count.toLocaleString()}</td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
          {truncated && <Notice>A limit on the read was reached: some connections aren't listed.</Notice>}
          {next && !error && (
            <div className="form-actions">
              <button type="button" className="button" disabled={busy} onClick={() => void read(win, next)}>
                {busy ? "Reading…" : "Show older connections"}
              </button>
            </div>
          )}
          <Expand title="Reading this list">
            <ul>
              <li>It counts connections, not requests. A refused attempt can count more than once, as it's retried.</li>
              <li>"Not shown" is an app in another environment, or one your roles don't let you read.</li>
              <li>Names aren't given either where an environment runs more than 20 apps you can read.</li>
            </ul>
          </Expand>
        </>
      )}
      <ApiEquivalent request={{ method: "GET", path: `/v1/deployments/${id}/flows?${query(win)}` }} />
    </section>
  );
}

const minDurations = [
  { value: "", label: "Any duration" },
  { value: "100ms", label: "100 ms or longer" },
  { value: "500ms", label: "500 ms or longer" },
  { value: "1s", label: "1 s or longer" },
  { value: "5s", label: "5 s or longer" },
];

/**
 * TracesSection: a Deployment's traces (spec 025 criterion 7), greyed out
 * until the tracing package is ready. Reading them is its own permission,
 * as logs are.
 */
interface TracesProps {
  id: string;
  range: string;
  allowed: boolean | undefined;
  /** The trace that's open: it takes the list's place, which waits as it was. */
  open: string | undefined;
  onOpen: (traceId: string | undefined) => void;
  filters: ReactNode;
}
export function TracesSection(props: TracesProps) {
  const opt = useOptional("tracing");
  if (!opt.loaded) return null;
  if (availability(opt.readiness) !== "ready") {
    return <AvailabilityGate title="Traces" id="obs-traces" readiness={opt.readiness} packageName={opt.packageName} what="traces" />;
  }
  return <TraceList {...props} />;
}

function TraceList({ id, range, allowed, open, onOpen, filters }: TracesProps) {
  const [errorsOnly, setErrorsOnly] = useState(false);
  const [minDuration, setMinDuration] = useState("");
  const [win, setWin] = useState(() => rangeEnding(range));
  const [traces, setTraces] = useState<TraceSummary[]>();
  const [next, setNext] = useState<string>();
  const [truncated, setTruncated] = useState(false);
  const [error, setError] = useState<ApiError | NetworkError>();
  const [busy, setBusy] = useState(false);
  const ctrl = useRef<AbortController | undefined>(undefined);

  const query = (w: { from: string; to: string }, before?: string) => {
    const q = new URLSearchParams({ from: w.from, to: w.to, limit: "50" });
    if (errorsOnly) q.set("errorsOnly", "true");
    if (minDuration) q.set("minDuration", minDuration);
    if (before) q.set("before", before);
    return q.toString();
  };

  async function read(w: { from: string; to: string }, before: string | undefined) {
    ctrl.current?.abort();
    const c = new AbortController();
    ctrl.current = c;
    setBusy(true);
    setError(undefined);
    if (!before) {
      setTraces(undefined);
      setNext(undefined);
      setTruncated(false);
    }
    try {
      const page = await apiFetch<TracePage>("GET", `/v1/deployments/${enc(id)}/traces?${query(w, before)}`, undefined, c.signal, QUERY_TIMEOUT_MS);
      setTraces((prev) => [...(before ? (prev ?? []) : []), ...(page.traces ?? [])]);
      setNext(page.next || undefined);
      if (page.truncated) setTruncated(true);
    } catch (err) {
      if (!c.signal.aborted && isShown(err)) setError(err);
    } finally {
      if (ctrl.current === c) setBusy(false);
    }
  }

  useEffect(() => {
    if (!allowed) return;
    const w = rangeEnding(range);
    setWin(w);
    void read(w, undefined);
    return () => ctrl.current?.abort();
  }, [id, range, errorsOnly, minDuration, allowed]);

  const why = notAvailableReason(error);
  return (
    <>
    {open && allowed && <TraceDetail key={open} deployment={id} traceId={open} onClose={() => onOpen(undefined)} />}
    <section className="section" aria-label="Traces" aria-busy={busy} hidden={Boolean(open && allowed)}>
      {allowed === false ? (
        <p className="state-body">Traces can hold sensitive data. Reading them needs the Log Reader, Contributor or Owner role.</p>
      ) : allowed === undefined ? (
        <LoadingState what="your access" />
      ) : why ? (
        <NotAvailable why={why} />
      ) : (
        <>
          <div className="form-row">
            {filters}
            <SelectField id="obs-min-duration" label="Duration" value={minDuration} onChange={(e) => setMinDuration(e.target.value)} options={minDurations} />
            <label className="checkbox">
              <input type="checkbox" checked={errorsOnly} onChange={(e) => setErrorsOnly(e.target.checked)} />
              Only traces with an error
            </label>
            <button type="button" className="button" disabled={busy} onClick={() => (setWin(rangeEnding(range)), void read(rangeEnding(range), undefined))}>
              {busy ? "Reading…" : "Refresh"}
            </button>
          </div>
          {error ? (
            <RequestError error={error} what="traces" />
          ) : !traces ? (
            <LoadingState what="traces" />
          ) : traces.length === 0 ? (
            <p className="state-body">No traces in this range. Apps deployed since the tracing package was installed can send them to <Mono>OTEL_EXPORTER_OTLP_ENDPOINT</Mono>.</p>
          ) : (
            <div className="table-wrap" ref={scrollable}>
              <table className="table">
                <thead>
                  <tr>
                    <th scope="col">Started</th>
                    <th scope="col">Request</th>
                    <th scope="col">Duration</th>
                    <th scope="col">Spans</th>
                    <th scope="col">Result</th>
                  </tr>
                </thead>
                <tbody>
                  {traces.map((t) => (
                    <tr key={t.traceId}>
                      <td>{new Date(t.start).toLocaleString()}</td>
                      <td>
                        <button type="button" className="link-button mono" onClick={() => onOpen(t.traceId)}>
                          {t.root ?? "(root not stored)"}
                        </button>
                      </td>
                      <td>{durationText(t.durationNs)}</td>
                      <td>{t.spans}</td>
                      <td>{t.hasErrors ? <StatusText kind="error">Error</StatusText> : <StatusText kind="ok">OK</StatusText>}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {truncated && <Notice>A limit on the read was reached: some traces aren't listed.</Notice>}
          {next && !error && (
            <div className="form-actions">
              <button type="button" className="button" disabled={busy} onClick={() => void read(win, next)}>
                {busy ? "Reading…" : "Show older traces"}
              </button>
            </div>
          )}
        </>
      )}
      <ApiEquivalent request={{ method: "GET", path: `/v1/deployments/${id}/traces?${query(win)}` }} />
    </section>
    </>
  );
}

const Mono = ({ children }: { children: string }) => (
  <span className="mono" translate="no">
    {children}
  </span>
);

/** Bar geometry inside the waterfall's SVG, in its own units. */
const BAR_H = 14;

/** TraceDetail: one trace's spans as a waterfall, and a chosen span's attributes. */
function TraceDetail({ deployment, traceId, onClose }: { deployment: string; traceId: string; onClose: () => void }) {
  const names = useNames();
  const [trace, setTrace] = useState<TraceView>();
  const [error, setError] = useState<ApiError | NetworkError>();
  const [chosen, setChosen] = useState<string>();
  useEffect(() => {
    const c = new AbortController();
    apiFetch<TraceView>("GET", `/v1/deployments/${enc(deployment)}/traces/${enc(traceId)}`, undefined, c.signal, QUERY_TIMEOUT_MS)
      .then(setTrace)
      .catch((err: unknown) => {
        if (!c.signal.aborted && isShown(err)) setError(err);
      });
    return () => c.abort();
  }, [deployment, traceId]);

  const path = `/v1/deployments/${deployment}/traces/${traceId}`;
  const back = (
    <div>
      <button type="button" className="link-button" onClick={onClose}>
        All traces
      </button>
    </div>
  );
  if (error)
    return (
      <>
        {back}
        {notAvailableReason(error) ? <NotAvailable why={notAvailableReason(error)!} /> : <RequestError error={error} what="the trace" />}
      </>
    );
  if (!trace) return <LoadingState what="the trace" />;
  const { rows, totalNs } = waterfall(trace.spans ?? []);
  const span: Span | undefined = rows.find((r) => r.span.spanId === chosen)?.span;
  return (
    <section className="section" aria-labelledby="trace-title">
      {back}
      <h2 id="trace-title" className="section-title mono">
        Trace {traceId}
      </h2>
      <p className="field-hint">
        {rows.length} {rows.length === 1 ? "span" : "spans"} over {durationText(totalNs)}. Choose one for its details.
      </p>
      {trace.partial && <Notice>Some spans are from apps your roles don't let you read, and aren't shown.</Notice>}
      {trace.truncated && <Notice>The trace has more spans than one read returns: some aren't shown.</Notice>}
      {rows.length === 0 ? (
        <p className="state-body">No spans of this trace are stored.</p>
      ) : (
        <div className="table-wrap" ref={scrollable}>
          <table className="table waterfall">
            <thead>
              <tr>
                <th scope="col">Span</th>
                <th scope="col">App</th>
                <th scope="col">Duration</th>
                <th scope="col" className="waterfall-col">
                  Timeline
                </th>
              </tr>
            </thead>
            <tbody>
              {rows.map(({ span: s, depth, offset, width }) => (
                <tr key={s.spanId} aria-selected={s.spanId === chosen}>
                  <td>
                    <button type="button" className={`link-button mono waterfall-depth-${Math.min(depth, 12)}`} onClick={() => setChosen(s.spanId === chosen ? undefined : s.spanId)}>
                      {s.name}
                    </button>
                    {s.failed && (
                      <>
                        {" "}
                        <StatusText kind="error">Error</StatusText>
                      </>
                    )}
                  </td>
                  <td>{names.comps.get(s.component) ?? s.component}</td>
                  <td>{durationText(s.durationNs)}</td>
                  <td className="waterfall-col">
                    <svg className="waterfall-track" viewBox={`0 0 100 ${BAR_H}`} preserveAspectRatio="none" role="img" aria-label={`starts ${durationText((offset / 100) * totalNs)} in, lasts ${durationText(s.durationNs)}`}>
                      <rect className={s.failed ? "waterfall-bar waterfall-bar--failed" : "waterfall-bar"} x={offset} y={2} width={Math.max(width, 0.3)} height={BAR_H - 4} />
                    </svg>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {span && (
        <section aria-label={`Span ${span.name}`}>
          <h3 className="subsection-title mono">{span.name}</h3>
          <KeyValueList
            items={[
              ["Started", new Date(span.start).toLocaleString()],
              ["Duration", durationText(span.durationNs)],
              ["Kind", span.kind ?? ""],
              ["Status", span.status ?? (span.failed ? "error" : "")],
              ["App", names.comps.get(span.component) ?? span.component],
              ["Environment", names.envs.get(span.environment) ?? span.environment],
              ...Object.entries(span.attributes ?? {})
                .sort(([a], [b]) => a.localeCompare(b))
                .map(([k, v]): [string, string] => [k, v]),
            ]}
          />
        </section>
      )}
      <ApiEquivalent request={{ method: "GET", path }} />
    </section>
  );
}
