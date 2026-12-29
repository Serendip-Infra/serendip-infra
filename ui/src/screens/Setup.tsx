import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { apiFetch, ApiError, isShown, setupFetch, signOut, type NetworkError } from "../api/client";
import {
  clearSetupCode,
  saveSetupCode,
  savedSetupCode,
  type SetupCapabilityOption,
  type SetupConfirmed,
  type SetupDraft,
  type SetupFit,
  type SetupOptions,
  type SetupPackageOption,
  type SetupProgressItem,
  type SetupRestoreLook,
  type SetupRestoreProgress,
  type SetupReview,
  type SetupSession,
  type SetupState,
  type SetupStateView,
} from "../api/setup";
import type { HTTPSCheckReport, HTTPSSpecRecord, SetupHTTPS } from "../api/https";
import { ApiEquivalent, type ApiRequest } from "../components/ApiEquivalent";
import { Choice } from "../components/Choice";
import { KeyValueList } from "../components/Data";
import { TextAreaField, TextField } from "../components/Field";
import { FormFailure } from "../components/RequestError";
import { SetupFrame } from "../components/SetupFrame";
import { Expand } from "../components/Small";
import { LoadingState, Notice } from "../components/States";
import { StatusText } from "../components/Status";
import {
  failureSubject,
  freshPages,
  initialDraft,
  memoryText,
  normalizeCode,
  pageOfField,
  passwordError,
  progressKind,
  progressWord,
  restoreStepKind,
  restoreStepWords,
  usernameError,
  wizardState,
  type FreshPage,
} from "../lib/setup";
import { packageLine, packageNames, sentence, serviceName } from "../lib/packages";
import { addressOf, draftErrors, draftFrom, setupBodyOf, shownBody, specSummary, type HTTPSDraft } from "../lib/https";
import { CATrust, CheckReport, HTTPSChoiceForm, useCheck } from "./HTTPSForm";
import { scrollable } from "../lib/scrollable";

// The setup wizard (spec 033 Parts B and C, plan decision 12). It runs before
// anyone can sign in, so it has no rail and no session: every call but
// GET /v1/setup carries the setup code serendipd printed. Each page shows the
// request it sends, never the code, a password or the recovery kit.

type Failure = ApiError | NetworkError;

const signInTo = (returnTo: string) => `/auth/login?return=${encodeURIComponent(returnTo)}`;
const hidden = "(hidden)";

/** SetupWizard is /setup while the install isn't set up, installing or restoring. */
export function SetupWizard({ initial }: { initial: SetupStateView }) {
  const [state, setState] = useState<SetupState>(initial.state);
  const [code, setCode] = useState(savedSetupCode);
  const [checked, setChecked] = useState(false);
  const [refused, setRefused] = useState<string>();
  // The HTTPS choice confirm answered (spec 034), for the installed page's
  // address and CA. Memory only: a reload leaves the page without them.
  const [chosen, setChosen] = useState<HTTPSSpecRecord>();

  const forget = useCallback((reason?: string) => {
    clearSetupCode();
    setCode("");
    setChecked(false);
    setRefused(reason);
  }, []);

  /** A setup call answered 401: the code stopped working (setup moved on) or never did. */
  const onRefused = useCallback(() => forget("The setup code was refused. If setup has moved on, reload the page."), [forget]);
  const onCodeGone = useCallback(() => forget(), [forget]);
  const onInstalling = useCallback((https?: HTTPSSpecRecord) => {
    if (https) setChosen(https);
    setState("installing");
  }, []);

  // A code kept from before a reload is checked once before it's used.
  useEffect(() => {
    if (!code || checked) return;
    const ctrl = new AbortController();
    checkCode(code, ctrl.signal)
      .then((s) => {
        setState(s.state);
        setChecked(true);
      })
      .catch((err: unknown) => {
        if (ctrl.signal.aborted) return;
        forget(err instanceof ApiError && err.status === 401 ? "The setup code kept from before no longer works. Enter it again." : undefined);
      });
    return () => ctrl.abort();
  }, [code, checked, forget]);

  if (state === "installing" || state === "installed" || state === "done") {
    return <InstallProgress code={checked ? code : ""} onCodeGone={onCodeGone} chosen={chosen} />;
  }
  if (!code) {
    return (
      <CodePage
        state={state}
        refused={refused}
        onCode={(c, s) => {
          saveSetupCode(c);
          setCode(c);
          setChecked(true);
          setRefused(undefined);
          setState(s.state);
        }}
      />
    );
  }
  if (!checked) return <SetupFrame title="Checking the setup code"><LoadingState what="the setup" /></SetupFrame>;
  if (state === "restoring") return <RestoreFlow code={code} resumed onRefused={onRefused} onBack={undefined} />;
  return <FreshFlow code={code} onRefused={onRefused} onInstalling={onInstalling} />;
}

/** GET /v1/setup/session: the code works. Sent once: a retry would count as another wrong code against the lockout. */
function checkCode(code: string, signal?: AbortSignal): Promise<SetupSession> {
  return setupFetch<SetupSession>("GET", "/v1/setup/session", code, undefined, signal);
}

function CodePage({ state, refused, onCode }: { state: SetupState; refused: string | undefined; onCode: (code: string, s: SetupSession) => void }) {
  const [typed, setTyped] = useState("");
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<Failure>();
  const c = normalizeCode(typed);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!c) return;
    setBusy(true);
    setFailure(undefined);
    try {
      // A session cookie left by an earlier install here makes the server
      // refuse any code (a cookie and a Setup credential together), and the
      // console can't see an HttpOnly cookie: end it first, once.
      await signOut().catch(() => "/");
      onCode(c, await checkCode(c));
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }

  const wrong = failure instanceof ApiError && failure.status === 401;
  const locked = failure instanceof ApiError && failure.status === 429;
  return (
    <SetupFrame title={state === "restoring" ? "A restore is waiting" : "Set up Serendip"}>
      <p className="state-body">
        Enter the setup code to begin. <span className="mono">serendipd</span> printed it when it started. After <span className="mono">install.sh</span>, this shows it again:
      </p>
      <pre className="text-block mono" translate="no">
        sudo cat /var/lib/serendip/serendipd.db.setup-code
      </pre>
      {refused && <Notice>{refused}</Notice>}
      <form className="panel form" onSubmit={submit} noValidate aria-label="Enter the setup code">
        <TextField
          id="setup-code"
          label="Setup code"
          mono
          value={typed}
          onChange={(e) => setTyped(e.target.value)}
          hint="Started serendipd yourself? It's in serendipd.db.setup-code, beside the store."
          {...(wrong ? { error: "That code isn't this install's setup code." } : locked ? { error: `Too many wrong codes: setup is locked${failure.retryAfterSeconds ? ` for ${failure.retryAfterSeconds} seconds` : " for a while"}.` } : {})}
        />
        {failure && !wrong && !locked && <FormFailure error={failure} />}
        <div className="form-actions">
          <button className="button button--primary" type="submit" disabled={busy || !c}>
            {busy ? "Checking…" : "Continue"}
          </button>
        </div>
      </form>
      <ApiEquivalent request={{ method: "GET", path: "/v1/setup/session" }} />
    </SetupFrame>
  );
}

// ---- Start fresh (Part B) ----

const pageTitles: Record<FreshPage, string> = {
  machine: "The machine",
  path: "Start fresh or restore",
  capabilities: "Platform services",
  packages: "Optional packages",
  domain: "Domain and certificates",
  admin: "The first administrator",
  review: "Review",
};
/** The pages' names in the steps, short enough for one line. */
const stepOf: Record<FreshPage, string> = { machine: "Machine", path: "Start", capabilities: "Services", packages: "Packages", domain: "Domain", admin: "Administrator", review: "Review" };
const stepNames = freshPages.map((p) => stepOf[p]);

function FreshFlow({ code, onRefused, onInstalling }: { code: string; onRefused: () => void; onInstalling: (https?: HTTPSSpecRecord) => void }) {
  const [options, setOptions] = useState<SetupOptions>();
  const [loadFailure, setLoadFailure] = useState<Failure>();
  const [draft, setDraft] = useState<SetupDraft>();
  const [again, setAgain] = useState("");
  const [page, setPage] = useState<FreshPage>("machine");
  const [restore, setRestore] = useState(false);
  const [generated, setGenerated] = useState<string>();
  // The domain page's form (spec 034): its DNS credentials and an uploaded
  // key live only here until confirm sends them.
  const [https, setHTTPS] = useState<HTTPSDraft>();
  const [confirmedHTTPS, setConfirmedHTTPS] = useState<HTTPSSpecRecord>();

  useEffect(() => {
    const ctrl = new AbortController();
    setupFetch<SetupOptions>("GET", "/v1/setup/options", code, undefined, ctrl.signal)
      .then((o) => {
        setOptions(o);
        setDraft((d) => d ?? initialDraft(o));
        setHTTPS((h) => h ?? draftFrom(o.https?.recommended, o.https));
      })
      .catch((err: unknown) => {
        if (ctrl.signal.aborted) return;
        if (err instanceof ApiError && err.status === 401) onRefused();
        else if (isShown(err)) setLoadFailure(err);
      });
    return () => ctrl.abort();
  }, [code, onRefused]);

  if (generated !== undefined) return <GeneratedPassword password={generated} username={draft?.admin.username || "admin"} onSaved={() => onInstalling(confirmedHTTPS)} />;
  if (restore) return <RestoreFlow code={code} resumed={false} onRefused={onRefused} onBack={() => setRestore(false)} />;
  if (loadFailure) {
    return (
      <SetupFrame title="Set up Serendip">
        <FormFailure error={loadFailure} />
      </SetupFrame>
    );
  }
  if (!options || !draft || !https) return <SetupFrame title="Set up Serendip"><LoadingState what="what Serendip found" /></SetupFrame>;
  // The draft review and confirm take: the HTTPS choice left out keeps localhost.
  const httpsChoice = setupBodyOf(https, options.https);
  const full: SetupDraft = httpsChoice ? { ...draft, https: httpsChoice } : draft;

  const i = freshPages.indexOf(page);
  const next = () => setPage(freshPages[i + 1] ?? page);
  const back = i > 0 ? () => setPage(freshPages[i - 1] ?? page) : undefined;
  const frame = (body: React.ReactNode) => (
    <SetupFrame title={pageTitles[page]} steps={stepNames} current={stepOf[page]} onStep={(n) => setPage(freshPages[n] ?? page)}>
      {body}
    </SetupFrame>
  );

  switch (page) {
    case "machine":
      return frame(<MachinePage o={options} onNext={next} />);
    case "path":
      return frame(<PathPage onFresh={next} onRestore={() => setRestore(true)} onBack={back} />);
    case "capabilities":
      return frame(<CapabilitiesPage caps={options.capabilities} draft={draft} setDraft={setDraft} onNext={next} onBack={back} />);
    case "packages":
      return frame(<PackagesPage o={options} code={code} draft={draft} setDraft={setDraft} onNext={next} onBack={back} />);
    case "domain":
      return frame(<DomainPage o={options} code={code} draft={https} setDraft={setHTTPS} choice={httpsChoice} onRefused={onRefused} onNext={next} onBack={back} />);
    case "admin":
      return frame(<AdminPage draft={draft} setDraft={setDraft} again={again} setAgain={setAgain} onNext={next} onBack={back} />);
    case "review":
      return frame(
        <ReviewPage
          code={code}
          o={options}
          draft={full}
          goTo={setPage}
          onRefused={onRefused}
          onConfirmed={(c) => {
            // The draft held the password, and the HTTPS form the DNS
            // credentials and a key: drop them now they're sent.
            setDraft({ ...draft, admin: { username: draft.admin.username } });
            setAgain("");
            setHTTPS({ ...https, credentials: {}, key: "" });
            setConfirmedHTTPS(c.choices.https);
            if (c.password) setGenerated(c.password);
            else onInstalling(c.choices.https);
          }}
        />,
      );
  }
}

function Nav({ onNext, onBack, nextLabel = "Next", disabled = false }: { onNext?: (() => void) | undefined; onBack?: (() => void) | undefined; nextLabel?: string; disabled?: boolean }) {
  return (
    <div className="form-actions">
      {onBack && (
        <button type="button" className="button" onClick={onBack}>
          Back
        </button>
      )}
      {onNext && (
        <button type="button" className="button button--primary" onClick={onNext} disabled={disabled}>
          {nextLabel}
        </button>
      )}
    </div>
  );
}

function FitLine({ fit }: { fit: SetupFit }) {
  if (fit.allocatableMiB <= 0) return <p>The machines' memory can't be read, so whether it fits isn't known.</p>;
  return (
    <>
      <p>
        {fit.fits ? <StatusText kind="ok">{`It fits, with ${memoryText(fit.appsMiB)} left for apps`}</StatusText> : <StatusText kind="error">{`Not enough memory: ${memoryText(fit.shortMiB ?? 0)} short`}</StatusText>}
      </p>
      <Expand title="How that's worked out" open={!fit.fits}>
        <KeyValueList
          items={[
            ["Memory to use", memoryText(fit.allocatableMiB)],
            ["Serendip", `${memoryText(fit.platformMiB)} idle`],
            ["Optional packages", fit.packagesMiB > 0 ? `${memoryText(fit.packagesMiB)} idle` : "None chosen"],
            ["Left for apps", `${memoryText(fit.appsMiB)} (at least ${memoryText(fit.headroomMiB)} is kept)`],
          ]}
        />
        <p className="field-hint">An estimate, measured idle on reference hardware. Busy apps can still run the machine out of memory.</p>
      </Expand>
    </>
  );
}

function MachinePage({ o, onNext }: { o: SetupOptions; onNext: () => void }) {
  const m = o.machine;
  const nodes = m.nodes ?? [];
  return (
    <>
      <p className="state-body">What Serendip found here.</p>
      {m.nodesError && (
        <Notice tone="danger">
          <p>The machines couldn't be read: {m.nodesError}</p>
        </Notice>
      )}
      {nodes.length > 0 && (
        <div className="table-wrap" ref={scrollable}>
          <table className="table" aria-label="Machines">
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">State</th>
                <th scope="col">Hardware</th>
              </tr>
            </thead>
            <tbody>
              {nodes.map((n) => (
                <tr key={n.name}>
                  <td className="mono">
                    {n.name}
                    {n.controlPlane ? " (control plane)" : ""}
                  </td>
                  <td>{n.ready ? <StatusText kind="ok">Ready</StatusText> : <StatusText kind="warn">Not ready</StatusText>}</td>
                  <td>
                    {[n.cpuMillicores > 0 && `${n.cpuMillicores / 1000} cores`, n.memoryMiB > 0 && `${memoryText(n.memoryMiB)} memory`, n.diskGiB > 0 && `${n.diskGiB} GiB disk`].filter(Boolean).join(", ") || "Unknown"}
                    <span className="cell-detail">{[n.os, n.arch, n.kubernetesVersion].filter(Boolean).join(", ")}</span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {m.profile && (
        <section className="section" aria-labelledby="setup-profile">
          <h2 id="setup-profile" className="section-title">
            Best fit: <span className="mono">{m.profile.name}</span>
          </h2>
          <p>{sentence(m.profile.summary)}</p>
          {(m.notes ?? []).map((n) => (
            <Notice key={n}>
              <p>{n}</p>
            </Notice>
          ))}
          {m.profile.lacks.length > 0 && (
            <>
              <p>What it doesn't give you:</p>
              <ul>
                {m.profile.lacks.map((l) => (
                  <li key={l}>{l}</li>
                ))}
              </ul>
            </>
          )}
        </section>
      )}
      <section className="section" aria-labelledby="setup-fit">
        <h2 id="setup-fit" className="section-title">
          Memory
        </h2>
        <FitLine fit={o.fit} />
      </section>
      <Nav onNext={onNext} />
      <ApiEquivalent request={{ method: "GET", path: "/v1/setup/options" }} />
    </>
  );
}

function PathPage({ onFresh, onRestore, onBack }: { onFresh: () => void; onRestore: () => void; onBack: (() => void) | undefined }) {
  const [choice, setChoice] = useState<"fresh" | "restore">("fresh");
  return (
    <>
      <fieldset className="rows">
        <legend className="visually-hidden">How this install starts</legend>
        <Choice name="setup-path" checked={choice === "fresh"} onChange={() => setChoice("fresh")} title="Start fresh">
          Choose the services and the first administrator.
        </Choice>
        <Choice name="setup-path" checked={choice === "restore"} onChange={() => setChoice("restore")} title="Restore from a backup">
          Bring back an earlier Serendip. You need its recovery kit.
        </Choice>
      </fieldset>
      <Nav onNext={choice === "fresh" ? onFresh : onRestore} onBack={onBack} />
    </>
  );
}

function availabilityWords(p: { availability: string; reason?: string | undefined }): string {
  if (p.availability === "built") return "";
  if (p.availability === "planned") return "Not available in this version.";
  return sentence(p.reason ?? `not available: ${p.availability}`);
}

/**
 * CapabilitiesPage: a service with one possible provider is a line, since
 * there's nothing to decide; one with several is a choice. What this version
 * can't run stays listed, folded away.
 */
function CapabilitiesPage({
  caps,
  draft,
  setDraft,
  onNext,
  onBack,
}: {
  caps: SetupCapabilityOption[];
  draft: SetupDraft;
  setDraft: (d: SetupDraft) => void;
  onNext: () => void;
  onBack: (() => void) | undefined;
}) {
  const found = caps.filter((c) => c.chosenAt === "bootstrap");
  const chosen = caps.filter((c) => c.chosenAt !== "bootstrap");
  const can = (c: SetupCapabilityOption) => c.providers.filter((p) => p.choosable);
  const choices = chosen.filter((c) => can(c).length > 1);
  const settled = chosen.filter((c) => can(c).length <= 1);
  const others = chosen.flatMap((c) => c.providers.filter((p) => !p.choosable).map((p) => ({ c, p })));
  const name = (c: SetupCapabilityOption) => c.title ?? c.name;
  const changes = [...new Set(found.map((c) => c.change).filter(Boolean))];
  const unknown = found.filter((c) => !c.found);
  return (
    <>
      <p className="state-body">{choices.length > 0 ? "What the platform runs on. The recommended ones suit this machine." : "What the platform runs on. This version has one choice for each, so there's nothing to decide."}</p>
      {choices.map((c) => (
        <fieldset className="section rows" key={c.name}>
          <legend className="section-title">{name(c)}</legend>
          {can(c).map((p) => (
            <Choice
              key={p.name}
              name={`setup-cap-${c.name}`}
              checked={draft.providers[c.name] === p.name}
              onChange={() => setDraft({ ...draft, providers: { ...draft.providers, [c.name]: p.name } })}
              title={`${p.name}${p.recommended ? " (recommended)" : ""}`}
            >
              {p.summary && <span>{sentence(p.summary)} </span>}
              {p.recommended && c.recommendation && <span>{sentence(c.recommendation)}</span>}
            </Choice>
          ))}
        </fieldset>
      ))}
      {settled.length > 0 && (
        <KeyValueList
          items={settled.map((c): [string, React.ReactNode] => {
            const p = can(c)[0];
            return [
              name(c),
              p ? (
                <span key={c.name}>
                  <span className="mono">{p.name}</span>
                  {(p.summary || c.recommendation) && <span className="cell-detail">{sentence(p.summary ?? c.recommendation ?? "")}</span>}
                </span>
              ) : (
                "Nothing available in this version"
              ),
            ];
          })}
        />
      )}
      {found.length > 0 && (
        <section className="section" aria-labelledby="setup-found">
          <h2 id="setup-found" className="section-title">
            Already on this machine
          </h2>
          <KeyValueList
            items={found.map((c): [string, React.ReactNode] => {
              const summary = c.providers.find((p) => p.name === c.found)?.summary;
              return [
                name(c),
                c.found ? (
                  <span key={c.name}>
                    <span className="mono">{c.found}</span>
                    {summary && <span className="cell-detail">{sentence(summary)}</span>}
                  </span>
                ) : (
                  <StatusText key={c.name} kind="unknown">
                    Not recognised
                  </StatusText>
                ),
              ];
            })}
          />
          {unknown.map((c) => (
            <p key={c.name} className="field-hint">
              Serendip couldn't tell which {name(c)} this is{c.foundError && c.foundError !== "it couldn't be told" ? `: ${c.foundError}` : ""}. Setup goes on without naming it.
            </p>
          ))}
          {changes.map((t) => (
            <p key={t} className="field-hint">
              {sentence(t!)}
            </p>
          ))}
        </section>
      )}
      {others.length > 0 && (
        <Expand title={`Other choices, not available here (${others.length})`}>
          <KeyValueList
            items={others.map(({ c, p }): [string, React.ReactNode] => [
              p.name,
              <span key={p.name}>
                {name(c)}
                <span className="cell-detail">
                  {p.summary && `${sentence(p.summary)} `}
                  <span>{availabilityWords(p)}</span>
                </span>
              </span>,
            ])}
          />
        </Expand>
      )}
      <Nav onNext={onNext} onBack={onBack} />
    </>
  );
}

const capitalFirst = (s: string) => (s ? s[0]!.toUpperCase() + s.slice(1) : s);

function idleMiB(p: SetupPackageOption): number | undefined {
  const r = p.requirements as { idleMemoryMiB?: unknown } | null;
  return r && typeof r.idleMemoryMiB === "number" ? r.idleMemoryMiB : undefined;
}

/** POST /v1/setup/review's fit for the packages as ticked: it writes nothing. */
function useReview(code: string, draft: SetupDraft, delayMs: number) {
  const [review, setReview] = useState<SetupReview>();
  const [failure, setFailure] = useState<Failure>();
  const body = JSON.stringify(draft);
  useEffect(() => {
    const ctrl = new AbortController();
    const t = setTimeout(() => {
      setupFetch<SetupReview>("POST", "/v1/setup/review", code, JSON.parse(body) as SetupDraft, ctrl.signal)
        .then((r) => {
          setReview(r);
          setFailure(undefined);
        })
        .catch((err: unknown) => {
          if (!ctrl.signal.aborted && isShown(err)) setFailure(err);
        });
    }, delayMs);
    return () => {
      clearTimeout(t);
      ctrl.abort();
    };
  }, [code, body, delayMs]);
  return { review, failure };
}

/** A draft as the "Same request" box shows it: the password, DNS credentials and a key hidden. */
function shownDraft(d: SetupDraft): SetupDraft {
  return { ...d, admin: { ...d.admin, ...(d.admin.password ? { password: hidden } : {}) }, ...(d.https ? { https: shownBody(d.https, hidden) } : {}) };
}

function PackagesPage({
  o,
  code,
  draft,
  setDraft,
  onNext,
  onBack,
}: {
  o: SetupOptions;
  code: string;
  draft: SetupDraft;
  setDraft: (d: SetupDraft) => void;
  onNext: () => void;
  onBack: (() => void) | undefined;
}) {
  // Only the packages matter here; the admin isn't chosen yet.
  const { review } = useReview(code, { providers: draft.providers, packages: draft.packages, admin: { username: "", generate: true } }, 300);
  const offered = o.packages.filter((p) => p.fit.tickable || draft.packages.includes(p.name));
  const notHere = o.packages.filter((p) => !offered.includes(p));
  const toggle = (name: string, on: boolean) => setDraft({ ...draft, packages: on ? [...draft.packages, name] : draft.packages.filter((p) => p !== name) });
  return (
    <>
      <p className="state-body">Extra features. Each uses memory all the time, and can be added later under Packages.</p>
      {o.packages.length === 0 && <p>There are no optional packages in this version.</p>}
      <fieldset className="rows">
        <legend className="visually-hidden">Packages</legend>
        {offered.map((p) => {
          const mib = idleMiB(p);
          return (
            <Choice
              key={p.name}
              type="checkbox"
              checked={draft.packages.includes(p.name)}
              onChange={(on) => toggle(p.name, on)}
              title={`${packageNames[p.capability] ?? p.name}${p.recommended ? " (recommended)" : ""}`}
            >
              {packageLine(p.capability, p.description)}
              {mib !== undefined && ` Uses ${memoryText(mib)} idle.`}
            </Choice>
          );
        })}
      </fieldset>
      {notHere.length > 0 && (
        <Expand title={`Not for this machine (${notHere.length})`}>
          <KeyValueList
            items={notHere.map((p): [string, React.ReactNode] => [
              packageNames[p.capability] ?? p.name,
              <span key={p.name}>
                {packageLine(p.capability, p.description)}
                {p.fit.reason && <span className="cell-detail">Can't be chosen: {p.fit.reason.replace(/^package \S+ isn't offered here: /, "")}.</span>}
              </span>,
            ])}
          />
        </Expand>
      )}
      <section className="section" aria-labelledby="setup-pkg-fit">
        <h2 id="setup-pkg-fit" className="section-title">
          Memory
        </h2>
        {review ? <FitLine fit={review.fit} /> : <FitLine fit={o.fit} />}
      </section>
      <Nav onNext={onNext} onBack={onBack} disabled={review !== undefined && !review.fit.fits && draft.packages.length > 0} />
      <ApiEquivalent request={{ method: "POST", path: "/v1/setup/review", body: { providers: draft.providers, packages: draft.packages, admin: { username: "", generate: true } } }} />
    </>
  );
}

/**
 * DomainPage is spec 034's "Domain and certificates": the recommended
 * choice starts selected, Check asks serendipd (with the setup code) and
 * changes nothing, and the choice is checked again by review.
 */
function DomainPage({
  o,
  code,
  draft,
  setDraft,
  choice,
  onRefused,
  onNext,
  onBack,
}: {
  o: SetupOptions;
  code: string;
  draft: HTTPSDraft;
  setDraft: (d: HTTPSDraft) => void;
  choice: SetupHTTPS | undefined;
  onRefused: () => void;
  onNext: () => void;
  onBack: (() => void) | undefined;
}) {
  const [tried, setTried] = useState(false);
  const h = o.https;
  const errors = draftErrors(draft, h, { upload: true });
  const checking = useCheck((signal) => setupFetch<HTTPSCheckReport>("POST", "/v1/setup/https/check", code, choice, signal, 60_000), JSON.stringify(choice ?? null));
  useEffect(() => {
    if (checking.failure instanceof ApiError && checking.failure.status === 401) onRefused();
  }, [checking.failure, onRefused]);
  if (!h) {
    return (
      <>
        <p className="state-body">HTTPS can't be chosen here: this install starts on plain HTTP, on this machine.</p>
        <Nav onNext={onNext} onBack={onBack} />
      </>
    );
  }
  return (
    <>
      <p className="state-body">How people reach Serendip and its apps. You can change it later in Settings.</p>
      <HTTPSChoiceForm idPrefix="setup-https" o={h} draft={draft} setDraft={setDraft} mode="setup" recommendedWithDomain={h.recommendedWithDomain} errors={tried ? errors : {}} />
      {choice && (
        <section className="section rows" aria-labelledby="setup-https-check">
          <h2 id="setup-https-check" className="section-title">
            Check
          </h2>
          <p className="field-hint">Tries the names and the DNS credentials, and shows the DNS records to make. It changes nothing.</p>
          <div className="form-actions">
            <button type="button" className="button" onClick={checking.check} disabled={checking.busy || Object.keys(errors).length > 0}>
              {checking.busy ? "Checking…" : "Check"}
            </button>
          </div>
          {checking.failure && !(checking.failure instanceof ApiError && checking.failure.status === 401) && <FormFailure error={checking.failure} />}
          {checking.report && <CheckReport report={checking.report} />}
        </section>
      )}
      {tried && Object.keys(errors).length > 0 && <Notice tone="danger">Some fields need attention.</Notice>}
      <Nav
        onNext={() => {
          setTried(true);
          if (Object.keys(errors).length === 0) onNext();
        }}
        onBack={onBack}
      />
      {choice && <ApiEquivalent request={{ method: "POST", path: "/v1/setup/https/check", body: shownBody(choice, hidden) }} />}
    </>
  );
}

function AdminPage({
  draft,
  setDraft,
  again,
  setAgain,
  onNext,
  onBack,
}: {
  draft: SetupDraft;
  setDraft: (d: SetupDraft) => void;
  again: string;
  setAgain: (s: string) => void;
  onNext: () => void;
  onBack: (() => void) | undefined;
}) {
  const [touched, setTouched] = useState(false);
  const a = draft.admin;
  const set = (p: Partial<SetupDraft["admin"]>) => setDraft({ ...draft, admin: { ...a, ...p } });
  const uErr = usernameError(a.username);
  const pErr = a.generate ? undefined : passwordError(a.password ?? "", again);
  return (
    <>
      <p className="state-body">They own the whole platform, and add everyone else.</p>
      <div className="panel form">
        <TextField id="setup-admin-user" label="Username" mono value={a.username} onChange={(e) => set({ username: e.target.value })} hint="3 to 32 characters: lowercase letters, digits, dots, hyphens, underscores." {...(uErr ? { error: uErr } : {})} />
        <fieldset className="rows">
          <legend>Password</legend>
          <Choice name="setup-admin-pw" checked={!a.generate} onChange={() => set({ generate: false })} title="Choose a password" />
          <Choice
            name="setup-admin-pw"
            checked={a.generate === true}
            onChange={() => {
              setAgain("");
              setDraft({ ...draft, admin: { username: a.username, generate: true } });
            }}
            title="Let Serendip generate one"
          >
            It's shown once, when setup starts.
          </Choice>
        </fieldset>
        {!a.generate && (
          <>
            <TextField id="setup-admin-pw1" label="Password" type="password" autoComplete="new-password" value={a.password ?? ""} onChange={(e) => set({ password: e.target.value })} hint="At least 12 characters." />
            <TextField
              id="setup-admin-pw2"
              label="The password again"
              type="password"
              autoComplete="new-password"
              value={again}
              onChange={(e) => setAgain(e.target.value)}
              {...(touched && pErr ? { error: pErr } : {})}
            />
          </>
        )}
      </div>
      <Nav
        onNext={() => {
          setTouched(true);
          if (!uErr && !pErr) onNext();
        }}
        onBack={onBack}
      />
    </>
  );
}

function ReviewPage({
  code,
  o,
  draft,
  goTo,
  onRefused,
  onConfirmed,
}: {
  code: string;
  o: SetupOptions;
  draft: SetupDraft;
  goTo: (p: FreshPage) => void;
  onRefused: () => void;
  onConfirmed: (c: SetupConfirmed) => void;
}) {
  const { review, failure } = useReview(code, draft, 0);
  const [busy, setBusy] = useState(false);
  const [confirmFailure, setConfirmFailure] = useState<Failure>();
  useEffect(() => {
    if (failure instanceof ApiError && failure.status === 401) onRefused();
  }, [failure, onRefused]);

  async function confirm() {
    setBusy(true);
    setConfirmFailure(undefined);
    try {
      onConfirmed(await setupFetch<SetupConfirmed>("POST", "/v1/setup/confirm", code, draft, undefined, 60_000));
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) return onRefused();
      if (isShown(err)) setConfirmFailure(err);
      setBusy(false);
    }
  }

  const titles = Object.fromEntries(o.capabilities.map((c) => [c.name, c.title ?? c.name]));
  const title = (cap: string) => titles[cap] ?? cap;
  const request: ApiRequest = { method: "POST", path: "/v1/setup/confirm", body: shownDraft(draft) };
  if (failure && !(failure instanceof ApiError && failure.status === 401)) return <FormFailure error={failure} />;
  if (!review) return <LoadingState what="the review" />;
  const ch = review.choices;
  return (
    <>
      <p className="state-body">Nothing is installed until you confirm. Installing takes a few minutes.</p>
      <KeyValueList
        items={[
          ["Profile", ch.profile ? <span className="mono">{ch.profile}</span> : "unknown"],
          ...Object.entries(ch.providers ?? {})
            .sort(([a], [b]) => a.localeCompare(b))
            .map(([cap, p]): [string, React.ReactNode] => [title(cap), <span key={cap} className="mono">{p}</span>]),
          ["Optional packages", ch.packages?.length ? ch.packages.map((n) => packageNames[o.packages.find((x) => x.name === n)?.capability ?? ""] ?? serviceName(n)).join(", ") : "None"],
          ["Domain and certificates", specSummary(ch.https)],
          ["Administrator", <span key="u" className="mono">{ch.adminUsername || "admin"}</span>],
          ["Password", review.password === "generated" ? "Generated, shown once when setup starts" : "The one you chose"],
        ]}
      />
      <FitLine fit={review.fit} />
      {review.failures.length > 0 && (
        <Notice tone="danger">
          <p>Setup can't start yet:</p>
          <ul>
            {review.failures.map((f) => (
              <li key={`${f.field}-${f.reason}`}>
                {failureSubject(f.field, titles) ? `${failureSubject(f.field, titles)}: ` : ""}
                {f.reason}.{" "}
                {pageOfField(f.field) !== "review" && (
                  <button type="button" className="link-button" onClick={() => goTo(pageOfField(f.field))}>
                    Change {pageTitles[pageOfField(f.field)].toLowerCase()}
                  </button>
                )}
              </li>
            ))}
          </ul>
        </Notice>
      )}
      {confirmFailure && <FormFailure error={confirmFailure} />}
      <div className="form-actions">
        <button type="button" className="button" onClick={() => goTo("admin")} disabled={busy}>
          Back
        </button>
        <button type="button" className="button button--primary" onClick={confirm} disabled={busy || !review.ok}>
          {busy ? "Starting…" : "Set up Serendip"}
        </button>
      </div>
      <ApiEquivalent request={request} />
    </>
  );
}

/** The generated password, shown once from confirm's answer, held only here until the person says they saved it. */
function GeneratedPassword({ password, username, onSaved }: { password: string; username: string; onSaved: () => void }) {
  const [copied, setCopied] = useState<boolean>();
  return (
    <SetupFrame title="The administrator's password">
      <Notice>
        <p>Shown only now. Save it in your password manager before you go on.</p>
      </Notice>
      <KeyValueList items={[["Username", <span key="u" className="mono">{username}</span>]]} />
      <pre className="text-block mono" translate="no">
        {password}
      </pre>
      {copied === false && <p className="field-error">The browser didn't allow copying. Select the text and copy it.</p>}
      <div className="form-actions">
        <button
          type="button"
          className="button"
          onClick={() =>
            navigator.clipboard.writeText(password).then(
              () => setCopied(true),
              () => setCopied(false),
            )
          }
        >
          {copied ? "Copied" : "Copy password"}
        </button>
        <button type="button" className="button button--primary" onClick={onSaved}>
          I've saved it
        </button>
      </div>
    </SetupFrame>
  );
}

// ---- Progress, then sign-in ----

function InstallProgress({ code, onCodeGone, chosen }: { code: string; onCodeGone: () => void; chosen?: HTTPSSpecRecord | undefined }) {
  const [view, setView] = useState<SetupStateView>();
  const [failure, setFailure] = useState<Failure>();

  useEffect(() => {
    let stopped = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const ctrl = new AbortController();
    async function run() {
      try {
        let v: SetupStateView;
        const c = code;
        if (c) {
          try {
            v = await setupFetch<SetupStateView>("GET", "/v1/setup/progress", c, undefined, ctrl.signal);
          } catch (err) {
            // The code stops working once the install is up.
            if (!(err instanceof ApiError && err.status === 401)) throw err;
            onCodeGone();
            v = await apiFetch<SetupStateView>("GET", "/v1/setup", undefined, ctrl.signal);
          }
        } else {
          v = await apiFetch<SetupStateView>("GET", "/v1/setup", undefined, ctrl.signal);
        }
        if (stopped) return;
        setView(v);
        setFailure(undefined);
        if (!wizardState(v.state)) {
          clearSetupCode();
          return;
        }
      } catch (err) {
        if (stopped || ctrl.signal.aborted) return;
        if (isShown(err)) setFailure(err);
      }
      timer = setTimeout(run, 3_000);
    }
    void run();
    return () => {
      stopped = true;
      ctrl.abort();
      if (timer) clearTimeout(timer);
    };
  }, [code, onCodeGone]);

  if (view && !wizardState(view.state)) {
    return (
      <SetupFrame title="Serendip is installed">
        <p className="state-body">Sign in as the administrator you chose. Two settings are left: the currency, and Serendip's own backup.</p>
        <div>
          <a className="button button--primary" href={signInTo("/setup/finish")}>
            Sign in
          </a>
        </div>
        {chosen && addressOf(chosen) && (
          <section className="section rows" aria-labelledby="setup-https-done">
            <h2 id="setup-https-done" className="section-title">
              The platform's address
            </h2>
            <p>
              The console will be at <span className="mono">{addressOf(chosen)}</span> once its certificates are ready. This address keeps working on this machine.
            </p>
            {chosen.certificateSource === "internalCA" && chosen.domain && <CATrust domain={chosen.domain} idPrefix="setup-ca" />}
          </section>
        )}
      </SetupFrame>
    );
  }
  const items: SetupProgressItem[] = [...(view?.progress?.capabilities ?? []), ...(view?.progress?.packages ?? [])];
  const pkgs = new Set((view?.progress?.packages ?? []).map((p) => p.name));
  return (
    <SetupFrame title="Installing Serendip">
      <p className="state-body" role="status">
        {items.length > 0 ? `${items.filter((it) => it.ready).length} of ${items.length} services are ready.` : "Starting."} It usually takes a few minutes.{code ? "" : " Whoever has the setup code sees why one fails."}
      </p>
      {failure && <FormFailure error={failure} />}
      {!view ? (
        <LoadingState what="the progress" />
      ) : (
        <div className="table-wrap" ref={scrollable}>
          <table className="table" aria-label="Progress">
            <thead>
              <tr>
                <th scope="col">Service</th>
                <th scope="col">State</th>
                <th scope="col">Detail</th>
              </tr>
            </thead>
            <tbody>
              {items.map((it) => (
                <tr key={`${pkgs.has(it.name) ? "p" : "c"}-${it.name}`}>
                  <td>
                    {serviceName(it.name)}
                    {pkgs.has(it.name) ? " (package)" : ""}
                  </td>
                  <td>
                    <StatusText kind={progressKind(it)}>{progressWord(it)}</StatusText>
                  </td>
                  <td>{it.message ? sentence(it.message) : it.ready || !it.reason ? "" : it.reason === "Pending" ? "Waiting for its turn." : <span className="mono">{it.reason}</span>}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <ApiEquivalent request={{ method: "GET", path: code ? "/v1/setup/progress" : "/v1/setup" }} />
    </SetupFrame>
  );
}

// ---- Restore (Part C) ----

const restoreSteps = ["Recovery kit", "Backup", "Confirm", "Restore"];

function RestoreFlow({ code, resumed, onRefused, onBack }: { code: string; resumed: boolean; onRefused: () => void; onBack: (() => void) | undefined }) {
  // The kit lives only here, in memory, for the restore (one-time value).
  const [kit, setKit] = useState("");
  const [look, setLook] = useState<SetupRestoreLook>();
  const [backup, setBackup] = useState("");
  const [page, setPage] = useState<"status" | "kit" | "backup" | "confirm" | "steps">(resumed ? "status" : "kit");
  const [progress, setProgress] = useState<SetupRestoreProgress>();

  const refused = useCallback(
    (err: unknown) => {
      if (err instanceof ApiError && err.status === 401) {
        onRefused();
        return true;
      }
      return false;
    },
    [onRefused],
  );

  if (page === "status") {
    return (
      <RestoreStatus
        code={code}
        onRefused={refused}
        onRunning={(p) => {
          setProgress(p);
          setPage("steps");
        }}
        onNeedsKit={(p) => {
          setProgress(p);
          setPage("kit");
        }}
      />
    );
  }
  if (page === "steps") return <RestoreSteps code={code} first={progress} onRefused={refused} onAgain={() => setPage("kit")} />;
  const frame = (title: string, step: string, body: React.ReactNode) => (
    <SetupFrame title={title} steps={restoreSteps} current={step}>
      {body}
    </SetupFrame>
  );
  if (page === "kit") {
    return frame(
      "Restore from a platform backup",
      "Recovery kit",
      <KitPage
        code={code}
        kit={kit}
        setKit={setKit}
        interrupted={progress && (progress.status === "failed" || progress.status === "cutShort") ? progress : undefined}
        onRefused={refused}
        onLook={(l) => {
          setLook(l);
          setBackup(l.chosen?.id ?? "");
          setPage("backup");
        }}
        onBack={onBack}
      />,
    );
  }
  if (page === "backup" && look) {
    return frame(
      "Choose the backup",
      "Backup",
      <BackupPage
        code={code}
        kit={kit}
        look={look}
        backup={backup}
        onRefused={refused}
        onLook={(l, id) => {
          setLook(l);
          setBackup(id);
        }}
        onNext={() => setPage("confirm")}
        onBack={() => setPage("kit")}
      />,
    );
  }
  return frame(
    "Confirm the restore",
    "Confirm",
    <ConfirmRestore
      code={code}
      kit={kit}
      look={look}
      backup={backup}
      onRefused={refused}
      onStarted={(p) => {
        setProgress(p);
        setPage("steps");
      }}
      onBack={() => setPage("backup")}
    />,
  );
}

function RestoreStatus({ code, onRefused, onRunning, onNeedsKit }: { code: string; onRefused: (e: unknown) => boolean; onRunning: (p: SetupRestoreProgress) => void; onNeedsKit: (p: SetupRestoreProgress) => void }) {
  const [failure, setFailure] = useState<Failure>();
  const on = useRef({ onRefused, onRunning, onNeedsKit });
  on.current = { onRefused, onRunning, onNeedsKit };
  useEffect(() => {
    const ctrl = new AbortController();
    setupFetch<SetupRestoreProgress>("GET", "/v1/setup/restore", code, undefined, ctrl.signal)
      .then((p) => (p.status === "running" || p.status === "restored" ? on.current.onRunning(p) : on.current.onNeedsKit(p)))
      .catch((err: unknown) => {
        if (ctrl.signal.aborted || on.current.onRefused(err)) return;
        if (isShown(err)) setFailure(err);
      });
    return () => ctrl.abort();
  }, [code]);
  return <SetupFrame title="A restore is waiting">{failure ? <FormFailure error={failure} /> : <LoadingState what="the restore" />}</SetupFrame>;
}

function KitPage({
  code,
  kit,
  setKit,
  interrupted,
  onRefused,
  onLook,
  onBack,
}: {
  code: string;
  kit: string;
  setKit: (k: string) => void;
  interrupted: SetupRestoreProgress | undefined;
  onRefused: (e: unknown) => boolean;
  onLook: (l: SetupRestoreLook) => void;
  onBack: (() => void) | undefined;
}) {
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<Failure>();
  const [fileError, setFileError] = useState<string>();

  async function look(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setFailure(undefined);
    try {
      onLook(await setupFetch<SetupRestoreLook>("POST", "/v1/setup/restore/look", code, { kit }, undefined, 60_000));
    } catch (err) {
      if (onRefused(err)) return;
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }

  function readFile(f: File | undefined) {
    setFileError(undefined);
    if (!f) return;
    if (f.size > 64 * 1024) {
      setFileError("That file is too big to be a recovery kit.");
      return;
    }
    f.text().then(setKit, () => setFileError("The file couldn't be read."));
  }

  return (
    <>
      {interrupted && (
        <Notice>
          <p>
            {interrupted.status === "cutShort" ? "A restore was cut short" : "The restore stopped"}
            {interrupted.backup ? ` (backup ${interrupted.backup})` : ""}
            {interrupted.error ? `: ${interrupted.error}` : "."} Give the recovery kit to go on.
          </p>
        </Notice>
      )}
      <p className="state-body">The text Serendip showed once, when backups were set up. It's never stored.</p>
      <form className="panel form" onSubmit={look} noValidate aria-label="Give the recovery kit">
        <TextAreaField id="setup-kit" label="Recovery kit" rows={8} value={kit} onChange={(e) => setKit(e.target.value)} hint="All of it, exactly as you saved it." />
        <div className="field">
          <label htmlFor="setup-kit-file">Or the kit's file</label>
          <input id="setup-kit-file" type="file" accept=".txt,text/plain" onChange={(e) => readFile(e.target.files?.[0])} />
          {fileError && <span className="field-error">{fileError}</span>}
        </div>
        {failure && <FormFailure error={failure} />}
        <div className="form-actions">
          <button className="button button--primary" type="submit" disabled={busy || !kit.trim()}>
            {busy ? "Looking…" : "Find the backups"}
          </button>
          {onBack && (
            <button type="button" className="button" onClick={onBack} disabled={busy}>
              Back
            </button>
          )}
        </div>
      </form>
      <ApiEquivalent request={{ method: "POST", path: "/v1/setup/restore/look", body: { kit: hidden } }} />
    </>
  );
}

function BackupPage({
  code,
  kit,
  look,
  backup,
  onRefused,
  onLook,
  onNext,
  onBack,
}: {
  code: string;
  kit: string;
  look: SetupRestoreLook;
  backup: string;
  onRefused: (e: unknown) => boolean;
  onLook: (l: SetupRestoreLook, id: string) => void;
  onNext: () => void;
  onBack: () => void;
}) {
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<Failure>();

  async function choose(id: string) {
    setBusy(true);
    setFailure(undefined);
    try {
      onLook(await setupFetch<SetupRestoreLook>("POST", "/v1/setup/restore/look", code, { kit, backup: id }, undefined, 60_000), id);
    } catch (err) {
      if (onRefused(err)) return;
      if (isShown(err)) setFailure(err);
    }
    setBusy(false);
  }

  const c = look.chosen;
  return (
    <>
      <KeyValueList
        items={[
          ["Vault", look.vault],
          ["Made by the install", <span key="i" className="mono">{look.install}</span>],
        ]}
      />
      {look.unfinished && (
        <Notice>
          <p>
            A restore of backup <span className="mono">{look.unfinished.backup}</span>, started {new Date(look.unfinished.startedAt).toLocaleString()}, was cut short here. This goes on
            with it.
          </p>
        </Notice>
      )}
      {look.backups.length === 0 ? (
        <Notice tone="danger">
          <p>The kit's vault has no backups of Serendip.</p>
        </Notice>
      ) : (
        <fieldset className="rows">
          <legend className="section-title">Backups, newest first</legend>
          {look.backups.map((b) => (
            <Choice key={b.id} name="setup-backup" checked={b.id === backup} disabled={busy} onChange={() => void choose(b.id)} title={new Date(b.madeAt).toLocaleString()}>
              <span className="mono">{b.id}</span>
            </Choice>
          ))}
          {look.more ? <p className="field-hint">{look.more} older ones aren't listed.</p> : null}
        </fieldset>
      )}
      {c && (
        <section className="section" aria-labelledby="setup-chosen">
          <h2 id="setup-chosen" className="section-title">
            The backup chosen
          </h2>
          <KeyValueList
            items={[
              ["Made", new Date(c.madeAt).toLocaleString()],
              ["Parts", c.parts?.join(", ") || "unknown"],
              ...(c.versions
                ? ([
                    ["Store schema", String(c.versions.storeSchema)],
                    ["Secrets", c.versions.secrets ?? "unknown"],
                    ["Identity", c.versions.identity ?? "unknown"],
                  ] as Array<[string, string]>)
                : []),
              ...Object.entries(c.counts ?? {})
                .sort(([a], [b]) => a.localeCompare(b))
                .map(([k, n]): [string, string] => [capitalFirst(k), String(n)]),
            ]}
          />
        </section>
      )}
      {look.refusals && look.refusals.length > 0 && (
        <Notice tone="danger">
          <p>It can't be restored here:</p>
          <ul>
            {look.refusals.map((r) => (
              <li key={r}>{r}</li>
            ))}
          </ul>
        </Notice>
      )}
      {failure && <FormFailure error={failure} />}
      <Nav onNext={onNext} onBack={onBack} disabled={busy || !look.canRestore} />
      <ApiEquivalent request={{ method: "POST", path: "/v1/setup/restore/look", body: { kit: hidden, backup } }} />
    </>
  );
}

function ConfirmRestore({
  code,
  kit,
  look,
  backup,
  onRefused,
  onStarted,
  onBack,
}: {
  code: string;
  kit: string;
  look: SetupRestoreLook | undefined;
  backup: string;
  onRefused: (e: unknown) => boolean;
  onStarted: (p: SetupRestoreProgress) => void;
  onBack: () => void;
}) {
  const [word, setWord] = useState("");
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<Failure>();

  async function start(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setFailure(undefined);
    try {
      onStarted(await setupFetch<SetupRestoreProgress>("POST", "/v1/setup/restore", code, { kit, backup, confirm: word.trim() }, undefined, 60_000));
    } catch (err) {
      if (onRefused(err)) return;
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }

  const when = look?.chosen ? new Date(look.chosen.madeAt).toLocaleString() : backup;
  return (
    <form className="panel form" onSubmit={start} noValidate aria-label="Confirm the restore">
      <p>
        This brings back Serendip's settings, secrets, people and roles from {when}. It then waits for an Owner's review.
      </p>
      <p>Apps' files come from their own backups, chosen in that review.</p>
      <TextField id="setup-restore-word" label="Type restore to confirm" mono value={word} onChange={(e) => setWord(e.target.value)} />
      {failure && <FormFailure error={failure} />}
      <div className="form-actions">
        <button className="button button--primary" type="submit" disabled={busy || word.trim() !== "restore"}>
          {busy ? "Starting…" : "Restore"}
        </button>
        <button type="button" className="button" onClick={onBack} disabled={busy}>
          Back
        </button>
      </div>
      <ApiEquivalent request={{ method: "POST", path: "/v1/setup/restore", body: { kit: hidden, backup, confirm: "restore" } }} />
    </form>
  );
}

function RestoreSteps({ code, first, onRefused, onAgain }: { code: string; first: SetupRestoreProgress | undefined; onRefused: (e: unknown) => boolean; onAgain: () => void }) {
  const [p, setP] = useState(first);
  const [failure, setFailure] = useState<Failure>();
  // After "restored", serendipd exits to start with the restored store:
  // the wizard waits for it to answer again.
  const [back, setBack] = useState<SetupState>();
  const done = p?.status === "restored";

  useEffect(() => {
    let stopped = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const ctrl = new AbortController();
    async function run() {
      try {
        if (!done) {
          const v = await setupFetch<SetupRestoreProgress>("GET", "/v1/setup/restore", code, undefined, ctrl.signal);
          if (stopped) return;
          setP(v);
          setFailure(undefined);
          if (v.status === "failed" || v.status === "cutShort") return;
        } else {
          const v = await apiFetch<SetupStateView>("GET", "/v1/setup", undefined, ctrl.signal);
          if (stopped) return;
          if (!wizardState(v.state)) {
            clearSetupCode();
            setBack(v.state);
            return;
          }
        }
      } catch (err) {
        if (stopped || ctrl.signal.aborted) return;
        // While serendipd restarts it doesn't answer; the code then stops working.
        if (!done && onRefused(err)) return;
        if (!done && isShown(err)) setFailure(err);
      }
      timer = setTimeout(run, 2_000);
    }
    void run();
    return () => {
      stopped = true;
      ctrl.abort();
      if (timer) clearTimeout(timer);
    };
  }, [code, done, onRefused]);

  if (back) {
    return (
      <SetupFrame title="Serendip is restored">
        <p className="state-body">It changes nothing until an Owner signs in, reviews the restore and resumes it.</p>
        <p className="field-hint">Sign-in can take a minute or two to come back.</p>
        <div>
          <a className="button button--primary" href={signInTo("/platform/restore")}>
            Sign in
          </a>
        </div>
      </SetupFrame>
    );
  }
  const stopped = p?.status === "failed" || p?.status === "cutShort";
  return (
    <SetupFrame title={done ? "Restored: starting again" : stopped ? "The restore stopped" : "Restoring"} steps={restoreSteps} current="Restore">
      {failure && <FormFailure error={failure} />}
      {p?.look && p.look.length > 0 && <pre className="text-block mono">{p.look.join("\n")}</pre>}
      <ol className="plain-list" aria-label="Restore steps">
        {(p?.steps ?? []).map((s) => (
          <li key={s.number} className="panel rows">
            <div className="pipeline-head">
              <span>
                {s.number}. {s.title}
              </span>
              <StatusText kind={restoreStepKind(s.status)}>{restoreStepWords[s.status] ?? s.status}</StatusText>
            </div>
            {s.lines && s.lines.length > 0 && <pre className="text-block mono">{s.lines.join("\n")}</pre>}
          </li>
        ))}
      </ol>
      {p?.error && (
        <Notice tone="danger">
          <p>{p.error}</p>
        </Notice>
      )}
      {p?.next && <p role="status">{p.next}</p>}
      {done && <p role="status">Waiting for serendipd to start again. If systemd doesn't run it, start it yourself.</p>}
      {stopped && (
        <div className="form-actions">
          <button type="button" className="button button--primary" onClick={onAgain}>
            Give the kit again
          </button>
        </div>
      )}
      <ApiEquivalent request={{ method: "GET", path: done ? "/v1/setup" : "/v1/setup/restore" }} />
    </SetupFrame>
  );
}
