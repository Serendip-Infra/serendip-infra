import { useState } from "react";
import { apiFetch, apiList } from "../../api/client";
import type { AIStatus, Component, Incident, Investigation, OverviewDeployment, ProjectOverview } from "../../api/types";
import { ActionConfirm } from "../../components/ActionConfirm";
import { ApiEquivalent } from "../../components/ApiEquivalent";
import { SidePanel } from "../../components/SidePanel";
import { copyText } from "../../components/Small";
import { StatusText } from "../../components/Status";
import { usePermissions } from "../../hooks/usePermissions";
import { useNow, usePoll } from "../../hooks/usePoll";
import { incidentActions, incidentName, isOpen } from "../../lib/incidents";
import { confidenceWord, isActive, reasonWord } from "../../lib/investigations";
import type { Entry } from "../../lib/logs";
import { action, investigationActions } from "../../lib/permissions";
import { goBackTo, runningRef, versionWords } from "../../lib/rollout";
import { Link } from "../../lib/router";
import { formatAge } from "../../lib/time";
import { useInvestigations } from "../Investigations";
import { appPath, inEnv } from "./data";
import type { Place } from "./Observed";
import { useReleaseActions } from "./Releases";

const enc = encodeURIComponent;

export interface Failing {
  what: string;
  meanwhile?: string;
  /** The build that failed, when it's that. */
  build?: string;
  /** The instances that fail, as the lines name them. */
  instances?: string[];
  /** Its configuration puts it right. */
  configuration?: boolean;
}

/**
 * Why it failed (spec 035 item 54). First Serendip's own answer, at once,
 * from what it knows: what's wrong, the lines that say the most, and which
 * version worked. AI is asked only when a person says so, as an incident's
 * investigation (spec 029), and its answer is always named as AI's.
 */
export function Answer({ project, appId, comp, at, cell, overview, refresh, failing, lines, onLine, onClose }: { project: string; appId: string; comp: Component; at: Place; cell: OverviewDeployment | undefined; overview: ProjectOverview | undefined; refresh: () => void; failing: Failing; lines: Entry[]; onLine: (e: Entry) => void; onClose: () => void }) {
  const now = useNow();
  const act = useReleaseActions({ project, comp, overview, refresh });
  const canWrite = usePermissions({ kind: "Environment", id: at.env.id }).can(action("Deployment", "write"));
  const page = (section: string) => inEnv(appPath(project, appId, comp.metadata.id, section), at.env.id);
  const build = failing.build !== undefined;
  const back = cell && !build ? goBackTo(cell)[0] : undefined;
  const tried = cell?.rollingOut ?? runningRef(cell);
  // What's on the panel, for a chat or a ticket.
  const said = [
    `${comp.metadata.name} in ${at.env.name}: ${failing.what}`,
    failing.meanwhile,
    !build && tried?.version && `Failing: version ${tried.version}`,
    !build && back?.version && `Before it: version ${back.version}`,
    ...lines.map((e) => `${e.time} ${e.instance} ${[e.text, ...e.more].join("\n")}`),
  ];
  return (
    <SidePanel label="Why it failed" at={-1} total={0} onMove={() => undefined} onClose={onClose}>
      {act.dialog}
      <p className="problem-what">{failing.what}</p>
      {lines.length > 0 && (
        <section aria-labelledby="answer-lines">
          <h3 id="answer-lines" className="field-hint">
            From these lines
          </h3>
          <ul className="log-quotes">
            {lines.map((e) => (
              <li key={`${e.at}-${e.instance}-${e.text}`}>
                <button type="button" className="log-quote" translate="no" onClick={() => onLine(e)}>
                  {e.text.slice(0, 300)}
                </button>
              </li>
            ))}
          </ul>
        </section>
      )}
      {!build && tried && (
        <dl className="facts">
          <div>
            <dt>Failing</dt>
            <dd>{tried.version ? `Version ${tried.version}` : "The new version"}</dd>
          </div>
          {back && (
            <div>
              <dt>Before it</dt>
              <dd>
                {back.version ? `Version ${back.version}` : "An earlier one"}
                {back.release === cell?.release && cell.releasedAt && `, deployed ${formatAge(cell.releasedAt, now)}`}
              </dd>
            </div>
          )}
        </dl>
      )}
      <div className="form-actions">
        {back && canWrite && cell && (
          <button type="button" className="button" onClick={() => act.open({ kind: "rollback", d: cell, env: at.env })}>
            Roll back to {versionWords(back)}
          </button>
        )}
        <button type="button" className="button" onClick={() => copyText(said.filter(Boolean).join("\n"), "Reason copied")}>
          Copy the reason
        </button>
        <Link className="button" to={build ? page("builds") : page("configuration")}>
          {build ? "Open the build" : "Open configuration"}
        </Link>
      </div>
      <AskAI project={project} name={comp.metadata.name} at={at} failing={failing} />
    </SidePanel>
  );
}

/** AI's answer: the investigation of an open incident about this app here, or the offer to ask. */
function AskAI({ project, name, at, failing }: { project: string; name: string; at: Place; failing: Failing }) {
  const about = `${name} in ${at.env.name}: `;
  const list = usePoll((s) => apiList<Incident>(`/v1/incidents?ownerId=${enc(project)}&limit=500`, s), 30_000, `app-incidents-${project}`);
  const ai = usePoll((s) => apiFetch<AIStatus>("GET", "/v1/ai", undefined, s), 60_000, "ai-status");
  const access = usePermissions({ kind: "Project", id: project });
  const [asking, setAsking] = useState(false);
  const [made, setMade] = useState<Incident>();
  const incident = made ?? list.data?.find((i) => isOpen(i.spec.status) && i.spec.title.startsWith(about));
  const may = access.can(incidentActions.write) && access.can(investigationActions.write);

  const open = { metadata: { ownerRefs: [{ kind: "Project", id: project }] }, spec: { title: `${about}${failing.what}`.slice(0, 200), severity: "medium" } };
  const start = { notes: `Why does ${name} fail in ${at.env.name}? Serendip says: ${failing.what} ${failing.meanwhile ?? ""} Its Deployment is ${at.id}.`.slice(0, 2000), windowMinutes: 60 };
  async function send() {
    const i = incident ?? (await apiFetch<Incident>("POST", "/v1/incidents", open));
    setMade(i); // it's there from now on, also when the next step fails
    return apiFetch<Investigation>("POST", `/v1/incidents/${enc(i.metadata.id)}/investigations`, start);
  }
  if (!list.data) return null;
  return (
    <section className="rows" aria-label="AI">
      {incident && <AIAnswer key={incident.metadata.id} incident={incident} canAsk={may === true} onAsk={() => setAsking(true)} />}
      {!incident && ai.data?.runnerConnected === false && (
        <p className="field-hint">
          AI can look into it once it's set up. <Link to="/settings/ai">Set up AI</Link>
        </p>
      )}
      {!incident && ai.data?.runnerConnected !== false && may && (
        <div className="form-actions">
          <button type="button" className="button" onClick={() => setAsking(true)}>
            Ask AI to look into it
          </button>
        </div>
      )}
      {asking && (
        <ActionConfirm<Investigation>
          label="Ask AI why it fails"
          request={{ method: "POST", path: incident ? `/v1/incidents/${incident.metadata.id}/investigations` : "/v1/incidents", body: incident ? start : open }}
          confirm="Ask AI"
          busyLabel="Asking…"
          send={send}
          onDone={() => {
            setAsking(false);
            list.refresh();
          }}
          onCancel={() => setAsking(false)}
        >
          <p>AI reads its stored logs, metrics and recent changes. It changes nothing.</p>
          {!incident && (
            <>
              <p>This opens an incident in the project, which keeps the answer.</p>
              <ApiEquivalent summary="Then, on that incident" request={{ method: "POST", path: "/v1/incidents/{id}/investigations", body: start }} />
            </>
          )}
        </ActionConfirm>
      )}
    </section>
  );
}

function AIAnswer({ incident, canAsk, onAsk }: { incident: Incident; canAsk: boolean; onAsk: () => void }) {
  const invs = useInvestigations(incident.metadata.id);
  const inv = invs.data?.find((x) => x.spec.purpose === "diagnosis");
  const link = <Link to={`/incidents/${enc(incident.metadata.id)}`}>{incidentName(incident)}</Link>;
  if (!invs.data) return null;
  const report = inv?.status.report;
  const told = report?.rootCauses?.[0];
  const ask = canAsk && (
    <div className="form-actions">
      <button type="button" className="button" onClick={onAsk}>
        {inv ? "Ask AI again" : "Ask AI to look into it"}
      </button>
    </div>
  );
  if (!inv)
    return (
      <>
        <p className="field-hint">There's an incident about this: {link}.</p>
        {ask}
      </>
    );
  if (isActive(inv))
    return (
      <p role="status">
        <StatusText kind="progress">{inv.status.state === "running" ? "AI is reading" : "Waiting for AI to start"}</StatusText> <span className="field-hint">It's kept in {link}.</span>
      </p>
    );
  return (
    <>
      <h3 className="section-title">What AI says</h3>
      {report ? (
        <>
          <p className="text-block">{told?.statement ?? report.summary}</p>
          {told && <p className="field-hint">{confidenceWord[told.confidence] ?? told.confidence}</p>}
          {told && <p className="text-block">{report.summary}</p>}
          <p className="field-hint">AI changed nothing, and can be wrong. Its evidence and advice: {link}.</p>
        </>
      ) : (
        <>
          <p>{(inv.status.reason && reasonWord[inv.status.reason]) ?? "It ended without an answer."}</p>
          {ask}
        </>
      )}
    </>
  );
}
