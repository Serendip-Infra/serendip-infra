import { useState, type FormEvent, type ReactNode } from "react";
import { apiFetch } from "../api/client";
import type {
  ApplyResult,
  ExcludedCause,
  Finding,
  HiddenEntry,
  Incident,
  Investigation,
  InvestigationRead,
  Judgement,
  PastCause,
  Recommendation,
  RootCause,
  Scope,
  StartInvestigation,
} from "../api/types";
import { ActionConfirm } from "../components/ActionConfirm";
import { ApiEquivalent, type ApiRequest } from "../components/ApiEquivalent";
import { KeyValueList } from "../components/Data";
import { SelectField, TextAreaField, TextField } from "../components/Field";
import { Guarded } from "../components/Guarded";
import { LoadingState, Notice } from "../components/States";
import { StatusText, type StatusKind } from "../components/Status";
import { usePermissions, type Access } from "../hooks/usePermissions";
import { usePoll, type Poll } from "../hooks/usePoll";
import { who } from "../lib/incidents";
import {
  applyState,
  confidenceWord,
  hiddenWord,
  investigationStateWord,
  isActive,
  isHidden,
  judgementWord,
  offerClusterAccess,
  outcomeWord,
  reasonWord,
  refusedClusterReads,
  runnerWord,
} from "../lib/investigations";
import { action, investigationActions } from "../lib/permissions";
import { Link } from "../lib/router";
import { formatAge } from "../lib/time";
import { Failure, useWrite } from "./common";

// Spec 029 T015: the Investigation panel on an Incident's page. A run's
// report is model output: every string in it is shown as text, never as
// HTML, and its evidence links point at the run's own read log. Apply
// shows the request the server says it would send before anything is
// sent; the server decides it as the person who clicks.

const enc = encodeURIComponent;
const invBase = (incidentId: string) => `/v1/incidents/${incidentId}/investigations`;

const stateKind: Record<Investigation["status"]["state"], StatusKind> = { pending: "progress", running: "progress", succeeded: "ok", failed: "error", cancelled: "unknown" };

export function InvestigationStateText({ inv }: { inv: Investigation }) {
  return <StatusText kind={stateKind[inv.status.state] ?? "unknown"}>{investigationStateWord[inv.status.state] ?? inv.status.state}</StatusText>;
}

/** The Incident's investigations, newest first; polled often, as a run moves in seconds. */
export function useInvestigations(incidentId: string) {
  return usePoll(
    async (s) => {
      const v = await apiFetch<Investigation[] | null>("GET", `/v1/incidents/${enc(incidentId)}/investigations`, undefined, s);
      return Array.isArray(v) ? v : [];
    },
    5_000,
    `incident-investigations-${incidentId}`,
  );
}

export type Target = (s: Scope) => ReactNode;

const accessWord = (inv: Investigation) =>
  (inv.spec.access ?? "stored") === "cluster"
    ? `Stored data and the live cluster${inv.status.accessBy ? `, allowed by ${who(inv.status.accessBy)}` : ""}`
    : "Stored data only: Serendip's records and stored logs, metrics and traces";

export function InvestigationPanel({ i, invs, access, target, now, onChanged }: { i: Incident; invs: Poll<Investigation[]>; access: Access; target: Target; now: Date; onChanged: () => void }) {
  const list = invs.data ?? [];
  const diagnoses = list.filter((x) => x.spec.purpose === "diagnosis");
  const [shownId, setShownId] = useState<string>();
  const [starting, setStarting] = useState(false);
  const shown = diagnoses.find((x) => x.metadata.id === shownId) ?? diagnoses[0];
  const active = list.find(isActive);
  const canWrite = access.can(investigationActions.write);
  const changed = () => (invs.refresh(), onChanged());
  return (
    <section className="section" aria-labelledby="incident-investigation">
      <div className="pipeline-head">
        <h2 id="incident-investigation" className="section-title">
          AI investigation
        </h2>
        {invs.data && !active && !starting && (
          <Guarded allowed={canWrite} label={diagnoses.length ? "Re-run" : "Investigate"} reason="Your roles here don't allow starting investigations.">
            <button type="button" className="button" onClick={() => setStarting(true)}>
              {diagnoses.length ? "Re-run" : "Investigate"}
            </button>
          </Guarded>
        )}
      </div>
      {starting && (
        <StartForm
          i={i}
          access={access}
          onDone={(inv) => (setStarting(false), setShownId(inv.metadata.id), changed())}
          onCancel={() => setStarting(false)}
        />
      )}
      {invs.error && <Failure error={invs.error} what="The investigations couldn't be read." />}
      {!invs.data && !invs.error && <LoadingState what="the investigations" />}
      {active && active.spec.purpose === "postmortem" && <p className="field-hint">A postmortem draft is being written. A new investigation can start once it finishes.</p>}
      {invs.data && !shown && !starting && (
        <p className="state-body">
          Not investigated yet. An investigation reads this incident's records and its stored logs, metrics and traces, then reports the likely causes with the evidence for each. It changes nothing.
        </p>
      )}
      {shown && <InvestigationView i={i} inv={shown} access={access} target={target} now={now} onChanged={changed} />}
      {diagnoses.length > 1 && <History list={diagnoses} shown={shown} now={now} onShow={setShownId} />}
      <PastCauses incidentId={i.metadata.id} now={now} />
    </section>
  );
}

// ---- Starting one ----

const runnerOptions = [
  { value: "", label: "Any runner that's connected" },
  { value: "builtIn", label: "The built-in runner" },
  { value: "watcher", label: "A watcher (serendip investigate --watch)" },
  { value: "plugin", label: "The Claude Code plugin" },
];

function StartForm({ i, access, onDone, onCancel }: { i: Incident; access: Access; onDone: (inv: Investigation) => void; onCancel: () => void }) {
  const [notes, setNotes] = useState("");
  const [runner, setRunner] = useState("");
  const [windowText, setWindowText] = useState("");
  const [cluster, setCluster] = useState(false);
  const [windowError, setWindowError] = useState<string>();
  const w = useWrite();
  const mayRaise = access.can(investigationActions.access);
  const minutes = Number(windowText);
  const body: StartInvestigation = {
    ...(notes.trim() ? { notes: notes.trim() } : {}),
    ...(runner ? { runner } : {}),
    ...(windowText.trim() && Number.isInteger(minutes) ? { windowMinutes: minutes } : {}),
    ...(cluster ? { access: "cluster" as const } : {}),
  };
  const path = invBase(i.metadata.id);
  function submit(e: FormEvent) {
    e.preventDefault();
    if (windowText.trim() && (!Number.isInteger(minutes) || minutes < 1 || minutes > 1440)) {
      setWindowError("Enter whole minutes, 1 to 1440.");
      return;
    }
    setWindowError(undefined);
    void w.run<Investigation>("POST", `/v1/incidents/${enc(i.metadata.id)}/investigations`, body, onDone);
  }
  return (
    <form className="panel form" onSubmit={submit} noValidate aria-label="Start an investigation">
      <TextAreaField id="inv-notes" label="Notes for the investigation" hint="Optional. What you already know or suspect." prose value={notes} maxLength={2000} onChange={(e) => setNotes(e.target.value)} />
      <div className="form-row">
        <SelectField id="inv-runner" label="Runner" options={runnerOptions} value={runner} onChange={(e) => setRunner(e.target.value)} />
        <TextField id="inv-window" label="Window, in minutes" hint="How far back it reads. 30 by default." inputMode="numeric" value={windowText} {...(windowError ? { error: windowError } : {})} onChange={(e) => setWindowText(e.target.value)} />
      </div>
      {mayRaise && (
        <label className="checkbox">
          <input type="checkbox" checked={cluster} onChange={(e) => setCluster(e.target.checked)} />
          With cluster access: it may also read Deployments' live state, events and logs from the cluster
        </label>
      )}
      {w.failure && <Failure error={w.failure} what="The investigation didn't start." />}
      <div className="form-actions">
        <button type="submit" className="button button--primary" disabled={w.busy}>
          {w.busy ? "Starting…" : "Investigate"}
        </button>
        <button type="button" className="button" onClick={onCancel} disabled={w.busy}>
          Cancel
        </button>
      </div>
      <ApiEquivalent request={{ method: "POST", path, ...(Object.keys(body).length ? { body } : {}) }} />
    </form>
  );
}

// ---- One investigation ----

function InvestigationView({ i, inv, access, target, now, onChanged }: { i: Incident; inv: Investigation; access: Access; target: Target; now: Date; onChanged: () => void }) {
  const iid = inv.metadata.id;
  const base = `${invBase(i.metadata.id)}/${iid}`;
  const [open, setOpen] = useState<"cancel" | "access">();
  const canWrite = access.can(investigationActions.write);
  const offer = offerClusterAccess(inv);
  const rep = inv.status.report;
  const at = (t: string) => `${new Date(t).toLocaleString()} (${formatAge(t, now)})`;
  const facts: Array<[string, ReactNode]> = [
    ["State", <InvestigationStateText inv={inv} />],
    ["Asked", `${at(inv.status.requestedAt)}${inv.status.requestedBy ? `, by ${who(inv.status.requestedBy)}` : inv.spec.trigger === "automatic" ? ", automatically" : ""}`],
  ];
  if (inv.status.runner) facts.push(["Runner", `${runnerWord[inv.status.runner.type] ?? inv.status.runner.type}${inv.status.runner.name ? ` (${inv.status.runner.name})` : ""}, as ${who(inv.status.runner.principal)}`]);
  else if (inv.spec.runner) facts.push(["Runner", `Waiting for ${runnerWord[inv.spec.runner] ?? inv.spec.runner}`]);
  facts.push(["Reads", accessWord(inv)]);
  if (inv.spec.continues) facts.push(["Continues", <span className="mono">{inv.spec.continues}</span>]);
  if (inv.spec.notes) facts.push(["Notes", <span className="text-block">{inv.spec.notes}</span>]);
  if (inv.status.finishedAt) facts.push(["Finished", at(inv.status.finishedAt)]);
  if (inv.status.usage && (inv.status.usage.promptTokens || inv.status.usage.completionTokens))
    facts.push(["Tokens", `${inv.status.usage.promptTokens ?? 0} in, ${inv.status.usage.completionTokens ?? 0} out`]);
  const refused = refusedClusterReads(inv);
  return (
    <div className="rows" aria-label={`Investigation ${iid}`}>
      <div className="pipeline-head">
        <h3 className="subsection-title">{inv.status.state === "succeeded" || inv.status.state === "failed" || inv.status.state === "cancelled" ? "Investigation" : "Investigation in progress"}</h3>
        {isActive(inv) && (
          <Guarded allowed={canWrite} label="Cancel investigation" reason="Your roles here don't allow cancelling investigations.">
            <button type="button" className="button" disabled={open === "cancel"} onClick={() => setOpen("cancel")}>
              Cancel investigation
            </button>
          </Guarded>
        )}
      </div>
      {open === "cancel" && (
        <ActionConfirm<Investigation> label="Cancel the investigation" request={{ method: "POST", path: `${base}/cancel` }} confirm="Cancel investigation" busyLabel="Cancelling…" onDone={() => (setOpen(undefined), onChanged())} onCancel={() => setOpen(undefined)}>
          <p>The run stops at its next read. What it found so far isn't kept.</p>
        </ActionConfirm>
      )}
      <KeyValueList items={facts} />
      {inv.status.state === "failed" && (
        <Notice tone="danger">
          <p>{(inv.status.reason && reasonWord[inv.status.reason]) ?? "It failed."}</p>
          {inv.status.message && <p className="text-block">{inv.status.message}</p>}
        </Notice>
      )}
      {inv.status.state === "cancelled" && inv.status.message && <p className="field-hint">{inv.status.message}</p>}
      {refused.length > 0 && (
        <div>
          <p>
            It was refused {refused.length === 1 ? "a cluster read" : `${refused.length} cluster reads`}, because it reads stored data only:
          </p>
          <ul className="plain-list" aria-label="Cluster reads it was refused">
            {refused.map((u) => (
              <li key={u.read}>
                <ReadLink n={u.read} />: {u.target ? target(u.target) : "the cluster"}
              </li>
            ))}
          </ul>
        </div>
      )}
      {offer && (
        <ClusterAccess i={i} inv={inv} offer={offer} access={access} open={open === "access"} onOpen={() => setOpen("access")} onClose={() => setOpen(undefined)} onDone={() => (setOpen(undefined), onChanged())} />
      )}
      {rep && <Report i={i} inv={inv} access={access} target={target} onChanged={onChanged} />}
      {(inv.status.validation ?? []).length > 0 && (
        <div>
          <h4 className="subsection-title">What the server dropped from the report</h4>
          <p className="field-hint">The report was checked against what the run actually read. The server changed or left out these parts.</p>
          <ul className="plain-list" aria-label="Dropped from the report">
            {(inv.status.validation ?? []).map((v, n) => (
              <li key={n}>
                <span className="mono">{v.path}</span>: {v.problem}
              </li>
            ))}
          </ul>
        </div>
      )}
      <ReadPath inv={inv} target={target} />
    </div>
  );
}

/** Continue with cluster access (a finished run the server marked), or raise a running one. A person's act only. */
function ClusterAccess({ i, inv, offer, access, open, onOpen, onClose, onDone }: {
  i: Incident;
  inv: Investigation;
  offer: "continue" | "raise";
  access: Access;
  open: boolean;
  onOpen: () => void;
  onClose: () => void;
  onDone: () => void;
}) {
  const label = offer === "continue" ? "Continue with cluster access" : "Allow cluster reads";
  const request: ApiRequest = { method: "POST", path: `${invBase(i.metadata.id)}/${inv.metadata.id}/access`, body: { level: "cluster" } };
  return (
    <Notice>
      <p>
        {offer === "continue"
          ? "It found no likely cause from stored data, and it was refused reads of the live cluster. A new run can continue from what it found, with cluster access."
          : "It's asking for reads of the live cluster. Allowing them lets this run read Deployments' live state, events and logs from its next read on."}
      </p>
      {!open && (
        <Guarded allowed={access.can(investigationActions.access)} label={label} reason="Only a person whose roles include raising an investigation's access can allow this.">
          <button type="button" className="button button--primary" onClick={onOpen}>
            {label}
          </button>
        </Guarded>
      )}
      {open && (
        <ActionConfirm<Investigation> label={label} request={request} confirm={label} busyLabel="Allowing…" onDone={onDone} onCancel={onClose}>
          <p>
            {offer === "continue"
              ? "This starts a new investigation that may read the cluster. It's recorded as allowed by you."
              : "This run may then read the cluster. It's recorded as allowed by you."}
          </p>
        </ActionConfirm>
      )}
    </Notice>
  );
}

// ---- The report ----

function Report({ i, inv, access, target, onChanged }: { i: Incident; inv: Investigation; access: Access; target: Target; onChanged: () => void }) {
  const rep = inv.status.report!;
  const j = inv.status.judgements;
  const causes = rep.rootCauses ?? [];
  return (
    <>
      <h4 className="subsection-title">Summary</h4>
      <p className="text-block">{rep.summary}</p>
      {rep.result === "noRootCauseIdentified" && <p>{(rep.outcome && outcomeWord[rep.outcome]) ?? "No root cause was identified."}</p>}
      {rep.explanation && <p className="text-block">{rep.explanation}</p>}
      {causes.length > 0 && (
        <>
          <h4 className="subsection-title">Likely causes</h4>
          <ul className="plain-list rows" aria-label="Likely causes">
            {causes.map((c) => (
              <li key={c.id} className="panel">
                <Cause i={i} inv={inv} c={c} judged={j?.rootCauses?.[c.id]} access={access} onChanged={onChanged} />
              </li>
            ))}
          </ul>
        </>
      )}
      {(rep.excludedCauses ?? []).length > 0 && (
        <>
          <h4 className="subsection-title">Ruled out</h4>
          <ul className="plain-list rows" aria-label="Ruled out">
            {(rep.excludedCauses ?? []).map((c, n) => (
              <li key={n}>
                <Excluded c={c} />
              </li>
            ))}
          </ul>
        </>
      )}
      {(rep.recommendations ?? []).length > 0 && (
        <>
          <h4 className="subsection-title">Recommendations</h4>
          <ul className="plain-list rows" aria-label="Recommendations">
            {(rep.recommendations ?? []).map((r) => (
              <li key={r.id} className="panel">
                <RecommendationCard i={i} inv={inv} r={r} causes={causes} judged={j?.recommendations?.[r.id]} access={access} target={target} onChanged={onChanged} />
              </li>
            ))}
          </ul>
        </>
      )}
      {j?.by && (
        <p className="field-hint">
          Last judged by {who(j.by)}
          {j.at ? ` on ${new Date(j.at).toLocaleString()}` : ""}.
        </p>
      )}
    </>
  );
}

function Cause({ i, inv, c, judged, access, onChanged }: { i: Incident; inv: Investigation; c: RootCause; judged: Judgement | undefined; access: Access; onChanged: () => void }) {
  const w = useWrite();
  const path = `${invBase(i.metadata.id)}/${inv.metadata.id}/judge`;
  const judge = (v: "accepted" | "rejected") => void w.run("POST", `/v1/incidents/${enc(i.metadata.id)}/investigations/${enc(inv.metadata.id)}/judge`, { rootCauses: { [c.id]: v } }, onChanged);
  const canWrite = access.can(investigationActions.write);
  const noWrite = "Your roles here don't allow judging investigations.";
  return (
    <div className="rows">
      <p>
        <strong>{c.statement}</strong>
      </p>
      <p>
        {confidenceWord[c.confidence] ?? c.confidence}
        {judged ? `. ${judgementWord[judged]}.` : ""}
      </p>
      {c.analysis && <p className="text-block">{c.analysis}</p>}
      <Findings findings={c.findings} />
      <div className="form-actions">
        {judged !== "accepted" && (
          <Guarded allowed={canWrite} label="Accept" reason={noWrite}>
            <button type="button" className="button" disabled={w.busy} onClick={() => judge("accepted")} aria-label={`Accept: ${c.statement}`}>
              Accept
            </button>
          </Guarded>
        )}
        {judged !== "rejected" && (
          <Guarded allowed={canWrite} label="Reject" reason={noWrite}>
            <button type="button" className="button" disabled={w.busy} onClick={() => judge("rejected")} aria-label={`Reject: ${c.statement}`}>
              Reject
            </button>
          </Guarded>
        )}
      </div>
      {w.failure && <Failure error={w.failure} what="The judgement wasn't saved." />}
      <ApiEquivalent request={{ method: "POST", path, body: { rootCauses: { [c.id]: "accepted" } } }} />
    </div>
  );
}

function Excluded({ c }: { c: ExcludedCause }) {
  return (
    <div className="rows">
      <p>
        <strong>{c.statement}</strong>
      </p>
      {c.reason && <p className="text-block">{c.reason}</p>}
      <Findings findings={c.findings} />
    </div>
  );
}

/** Evidence: each finding links to the read it came from. An unverified one says so; one from a read the caller can't make shows only its kind. */
function Findings({ findings }: { findings: Array<Finding | HiddenEntry> | undefined }) {
  if (!findings?.length) return null;
  return (
    <ul className="plain-list" aria-label="Evidence">
      {findings.map((f, n) =>
        isHidden(f) ? (
          <li key={n}>{hiddenWord(f)}.</li>
        ) : (
          <li key={n}>
            <ReadLink n={f.read} />
            {f.unverified && (
              <>
                {" "}
                <StatusText kind="warn">Unverified</StatusText> the quoted text wasn't found in that read, so it was left out.
              </>
            )}
            {f.excerpt && <pre className="text-block mono">{f.excerpt}</pre>}
            {f.note && <p className="text-block">{f.note}</p>}
          </li>
        ),
      )}
    </ul>
  );
}

// ---- Recommendations ----

function RecommendationCard({ i, inv, r, causes, judged, access, target, onChanged }: {
  i: Incident;
  inv: Investigation;
  r: Recommendation;
  causes: RootCause[];
  judged: Judgement | undefined;
  access: Access;
  target: Target;
  onChanged: () => void;
}) {
  const [applying, setApplying] = useState(false);
  const [applied, setApplied] = useState<ApplyResult>();
  const dismiss = useWrite();
  const state = applyState(r);
  const iPath = `${invBase(i.metadata.id)}/${inv.metadata.id}`;
  // Apply is decided by the target route as the caller; a guess from their roles at the target only saves a refused click.
  const atTarget = usePermissions(r.target?.kind && r.target.id ? r.target : { kind: "Incident", id: i.metadata.id });
  const mayApply = r.target?.kind && r.target.id ? atTarget.can(action(r.target.kind, "write")) : access.can(investigationActions.write);
  const addresses = (r.addresses ?? []).map((id) => causes.find((c) => c.id === id)?.statement ?? id);
  const req = r.request;
  const done = judged === "applied" || judged === "dismissed";
  return (
    <div className="rows">
      <p>
        <strong>{r.title}</strong>
        {judged ? ` (${judgementWord[judged]})` : ""}
      </p>
      {r.rationale && <p className="text-block">{r.rationale}</p>}
      {addresses.length > 0 && <p>Addresses: {addresses.join("; ")}</p>}
      {r.target && <p>On {target(r.target)}</p>}
      {state.kind === "advice" && <p className="field-hint">Advice only: nothing to apply.</p>}
      {state.kind === "refused" && <Notice>{state.why}</Notice>}
      {state.kind === "ready" && req && (
        <>
          <p>
            Apply sends <span className="mono">{r.action?.operation}</span> as you:
          </p>
          <ApiEquivalent open summary="What Apply sends" request={{ method: req.method as ApiRequest["method"], path: req.path!, ...(req.body !== undefined ? { body: req.body } : {}) }} />
        </>
      )}
      {applied && (
        <Notice>
          Applied: {applied.method} <span className="mono">{applied.path}</span> answered {applied.status}.
        </Notice>
      )}
      {!done && !applying && (
        <div className="form-actions">
          {state.kind === "ready" && mayApply && (
            <button type="button" className="button button--primary" onClick={() => setApplying(true)}>
              Apply
            </button>
          )}
          {state.kind === "ready" && mayApply === undefined && <p className="field-hint">Checking your access…</p>}
          <Guarded allowed={access.can(investigationActions.write)} label="Dismiss" reason="Your roles here don't allow judging investigations.">
            <button
              type="button"
              className="button"
              disabled={dismiss.busy}
              onClick={() => void dismiss.run("POST", `/v1/incidents/${enc(i.metadata.id)}/investigations/${enc(inv.metadata.id)}/judge`, { recommendations: { [r.id]: "dismissed" } }, onChanged)}
            >
              Dismiss
            </button>
          </Guarded>
        </div>
      )}
      {state.kind === "ready" && mayApply === false && !done && <p className="field-hint">Applying it needs write access where it applies; your roles don't include that.</p>}
      {dismiss.failure && <Failure error={dismiss.failure} what="It wasn't dismissed." />}
      {applying && (
        <ActionConfirm<ApplyResult>
          label={`Apply ${r.title}`}
          request={{ method: "POST", path: `${iPath}/recommendations/${r.id}/apply` }}
          confirm="Apply"
          busyLabel="Applying…"
          onDone={(got) => (setApplying(false), setApplied(got), onChanged())}
          onCancel={() => setApplying(false)}
        >
          <p>
            This sends the request above as you, through the ordinary route, so your roles decide it. The audit log records this investigation as its cause.
          </p>
        </ActionConfirm>
      )}
    </div>
  );
}

// ---- The read log ----

/** A link to a read in a log, opening the log first so the browser can scroll to it. */
export function ReadLink({ n, log = "inv" }: { n: number; log?: string }) {
  const open = () => {
    const d = document.getElementById(`${log}-reads`);
    if (d instanceof HTMLDetailsElement) d.open = true;
  };
  return (
    <a href={`#${log}-read-${n}`} onClick={open}>
      Read {n}
    </a>
  );
}

function ReadPath({ inv, target }: { inv: Investigation; target: Target }) {
  return <ReadLog path={inv.status.path ?? []} target={target} />;
}

/** A run's read log, as a table whose rows the ReadLinks with the same log point at. */
export function ReadLog({ path, target, log = "inv" }: { path: Array<InvestigationRead | HiddenEntry>; target: Target; log?: string }) {
  if (path.length === 0) return null;
  return (
    <details id={`${log}-reads`}>
      <summary>What it read ({path.length === 1 ? "1 read" : `${path.length} reads`})</summary>
      <div className="table-wrap">
        <table className="table">
          <caption className="visually-hidden">The reads made, in order</caption>
          <thead>
            <tr>
              <th scope="col">Read</th>
              <th scope="col">Operation</th>
              <th scope="col">Of</th>
              <th scope="col">Answer</th>
              <th scope="col">At</th>
            </tr>
          </thead>
          <tbody>
            {path.map((rd, k) =>
              isHidden(rd) ? (
                <tr key={k} id={rd.n ? `${log}-read-${rd.n}` : undefined}>
                  <td>{rd.n}</td>
                  <td colSpan={4}>{hiddenWord(rd)}</td>
                </tr>
              ) : (
                <tr key={k} id={`${log}-read-${rd.n}`}>
                  <td>{rd.n}</td>
                  <td className="mono">{rd.operation}</td>
                  <td>{rd.target ? target(rd.target) : ""}</td>
                  <td>
                    {rd.status}, {rd.bytes} bytes
                  </td>
                  <td>
                    <time dateTime={rd.at}>{new Date(rd.at).toLocaleTimeString()}</time>
                  </td>
                </tr>
              ),
            )}
          </tbody>
        </table>
      </div>
    </details>
  );
}

// ---- History ----

function History({ list, shown, now, onShow }: { list: Investigation[]; shown: Investigation | undefined; now: Date; onShow: (id: string) => void }) {
  return (
    <>
      <h3 className="subsection-title">Earlier investigations</h3>
      <div className="table-wrap">
        <table className="table">
          <caption className="visually-hidden">This incident's investigations, newest first</caption>
          <thead>
            <tr>
              <th scope="col">Asked</th>
              <th scope="col">State</th>
              <th scope="col">Summary</th>
              <th scope="col">
                <span className="visually-hidden">Show</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {list.map((inv) => (
              <tr key={inv.metadata.id}>
                <td>
                  <time dateTime={inv.status.requestedAt}>{formatAge(inv.status.requestedAt, now)}</time>
                </td>
                <td>
                  <InvestigationStateText inv={inv} />
                </td>
                <td>{inv.status.report?.summary ?? (inv.status.reason ? reasonWord[inv.status.reason] ?? inv.status.reason : "")}</td>
                <td>
                  {inv.metadata.id === shown?.metadata.id ? (
                    "Shown above"
                  ) : (
                    <button type="button" className="link-button" onClick={() => onShow(inv.metadata.id)}>
                      Show
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </>
  );
}

/** Closed incidents of the last 90 days that share a rule or a Component, with the causes people accepted (GET …/history). */
function PastCauses({ incidentId, now }: { incidentId: string; now: Date }) {
  const past = usePoll(
    async (s) => {
      const v = await apiFetch<{ causes?: PastCause[] } | null>("GET", `/v1/incidents/${enc(incidentId)}/history`, undefined, s);
      return Array.isArray(v?.causes) ? v.causes : [];
    },
    120_000,
    `incident-history-${incidentId}`,
  );
  if (!past.data?.length) return null;
  return (
    <>
      <h3 className="subsection-title">Similar past incidents</h3>
      <ul className="plain-list rows" aria-label="Similar past incidents">
        {past.data.map((p) => (
          <li key={p.incidentId}>
            <Link to={`/incidents/${enc(p.incidentId)}`}>
              {p.name}: {p.title}
            </Link>
            , closed {formatAge(p.closedAt, now)}
            {(p.acceptedCauses ?? []).length > 0 && <span className="text-block">Accepted cause: {(p.acceptedCauses ?? []).join("; ")}</span>}
            {p.postmortemRootCause && <span className="text-block">Postmortem root cause: {p.postmortemRootCause}</span>}
          </li>
        ))}
      </ul>
    </>
  );
}
