import { useMemo, useState, type ReactNode } from "react";
import { ApiError, apiFetch, apiList, isShown, type NetworkError } from "../../api/client";
import type { Build, BuildPhase, Component, ComponentSource, DeliveryRecord, LogLine, RuntimeEvent } from "../../api/types";
import { ActionConfirm } from "../../components/ActionConfirm";
import { ApiEquivalent } from "../../components/ApiEquivalent";
import { AvailabilityGate } from "../../components/Availability";
import { KeyValueList } from "../../components/Data";
import { SelectField, TextField } from "../../components/Field";
import { Guarded } from "../../components/Guarded";
import { Icon } from "../../components/Icon";
import { LogView } from "../../components/LogView";
import { FormFailure, RequestError } from "../../components/RequestError";
import { PageHeader } from "../../components/Shell";
import { Expand, say } from "../../components/Small";
import { EmptyState, LoadingState, Notice } from "../../components/States";
import { findCondition, StatusText, type StatusKind } from "../../components/Status";
import { useOptional } from "../../hooks/useOptional";
import { usePermissions } from "../../hooks/usePermissions";
import { useNow, usePoll } from "../../hooks/usePoll";
import { action, readLogs } from "../../lib/permissions";
import { Link, navigate } from "../../lib/router";
import { putSpec } from "../../lib/specWrite";
import { orderEnvironments } from "../../lib/pipeline";
import { NotFound } from "../common";
import { noLogs } from "../Observability";
import { codeOf, deploysOf, deployStage, finished, outcomeOf, stagesOf, takesNew, whenWords, whereWords, type Place, type Stage } from "./buildStages";
import { CopyLines, EventsTable } from "./Stream";
import { appPath, environmentOf, useDeployData } from "./data";
import { useRunningLines } from "./logLines";
import { scrollable } from "../../lib/scrollable";

const enc = encodeURIComponent;

const phaseKind: Record<BuildPhase, StatusKind> = { Queued: "progress", Running: "progress", Succeeded: "ok", Failed: "error", Cancelled: "unknown" };

/** A build's phase in words; a Build the reconciler hasn't seen yet is queued. */
function PhaseText({ phase }: { phase: BuildPhase | undefined }) {
  const p = phase ?? "Queued";
  return <StatusText kind={phaseKind[p] ?? "unknown"}>{p === "Running" ? "Building" : p}</StatusText>;
}

/** "1 min 20 s"; while running, up to now. Empty before it starts. */
export function buildDuration(b: Build, now: Date): string {
  return b.status.startedAt ? took(b.status.startedAt, b.status.finishedAt, now) : "";
}

function took(from: string, to: string | undefined, now: Date): string {
  const start = Date.parse(from);
  const end = to ? Date.parse(to) : now.getTime();
  if (Number.isNaN(start) || Number.isNaN(end)) return "";
  const s = Math.max(0, Math.round((end - start) / 1000));
  return s < 60 ? `${s} s` : `${Math.floor(s / 60)} min ${s % 60} s`;
}

const commitRE = /^([0-9a-f]{40}|[0-9a-f]{64})$/;

/** Where the app's builds went and go. Without a Project it runs nowhere; what can't be read is left out. */
interface Went {
  records: DeliveryRecord[] | undefined;
  envs: Place[];
  goes: Place[];
}
function useWent(project: string | undefined, appId: string, comp: Component, builds: Build[] | undefined): Went | undefined {
  const id = comp.metadata.id;
  const at = useDeployData(project, id);
  // From the day before the oldest build listed. A longer time than 400 days is refused.
  const oldest = builds?.length ? Math.min(...builds.map((b) => Date.parse(b.metadata.createdAt) || 0)) - 86_400_000 : undefined;
  const from = oldest === undefined ? undefined : new Date(Math.max(oldest, Date.now() - 390 * 86_400_000)).toISOString().slice(0, 10);
  const records = usePoll((s) => (project && from ? apiFetch<{ records?: DeliveryRecord[] | null; truncated?: boolean }>("GET", `/v1/deliveries?application=${enc(appId)}&from=${from}`, undefined, s) : Promise.resolve(undefined)), 10_000, `build-deploys-${appId}-${from}-${project !== undefined}`);
  return useMemo(() => {
    if (!at.data) return undefined;
    const envs = orderEnvironments(at.data.project.spec.pipeline, at.data.envs).map(({ env }) => ({ id: env.metadata.id, name: env.metadata.name }));
    return { envs, goes: takesNew(at.data.deployments, envs, environmentOf), // One that's cut has the oldest only, so it can't say where a build went.
      records: records.data && !records.data.truncated ? (records.data.records ?? []).filter((r) => r.component.id === id) : undefined };
  }, [at.data, records.data, id]);
}

/**
 * An app's builds (spec 022), newest first, a line each. One opens as a page
 * of its own. Greyed out until the builds package is ready.
 */
export function AppBuilds({ project, appId, comp, item, page }: { project: string | undefined; appId: string; comp: Component; /** How a build was addressed when it opened beside the list. */ item?: string | undefined; page?: string | undefined }) {
  const opt = useOptional("build");
  const now = useNow();
  const id = comp.metadata.id;
  const canWrite = usePermissions({ kind: "Component", id }).can(action("Build", "write"));
  const ready = opt.loaded && comp.spec.source !== undefined;
  const builds = usePoll((s) => (ready ? apiList<Build>(`/v1/components/${enc(id)}/builds`, s) : Promise.resolve([])), 5_000, `builds-${id}-${ready}`);
  const went = useWent(project, appId, comp, builds.data);
  const [starting, setStarting] = useState(false);
  const base = appPath(project, appId, id, "builds");
  const open = (b: string) => navigate(project ? `${base}/${enc(b)}` : `${base}?item=${enc(b)}`);
  const list = builds.data ?? [];
  const configuration = appPath(project, appId, id, project ? "configuration" : "edit");

  const one = page ?? item;
  if (one) {
    const b = list.find((x) => x.metadata.id === one);
    if (builds.error) return <RequestError error={builds.error} what="build" />;
    if (!opt.loaded || !builds.data) return <LoadingState what="the build" />;
    if (!b) return <NotFound />;
    return (
      <>
        <PageHeader title={`Build ${codeOf(b)}`} meta={<Link to={base}>All builds</Link>} />
        <BuildDetail key={one} b={b} source={comp.spec.source} compId={id} went={went} configuration={configuration} canWrite={canWrite} onChanged={builds.refresh} />
      </>
    );
  }

  const auto = findCondition(comp.status.conditions, "AutoBuild");
  return (
    <>
      <PageHeader
        title="Builds"
        actions={
          comp.spec.source && (
            <Guarded allowed={canWrite} label="Start build" reason="Your roles here don't allow starting builds.">
              <button type="button" className="button button--primary" onClick={() => setStarting(true)}>
                Start build
              </button>
            </Guarded>
          )
        }
      />
      {starting && <StartBuild compId={id} onDone={(b) => (setStarting(false), builds.refresh(), say("Build started"), open(b.metadata.id))} onCancel={() => setStarting(false)} />}
      {!opt.loaded ? (
        <LoadingState what="package availability" />
      ) : (
        <AvailabilityGate bare title="Builds" id="builds-title" readiness={opt.readiness} packageName={opt.packageName} what="builds from source">
          {!comp.spec.source ? (
            <EmptyState title="Nothing to build" action={<Link to={configuration}>Build it from Git instead</Link>}>
              This app runs a ready-made image, so it has no builds.
            </EmptyState>
          ) : (
            <>
              {comp.spec.source.autoBuild ? (
                auto && (
                  <p>
                    <StatusText kind={auto.status === "True" ? "ok" : "warn"}>{auto.status === "True" ? "Builds each new commit" : "Can't see new commits"}</StatusText> {auto.status !== "True" && auto.message}
                  </p>
                )
              ) : (
                <p className="field-hint">
                  Builds start only by hand. <Link to={configuration}>Build each new commit</Link>
                </p>
              )}
              {builds.error ? (
                <RequestError error={builds.error} what="builds" />
              ) : !builds.data ? (
                <LoadingState what="builds" />
              ) : list.length === 0 ? (
                <EmptyState title="No builds yet" />
              ) : (
                <BuildTable list={list} went={went} now={now} onOpen={open} />
              )}
            </>
          )}
        </AvailabilityGate>
      )}
      <ApiEquivalent request={{ method: "GET", path: `/v1/components/${id}/builds` }} />
    </>
  );
}

function BuildTable({ list, went, now, onOpen }: { list: Build[]; went: Went | undefined; now: Date; onOpen: (id: string) => void }) {
  const headings = ["Build", ...(went?.records ? ["Environment"] : []), "State", "Started"];
  return (
    <div className="table-wrap" ref={scrollable}>
      <table className="table">
        <caption className="visually-hidden">Builds, newest first</caption>
        <thead>
          <tr>
            {headings.map((h) => (
              <th key={h} scope="col">
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {list.map((b) => {
            const at = b.status.startedAt ?? b.metadata.createdAt;
            return (
              <tr key={b.metadata.id} className="row-link" onClick={() => onOpen(b.metadata.id)}>
                <td>
                  <button type="button" className="link-button mono" translate="no">
                    {codeOf(b)}
                  </button>
                </td>
                {went?.records && <td>{whereWords(b, deploysOf(b.metadata.id, went.records, went.envs), went.goes, now)}</td>}
                <td>
                  <PhaseText phase={b.status.phase} />
                </td>
                <td>
                  <time dateTime={at} title={at}>
                    {whenWords(at, now)}
                  </time>
                  {buildDuration(b, now) && <span className="cell-detail">{buildDuration(b, now)}</span>}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

/** Starts a build: of the branch's newest commit, or of one given in full. */
function StartBuild({ compId, onDone, onCancel }: { compId: string; onDone: (b: Build) => void; onCancel: () => void }) {
  const [commit, setCommit] = useState("");
  const c = commit.trim();
  const invalid = c !== "" && !commitRE.test(c);
  return (
    <ActionConfirm<Build>
      label="Start a build"
      request={{ method: "POST", path: `/v1/components/${compId}/builds`, ...(c ? { body: { commit: c } } : {}) }}
      confirm="Start build"
      busyLabel="Starting…"
      disabled={invalid}
      onDone={onDone}
      onCancel={onCancel}
    >
      <p>When it succeeds, its image becomes the app's new version.</p>
      <TextField
        id="build-commit"
        label="Commit (optional)"
        hint="Empty builds the branch's newest."
        mono
        value={commit}
        onChange={(e) => setCommit(e.target.value)}
        {...(invalid ? { error: "Enter the full commit ID: 40 or 64 lower-case hex digits." } : {})}
      />
    </ActionConfirm>
  );
}

/** A 410 is an expired run, or one that never ran: words, not an error. */
function explainBuildRead(err: ApiError | NetworkError): string | undefined {
  if (!(err instanceof ApiError)) return undefined;
  if (err.status === 410) return err.title === "logs expired" ? "Logs expired: a build's logs and events are kept for an hour after it ends." : "This build never ran, so it has no logs or events.";
  if (err.status === 409) return "The build hasn't started yet. Its logs appear once it's running.";
  return undefined;
}

/** What the build looked for and didn't find, and the folders that do have a Dockerfile, from its own lines (providers/build). */
export function missingIn(lines: LogLine[]): { what: string; folders: string[]; pages: string[]; /** The folder that was asked for isn't there. */ noFolder: boolean; /** The file no folder has. */ nowhere?: string | undefined } | undefined {
  const said = lines.map((l) => l.line);
  const file = said.map((l) => /^there's no (.+) in (\S.*)$/.exec(l)).find((m) => m && !m[1]!.endsWith(" anywhere"));
  const folder = said.map((l) => /^there's no folder (.+)$/.exec(l)).find(Boolean);
  if (!file && !folder) return undefined;
  const where = file?.[2] === "." ? "the repository's top folder" : file?.[2];
  return {
    what: folder ? `There's no folder ${folder[1]} in the repository.` : `There's no ${file![1]} in ${where}.`,
    pages: said.flatMap((l) => /^found a page: (.+)$/.exec(l)?.[1] ?? []),
    noFolder: Boolean(folder),
    nowhere: said.map((l) => /^there's no (.+) anywhere in the repository$/.exec(l)?.[1]).find(Boolean),
    folders: said.flatMap((l) => /^found one in: (.+)$/.exec(l)?.[1] ?? []),
  };
}

/** Whether a build was of the code the app still points at: an older one's advice isn't about today's. */
const sameCode = (a: ComponentSource | undefined, b: ComponentSource | undefined) =>
  !!a && !!b && a.repository === b.repository && (a.branch || "main") === (b.branch || "main") && (a.path || ".") === (b.path || ".") && (a.dockerfile || "Dockerfile") === (b.dockerfile || "Dockerfile") && (a.homePage ?? "") === (b.homePage ?? "");

/** The same code, served as it is. A folder that isn't there goes: the pages are the top folder's. */
function plainWebsite({ dockerfile: _, path, ...rest }: ComponentSource, homePage: string, noFolder: boolean): ComponentSource {
  return { ...rest, ...(path && !noFolder ? { path } : {}), homePage };
}

/** The build looked in the wrong folder: what was missing, and the right one a press away. Saving it starts a build by itself. */
function WrongFolder({ b, current, compId, missing, configuration, canChange, onChanged }: { b: Build; /** The app still builds what this build did. */ current: boolean; compId: string; missing: { what: string; folders: string[]; pages: string[]; noFolder: boolean; nowhere?: string | undefined }; configuration: string; canChange: boolean | undefined; onChanged: () => void }) {
  const [folder, setFolder] = useState(missing.folders.length === 1 ? missing.folders[0]! : "");
  const [state, setState] = useState<"asked" | "saving" | "saved" | "stale">("asked");
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const [page, setPage] = useState(() => ["index.html", "home.html"].find((p) => missing.pages.includes(p)) ?? (missing.pages.length === 1 ? missing.pages[0]! : ""));
  const offer = current && canChange && missing.folders.length > 0;
  // Its pages can be served as they are, without a Dockerfile.
  const website = current && canChange && !offer && missing.pages.length > 0;
  async function build() {
    setState("saving");
    setFailure(undefined);
    try {
      const path = `/v1/components/${enc(compId)}`;
      const now = await apiFetch<Component>("GET", path);
      const source = now.spec.source;
      if (!source || !sameCode(source, b.status.source)) return setState("stale");
      const spec: Component["spec"] = { ...now.spec, source: website ? plainWebsite(source, page, missing.noFolder) : { ...source, path: folder } };
      // One port was chosen for other code: 0 takes the image's own.
      if (website && spec.ports?.[0] && !spec.ports.some((p) => p.port === 0)) spec.ports = [{ ...spec.ports[0], port: 0 }, ...spec.ports.slice(1)];
      await putSpec(path, now, spec);
      setState("saved");
      say(website ? "Building the website" : `Building ${folder}`);
      onChanged();
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setState("asked");
    }
  }
  return (
    <>
      <Notice tone="danger">
        <p>{missing.nowhere === "Dockerfile" ? "This repository has no Dockerfile, so it can't be built yet." : missing.nowhere ? `There's no ${missing.nowhere} anywhere in the repository.` : missing.what}</p>
        {missing.nowhere === "Dockerfile" && !website && <p>A Dockerfile says how to turn the code into an app. Add one to the repository, then build again.</p>}
      </Notice>
      {failure && <FormFailure error={failure} />}
      {state === "saved" ? (
        <p role="status">Changed. A new build is starting.</p>
      ) : state === "stale" ? (
        <p role="status">Someone changed this app's source meanwhile, so nothing was saved.</p>
      ) : offer ? (
        <>
          <SelectField
            id="build-folder"
            label="Folder to build"
            value={folder}
            onChange={(e) => setFolder(e.target.value)}
            options={[...(folder ? [] : [{ value: "", label: "Choose a folder" }]), ...missing.folders.map((f) => ({ value: f, label: f === "." ? "The top folder" : f }))]}
          />
          <div className="form-actions">
            <button type="button" className="button button--primary" disabled={!folder || state === "saving"} onClick={() => void build()}>
              Build this folder
            </button>
          </div>
        </>
      ) : website ? (
        <>
          <p>It can run as a plain website: every file but hidden ones can be opened.</p>
          <SelectField id="build-page" label="Home page" value={page} onChange={(e) => setPage(e.target.value)} options={[...(page ? [] : [{ value: "", label: "Choose a page" }]), ...missing.pages.map((p) => ({ value: p, label: p }))]} />
          <div className="form-actions">
            <button type="button" className="button button--primary" disabled={!page || state === "saving"} onClick={() => void build()}>
              Build as a website
            </button>
          </div>
        </>
      ) : (
        current && (
          <p>
            <Link to={configuration}>{missing.nowhere ? "Open configuration" : "Set the folder"}</Link>
          </p>
        )
      )}
    </>
  );
}

/** Why a build stopped, from the step that failed, and from its lines when they say it plainly. */
function WhyFailed({ b, current, step, lines, compId, configuration, canChange, onChanged }: { b: Build; current: boolean; step: string; lines: LogLine[]; compId: string; configuration: string; canChange: boolean | undefined; onChanged: () => void }) {
  const missing = useMemo(() => (step === "checkout" ? undefined : missingIn(lines)), [step, lines]);
  if (missing) return <WrongFolder b={b} current={current} compId={compId} missing={missing} configuration={configuration} canChange={canChange} onChanged={onChanged} />;
  return (
    <Notice tone="danger">
      {step === "checkout" ? (
        <>
          <p>The code couldn't be fetched.</p>
          <p>
            Check the repository's address and branch, and a private one's credential. <Link to={configuration}>Open configuration</Link>
          </p>
        </>
      ) : (
        <p>The image couldn't be built. The end of that stage says why.</p>
      )}
    </Notice>
  );
}

/** One stage of a build: its state and time, and its lines once it's opened. The one that runs or failed is open by itself. */
function StageRow({ stage, now, children }: { stage: Stage; now: Date; children?: ReactNode }) {
  const [chosen, setChosen] = useState<boolean>();
  const open = chosen ?? (stage.kind === "error" || stage.kind === "progress");
  const time = stage.startedAt && (stage.finishedAt || stage.kind === "progress") ? took(stage.startedAt, stage.finishedAt, now) : "";
  return (
    <li className="stage">
      <button type="button" className="stage-head" aria-expanded={open} onClick={() => setChosen(!open)}>
        <Icon name={open ? "down" : "next"} size={16} />
        <span className="stage-title">{stage.title}</span>
        <span className="stage-time">{time}</span>
        <StatusText kind={stage.kind}>{stage.word}</StatusText>
      </button>
      {open && <div className="stage-body">{children}</div>}
    </li>
  );
}

/** The build's log: its stages, or all of its lines in one list. */
function BuildLog({ b, lines, truncated, note, went, live, now }: { b: Build; /** Absent when they can't be shown: note says why. */ lines: LogLine[] | undefined; truncated: boolean; note: ReactNode; went: Went | undefined; live: boolean; now: Date }) {
  const [full, setFull] = useState(false);
  const [find, setFind] = useState("");
  const wanted = find.trim().toLowerCase();
  const shown = useMemo(() => (wanted ? lines?.filter((l) => l.line.toLowerCase().includes(wanted)) : lines), [lines, wanted]);
  const stages = useMemo(() => stagesOf(b, lines), [b, lines]);
  const deploys = went?.records ? deploysOf(b.metadata.id, went.records, went.envs) : [];
  return (
    <section className="section" aria-labelledby="bd-log">
      <div className="section-row">
        <h2 id="bd-log" className="section-title">
          Log
        </h2>
        {lines && lines.length > 0 && (
          <button type="button" className="button" onClick={() => setFull(!full)}>
            {full ? "Show stages" : "Show full log"}
          </button>
        )}
      </div>
      {note}
      {full && shown ? (
        <>
          <div className="form-row">
            <TextField id="bd-find" label="Find in these lines" value={find} onChange={(e) => setFind(e.target.value)} />
            <CopyLines lines={shown} />
          </div>
          <LogView lines={shown} label="Log lines" following={live} newestLast />
        </>
      ) : (
        <ol className="stages">
          {stages.map((st) => (
            <StageRow key={st.id} stage={st} now={now}>
              {st.lines.length > 0 ? <LogView lines={st.lines} label={`${st.title}: log lines`} following={live && st.kind === "progress"} newestLast /> : <p className="state-body">{lines ? "Nothing was written here." : "No lines to show."}</p>}
            </StageRow>
          ))}
          {went?.records && (
            <StageRow stage={{ id: "deploy", title: "Deploy", lines: [], ...deployStage(b, deploys, went.goes, now) }} now={now}>
              {deploys.length === 0 ? (
                <p className="state-body">{finished(b) ? "This build isn't in any environment's records." : went.goes.length > 0 ? `It goes to ${went.goes.map((e) => e.name).join(", ")}.` : "No environment takes new versions of this app."}</p>
              ) : (
                <KeyValueList
                  items={deploys.map(({ env, record }) => {
                    const [kind, word] = outcomeOf(record);
                    const at = record.readyAt ?? record.failedAt ?? record.requestedAt;
                    return [
                      env.name,
                      <>
                        <StatusText kind={kind}>{word}</StatusText> {whenWords(at, now)}
                      </>,
                    ] as [string, ReactNode];
                  })}
                />
              )}
            </StageRow>
          )}
        </ol>
      )}
      {truncated && <Notice>Only the newest 1,000 lines of each step are shown.</Notice>}
      <ApiEquivalent request={{ method: "GET", path: `/v1/builds/${b.metadata.id}/logs?${live ? "follow=true&" : ""}tailLines=1000` }} />
    </section>
  );
}

function BuildDetail({ b, source, compId, went, configuration, canWrite, onChanged }: { b: Build; source: ComponentSource | undefined; compId: string; went: Went | undefined; configuration: string; canWrite: boolean | undefined; onChanged: () => void }) {
  const now = useNow();
  const id = b.metadata.id;
  const access = usePermissions({ kind: "Component", id: compId });
  const canLogs = access.can(readLogs);
  const [cancelling, setCancelling] = useState(false);
  const [stopped, setStopped] = useState(false);
  const started = Boolean(b.status.started);
  const live = !finished(b) && !stopped;
  const log = useRunningLines(`/v1/builds/${enc(id)}/logs`, { allowed: started && canLogs === true, live, from: Date.parse(b.metadata.createdAt) - 60_000, tail: 1000, skip: false, ended: finished(b), onStop: () => setStopped(true) });
  const events = usePoll(
    (s) => (started ? apiFetch<{ events: RuntimeEvent[] }>("GET", `/v1/builds/${enc(id)}/events`, undefined, s) : Promise.resolve(undefined)),
    finished(b) ? 60_000 : 10_000,
    `build-events-${id}-${started}`,
  );
  const failed = b.status.steps?.find((s) => s.phase === "Failed");
  const eventsExplained = events.error && explainBuildRead(events.error);
  const explained = log.error && explainBuildRead(log.error);
  const note = !started ? (
    <p className="state-body">{finished(b) ? "This build never ran, so it has no log." : "The build hasn't started yet."}</p>
  ) : canLogs === false ? (
    <p className="state-body">{noLogs}</p>
  ) : explained ? (
    <p className="state-body">{explained}</p>
  ) : log.error ? (
    <RequestError error={log.error} what="log" />
  ) : stopped && !finished(b) ? (
    <p className="state-body" role="status">
      {log.note}{" "}
      <button type="button" className="link-button" onClick={() => setStopped(false)}>
        Go live again
      </button>
    </p>
  ) : !log.lines ? (
    <LoadingState what="the log" />
  ) : null;
  const src = b.status.source;

  return (
    <>
      <section className="section" aria-label="Result">
        <PhaseText phase={b.status.phase} />
        {failed && (
          <WhyFailed b={b} current={sameCode(source, src)} step={failed.name} lines={log.lines ?? noLines} compId={compId} configuration={configuration} canChange={access.can(action("Component", "write"))} onChanged={onChanged} />
        )}
        <KeyValueList
          items={[
            ...(b.status.startedAt ? [["Started", whenWords(b.status.startedAt, now)] as [string, ReactNode]] : []),
            ["Took", buildDuration(b, now) || "Not started"],
            ...(src ? [["Repository", <span className="mono">{src.repository}</span>] as [string, ReactNode], ...(src.path && src.path !== "." ? [["Folder", <span className="mono">{src.path}</span>] as [string, ReactNode]] : [])] : []),
            ["Commit", <span className="mono">{b.status.commit ?? b.spec.commit ?? "The branch's newest, read when it starts"}</span>],
            ...(b.spec.cancel && !finished(b) ? [["Cancel", "Asked for; the build stops shortly"] as [string, ReactNode]] : []),
          ]}
        />
        {cancelling ? (
          <ActionConfirm<Build>
            label="Cancel this build"
            request={{ method: "POST", path: `/v1/builds/${id}/cancel` }}
            confirm="Cancel build"
            busyLabel="Cancelling…"
            onDone={() => (setCancelling(false), onChanged())}
            onCancel={() => setCancelling(false)}
          >
            <p>Stop this build? What's running now is unchanged.</p>
          </ActionConfirm>
        ) : (
          !finished(b) &&
          !b.spec.cancel && (
            <div className="form-actions">
              <Guarded allowed={canWrite} label="Cancel build" reason="Your roles here don't allow cancelling builds.">
                <button type="button" className="button" onClick={() => setCancelling(true)}>
                  Cancel build
                </button>
              </Guarded>
            </div>
          )
        )}
      </section>

      <BuildLog b={b} lines={started && canLogs && !log.error ? log.lines : undefined} truncated={Boolean(log.truncated)} note={note} went={went} live={live} now={now} />

      <Expand title="Details">
        <KeyValueList
          items={[
            ["Name", <span className="mono">{b.metadata.name}</span>],
            ["ID", <span className="mono">{id}</span>],
            ...(b.status.image ? [["Image", <span className="mono">{b.status.image}</span>] as [string, ReactNode]] : []),
            ...(b.status.steps ?? []).flatMap((st) => (st.message ? [[st.name, st.message] as [string, ReactNode]] : [])),
          ]}
        />
        {started && (eventsExplained ? <p className="state-body">{eventsExplained}</p> : events.error ? <RequestError error={events.error} what="events" /> : !events.data ? <LoadingState what="events" /> : <EventsTable events={events.data.events} now={now} />)}
        <ApiEquivalent request={{ method: "GET", path: `/v1/builds/${id}` }} />
      </Expand>
    </>
  );
}

const noLines: LogLine[] = [];
