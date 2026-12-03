import { useEffect, useState, type FormEvent } from "react";
import { apiFetch, apiList, apiStream, isShown, type ApiError, type NetworkError } from "../api/client";
import type { ApplyResult, AskResponse, ChatStreamLine, Incident, IncidentConversation, IncidentMessage, PreparedAction, PreparedRequest } from "../api/types";
import { ActionConfirm } from "../components/ActionConfirm";
import { ApiEquivalent, type ApiRequest } from "../components/ApiEquivalent";
import { TextAreaField } from "../components/Field";
import { Guarded } from "../components/Guarded";
import { LoadingState, Notice } from "../components/States";
import { StatusText } from "../components/Status";
import type { Access } from "../hooks/usePermissions";
import { usePoll } from "../hooks/usePoll";
import { answerProblem, applyState, isUnderway, runnerWord, streamed } from "../lib/investigations";
import { investigationActions } from "../lib/permissions";
import { Link } from "../lib/router";
import { formatAge } from "../lib/time";
import { Failure, useWrite } from "./common";
import { ReadLink, ReadLog, type Target } from "./Investigations";

// Spec 029 T016: the chat card on an Incident's page. A conversation is
// its owner's alone: the server answers anyone else 404, so the list here
// is only ever the caller's. An answer is model output, shown as text
// only; its citations link to its own read log, and Apply shows the
// request the server says it would send before anything is sent.

const enc = encodeURIComponent;
const MAX_QUESTION = 4000;

const accessWord = (c: IncidentConversation) =>
  (c.spec.access ?? "stored") === "cluster" ? "Stored data and the live cluster" : "Stored data only: Serendip's records and stored logs, metrics and traces";

export function IncidentChat({ i, access, target, now }: { i: Incident; access: Access; target: Target; now: Date }) {
  const base = `/v1/incidents/${enc(i.metadata.id)}/conversations`;
  const convs = usePoll((s) => apiList<IncidentConversation>(base, s), 60_000, `incident-conversations-${i.metadata.id}`);
  const [shownId, setShownId] = useState<string>();
  const create = useWrite();
  const list = convs.data ?? [];
  const shown = list.find((c) => c.metadata.id === shownId) ?? list[0];
  const canWrite = access.can(investigationActions.write);
  const start = () => void create.run<IncidentConversation>("POST", base, {}, (c) => (setShownId(c.metadata.id), convs.refresh()));
  return (
    <section className="section" aria-labelledby="incident-chat">
      <div className="pipeline-head">
        <h2 id="incident-chat" className="section-title">
          Ask about this incident
        </h2>
        {convs.data && (
          <Guarded allowed={canWrite} label="New conversation" reason="Your roles here don't allow asking about investigations.">
            <button type="button" className="button" disabled={create.busy} onClick={start}>
              {create.busy ? "Starting…" : "New conversation"}
            </button>
          </Guarded>
        )}
      </div>
      <p className="field-hint">Only you see your conversations. Answers read what you may read, change nothing, and cite the reads they made.</p>
      {create.failure && <Failure error={create.failure} what="The conversation didn't start." />}
      {convs.error && <Failure error={convs.error} what="Your conversations couldn't be read." />}
      {!convs.data && !convs.error && <LoadingState what="your conversations" />}
      {convs.data && list.length === 0 && <p className="state-body">No conversations yet. Start one to ask a question about this incident in your own words.</p>}
      {list.length > 1 && (
        <nav aria-label="Your conversations">
          <ul className="rows">
            {list.map((c) => (
              <li key={c.metadata.id}>
                <button type="button" className="link-button" aria-pressed={c.metadata.id === shown?.metadata.id} onClick={() => setShownId(c.metadata.id)}>
                  {c.spec.title}
                </button>{" "}
                <span className="field-hint">{formatAge(c.metadata.createdAt ?? "", now)}</span>
              </li>
            ))}
          </ul>
        </nav>
      )}
      {shown && <Conversation key={shown.metadata.id} base={base} c={shown} access={access} target={target} onChanged={convs.refresh} />}
    </section>
  );
}

function Conversation({ base, c, access, target, onChanged }: { base: string; c: IncidentConversation; access: Access; target: Target; onChanged: () => void }) {
  const path = `${base}/${enc(c.metadata.id)}`;
  const [msgs, setMsgs] = useState<IncidentMessage[]>();
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const [raising, setRaising] = useState(false);
  const underway = msgs?.find(isUnderway);
  const replace = (got: IncidentMessage) => setMsgs((l) => l?.map((m) => (m.metadata.id === got.metadata.id ? got : m)));

  useEffect(() => {
    const ctl = new AbortController();
    apiList<IncidentMessage>(`${path}/messages`, ctl.signal).then(setMsgs, (err) => isShown(err) && setFailure(err));
    return () => ctl.abort();
  }, [path]);

  // Follow the answer under way: the stream starts with the text so far,
  // so the shown text is reset each time it's opened.
  const mid = underway?.metadata.id;
  useEffect(() => {
    if (!mid) return;
    const ctl = new AbortController();
    const url = `${path}/messages/${enc(mid)}`;
    void (async () => {
      let finished = false;
      for (let opened = 0; !finished && opened < 4; opened++) {
        setMsgs((l) => l?.map((m) => (m.metadata.id === mid ? { ...m, spec: { ...m.spec, text: "" } } : m)));
        const end = await apiStream<ChatStreamLine>(
          `${url}/stream`,
          (line) => {
            if (line.done) finished = true;
            setMsgs((l) => l?.map((m) => (m.metadata.id === mid ? streamed(m, line) : m)));
          },
          ctl.signal,
          "The answer's stream was cut off.",
        );
        if (end !== "maxDuration") break;
      }
      if (!finished) replace(await apiFetch<IncidentMessage>("GET", url, undefined, ctl.signal));
    })().catch((err) => isShown(err) && setFailure(err));
    return () => ctl.abort();
  }, [path, mid]);

  const atStored = (c.spec.access ?? "stored") === "stored";
  return (
    <div className="panel">
      <h3 className="subsection-title">{c.spec.title}</h3>
      <p>
        Reads: {accessWord(c)}{" "}
        {atStored && !raising && (
          <Guarded allowed={access.can(investigationActions.access)} label="Allow cluster reads" reason="Only a person whose roles include raising an investigation's access can allow this.">
            <button type="button" className="button" onClick={() => setRaising(true)}>
              Allow cluster reads
            </button>
          </Guarded>
        )}
      </p>
      {raising && (
        <ActionConfirm<IncidentConversation>
          label="Allow cluster reads"
          request={{ method: "POST", path: `${path}/access`, body: { level: "cluster" } }}
          confirm="Allow cluster reads"
          busyLabel="Allowing…"
          onDone={() => (setRaising(false), onChanged())}
          onCancel={() => setRaising(false)}
        >
          <p>Its answers may then also read Deployments' live state, events and logs from the cluster, from the next read on. It's recorded as allowed by you.</p>
        </ActionConfirm>
      )}
      {failure && <Failure error={failure} what="The conversation couldn't be read." />}
      {!msgs && !failure && <LoadingState what="the conversation" />}
      {msgs && msgs.length > 0 && (
        <ol className="rows" aria-label="Messages">
          {msgs.map((m) =>
            m.spec.role === "user" ? (
              <li key={m.metadata.id}>
                <p className="text-block">
                  <strong>You asked:</strong> {m.spec.text}
                </p>
              </li>
            ) : (
              <li key={m.metadata.id}>
                <Answer path={path} m={m} access={access} target={target} onChanged={replace} />
              </li>
            ),
          )}
        </ol>
      )}
      {msgs && <AskForm path={path} busy={!!underway} access={access} onAsked={(a) => setMsgs((l) => [...(l ?? []), a.question, a.answer])} />}
    </div>
  );
}

function AskForm({ path, busy, access, onAsked }: { path: string; busy: boolean; access: Access; onAsked: (a: AskResponse) => void }) {
  const [text, setText] = useState("");
  const w = useWrite();
  const body = { text: text.trim() };
  function submit(e: FormEvent) {
    e.preventDefault();
    if (!body.text) return;
    void w.run<AskResponse>("POST", `${path}/messages`, body, (a) => (setText(""), onAsked(a)));
  }
  return (
    <form className="form" onSubmit={submit} noValidate aria-label="Ask a question">
      <TextAreaField id={`ask-${path}`} label="Your question" prose value={text} maxLength={MAX_QUESTION} onChange={(e) => setText(e.target.value)} {...(busy ? { hint: "You can ask again once this answer finishes, or cancel it." } : {})} />
      {w.failure && <Failure error={w.failure} what="The question wasn't asked." />}
      <div className="form-actions">
        <Guarded allowed={access.can(investigationActions.write)} label="Ask" reason="Your roles here don't allow asking about investigations.">
          <button type="submit" className="button button--primary" disabled={w.busy || busy || !body.text}>
            {w.busy ? "Asking…" : "Ask"}
          </button>
        </Guarded>
      </div>
      <ApiEquivalent request={{ method: "POST", path: `${path}/messages`, body }} />
    </form>
  );
}

function Answer({ path, m, access, target, onChanged }: { path: string; m: IncidentMessage; access: Access; target: Target; onChanged: (m: IncidentMessage) => void }) {
  const url = `${path}/messages/${enc(m.metadata.id)}`;
  const cancel = useWrite();
  const log = `chat-${m.metadata.id}`;
  const problem = answerProblem(m);
  const noRunner = m.status.state === "failed" && m.status.reason === "noRunner";
  const actions = m.status.state === "done" ? (m.spec.actions ?? []) : [];
  return (
    <div className="rows">
      {/* The stream carries text only, so a runner's claim isn't seen here: until text comes, it's waiting either way. */}
      {isUnderway(m) && !m.spec.text && <StatusText kind="progress">Waiting for the answer to start</StatusText>}
      {isUnderway(m) && !!m.spec.text && <StatusText kind="progress">Answering</StatusText>}
      {m.spec.text && <p className="text-block">{m.spec.text}</p>}
      {isUnderway(m) && (
        <div className="form-actions">
          <Guarded allowed={access.can(investigationActions.write)} label="Cancel" reason="Your roles here don't allow asking about investigations.">
            <button type="button" className="button" disabled={cancel.busy} onClick={() => void cancel.run<IncidentMessage>("POST", `${url}/cancel`, undefined, onChanged)}>
              {cancel.busy ? "Cancelling…" : "Cancel"}
            </button>
          </Guarded>
        </div>
      )}
      {cancel.failure && <Failure error={cancel.failure} what="It wasn't cancelled." />}
      {noRunner && (
        <Notice>
          No runner is available to answer. Connect a model on the <Link to="/settings/ai">AI settings page</Link>, or run <span className="mono">serendip investigate --watch</span> on your machine, then ask again.
        </Notice>
      )}
      {problem && <Notice>{problem}</Notice>}
      {m.status.state === "done" && m.status.message && <p className="field-hint">What the server dropped: {m.status.message}</p>}
      {(m.spec.citations ?? []).length > 0 && (
        <p>
          Sources:{" "}
          {(m.spec.citations ?? []).map((n, k) => (
            <span key={n}>
              {k > 0 && ", "}
              <ReadLink n={n} log={log} />
            </span>
          ))}
        </p>
      )}
      {actions.length > 0 && (
        <ul className="rows" aria-label="Actions it prepared">
          {actions.map((a, k) => (
            <li key={k}>
              <ChatAction url={`${url}/actions/${k + 1}/apply`} a={a} request={m.requests?.[k]} />
            </li>
          ))}
        </ul>
      )}
      {m.status.runner && m.status.state === "done" && <p className="field-hint">Answered by {runnerWord[m.status.runner] ?? m.status.runner}.</p>}
      <ReadLog path={m.status.path ?? []} target={target} log={log} />
    </div>
  );
}

function ChatAction({ url, a, request }: { url: string; a: PreparedAction; request: PreparedRequest | undefined }) {
  const [applying, setApplying] = useState(false);
  const [applied, setApplied] = useState<ApplyResult>();
  const state = applyState({ action: a, ...(request ? { request } : {}) });
  return (
    <div className="rows">
      <p>
        <span className="mono">{a.operation}</span>
      </p>
      {state.kind === "refused" && <Notice>{state.why}</Notice>}
      {state.kind === "ready" && request && (
        <ApiEquivalent open summary="What Apply sends" request={{ method: request.method as ApiRequest["method"], path: request.path!, ...(request.body !== undefined ? { body: request.body } : {}) }} />
      )}
      {applied && (
        <Notice>
          Applied: {applied.method} <span className="mono">{applied.path}</span> answered {applied.status}.
        </Notice>
      )}
      {state.kind === "ready" && !applied && !applying && (
        <div className="form-actions">
          <button type="button" className="button button--primary" onClick={() => setApplying(true)}>
            Apply
          </button>
        </div>
      )}
      {applying && (
        <ActionConfirm<ApplyResult>
          label={`Apply ${a.operation}`}
          request={{ method: "POST", path: url }}
          confirm="Apply"
          busyLabel="Applying…"
          onDone={(got) => (setApplying(false), setApplied(got))}
          onCancel={() => setApplying(false)}
        >
          <p>This sends the request above as you, through the ordinary route, so your roles decide it. The audit log records this conversation as its cause.</p>
        </ActionConfirm>
      )}
    </div>
  );
}
