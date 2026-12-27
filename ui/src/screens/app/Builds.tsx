import { useState, type ReactNode } from "react";
import { ApiError, apiFetch, apiList, type NetworkError } from "../../api/client";
import type { Build, BuildPhase, Component, RuntimeEvent } from "../../api/types";
import { ActionConfirm } from "../../components/ActionConfirm";
import { ApiEquivalent } from "../../components/ApiEquivalent";
import { AvailabilityGate } from "../../components/Availability";
import { KeyValueList } from "../../components/Data";
import { TextField } from "../../components/Field";
import { Guarded } from "../../components/Guarded";
import { RequestError } from "../../components/RequestError";
import { PageHeader } from "../../components/Shell";
import { SidePanel, WithPanel } from "../../components/SidePanel";
import { Expand, say } from "../../components/Small";
import { EmptyState, LoadingState, Notice } from "../../components/States";
import { findCondition, StatusText, type StatusKind } from "../../components/Status";
import { useOptional } from "../../hooks/useOptional";
import { usePermissions } from "../../hooks/usePermissions";
import { useNow, usePoll } from "../../hooks/usePoll";
import { action, readLogs } from "../../lib/permissions";
import { Link, navigate } from "../../lib/router";
import { formatAge } from "../../lib/time";
import { NotFound } from "../common";
import { EventsTable, Logs } from "./Stream";
import { appPath } from "./data";

const enc = encodeURIComponent;

const phaseKind: Record<BuildPhase, StatusKind> = { Queued: "progress", Running: "progress", Succeeded: "ok", Failed: "error", Cancelled: "unknown" };

/** A build's phase in words; a Build the reconciler hasn't seen yet is queued. */
function PhaseText({ phase }: { phase: BuildPhase | undefined }) {
  const p = phase ?? "Queued";
  return <StatusText kind={phaseKind[p] ?? "unknown"}>{p === "Running" ? "Building" : p}</StatusText>;
}

const done = (b: Build) => b.status.phase === "Succeeded" || b.status.phase === "Failed" || b.status.phase === "Cancelled";

/** "1 min 20 s"; while running, up to now. Empty before it starts. */
export function buildDuration(b: Build, now: Date): string {
  if (!b.status.startedAt) return "";
  const start = Date.parse(b.status.startedAt);
  const end = b.status.finishedAt ? Date.parse(b.status.finishedAt) : now.getTime();
  if (Number.isNaN(start) || Number.isNaN(end)) return "";
  const s = Math.max(0, Math.round((end - start) / 1000));
  return s < 60 ? `${s} s` : `${Math.floor(s / 60)} min ${s % 60} s`;
}

const shortCommit = (c: string | undefined) => (c ? c.slice(0, 12) : "");
const commitRE = /^([0-9a-f]{40}|[0-9a-f]{64})$/;

/**
 * An app's builds (spec 022), newest first. One opens beside the list, or
 * as a page of its own at its address. Greyed out until the builds package
 * is ready.
 */
export function AppBuilds({ project, appId, comp, item, page }: { project: string | undefined; appId: string; comp: Component; item?: string | undefined; page?: string | undefined }) {
  const opt = useOptional("build");
  const now = useNow();
  const id = comp.metadata.id;
  const canWrite = usePermissions({ kind: "Component", id }).can(action("Build", "write"));
  const ready = opt.loaded && comp.spec.source !== undefined;
  const builds = usePoll((s) => (ready ? apiList<Build>(`/v1/components/${enc(id)}/builds`, s) : Promise.resolve([])), 5_000, `builds-${id}-${ready}`);
  const [starting, setStarting] = useState(false);
  const base = appPath(project, appId, id, "builds");
  const open = (b: string | undefined) => navigate(b ? `${base}?item=${enc(b)}` : base);
  const list = builds.data ?? [];

  if (page) {
    const b = list.find((x) => x.metadata.id === page);
    if (builds.error) return <RequestError error={builds.error} what="build" />;
    if (!opt.loaded || !builds.data) return <LoadingState what="the build" />;
    if (!b) return <NotFound />;
    return (
      <>
        <PageHeader title={b.metadata.name} meta={<Link to={base}>All builds</Link>} />
        <BuildDetail b={b} compId={id} configuration={appPath(project, appId, id, project ? "configuration" : "edit")} canWrite={canWrite} onChanged={builds.refresh} />
      </>
    );
  }

  const at = list.findIndex((b) => b.metadata.id === item);
  const current = list[at];
  const auto = findCondition(comp.status.conditions, "AutoBuild");
  const configuration = appPath(project, appId, id, project ? "configuration" : "edit");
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
            <WithPanel
              panel={
                current && (
                  <SidePanel label={`Build ${current.metadata.name}`} at={at} total={list.length} onMove={(to) => open(list[to]!.metadata.id)} onClose={() => open(undefined)} fullPage={`${base}/${enc(current.metadata.id)}`}>
                    <h2 className="section-title mono" translate="no">
                      {current.metadata.name}
                    </h2>
                    <BuildDetail key={current.metadata.id} b={current} compId={id} configuration={configuration} canWrite={canWrite} onChanged={builds.refresh} />
                  </SidePanel>
                )
              }
            >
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
                <BuildTable list={list} current={current?.metadata.id} now={now} onOpen={open} />
              )}
            </WithPanel>
          )}
        </AvailabilityGate>
      )}
      <ApiEquivalent request={{ method: "GET", path: `/v1/components/${id}/builds` }} />
    </>
  );
}

function BuildTable({ list, current, now, onOpen }: { list: Build[]; current: string | undefined; now: Date; onOpen: (id: string) => void }) {
  return (
    <div className="table-wrap">
      <table className="table">
        <caption className="visually-hidden">Builds, newest first</caption>
        <thead>
          <tr>
            <th scope="col">Build</th>
            <th scope="col">State</th>
            <th scope="col">Commit</th>
            <th scope="col">Started</th>
            <th scope="col">Took</th>
          </tr>
        </thead>
        <tbody>
          {list.map((b) => (
            <tr key={b.metadata.id} aria-current={b.metadata.id === current ? "true" : undefined}>
              <td>
                <button type="button" className="link-button mono" onClick={() => onOpen(b.metadata.id)} aria-pressed={b.metadata.id === current}>
                  {b.metadata.name}
                </button>
              </td>
              <td>
                <PhaseText phase={b.status.phase} />
              </td>
              <td className="mono" translate="no">
                {shortCommit(b.status.commit ?? b.spec.commit) || "Newest"}
              </td>
              <td>
                {b.status.startedAt ? (
                  <time dateTime={b.status.startedAt} title={b.status.startedAt}>
                    {formatAge(b.status.startedAt, now)}
                  </time>
                ) : (
                  "Not yet"
                )}
              </td>
              <td>{buildDuration(b, now)}</td>
            </tr>
          ))}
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

const buildEndWords: Record<string, string> = {
  idle: "The stream stopped after 5 minutes without a new line.",
  ended: "The build finished.",
  error: "The platform failed part-way through, so some lines may be missing.",
};

/** A 410 is an expired run, or one that never ran: words, not an error. */
function explainBuildRead(err: ApiError | NetworkError): string | undefined {
  if (!(err instanceof ApiError)) return undefined;
  if (err.status === 410) return err.title === "logs expired" ? "Logs expired: a build's logs and events are kept for an hour after it ends." : "This build never ran, so it has no logs or events.";
  if (err.status === 409) return "The build hasn't started yet. Its logs appear once it's running.";
  return undefined;
}

/** Why a build stopped, from the step that failed. What the step itself said is in the log. */
function WhyFailed({ step, configuration }: { step: string; configuration: string }) {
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
        <p>The image couldn't be built. The end of the log says why.</p>
      )}
    </Notice>
  );
}

function BuildDetail({ b, compId, configuration, canWrite, onChanged }: { b: Build; compId: string; configuration: string; canWrite: boolean | undefined; onChanged: () => void }) {
  const now = useNow();
  const id = b.metadata.id;
  const access = usePermissions({ kind: "Component", id: compId });
  const canLogs = access.can(readLogs);
  const [cancelling, setCancelling] = useState(false);
  const started = Boolean(b.status.started);
  const events = usePoll(
    (s) => (started ? apiFetch<{ events: RuntimeEvent[] }>("GET", `/v1/builds/${enc(id)}/events`, undefined, s) : Promise.resolve(undefined)),
    done(b) ? 60_000 : 10_000,
    `build-events-${id}-${started}`,
  );
  const steps = b.status.steps ?? [];
  const failed = steps.find((s) => s.phase === "Failed");
  const eventsExplained = events.error && explainBuildRead(events.error);

  return (
    <>
      <section className="section" aria-label="Result">
        <PhaseText phase={b.status.phase} />
        {failed && <WhyFailed step={failed.name} configuration={configuration} />}
        <KeyValueList
          items={[
            ["Commit", <span className="mono">{b.status.commit ?? b.spec.commit ?? "The branch's head, read when it starts"}</span>],
            ...(b.status.image ? [["Image", <span className="mono">{b.status.image}</span>] as [string, ReactNode]] : []),
            ...(b.status.source ? [["Built from", <span className="mono">{[b.status.source.repository, b.status.source.path, `branch ${b.status.source.branch || "main"}`].filter((x) => x && x !== ".").join(", ")}</span>] as [string, ReactNode]] : []),
            ["Took", buildDuration(b, now) || "Not started"],
            ...(b.spec.cancel && !done(b) ? [["Cancel", "Asked for; the build stops shortly"] as [string, ReactNode]] : []),
          ]}
        />
        {steps.length > 0 && (
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th scope="col">Step</th>
                  <th scope="col">State</th>
                  <th scope="col">Message</th>
                </tr>
              </thead>
              <tbody>
                {steps.map((st) => (
                  <tr key={st.name}>
                    <td className="mono">{st.name}</td>
                    <td>
                      <PhaseText phase={st.phase} />
                    </td>
                    <td>{st.message ?? ""}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        {cancelling ? (
          <ActionConfirm<Build>
            label={`Cancel ${b.metadata.name}`}
            request={{ method: "POST", path: `/v1/builds/${id}/cancel` }}
            confirm="Cancel build"
            busyLabel="Cancelling…"
            onDone={() => (setCancelling(false), onChanged())}
            onCancel={() => setCancelling(false)}
          >
            <p>Stop this build? What's running now is unchanged.</p>
          </ActionConfirm>
        ) : (
          !done(b) &&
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
        <ApiEquivalent request={{ method: "GET", path: `/v1/builds/${id}` }} />
      </section>

      {!started ? (
        <section className="section" aria-labelledby="bd-logs">
          <h2 id="bd-logs" className="section-title">
            Logs
          </h2>
          <p className="state-body">{done(b) ? "This build never ran, so it has no logs or events." : "The build hasn't started yet. Its logs appear once it's running."}</p>
        </section>
      ) : (
        <Logs
          idPrefix="bd"
          path={`/v1/builds/${enc(id)}/logs`}
          allowed={canLogs}
          intro="The newest 100 lines from each step."
          endWords={buildEndWords}
          canFollow={!done(b)}
          explain={explainBuildRead}
          reloadKey={b.status.phase}
        />
      )}

      {started && (
        <Expand title="Events">
          {eventsExplained ? (
            <p className="state-body">{eventsExplained}</p>
          ) : events.error ? (
            <RequestError error={events.error} what="events" />
          ) : !events.data ? (
            <LoadingState what="events" />
          ) : (
            <EventsTable events={events.data.events} now={now} />
          )}
        </Expand>
      )}
    </>
  );
}
