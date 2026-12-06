import { apiDocument } from "../api/client";
import type { AppInsight, DeliveryRecord, InsightsAnswer } from "../api/types";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { KeyValueList } from "../components/Data";
import { RequestError } from "../components/RequestError";
import { EmptyState, LoadingState, Notice } from "../components/States";
import { usePoll } from "../hooks/usePoll";
import { Link } from "../lib/router";

// Spec 030 T024: delivery insights, DORA-aligned. An Application's card,
// and a Project's Applications side by side with no total (DORA measures
// one application at a time). Every number names the records behind it,
// and the limitations are always shown.

const enc = encodeURIComponent;

/** A duration in words: "45 s", "12 min", "3 h 20 min", "2 d 4 h". */
export function duration(s: number | undefined): string {
  if (s === undefined) return "none yet";
  if (s < 60) return `${s} s`;
  const m = Math.round(s / 60);
  if (m < 60) return `${m} min`;
  const h = Math.floor(m / 60);
  if (h < 48) return m % 60 ? `${h} h ${m % 60} min` : `${h} h`;
  return h % 24 ? `${Math.floor(h / 24)} d ${h % 24} h` : `${Math.floor(h / 24)} d`;
}

/** A rate with its counts, never a bare percentage. */
export function rate(failed: number, settled: number, r: number | undefined): string {
  if (settled === 0) return "no settled deploys";
  return `${failed} of ${settled}${r !== undefined ? ` (${(r * 100).toFixed(0)}%)` : ""}`;
}

/**
 * Opens the collapsed evidence before following a record link, so the row
 * shows in every browser (Chrome opens a closed details for a link target
 * by itself; not every browser does).
 */
function openEvidence(id: string) {
  const row = document.getElementById(id);
  const d = row?.closest("details");
  if (d) d.open = true;
}

/** Record IDs as links to their rows in the evidence table. */
function Evidence({ ids, prefix }: { ids: string[] | undefined; prefix: string }) {
  if (!ids?.length) return null;
  return (
    <span className="field-hint">
      {" "}
      (records:{" "}
      {ids.map((id, i) => (
        <span key={id}>
          {i > 0 && ", "}
          <a href={`#${prefix}-${id}`} onClick={() => openEvidence(`${prefix}-${id}`)}>
            {id.slice(-6)}
          </a>
        </span>
      ))}
      )
    </span>
  );
}

const leadText = (a: AppInsight) => {
  const l = a.leadTime;
  if (l.count === 0) return "no counted deploys with a commit time";
  if (l.valuesSeconds) return `${l.valuesSeconds.map(duration).join(", ")} (fewer than 5, so each is listed)`;
  return `median ${duration(l.medianSeconds)}, 90th percentile ${duration(l.p90Seconds)}, over ${l.count}`;
};

function Records({ records, prefix, app }: { records: DeliveryRecord[]; prefix: string; app: string }) {
  if (records.length === 0) return <p className="field-hint">No deploys recorded in this period.</p>;
  return (
    <details>
      <summary>Evidence: {records.length} delivery records</summary>
      <div className="table-wrap">
        <table className="table">
          <thead>
            <tr>
              <th scope="col">Record</th>
              <th scope="col">Component</th>
              <th scope="col">Release</th>
              <th scope="col">Kind</th>
              <th scope="col">Outcome</th>
              <th scope="col">Requested (UTC)</th>
              <th scope="col">Ready (UTC)</th>
              <th scope="col">Build</th>
              <th scope="col">Counted</th>
            </tr>
          </thead>
          <tbody>
            {records.map((r) => (
              <tr key={r.id} id={`${prefix}-${r.id}`}>
                <td className="mono">{r.id.slice(-6)}</td>
                <td>{r.component.name}</td>
                <td className="mono">{r.release ?? "—"}</td>
                <td>{r.kind ?? "—"}</td>
                <td>
                  {r.outcome}
                  {r.failed && r.outcome === "ready" && " (failed first)"}
                </td>
                <td>{r.requestedAt.slice(0, 16).replace("T", " ")}</td>
                <td>{r.readyAt ? r.readyAt.slice(0, 16).replace("T", " ") : "—"}</td>
                <td className="mono">{r.build ? <Link to={`/applications/${enc(app)}/components/${enc(r.component.id)}?tab=builds`}>{r.build.id.slice(-6)}</Link> : "—"}</td>
                <td>{r.counted ? "yes" : `no: ${r.notCounted ?? ""}`}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </details>
  );
}

function Limitations({ items }: { items: Array<{ code: string; text: string }> }) {
  return (
    <ul className="plain-list">
      {items.map((l) => (
        <li key={l.code + l.text} className="field-hint">
          {l.text}
        </li>
      ))}
    </ul>
  );
}

/**
 * A Project's limitations: those every Application shares once, and each
 * other one under its Application's name, so no caveat is hidden behind
 * another Application's.
 */
export function projectLimitations(apps: AppInsight[]): Array<{ code: string; text: string }> {
  const shared = (text: string) => apps.every((a) => a.limitations.some((l) => l.text === text));
  const out = (apps[0]?.limitations ?? []).filter((l) => shared(l.text));
  for (const a of apps) {
    for (const l of a.limitations) {
      if (!shared(l.text)) out.push({ code: `${a.application.id}-${l.code}`, text: `${a.application.name}: ${l.text}` });
    }
  }
  return out;
}

/** One Application's numbers, each with its evidence. */
function AppCard({ a, env }: { a: AppInsight; env: InsightsAnswer["environment"] }) {
  const p = a.application.id;
  const f = a.deploymentFrequency;
  const rf = a.rolloutFailureRate;
  const cf = a.changeFailRate;
  return (
    <>
      <p>
        In {env.name} ({env.chosen ? "chosen" : "defaulted to the pipeline's last Environment"}).
      </p>
      <KeyValueList
        items={[
          [
            "Deployment days",
            <span key="f">
              {f.deploymentDays} ({f.perWeek.toFixed(1)} a week{f.medianBetweenSeconds !== undefined ? `, median ${duration(f.medianBetweenSeconds)} apart` : ""})
              <Evidence ids={f.records} prefix={p} />
            </span>,
          ],
          ["Deploys per Component", f.perComponent.map((c) => `${c.component.name} ${c.deploys}`).join(", ") || "none"],
          [
            "Lead time (commit to Ready)",
            <span key="l">
              {leadText(a)}
              {a.leadTime.withoutCommit.length > 0 && ` (${a.leadTime.withoutCommit.length} without a commit time)`}
              <Evidence ids={a.leadTime.records} prefix={p} />
            </span>,
          ],
          [
            "Rollout failure rate",
            <div key="r">
              {rate(rf.failed, rf.settled, rf.rate)}
              <span className="field-hint"> {rf.label}</span>
              {rf.failures.length > 0 && (
                <div className="field-hint">
                  Failures:{" "}
                  {rf.failures.map((x, i) => (
                    <span key={x.record}>
                      {i > 0 && "; "}
                      <a href={`#${p}-${x.record}`} onClick={() => openEvidence(`${p}-${x.record}`)}>
                        {x.record.slice(-6)}
                      </a>
                      {` at ${x.failureAt.slice(0, 16).replace("T", " ")}${x.selfRecovered ? `, Ready by itself in ${duration(x.toReadySeconds)}` : ""}`}
                    </span>
                  ))}
                </div>
              )}
            </div>,
          ],
          [
            "Change fail rate",
            <span key="c">
              {rate(cf.failed, cf.settled, cf.rate)}
              <span className="field-hint"> {cf.label}</span>
              {cf.unresolved.length > 0 && ` (${cf.unresolved.length} unresolved)`}
              <Evidence ids={cf.records} prefix={p} />
            </span>,
          ],
          [
            "Recovery (failure to the next Ready deploy)",
            <span key="v">
              {a.recovery.recovered.length ? `median ${duration(a.recovery.medianSeconds)} over ${a.recovery.recovered.length}` : "none recovered"}
              {a.recovery.open.length > 0 && `, ${a.recovery.open.length} still open`}
              <span className="field-hint"> {a.recovery.note}</span>
              <Evidence ids={[...a.recovery.recovered.map((x) => x.record), ...a.recovery.open]} prefix={p} />
            </span>,
          ],
          [
            "Incident resolution",
            <span key="i">
              {a.incidentResolution.resolved.length ? `median ${duration(a.incidentResolution.medianSeconds)} over ${a.incidentResolution.resolved.length}` : "none resolved"}
              {a.incidentResolution.open.length > 0 && `, ${a.incidentResolution.open.length} open`}
              {a.incidents.length > 0 && (
                <span className="field-hint">
                  {" "}
                  (
                  {a.incidents.map((x, i) => (
                    <span key={x.id}>
                      {i > 0 && ", "}
                      <Link to={`/incidents/${enc(x.id)}`}>INC-{x.number}</Link>
                    </span>
                  ))}
                  )
                </span>
              )}
            </span>,
          ],
          [
            "Incidents during a release",
            <span key="x">
              {Object.keys(a.context.deploys).length === 0 ? "none" : `${Object.keys(a.context.deploys).length} deploys had an Incident open while they rolled out`}
              <span className="field-hint"> Context only, never counted as a failure ({a.context.label}).</span>
            </span>,
          ],
        ]}
      />
      <h3 className="subsection-title">Limitations</h3>
      <Limitations items={a.limitations} />
      <Records records={a.records} prefix={p} app={a.application.id} />
    </>
  );
}

/** The Insights card on an Application page. */
export function ApplicationInsights({ id }: { id: string }) {
  const path = `/v1/insights/delivery?application=${enc(id)}`;
  const q = usePoll((s) => apiDocument<InsightsAnswer>(path, "applications", s), 60_000, `insights-${id}`);
  const a = q.data?.applications[0];
  return (
    <section className="section" aria-labelledby="app-insights">
      <h2 id="app-insights" className="section-title">
        Delivery insights, last 30 days
      </h2>
      {q.error ? <RequestError error={q.error} what="the delivery insights" /> : !q.data ? <LoadingState what="the delivery insights" /> : a ? <AppCard a={a} env={q.data.environment} /> : <EmptyState title="No deploys recorded yet" />}
      <ApiEquivalent request={{ method: "GET", path }} />
    </section>
  );
}

/** A Project's Insights tab: its Applications side by side, never summed. */
export function ProjectInsights({ id }: { id: string }) {
  const path = `/v1/insights/delivery?project=${enc(id)}`;
  const q = usePoll((s) => apiDocument<InsightsAnswer>(path, "applications", s), 60_000, `insights-p-${id}`);
  return (
    <section className="section" aria-labelledby="project-insights">
      <h2 id="project-insights" className="section-title">
        Delivery insights, last 30 days
      </h2>
      {q.error ? (
        <RequestError error={q.error} what="the delivery insights" />
      ) : !q.data ? (
        <LoadingState what="the delivery insights" />
      ) : q.data.applications.length === 0 ? (
        <EmptyState title="No Applications yet" />
      ) : (
        <>
          <Notice>
            Each Application is measured on its own, in {q.data.environment.name} ({q.data.environment.chosen ? "chosen" : "defaulted to the pipeline's last Environment"}). There is no Project total: DORA measures one application at a time.
          </Notice>
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th scope="col">Application</th>
                  <th scope="col">Deployment days</th>
                  <th scope="col">Lead time (median)</th>
                  <th scope="col">Rollout failures</th>
                  <th scope="col">Change fails</th>
                  <th scope="col">Recovery (median)</th>
                  <th scope="col">Incident resolution (median)</th>
                </tr>
              </thead>
              <tbody>
                {q.data.applications.map((a) => (
                  <tr key={a.application.id}>
                    <td>
                      <Link to={`/applications/${enc(a.application.id)}`}>{a.application.name}</Link>
                    </td>
                    <td className="chart-num">{a.deploymentFrequency.deploymentDays}</td>
                    <td className="chart-num">{a.leadTime.count === 0 ? "none" : a.leadTime.valuesSeconds ? `${a.leadTime.count} deploys (fewer than 5: listed on its page)` : duration(a.leadTime.medianSeconds)}</td>
                    <td className="chart-num">{rate(a.rolloutFailureRate.failed, a.rolloutFailureRate.settled, a.rolloutFailureRate.rate)}</td>
                    <td className="chart-num">{rate(a.changeFailRate.failed, a.changeFailRate.settled, a.changeFailRate.rate)}</td>
                    <td className="chart-num">{a.recovery.recovered.length ? duration(a.recovery.medianSeconds) : "none"}</td>
                    <td className="chart-num">{a.incidentResolution.resolved.length ? duration(a.incidentResolution.medianSeconds) : "none"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <h3 className="subsection-title">Limitations</h3>
          <Limitations items={projectLimitations(q.data.applications)} />
          <p className="field-hint">Each Application's evidence is on its page.</p>
        </>
      )}
      <ApiEquivalent request={{ method: "GET", path }} />
    </section>
  );
}
