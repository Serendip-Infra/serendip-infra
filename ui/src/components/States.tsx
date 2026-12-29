import type { ReactNode } from "react";
import { Icon } from "./Icon";

/** A full-width notice under the page edge: topology, provider outages. */
export function Banner({ tone = "warn", children }: { tone?: "warn" | "danger"; children: ReactNode }) {
  return (
    <p className={tone === "danger" ? "banner banner--danger" : "banner"} role={tone === "danger" ? "alert" : undefined}>
      <Icon name={tone === "danger" ? "error" : "alert"} />
      <span>{children}</span>
    </p>
  );
}

/** An inline notice inside a page or form. */
export function Notice({ tone = "warn", children }: { tone?: "warn" | "danger"; children: ReactNode }) {
  return (
    <div className={tone === "danger" ? "notice notice--danger" : "notice"} role={tone === "danger" ? "alert" : undefined}>
      <Icon name={tone === "danger" ? "error" : "alert"} />
      <div>{children}</div>
    </div>
  );
}

export function EmptyState({ title, children, action }: { title: string; children?: ReactNode; action?: ReactNode | undefined }) {
  return (
    <div className="state">
      <h2 className="state-title">{title}</h2>
      {children && <p className="state-body">{children}</p>}
      {action}
    </div>
  );
}

/**
 * LoadingState keeps the space the page will fill with still, empty rows,
 * so nothing jumps when the data arrives (spec 035, P12). What's loading is
 * said to screen readers.
 */
export function LoadingState({ what, rows = 4 }: { what: string; rows?: number }) {
  return (
    <div role="status" aria-live="polite">
      <p className="visually-hidden">Loading {what}…</p>
      <div className="skeleton" aria-hidden="true">
        {Array.from({ length: rows }, (_, i) => (
          <div key={i} className="skeleton-row" />
        ))}
      </div>
    </div>
  );
}

/**
 * ErrorState shows what went wrong and what to do, plus the request ID to
 * quote when asking for help. Never a stack trace or a raw body.
 */
export function ErrorState({ title, detail, requestId, action }: { title: string; detail?: string | undefined; requestId?: string | undefined; action?: ReactNode }) {
  return (
    <div className="state" role="alert">
      <h2 className="state-title">{title}</h2>
      {detail && <p className="state-body">{detail}</p>}
      {requestId && <p className="request-id">Request ID <span className="mono">{requestId}</span></p>}
      {action}
    </div>
  );
}
