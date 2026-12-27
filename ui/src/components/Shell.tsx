import { createContext, lazy, Suspense, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { apiFetch, apiList } from "../api/client";
import type { AlertSummary, Application, Component, Environment, Project } from "../api/types";
import { useAfterWrites, usePoll } from "../hooks/usePoll";
import { applicationPath, componentPath, placeOf, projectPath, thingOf, type Place, type Thing } from "../lib/addresses";
import { bellCounts, bellLabel } from "../lib/alerts";
import { entryPath, isCurrent, kindOf, menus, settingsTabs, tabOf, type Entry } from "../lib/menus";
import { Link, useLocation } from "../lib/router";
import { EnvironmentSwitch, ProjectSwitch } from "./EnvironmentSwitch";
import { Icon } from "./Icon";
import { Initials, Toast } from "./Small";
import { Tabs } from "./Tabs";

const QuickMenu = lazy(() => import("./QuickMenu").then((m) => ({ default: m.QuickMenu })));

/** What the frame tells a page's header: where a page outside a Project puts its path, and a line to show under the name. */
const Frame = createContext<{ slot: HTMLElement | null; note: string }>({ slot: null, note: "" });

const enc = encodeURIComponent;
/** Each kind's list, as the way back from one of them. */
const thingLists: Record<Thing["kind"], string> = { secret: "All secrets", node: "All nodes" };
/** Pages in no menu still say what they are in the top bar. */
const others: Record<string, string> = { applications: "App groups", secrets: "Secrets", volumes: "Volumes", access: "Access control", setup: "Setup" };
const mac = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.userAgent);

/**
 * Shell is the frame of every signed-in page (spec 035 items 29 to 32): one
 * menu, which is the platform's, or that of the Project, Application,
 * Component or Secret that's open, with the way back at its top. waiting is how many
 * approvals wait for a decision. opens says whether an address has a page.
 */
export function Shell({
  path,
  query,
  actor,
  onSignOut,
  banner,
  waiting,
  alerts,
  opens,
  children,
}: {
  path: string;
  query: URLSearchParams;
  /** Who is signed in; undefined if the server didn't say. */
  actor: string | undefined;
  onSignOut: () => void;
  banner?: ReactNode;
  waiting?: string | undefined;
  /** The caller's firing Alerts; undefined while unknown. */
  alerts?: AlertSummary | undefined;
  opens: (path: string) => boolean;
  children: ReactNode;
}) {
  const place = placeOf(path);
  const thing = thingOf(path);
  const here = path + "?" + query;
  const [open, setOpen] = useState(false); // the menu, on a small screen
  const [quick, setQuick] = useState(false);
  const [slot, setSlot] = useState<HTMLElement | null>(null);
  const names = useNames(place, thing);
  const side = useRef<HTMLElement>(null);
  const opener = useRef<HTMLButtonElement>(null);
  useEffect(() => setOpen(false), [here]);
  useEffect(() => {
    if (open) side.current?.querySelector("a")?.focus();
  }, [open]);
  // A window made wider shows the menu beside the page again, so it isn't left open for the next narrow one.
  useEffect(() => {
    const narrow = window.matchMedia?.("(max-width: 720px)");
    const widened = () => !narrow?.matches && setOpen(false);
    narrow?.addEventListener("change", widened);
    return () => narrow?.removeEventListener("change", widened);
  }, []);
  useEffect(() => {
    const keys = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === "k") {
        e.preventDefault();
        // Never over a question that's waiting for its answer.
        setQuick((q) => q || !document.querySelector("dialog[open]"));
      } else if (e.key === "Escape" && side.current?.classList.contains("side--open")) {
        setOpen(false);
        opener.current?.focus();
      }
    };
    document.addEventListener("keydown", keys);
    return () => document.removeEventListener("keydown", keys);
  }, []);

  const groups = menus[thing?.kind ?? (place ? kindOf(place) : "platform")].map((g) => g.filter((e) => opens(entryPath(e, place, thing)))).filter((g) => g.length > 0);
  const current = groups.flat().find((e) => isCurrent(e, path, place, thing));
  // The pages of Settings have each other in reach.
  const tab = place && !thing ? tabOf(place) : undefined;
  const person = actor?.replace(/^person:/, "") ?? "";
  const firing = bellCounts(alerts).reduce((n, c) => n + c.count, 0);
  const note = place && !thing && query.get("env") && current && !(tab ?? current).follows && names.envs.length > 1 ? "This page covers all environments." : "";
  const frame = useMemo(() => ({ slot, note }), [slot, note]);

  return (
    <div className="shell">
      <a className="skip-link" href="#main">
        Skip to content
      </a>
      <nav ref={side} className={open ? "side side--open" : "side"} id="menu" aria-label="Menu" onClick={(e) => (e.target as Element).closest("a") && setOpen(false)}>
        <Link className="side-brand" to="/">
          <Icon name="layers" size={18} />
          Serendip
        </Link>
        {thing && (
          <div className="side-scope">
            <Link className="side-back" to={thing.list}>
              <Icon name="previous" /> {thingLists[thing.kind]}
            </Link>
          </div>
        )}
        {place && !thing && (
          <div className="side-scope">
            {kindOf(place) === "project" ? (
              <>
                <Link className="side-back" to="/projects">
                  <Icon name="previous" /> All projects
                </Link>
                <ProjectSwitch place={place} projects={names.projects} />
              </>
            ) : (
              <Link className="side-back" to={projectPath(place.project)}>
                <Icon name="previous" /> {names.project || "The project"}
              </Link>
            )}
            <EnvironmentSwitch path={path} query={query} project={names.projects.find((p) => p.metadata.id === place.project)} envs={names.envs} />
          </div>
        )}
        {groups.map((g) => (
          <ul key={g[0]!.label} className="side-group">
            {g.map((e) => (
              <li key={e.label}>
                <MenuEntry entry={e} to={entryPath(e, place, thing)} current={e === current} {...(place || thing ? {} : countOf(e, firing, waiting))} />
              </li>
            ))}
          </ul>
        ))}
        <div className="side-foot">
          {person && <Initials name={person} kind="person" />}
          <span className="side-person" title={person}>
            {person && <span className="visually-hidden">Signed in as </span>}
            {person}
          </span>
          <button type="button" className="link-button" onClick={onSignOut}>
            Sign out
          </button>
        </div>
      </nav>
      {open && <div className="side-veil" onClick={() => setOpen(false)} />}

      <div className="work">
        <div className="top">
          <button ref={opener} type="button" className="icon-button menu-button" aria-label="Menu" aria-expanded={open} aria-controls="menu" onClick={() => setOpen(!open)}>
            <Icon name="menu" size={20} />
          </button>
          {place ? (
            <Path place={place} names={names} thing={thing} />
          ) : (
            <>
              <div className="path-slot" ref={setSlot} />
              <span className="path-default">{current?.label ?? others[path.split("/")[1] ?? ""] ?? ""}</span>
            </>
          )}
          <div className="top-end">
            {place && firing > 0 && (
              <Link to="/alerts?state=firing" className="bell" aria-label={`Alerts: ${bellLabel(alerts)}`}>
                <Icon name="bell" size={16} /> {firing}
              </Link>
            )}
            <button type="button" className="button go-to" onClick={() => setQuick(true)} aria-keyshortcuts="Control+K Meta+K">
              <Icon name="search" size={16} /> Go to <kbd>{mac ? "⌘ K" : "Ctrl K"}</kbd>
            </button>
          </div>
        </div>
        <main id="main" className="main" tabIndex={-1}>
          {banner}
          <div className="content">
            {place && tab && <Tabs label="Settings" base="" current={tab.to} tabs={settingsTabs[kindOf(place)]!.map((t) => ({ id: t.to, label: t.label, to: entryPath(t, place) }))} />}
            <Frame value={frame}>{children}</Frame>
          </div>
        </main>
      </div>
      {quick && (
        <Suspense fallback={null}>
          <QuickMenu place={place} opens={opens} onClose={() => setQuick(false)} />
        </Suspense>
      )}
      <Toast />
    </div>
  );
}

function countOf(e: Entry, firing: number, waiting: string | undefined): { count?: string; what?: string; urgent?: boolean } {
  if (e.to === "/alerts" && firing > 0) return { count: String(firing), what: "firing", urgent: true };
  if (e.to === "/approvals" && waiting) return { count: waiting, what: "waiting" };
  return {};
}

function MenuEntry({ entry, to, current, count, what, urgent }: { entry: Entry; to: string; current: boolean; count?: string; what?: string; urgent?: boolean }) {
  return (
    <Link to={to} className="side-entry" aria-current={current ? "page" : undefined} aria-label={count ? `${entry.label}, ${count} ${what}` : undefined}>
      <Icon name={entry.icon} size={18} />
      {entry.label}
      {count && <span className={urgent ? "side-count side-count--urgent" : "side-count"}>{count}</span>}
    </Link>
  );
}

interface Names {
  projects: Project[];
  envs: Environment[];
  project: string;
  application: string;
  component: string;
  thing: string;
}

/** The names behind an address, and what its switches offer: only what the caller can read. */
function useNames(p: Place | undefined, thing: Thing | undefined): Names {
  const inside = p !== undefined;
  const projects = usePoll((s) => (inside ? apiList<Project>("/v1/projects", s) : Promise.resolve([])), 60_000, `frame-projects-${inside}`);
  const envs = usePoll((s) => (p ? apiList<Environment>(`/v1/environments?ownerId=${enc(p.project)}`, s) : Promise.resolve([])), 60_000, `frame-envs-${p?.project ?? ""}`);
  const app = usePoll((s) => (p?.application ? apiFetch<Application>("GET", `/v1/applications/${enc(p.application)}`, undefined, s) : Promise.resolve(undefined)), 60_000, `frame-app-${p?.application ?? ""}`);
  const comp = usePoll((s) => (p?.component ? apiFetch<Component>("GET", `/v1/components/${enc(p.component)}`, undefined, s) : Promise.resolve(undefined)), 60_000, `frame-comp-${p?.component ?? ""}`);
  useAfterWrites(projects, envs, app, comp);
  // Outside a Project the page shows its own path.
  const open = p && thing ? `/v1/${thing.kind}s/${enc(thing.id)}` : "";
  const named = usePoll((s) => (open ? apiFetch<{ metadata: { name: string } }>("GET", open, undefined, s) : Promise.resolve(undefined)), 60_000, `frame-thing-${open}`);
  return {
    thing: named.data?.metadata?.name ?? "",
    projects: projects.data ?? [],
    envs: envs.data ?? [],
    project: projects.data?.find((x) => x.metadata.id === p?.project)?.metadata.name ?? "",
    application: app.data?.metadata.name ?? "",
    component: comp.data?.metadata.name ?? "",
  };
}

/** Projects / shop / web, each a link (item 31). The app's group isn't a step on the way: its own pages show it. */
function Path({ place: p, names, thing }: { place: Place; names: Names; thing: Thing | undefined }) {
  const crumbs = [
    { label: "Projects", to: "/projects" },
    { label: names.project || "Project", to: projectPath(p.project) },
  ];
  if (p.application && !p.component) crumbs.push({ label: names.application || "Group", to: applicationPath(p.project, p.application) });
  if (p.component) crumbs.push({ label: names.component || "App", to: componentPath(p.project, p.application!, p.component) });
  if (thing) crumbs.push({ label: names.thing || "Secret", to: thing.base });
  return <Crumbs crumbs={crumbs} atLast={(thing ?? p).section === ""} />;
}

function Crumbs({ crumbs, atLast = false }: { crumbs: Array<{ label: string; to: string }>; atLast?: boolean }) {
  return (
    <nav className="breadcrumb" aria-label="Breadcrumb">
      {crumbs.map((c, i) => (
        <span key={c.to}>
          {i > 0 && <span aria-hidden="true"> / </span>}
          <Link to={c.to} aria-current={atLast && i === crumbs.length - 1 ? "page" : undefined}>
            {c.label}
          </Link>
        </span>
      ))}
    </nav>
  );
}

/** A page's name, state and actions. Outside a Project its crumbs show in the top bar; inside one the frame shows the whole path itself. */
export function PageHeader({ crumbs, title, status, actions, meta }: { crumbs?: Array<{ label: string; to: string }>; title: string; status?: ReactNode; actions?: ReactNode; meta?: ReactNode }) {
  const { slot, note } = useContext(Frame);
  const inside = placeOf(useLocation().path) !== undefined;
  useEffect(() => {
    document.title = `${title} | Serendip`;
  }, [title]);
  return (
    <header className="page-header">
      {crumbs && crumbs.length > 0 && !inside && slot && createPortal(<Crumbs crumbs={crumbs} />, slot)}
      <div className="page-title-row">
        <h1 className="page-title">{title}</h1>
        {status}
        {actions && <div className="page-actions">{actions}</div>}
      </div>
      {meta && <p className="page-meta">{meta}</p>}
      {note && <p className="page-meta">{note}</p>}
    </header>
  );
}
