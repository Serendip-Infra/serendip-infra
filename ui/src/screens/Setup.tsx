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
import { KeyValueList } from "../components/Data";
import { TextAreaField, TextField } from "../components/Field";
import { FormFailure } from "../components/RequestError";
import { SetupFrame } from "../components/SetupFrame";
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
import { addressOf, draftErrors, draftFrom, setupBodyOf, shownBody, specSummary, type HTTPSDraft } from "../lib/https";
import { CATrust, CheckReport, HTTPSChoiceForm, useCheck } from "./HTTPSForm";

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
        This Serendip isn't set up yet, so it installs nothing and nobody can sign in. To go on, enter the setup code that <span className="mono">serendipd</span> printed when it started.
        It's also in the file <span className="mono">serendipd.db.setup-code</span> beside its store (on an install by <span className="mono">install.sh</span>,{" "}
        <span className="mono">/var/lib/serendip/serendipd.db.setup-code</span>), which only serendipd's user and root can read.
      </p>
      {refused && <Notice>{refused}</Notice>}
      <form className="panel form" onSubmit={submit} noValidate aria-label="Enter the setup code">
        <TextField
          id="setup-code"
          label="Setup code"
          mono
          value={typed}
          onChange={(e) => setTyped(e.target.value)}
          hint="Letters and digits; hyphens and spaces don't matter."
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
const stepNames = freshPages.map((p) => pageTitles[p]);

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
    <SetupFrame title={pageTitles[page]} steps={stepNames} current={pageTitles[page]}>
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
      {onNext && (
        <button type="button" className="button button--primary" onClick={onNext} disabled={disabled}>
          {nextLabel}
        </button>
      )}
      {onBack && (
        <button type="button" className="button" onClick={onBack}>
          Back
        </button>
      )}
    </div>
  );
}

function FitLine({ fit }: { fit: SetupFit }) {
  if (fit.allocatableMiB <= 0) return <p>The machines' memory can't be read, so whether it fits isn't known.</p>;
  return (
    <>
      <KeyValueList
        items={[
          ["Memory for workloads", memoryText(fit.allocatableMiB)],
          ["Serendip's platform", `${memoryText(fit.platformMiB)} idle`],
          ["Optional packages", fit.packagesMiB > 0 ? `${memoryText(fit.packagesMiB)} idle` : "none chosen"],
          ["Left for apps", `${memoryText(fit.appsMiB)} (at least ${memoryText(fit.headroomMiB)} is kept)`],
          ["Fits", fit.fits ? <StatusText key="f" kind="ok">Yes</StatusText> : <StatusText key="f" kind="error">{`No, ${memoryText(fit.shortMiB ?? 0)} short`}</StatusText>],
        ]}
      />
      <p className="field-hint">An estimate from idle figures measured on reference hardware, not a promise: apps' real use can still run the machine out of memory.</p>
    </>
  );
}

function MachinePage({ o, onNext }: { o: SetupOptions; onNext: () => void }) {
  const m = o.machine;
  const nodes = m.nodes ?? [];
  return (
    <>
      <p className="state-body">What Serendip found on this cluster, read from Kubernetes.</p>
      {m.nodesError && (
        <Notice tone="danger">
          <p>The machines couldn't be read: {m.nodesError}</p>
        </Notice>
      )}
      {nodes.length > 0 && (
        <div className="table-wrap">
          <table className="table" aria-label="Machines">
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">State</th>
                <th scope="col">CPU</th>
                <th scope="col">Memory</th>
                <th scope="col">Disk</th>
                <th scope="col">System</th>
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
                  <td>{n.cpuMillicores > 0 ? `${n.cpuMillicores / 1000} cores` : "unknown"}</td>
                  <td>{memoryText(n.memoryMiB)}</td>
                  <td>{n.diskGiB > 0 ? `${n.diskGiB} GiB` : "unknown"}</td>
                  <td>{[n.os, n.arch, n.kubernetesVersion].filter(Boolean).join(", ") || "unknown"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {m.profile && (
        <section className="section" aria-labelledby="setup-profile">
          <h2 id="setup-profile" className="section-title">
            Recommended profile: <span className="mono">{m.profile.name}</span>
          </h2>
          <p>{m.profile.summary}</p>
          {(m.notes ?? []).map((n) => (
            <Notice key={n}>
              <p>{n}</p>
            </Notice>
          ))}
          {m.profile.lacks.length > 0 && (
            <>
              <p>What it doesn't have:</p>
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
        <legend>How this install starts</legend>
        <label className="checkbox">
          <input type="radio" name="setup-path" checked={choice === "fresh"} onChange={() => setChoice("fresh")} />
          Start fresh: choose the platform's services and its first administrator
        </label>
        <label className="checkbox">
          <input type="radio" name="setup-path" checked={choice === "restore"} onChange={() => setChoice("restore")} />
          Restore from a platform backup, with its recovery kit
        </label>
      </fieldset>
      <Nav onNext={choice === "fresh" ? onFresh : onRestore} onBack={onBack} />
    </>
  );
}

function availabilityWords(p: { availability: string; reason?: string | undefined }): string {
  if (p.availability === "built") return "";
  if (p.availability === "planned") return "not available in this version";
  return p.reason ?? `not available: ${p.availability}`;
}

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
  return (
    <>
      <p className="state-body">Each service the platform needs, with the one recommended for this machine. A provider added to Serendip later is one more choice here.</p>
      {caps.map((c) => {
        const id = `setup-cap-${c.name}`;
        const title = c.title ?? c.name;
        if (c.chosenAt === "bootstrap") {
          return (
            <section className="section" key={c.name} aria-labelledby={id}>
              <h2 id={id} className="section-title">
                {title}
              </h2>
              {c.found ? (
                <p>
                  Found: <span className="mono">{c.found}</span>
                  {c.providers.find((p) => p.name === c.found)?.summary ? `, ${c.providers.find((p) => p.name === c.found)?.summary}` : ""}.
                </p>
              ) : (
                <Notice>
                  <p>
                    What's in use couldn't be told{c.foundError && c.foundError !== "it couldn't be told" ? `: ${c.foundError}` : ""}. Setup goes on without naming it.
                  </p>
                </Notice>
              )}
              {c.change && <p className="field-hint">It was {c.change}.</p>}
            </section>
          );
        }
        return (
          <fieldset className="section rows" key={c.name}>
            <legend className="section-title">{title}</legend>
            {c.providers.map((p) => {
              const extra = availabilityWords(p);
              return (
                <div key={p.name}>
                  <label className="checkbox">
                    <input
                      type="radio"
                      name={id}
                      value={p.name}
                      disabled={!p.choosable}
                      checked={draft.providers[c.name] === p.name}
                      onChange={() => setDraft({ ...draft, providers: { ...draft.providers, [c.name]: p.name } })}
                    />
                    <span>
                      <span className="mono">{p.name}</span>
                      {p.recommended ? " (recommended)" : ""}
                      {p.summary ? `: ${p.summary}` : ""}
                    </span>
                  </label>
                  {p.recommended && c.recommendation && <p className="field-hint">{c.recommendation}</p>}
                  {extra && <p className="field-hint">{capitalFirst(extra)}.</p>}
                </div>
              );
            })}
          </fieldset>
        );
      })}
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
  const toggle = (name: string, on: boolean) => setDraft({ ...draft, packages: on ? [...draft.packages, name] : draft.packages.filter((p) => p !== name) });
  return (
    <>
      <p className="state-body">
        Packages add features beyond the platform. Each shows what it uses at idle, measured on reference hardware. Ones that fit and are recommended for this machine start ticked; they can
        also be installed later, from Packages.
      </p>
      {o.packages.length === 0 && <p>There are no optional packages in this version.</p>}
      <fieldset className="rows">
        <legend className="section-title">Packages</legend>
        {o.packages.map((p) => {
          const mib = idleMiB(p);
          const checked = draft.packages.includes(p.name);
          return (
            <div key={p.name}>
              <label className="checkbox">
                <input type="checkbox" checked={checked} disabled={!p.fit.tickable && !checked} onChange={(e) => toggle(p.name, e.target.checked)} />
                <span>
                  <span className="mono">{p.name}</span>
                  {p.recommended ? " (recommended)" : ""}
                  {mib !== undefined ? `, ${memoryText(mib)} idle` : ""}
                </span>
              </label>
              {p.description && <p className="field-hint">{p.description}</p>}
              {!p.fit.tickable && p.fit.reason && <p className="field-hint">Can't be chosen: {p.fit.reason}.</p>}
            </div>
          );
        })}
      </fieldset>
      <section className="section" aria-labelledby="setup-pkg-fit">
        <h2 id="setup-pkg-fit" className="section-title">
          Memory with these packages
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
        <p className="state-body">This serendipd offers no HTTPS choice at setup: the install stays on plain HTTP on this machine.</p>
        <Nav onNext={onNext} onBack={onBack} />
      </>
    );
  }
  return (
    <>
      <p className="state-body">
        How people and machines reach this Serendip: the console at the domain, sign-in at identity.&lt;domain&gt; and apps at names under it, all over HTTPS. Serendip applies it once the
        platform is installed. It can be changed later, under Settings › Domain and certificates.
      </p>
      <HTTPSChoiceForm idPrefix="setup-https" o={h} draft={draft} setDraft={setDraft} mode="setup" recommendedWithDomain={h.recommendedWithDomain} errors={tried ? errors : {}} />
      {choice && (
        <section className="section rows" aria-labelledby="setup-https-check">
          <h2 id="setup-https-check" className="section-title">
            Check
          </h2>
          <p className="field-hint">
            Looks the names up from this machine and compares them with its addresses, asks the CA's directory and tries the DNS provider's credentials. It changes nothing; the DNS records
            to make are shown with the results.
          </p>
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
      <p className="state-body">The person who signs in first, as the Owner of the whole platform. They can add everyone else after.</p>
      <div className="panel form">
        <TextField id="setup-admin-user" label="Username" mono value={a.username} onChange={(e) => set({ username: e.target.value })} hint="3 to 32 characters: lowercase letters, digits, dots, hyphens, underscores." {...(uErr ? { error: uErr } : {})} />
        <fieldset className="rows">
          <legend>Password</legend>
          <label className="checkbox">
            <input type="radio" name="setup-admin-pw" checked={!a.generate} onChange={() => set({ generate: false })} />
            Choose a password
          </label>
          <label className="checkbox">
            <input
              type="radio"
              name="setup-admin-pw"
              checked={a.generate === true}
              onChange={() => {
                setAgain("");
                setDraft({ ...draft, admin: { username: a.username, generate: true } });
              }}
            />
            Let Serendip generate one, shown once when setup starts
          </label>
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
      <p className="state-body">Nothing is installed until you confirm. Then Serendip installs the platform, which takes a few minutes, and you sign in as the administrator.</p>
      <KeyValueList
        items={[
          ["Profile", ch.profile ? <span className="mono">{ch.profile}</span> : "unknown"],
          ...Object.entries(ch.providers ?? {})
            .sort(([a], [b]) => a.localeCompare(b))
            .map(([cap, p]): [string, React.ReactNode] => [title(cap), <span key={cap} className="mono">{p}</span>]),
          ["Optional packages", ch.packages?.length ? ch.packages.join(", ") : "none"],
          ["Domain and certificates", specSummary(ch.https)],
          ["Administrator", <span key="u" className="mono">{ch.adminUsername || "admin"}</span>],
          ["Password", review.password === "generated" ? "generated, shown once when setup starts" : "chosen"],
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
        <button type="button" className="button button--primary" onClick={confirm} disabled={busy || !review.ok}>
          {busy ? "Starting…" : "Set up Serendip"}
        </button>
        <button type="button" className="button" onClick={() => goTo("admin")} disabled={busy}>
          Back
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
        <p>Shown only now. Save it in your password manager before you go on: Serendip doesn't keep it anywhere it can show it again.</p>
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
        <p className="state-body">
          Every platform service is ready, and the setup code no longer works. Sign in as the administrator you chose, then finish setting up: the currency for costs, and Serendip's own
          backup.
        </p>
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
              The console will be at <span className="mono">{addressOf(chosen)}</span>, sign-in at <span className="mono">{`https://identity.${chosen.domain}/`}</span>. They answer once the
              certificates are issued and the gateway serves them, usually within a few minutes: Settings › Domain and certificates shows each step. The address you're using now keeps
              working on this machine.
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
        Serendip is installing the platform services you chose. This usually takes a few minutes. A service that fails is retried; its reason is shown below
        {code ? "" : " to whoever holds the setup code"}.
      </p>
      {failure && <FormFailure error={failure} />}
      {!view ? (
        <LoadingState what="the progress" />
      ) : (
        <div className="table-wrap">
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
                  <td className="mono">
                    {it.name}
                    {pkgs.has(it.name) ? " (package)" : ""}
                  </td>
                  <td>
                    <StatusText kind={progressKind(it)}>{progressWord(it)}</StatusText>
                  </td>
                  <td>{it.message ?? (it.reason && !it.ready ? <span className="mono">{it.reason}</span> : "")}</td>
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
            {interrupted.error ? `: ${interrupted.error}` : "."} Give the recovery kit to go on from where it stopped.
          </p>
        </Notice>
      )}
      <p className="state-body">
        The recovery kit is the text Serendip showed once when its platform backup was set up. It says where the backups are and holds the keys to read them. It's sent to this serendipd
        only, kept in memory for the restore, and never stored or logged.
      </p>
      <form className="panel form" onSubmit={look} noValidate aria-label="Give the recovery kit">
        <TextAreaField id="setup-kit" label="Recovery kit" rows={8} value={kit} onChange={(e) => setKit(e.target.value)} hint="Paste all of it, exactly as you saved it, or choose the file." />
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
          ["Made by the install", <span key="i" className="mono">{look.install}</span>],
          ["Vault", look.vault],
        ]}
      />
      {look.unfinished && (
        <Notice>
          <p>
            A restore of backup <span className="mono">{look.unfinished.backup}</span>, started {new Date(look.unfinished.startedAt).toLocaleString()}, was cut short here. Restoring goes on
            with it.
          </p>
        </Notice>
      )}
      {look.backups.length === 0 ? (
        <Notice tone="danger">
          <p>The kit's vault holds no platform backups.</p>
        </Notice>
      ) : (
        <fieldset className="rows">
          <legend className="section-title">Platform backups, newest first</legend>
          {look.backups.map((b) => (
            <label className="checkbox" key={b.id}>
              <input type="radio" name="setup-backup" checked={b.id === backup} disabled={busy} onChange={() => void choose(b.id)} />
              <span>
                {new Date(b.madeAt).toLocaleString()} <span className="mono">{b.id}</span>
              </span>
            </label>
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
        Serendip restores the backup made {when}: its store, the Secrets' values, and the people who sign in with their roles. Then serendipd starts again with it, paused, until an Owner
        reviews the restore and resumes. Apps' volumes come back from their own backups, chosen in that review.
      </p>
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
        <p className="state-body">
          serendipd started again with the restored store. It's paused: it answers reads and changes nothing until an Owner of the platform signs in, reviews the restore and resumes.
        </p>
        <p className="state-body">Sign-in can take a minute or two more, while the platform's services start again.</p>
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
      {done && <p role="status">Waiting for serendipd to answer again. If systemd doesn't run it, start serendipd again yourself.</p>}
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
