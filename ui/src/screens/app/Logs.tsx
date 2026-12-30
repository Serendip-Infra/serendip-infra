import { useCallback, useEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import { ApiError, apiFetch, apiList, isShown } from "../../api/client";
import type { Build, Component, InsightsAnswer, LogLine, OverviewDeployment, ProjectOverview, RuntimeEvent, RuntimeObject } from "../../api/types";
import { ApiEquivalent } from "../../components/ApiEquivalent";
import { LineBars, shortTime } from "../../components/charts/LineBars";
import { Icon } from "../../components/Icon";
import { Lines, shortNames } from "../../components/LogView";
import { RequestError } from "../../components/RequestError";
import { copyText, say } from "../../components/Small";
import { WithPanel } from "../../components/SidePanel";
import { LoadingState } from "../../components/States";
import { useOptional } from "../../hooks/useOptional";
import { usePermissions } from "../../hooks/usePermissions";
import { useNow, usePoll } from "../../hooks/usePoll";
import { availability } from "../../lib/health";
import { bars, findLine, lineKey, lineTime, merge, STORED_LATE, telling, toEntries, type Entry, type Level } from "../../lib/logs";
import { withQuery } from "../../lib/oldAddresses";
import { readLogs, readRuntime } from "../../lib/permissions";
import { problemOf } from "../../lib/rollout";
import { currentLocation, href, Link, navigate, useLocation } from "../../lib/router";
import { buildFailed } from "../../lib/stages";
import { noLogs, rangeMs, ranges } from "../Observability";
import { Answer, type Failing } from "./Answer";
import { buildDuration } from "./Builds";
import { useOverview } from "./data";
import { useRunningLines, useStoredLines } from "./logLines";
import { Observed, type ObservedProps, type Place } from "./Observed";

const enc = encodeURIComponent;

/** What happened between the lines. */
type Happened = { at: number; key: string } & ({ kind: "build"; build: Build } | { kind: "deploy"; text: string; bad: boolean } | { kind: "stop"; text: string });
type Row = Entry | Happened;

const levels: Array<{ value: string; label: string }> = [
  { value: "", label: "All levels" },
  { value: "warn", label: "Warnings and errors" },
  { value: "error", label: "Errors only" },
];
const enough = (l: Level, want: string) => want === "" || l === "error" || (want === "warn" && l === "warn");

/** Changes what's shown, in the address: it can be sent, and coming back finds it again. */
function show(change: Record<string, string>) {
  const { path, query: q } = currentLocation();
  for (const [k, v] of Object.entries(change)) if (v) q.set(k, v);
    else q.delete(k);
  navigate(withQuery(path, q), { replace: true });
}

/** Copies this page's address, changed. */
function copyLink(change: Record<string, string>) {
  const { path, query: q } = currentLocation();
  for (const [k, v] of Object.entries(change)) if (v) q.set(k, v);
    else q.delete(k);
  copyText(window.location.origin + href(withQuery(path, q)), "Link copied");
}

/** A line as it's pasted elsewhere: its time, who wrote it, and all of it. */
const asText = (e: Entry) => `${e.time} ${e.instance} ${[e.text, ...e.more].join("\n")}`;
const iso = (at: number) => new Date(at).toISOString();

/**
 * LogsPage: what an app writes in one environment, with its builds, deploys
 * and stops in between (spec 035 item 54). What's shown is in the address.
 */
export function LogsPage(p: ObservedProps) {
  return (
    <Observed {...p} title="Logs" section="logs">
      {(at) => <LogsAt key={at.id} at={at} project={p.project} appId={p.app.metadata.id} comp={p.comp} />}
    </Observed>
  );
}

function LogsAt({ at, project, appId, comp }: { at: Place; project: string; appId: string; comp: Component }) {
  const allowed = usePermissions({ kind: "Deployment", id: at.id }).can(readLogs);
  const opt = useOptional("observability");
  if (allowed === false) return <p className="state-body">{noLogs}</p>;
  if (allowed === undefined || !opt.loaded) return <LoadingState what="logs" />;
  return <Page at={at} project={project} appId={appId} comp={comp} stored={availability(opt.readiness) === "ready"} />;
}

function Page({ at, project, appId, comp, stored: canStored }: { at: Place; project: string; appId: string; comp: Component; stored: boolean }) {
  const { query } = useLocation();
  const range = ranges.find((r) => r.value === query.get("range"))?.value ?? "1h";
  const level = levels.find((l) => l.value === query.get("level"))?.value ?? "";
  const source = query.get("source") ?? "";
  const wantedLine = query.get("line") ?? undefined;
  const span = spanOf(query.get("from"), query.get("to"));

  // Typing narrows what's here at once; the address and the search of older lines follow a moment later.
  const [text, setText] = useState(query.get("q") ?? "");
  const q = query.get("q") ?? "";
  useEffect(() => {
    if (text.trim() === q) return;
    const id = setTimeout(() => show({ q: text.trim() }), 350);
    return () => clearTimeout(id);
  }, [text, q]);

  const [live, setLive] = useState(!span && !wantedLine);
  const [opened, setOpened] = useState<number>(() => Date.now()); // when the range was last chosen
  const [pausedAt, setPausedAt] = useState<number>();
  const now = useNow().getTime();
  // A time chosen in the bars narrows the range; a linked line's, or one before the range, is a range of its own.
  const apart = span !== undefined && (wantedLine !== undefined || span.from < opened - rangeMs(range));
  const until = apart ? Math.min(span.to, opened) : undefined;
  const from = apart ? span.from : opened - rangeMs(range);
  const end = apart ? span.to : Math.max(opened, pausedAt ?? now);
  const pause = useCallback(() => {
    setLive(false);
    setPausedAt(Date.now());
  }, []);
  function resume() {
    if (span || wantedLine) show({ from: "", to: "", line: "" });
    setOpen(undefined);
    setGo(undefined);
    if (apart) setOpened(Date.now());
    setPausedAt(undefined);
    setLive(true);
  }

  const base = `/v1/deployments/${enc(at.id)}/logs`;
  const running = useRunningLines(base, { allowed: true, live, from, tail: canStored ? 200 : 1000, skip: until !== undefined && until < opened - 60_000 && canStored, onStop: pause });
  const kept = useStoredLines(base, { on: canStored, from, to: until, q: "" });
  // What wasn't read yet is searched by the server.
  const found = useStoredLines(base, { on: canStored && q !== "" && kept.more, from, to: until, q });
  const older = found.read && q !== "" ? found : kept;

  const lines = useMemo(() => merge(older.lines, running.lines ?? []), [older.lines, running.lines]);
  const appEntries = useMemo(() => toEntries(lines), [lines]);
  const name = useMemo(() => shortNames(lines), [lines]);

  const overview = useOverview(project);
  const cell = overview.data?.deployments.find((d) => d.id === at.id);
  const happened = useHappened(project, at, comp, cell, overview.data);
  const builds = happened.builds;
  const builtLines = useBuildLines(source === "build" ? builds.filter((b) => b.status.startedAt && Date.parse(b.status.finishedAt ?? iso(now)) >= from).slice(0, 3) : []);

  const first = apart ? from : Math.max(from, end - rangeMs(range));
  const words = text.trim().toLowerCase();
  const matching = useMemo(() => {
    const has = (e: Entry) => words === "" || e.text.toLowerCase().includes(words) || e.more.some((m) => m.toLowerCase().includes(words));
    return [...(source === "build" ? [] : appEntries), ...(source === "app" ? [] : builtLines.entries)].filter((e) => e.at >= from && has(e) && enough(e.level, level));
  }, [appEntries, builtLines.entries, source, words, level, from]);
  const rows = useMemo(() => {
    const between = happened.rows.filter((h) => {
      if (words !== "" || h.at < from || h.at > end + 60_000) return false;
      if (source !== "" && (h.kind === "build") !== (source === "build")) return false;
      return level === "" || h.kind === "stop" || (h.kind === "deploy" ? h.bad : h.build.status.phase === "Failed");
    });
    const all: Row[] = [...matching, ...between].sort((a, b) => a.at - b.at);
    return span ? all.filter((r) => r.at >= span.from && r.at <= span.to) : all;
  }, [matching, happened.rows, words, source, level, from, end, span?.from, span?.to]);

  const listed = useMemo(() => rows.filter((r) => r.kind === "line"), [rows]);

  // The line that's open, and one to go to.
  const [open, setOpen] = useState<Entry>();
  const [go, setGo] = useState<{ item: Row }>();
  const linked = useRef(wantedLine);
  const reads = useRef(0);
  const [missing, setMissing] = useState<string>();
  useEffect(() => {
    if (!linked.current) return;
    const e = findLine([...appEntries, ...builtLines.entries], linked.current);
    if (e) {
      linked.current = undefined;
      setOpen(e);
      setGo({ item: e });
    } else if (running.lines && (!canStored || kept.read) && !kept.busy && happened.read && !builtLines.busy) {
      // More was written after it than is read at once: end the time just after it, and look again.
      const soon = lineTime(linked.current) + STORED_LATE;
      if (kept.more && span && span.to > soon) return show({ to: iso(soon) });
      // Still more: a burst of lines. Read on, up to 12,000 of them.
      if (kept.more && reads.current++ < 5) return kept.readMore();
      linked.current = undefined;
      setMissing(kept.more ? "That line is further back than what was read." : "That line isn't kept any more. These are the ones around it.");
    }
  }, [appEntries, builtLines.entries, running.lines, kept.read, kept.busy, canStored, happened.read, builtLines.busy]);
  function look(e: Entry) {
    pause();
    setOpen(e);
    setGo({ item: e });
  }
  /** Everything around it: the filters go, and the line stays. */
  function around(e: Entry) {
    setText("");
    // A build's lines are shown once it's open, and what's older than the range has a time of its own.
    if (e.source === "build" && failing?.build && !builtLines.has(failing.build)) builtLines.toggle(failing.build);
    show({ q: "", level: "", source: "", ...(e.at < from ? { from: iso(e.at - 5 * 60_000), to: iso(e.at + 5 * 60_000) } : apart ? {} : { from: "", to: "" }) });
    look(e);
  }

  const failing = useFailing(at, comp, cell, builds[0]);
  // ?why=1 opens the answer at once: the app's own page links here with it.
  const [asked, setAsked] = useState(query.get("why") === "1");
  const askedBuild = asked ? failing?.build : undefined;
  useEffect(() => {
    if (askedBuild) builtLines.read(askedBuild);
  }, [askedBuild, builtLines.read]);
  function closeAnswer() {
    setAsked(false);
    if (query.has("why")) show({ why: "" });
  }
  const search = useRef<HTMLInputElement>(null);
  useEffect(() => {
    const keys = (e: globalThis.KeyboardEvent) => {
      if (e.key !== "/" || e.ctrlKey || e.metaKey || e.altKey || document.querySelector("dialog[open]") || (e.target as Element).closest?.("input, select, textarea")) return;
      e.preventDefault();
      search.current?.focus();
    };
    document.addEventListener("keydown", keys);
    return () => document.removeEventListener("keydown", keys);
  }, []);

  const filtered = text.trim() !== "" || level !== "" || source !== "" || (span !== undefined && !apart);
  const clear = () => {
    setText("");
    show({ q: "", level: "", source: "", from: "", to: "", line: "" });
  };
  const wide = typeof window.matchMedia !== "function" || !window.matchMedia("(max-width: 720px)").matches;
  const parts = bars(matching, first, Math.max(end, first + 1_000), wide ? 60 : 30);
  const readFrom = older.more ? (older.lines[0] ? Date.parse(older.lines[0].time) : end) : first;
  const loading = running.lines === undefined && !running.error && !kept.read;
  const note = running.note ?? missing;

  return (
    <WithPanel fill panel={asked && failing && <Answer project={project} appId={appId} comp={comp} at={at} cell={cell} overview={overview.data} refresh={overview.refresh} failing={failing} lines={failing.build !== undefined ? telling(builtLines.of(failing.build)) : telling(appEntries, failing.instances)} onLine={around} onClose={closeAnswer} />}>
      {failing && (
        <section className="problem problem--row" aria-label="What's wrong">
          <div>
            <p className="problem-what">{failing.what}</p>
            {failing.meanwhile && <p>{failing.meanwhile}</p>}
          </div>
          {!asked && (
            <button type="button" className="button" onClick={() => setAsked(true)}>
              Why did it fail?
            </button>
          )}
        </section>
      )}
      <div className="log-filters">
        <div className="log-find">
          <Icon name="search" size={18} />
          <input ref={search} type="search" className="input" placeholder="Find in logs" aria-label="Find in logs" maxLength={256} value={text} onChange={(e) => setText(e.target.value)} />
          <kbd aria-hidden="true">/</kbd>
        </div>
        <Pick label="Level" value={level} options={levels} onChange={(v) => show({ level: v })} />
        {comp.spec.source && (
          <Pick
            label="Source"
            value={source}
            options={[
              { value: "", label: "App and builds" },
              { value: "app", label: "App" },
              { value: "build", label: "Builds" },
            ]}
            onChange={(v) => show({ source: v })}
          />
        )}
        <Pick
          label="Time"
          value={range}
          options={ranges}
          onChange={(v) => {
            setOpened(Date.now());
            setPausedAt(undefined);
            setOpen(undefined);
            setGo(undefined);
            show({ range: v === "1h" ? "" : v, from: "", to: "", line: "" });
          }}
        />
        {span && (
          <button type="button" className="button" aria-label={`Show all times, not only ${shortTime(span.from)} to ${shortTime(span.to)}`} onClick={() => (apart && setOpened(Date.now()), show({ from: "", to: "", line: "" }))}>
            {shortTime(span.from)} to {shortTime(span.to)} <Icon name="close" size={16} />
          </button>
        )}
        <button type="button" className={live ? "button log-live log-live--on" : "button log-live"} aria-pressed={live} title={live ? "New lines appear as they're written" : "Show new lines as they're written"} onClick={() => (live ? pause() : resume())}>
          <span className="log-dot" aria-hidden="true" />
          {live ? "Live" : "Paused"}
        </button>
        <button type="button" className="button" disabled={listed.length === 0} title="Copy the lines listed below" onClick={() => copyText(listed.map(asText).join("\n"), listed.length === 1 ? "1 line copied" : `${listed.length.toLocaleString("en")} lines copied`)}>
          Copy logs
        </button>
      </div>
      <LineBars bars={parts} readFrom={readFrom} chosen={apart ? undefined : span} now={!apart && pausedAt === undefined} onChoose={(b) => (b ? (pause(), show({ from: iso(b.from), to: iso(b.to) })) : show({ from: "", to: "" }))} />
      <div className="log-state">
        <p className="field-hint" role="status">
          {note ?? (older.busy ? "Reading older lines…" : older.more ? `Read back to ${shortTime(readFrom)}.` : !canStored ? "Only what runs now: older lines need a package." : "")}
          {!note && !canStored && !older.busy && (
            <>
              {" "}
              <Link to="/packages">Packages</Link>
            </>
          )}
        </p>
        {older.more && !older.busy && (
          <button type="button" className="link-button" onClick={older.readMore}>
            Read older lines
          </button>
        )}
      </div>
      {running.error && !running.lines?.length && !kept.lines.length ? (
        <RequestError error={running.error} what="logs" />
      ) : loading ? (
        <LoadingState what="logs" />
      ) : rows.length === 0 ? (
        <div className="state">
          <p className="state-title">{filtered ? "No lines match." : "It wrote nothing in this time."}</p>
          {filtered && (
            <button type="button" className="button" onClick={clear}>
              Clear the filters
            </button>
          )}
        </div>
      ) : (
        <Lines
          // Other filters are another list, which starts at its end.
          key={[words, level, source, range, span?.from, builtLines.open].join("|")}
          className="log log--fill"
          items={rows}
          label="Log lines"
          following
          newestLast
          go={go && rows.includes(go.item) ? go : undefined}
          row={(r) =>
            r.kind === "line" ? (
              <LineRow e={r} from={r.source === "build" ? "build" : name(r.instance)} words={words} open={r === open} filtered={filtered} onOpen={() => (r === open ? setOpen(undefined) : (pause(), setOpen(r)))} onAround={() => around(r)} />
            ) : (
              <Between r={r} onBuild={(id) => builtLines.toggle(id)} shown={r.kind === "build" && builtLines.has(r.build.metadata.id)} />
            )
          }
        />
      )}
      <ApiEquivalent request={{ method: "GET", path: canStored ? `/v1/deployments/${at.id}/logs/search?from=${iso(from)}${q ? `&q=${enc(q)}` : ""}` : `/v1/deployments/${at.id}/logs?follow=true` }} />
    </WithPanel>
  );
}

function spanOf(from: string | null, to: string | null): { from: number; to: number } | undefined {
  const a = Date.parse(from ?? "");
  const b = Date.parse(to ?? "");
  return a < b ? { from: a, to: b } : undefined;
}

function Pick({ label, value, options, onChange }: { label: string; value: string; options: Array<{ value: string; label: string }>; onChange: (v: string) => void }) {
  return (
    <select className="input" aria-label={label} value={value} onChange={(e) => onChange(e.target.value)}>
      {options.map((o) => (
        <option key={o.value} value={o.value}>
          {o.label}
        </option>
      ))}
    </select>
  );
}

/** What was searched for, marked where it is. */
function Marked({ text, words }: { text: string; words: string }) {
  const i = words ? text.toLowerCase().indexOf(words) : -1;
  if (i < 0) return text;
  return (
    <>
      {text.slice(0, i)}
      <mark>{text.slice(i, i + words.length)}</mark>
      {text.slice(i + words.length)}
    </>
  );
}

const time = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23" });

function LineRow({ e, from, words, open, filtered, onOpen, onAround }: { e: Entry; from: string; words: string; open: boolean; filtered: boolean; onOpen: () => void; onAround: () => void }) {
  function keys(ev: KeyboardEvent<HTMLButtonElement>) {
    if (ev.key === "Escape" && open) {
      ev.stopPropagation();
      return onOpen();
    }
    const by = { ArrowDown: 1, ArrowUp: -1 }[ev.key];
    if (!by) return;
    ev.preventDefault();
    const all = [...(ev.currentTarget.closest("[role=log]")?.querySelectorAll<HTMLElement>(".log-row") ?? [])];
    all[all.indexOf(ev.currentTarget) + by]?.focus();
  }
  // A link to a line holds the time around it, so it's found again when it's no longer in the last hour.
  const link = () => copyLink({ why: "", line: lineKey(e), from: iso(e.at - 5 * 60_000), to: iso(e.at + 5 * 60_000), q: "", level: "", source: e.source === "build" ? "build" : "" });
  return (
    <div>
      <button type="button" className={`log-row${e.level ? ` log-row--${e.level}` : ""}`} aria-expanded={open} onClick={onOpen} onKeyDown={keys}>
        <time dateTime={e.time} title={e.time}>
          {time.format(e.at)}
        </time>
        {from && <span className="log-from">{from}</span>}
        <span className="log-words">
          {e.level === "error" && <span className="visually-hidden">Error: </span>}
          <Marked text={open ? [e.text, ...e.more].join("\n") : e.text} words={words} />
          {!open && e.more.length > 0 && <span className="log-from"> +{e.more.length} lines</span>}
        </span>
      </button>
      {open && (
        <div className="log-more">
          <span>{new Date(e.at).toLocaleString()}</span>
          <span translate="no">{e.instance}</span>
          <button type="button" className="button" onClick={() => copyText(asText(e), "Line copied")}>
            Copy line
          </button>
          <button type="button" className="button" onClick={link}>
            Copy link to this line
          </button>
          {filtered && (
            <button type="button" className="button" onClick={onAround}>
              Show the lines around it
            </button>
          )}
        </div>
      )}
    </div>
  );
}

function Between({ r, shown, onBuild }: { r: Happened; shown: boolean; onBuild: (id: string) => void }) {
  const at = <time dateTime={iso(r.at)}>{time.format(r.at)}</time>;
  if (r.kind !== "build")
    return (
      <div className={r.kind === "stop" || r.bad ? "log-between log-between--bad" : "log-between"}>
        <Icon name={r.kind === "stop" || r.bad ? "error" : "delivery"} size={16} />
        {at}
        <span>{r.text}</span>
      </div>
    );
  const b = r.build;
  const failed = b.status.phase === "Failed";
  const took = buildDuration(b, new Date());
  const word = failed ? "failed" : b.status.phase === "Succeeded" ? "succeeded" : b.status.phase === "Cancelled" ? "was cancelled" : "is running";
  return (
    <div className={failed ? "log-between log-between--bad" : "log-between"}>
      <Icon name={failed ? "error" : "build"} size={16} />
      {at}
      <span>
        The build{b.status.commit && ` of ${b.status.commit.slice(0, 7)}`} {word}
        {took && word !== "is running" && ` after ${took}`}
      </span>
      {b.status.started && (
        <button type="button" className="button" aria-expanded={shown} onClick={() => onBuild(b.metadata.id)}>
          {shown ? "Hide its lines" : "Show its lines"}
        </button>
      )}
    </div>
  );
}

/** The builds, deploys and stops of the app here. What can't be read is left out: the lines don't depend on it. */
function useHappened(project: string, at: Place, comp: Component, cell: OverviewDeployment | undefined, overview: ProjectOverview | undefined): { rows: Happened[]; builds: Build[]; /** The builds are known, or can't be. */ read: boolean } {
  const id = comp.metadata.id;
  const source = Boolean(comp.spec.source);
  const builds = usePoll((s) => (source ? apiList<Build>(`/v1/components/${enc(id)}/builds`, s) : Promise.resolve([])), 10_000, `log-builds-${id}-${source}`);
  const [since] = useState(() => iso(Date.now() - 3 * 86_400_000).slice(0, 10));
  const delivery = usePoll((s) => apiFetch<InsightsAnswer>("GET", `/v1/insights/delivery?project=${enc(project)}&environment=${enc(at.env.id)}&from=${since}`, undefined, s), 30_000, `log-deploys-${at.env.id}`);
  const canRead = usePermissions({ kind: "Deployment", id: at.id }).can(readRuntime);
  const events = usePoll((s) => (canRead ? apiFetch<{ events: RuntimeEvent[] | null }>("GET", `/v1/deployments/${enc(at.id)}/events`, undefined, s) : Promise.resolve(undefined)), 10_000, `log-events-${at.id}-${canRead}`);

  // A row is the same object until what it says changes, so it stays put on screen.
  const cache = useRef(new Map<string, { text: string; row: Happened }>());
  return useMemo(() => {
    const versions = new Map<string, number>();
    for (const d of overview?.deployments ?? [])
      if (d.component === id) {
        for (const r of [d.rollingOut, ...(d.history ?? [])]) if (r?.version) versions.set(r.release, r.version);
        if (d.release && d.version) versions.set(d.release, d.version);
      }
    const word = (release: string | undefined) => (release && versions.has(release) ? `Version ${versions.get(release)}` : "A new version");
    const out: Happened[] = [];
    for (const b of builds.data ?? []) {
      const t = Date.parse(b.status.startedAt ?? b.metadata.createdAt);
      if (!Number.isNaN(t)) out.push({ kind: "build", at: t, key: `build-${b.metadata.id}`, build: b });
    }
    const records = Array.isArray(delivery.data?.applications) ? delivery.data.applications.flatMap((a) => a.records ?? []).filter((r) => r.component.id === id) : undefined;
    for (const r of records ?? []) {
      const ready = r.readyAt && Date.parse(r.readyAt);
      const failed = !ready && r.failedAt && Date.parse(r.failedAt);
      const t = ready || failed || Date.parse(r.requestedAt);
      out.push({ kind: "deploy", at: t, key: `deploy-${r.id}`, bad: Boolean(failed), text: `${word(r.release ?? r.requestedRelease)} ${ready ? "runs" : failed ? "didn't start" : "was asked for"}` });
    }
    if (!records && cell?.releasedAt) out.push({ kind: "deploy", at: Date.parse(cell.releasedAt), key: `deploy-${cell.release}`, bad: false, text: `${word(cell.release)} was deployed` });
    for (const e of events.data?.events ?? []) {
      if (e.type !== "Warning" || !["BackOff", "OOMKilling", "Unhealthy", "FailedScheduling"].includes(e.reason)) continue;
      const times = (e.count ?? 0) > 1 ? ` (${e.count} times)` : "";
      const text = e.reason === "BackOff" ? (/pull/i.test(e.message) ? "Its image can't be downloaded" : "It stopped, and is being started again") : e.reason === "OOMKilling" ? "It ran out of memory and was stopped" : e.reason === "Unhealthy" ? "It didn't answer its health check" : "No machine has room for it";
      out.push({ kind: "stop", at: Date.parse(e.time), key: `event-${e.objectName}-${e.reason}-${e.message}`, text: text + times });
    }
    return {
      builds: builds.data ?? [],
      read: !builds.loading,
      rows: out.map((row) => {
        const text = JSON.stringify(row);
        const had = cache.current.get(row.key);
        if (had?.text === text) return had.row;
        cache.current.set(row.key, { text, row });
        return row;
      }),
    };
  }, [builds.data, builds.loading, delivery.data, events.data, overview, cell, id]);
}

const none: Entry[] = [];

/** The lines of the builds that were opened, and of those the filter asks for. */
function useBuildLines(wanted: Build[]) {
  const [chosen, setChosen] = useState<Record<string, boolean>>({});
  const [got, setGot] = useState<Record<string, LogLine[]>>({});
  const asked = useRef(new Set<string>());
  const ids = [...new Set([...wanted.map((b) => b.metadata.id).filter((id) => chosen[id] !== false), ...Object.keys(chosen).filter((id) => chosen[id])])].sort();
  const open = ids.join();
  const read = useCallback((id: string) => {
    if (asked.current.has(id)) return;
    asked.current.add(id);
    apiFetch<{ lines: LogLine[] | null }>("GET", `/v1/builds/${enc(id)}/logs?tailLines=1000`)
      .then((r) => setGot((g) => ({ ...g, [id]: r.lines ?? [] })))
      .catch((err: unknown) => {
        if (!isShown(err)) throw err;
        asked.current.delete(id);
        setChosen((c) => ({ ...c, [id]: false }));
        say(err instanceof ApiError && err.status === 404 ? "That build's lines aren't kept any more" : "That build's lines can't be read now");
      });
  }, []);
  useEffect(() => (open ? open.split(",") : []).forEach(read), [open, read]);
  const entries = useMemo(() => {
    const all = open ? open.split(",").flatMap((id) => (got[id] ? toEntries(got[id], "build") : [])) : [];
    return all.length > 0 ? all : none;
  }, [open, got]);
  return {
    entries,
    open,
    busy: ids.some((id) => !got[id]),
    read,
    /** One build's lines, also while the list doesn't show them. */
    of: (id: string) => (got[id] ? toEntries(got[id], "build") : none),
    has: (id: string) => ids.includes(id),
    toggle: (id: string) => setChosen((c) => ({ ...c, [id]: !ids.includes(id) })),
  };
}

/** What's wrong now, in the words of the app's own page: how it runs, or that its last build failed. */
function useFailing(at: Place, comp: Component, cell: OverviewDeployment | undefined, last: Build | undefined): Failing | undefined {
  const canRead = usePermissions({ kind: "Deployment", id: at.id }).can(readRuntime);
  const objects = usePoll((s) => (canRead ? apiFetch<{ objects: RuntimeObject[] }>("GET", `/v1/deployments/${enc(at.id)}/runtime`, undefined, s) : Promise.resolve(undefined)), 10_000, `app-runtime-${at.id}-${canRead}`);
  const problem = cell && problemOf(cell, objects.data?.objects);
  const instances = (objects.data?.objects ?? []).filter((o) => o.kind === "Pod" && o.health !== "Healthy").map((o) => o.name);
  if (problem) return { what: problem.what, instances, ...(problem.meanwhile ? { meanwhile: problem.meanwhile } : {}), ...(problem.port || problem.image ? { configuration: true } : {}) };
  if (buildFailed(comp) || last?.status.phase === "Failed") return { what: "The last build failed.", meanwhile: cell?.version ? `Version ${cell.version} keeps running.` : "Nothing was deployed.", build: last?.metadata.id ?? "" };
  return undefined;
}
