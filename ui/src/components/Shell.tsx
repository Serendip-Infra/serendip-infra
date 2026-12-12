import type { ReactNode } from "react";
import type { AlertSummary } from "../api/types";
import { bellCounts, bellLabel, severityWord } from "../lib/alerts";
import { Link } from "../lib/router";
import { Icon } from "./Icon";

const nav: Array<{ label: string; to?: string }> = [
  { label: "Overview", to: "/" },
  { label: "Projects", to: "/projects" },
  { label: "Applications", to: "/applications" },
  { label: "Secrets", to: "/secrets" },
  { label: "Incidents", to: "/incidents" },
  { label: "Approvals", to: "/approvals" },
  { label: "Costs", to: "/costs" },
  { label: "Platform", to: "/platform" },
  { label: "Nodes", to: "/nodes" },
  { label: "Packages", to: "/packages" },
  { label: "Settings", to: "/settings/notifications" },
  // Shown so the shape of the product is honest, never as a working link
  // (constitution 6, spec 016 "labelled, not mocked").
  { label: "Volumes" },
];

/**
 * Shell is the frame of every signed-in page. waiting is how many approvals
 * wait for a decision, shown beside Approvals in words.
 */
export function Shell({
  path,
  actor,
  onSignOut,
  banner,
  waiting,
  alerts,
  children,
}: {
  path: string;
  actor?: string;
  onSignOut?: () => void;
  banner?: ReactNode;
  waiting?: string | undefined;
  /** The caller's firing Alerts, for the top bar's bell; undefined while unknown. */
  alerts?: AlertSummary | undefined;
  children: ReactNode;
}) {
  const section = path === "/" ? "/" : "/" + (path.split("/")[1] ?? "");
  return (
    <div className="shell">
      <a className="skip-link" href="#main">
        Skip to content
      </a>
      <nav className="rail" aria-label="Primary">
        <div className="rail-brand">
          <Icon name="layers" size={18} />
          <span>Serendip</span>
        </div>
        {nav.map((item) =>
          item.to ? (
            <Link key={item.label} to={item.to} aria-current={section === (item.to === "/" ? "/" : "/" + (item.to.split("/")[1] ?? "")) ? "page" : undefined}>
              {item.label}
              {item.to === "/approvals" && waiting && ` (${waiting} waiting)`}
            </Link>
          ) : (
            <span key={item.label} className="rail-item rail-item--unavailable">
              {item.label} (not available yet)
            </span>
          ),
        )}
        {actor && (
          <div className="rail-foot">
            <span>Signed in as {actor.replace(/^person:/, "")}</span>
            {onSignOut && (
              <button type="button" onClick={onSignOut}>
                Sign out
              </button>
            )}
          </div>
        )}
      </nav>
      <div className="main">
        <div className="topbar">
          <Bell summary={alerts} current={section === "/alerts"} />
        </div>
        {banner}
        <main id="main" className="content" tabIndex={-1}>
          {children}
        </main>
      </div>
    </div>
  );
}

/**
 * Bell: firing Alerts by severity, in words, linking to the Alerts page
 * (spec 024 plan decision 14). Counts only what the caller can read.
 */
export function Bell({ summary, current }: { summary: AlertSummary | undefined; current: boolean }) {
  const counts = bellCounts(summary);
  return (
    <Link to="/alerts?state=firing" className="bell" aria-current={current ? "page" : undefined} aria-label={summary ? `Alerts: ${bellLabel(summary)}` : "Alerts"}>
      <Icon name="bell" size={16} />
      <span aria-hidden="true">
        {!summary ? "Alerts" : counts.length === 0 ? "No alerts firing" : counts.map((c) => `${c.count} ${severityWord[c.severity].toLowerCase()}`).join(" · ")}
      </span>
    </Link>
  );
}

export function PageHeader({ crumbs, title, status, actions, meta }: { crumbs?: Array<{ label: string; to: string }>; title: string; status?: ReactNode; actions?: ReactNode; meta?: ReactNode }) {
  return (
    <header className="page-header">
      {crumbs && crumbs.length > 0 && (
        <nav className="breadcrumb" aria-label="Breadcrumb">
          {crumbs.map((c, i) => (
            <span key={c.to}>
              {i > 0 && " / "}
              <Link to={c.to}>{c.label}</Link>
            </span>
          ))}
        </nav>
      )}
      <div className="page-title-row">
        <h1 className="page-title">{title}</h1>
        {status}
        {actions && <div className="page-actions">{actions}</div>}
      </div>
      {meta && <p className="page-meta">{meta}</p>}
    </header>
  );
}
