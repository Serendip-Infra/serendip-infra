import { useEffect, useId, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { Link } from "../lib/router";

export interface MenuItem {
  label: string;
  onSelect?: () => void;
  to?: string;
  /** Deletes: shown in the danger colour, and always last. */
  danger?: boolean;
  /** Why it can't be used now. It stays in the list, so the reason can be read. */
  reason?: string | undefined;
}

/**
 * More is the drop-down for actions used less often. Deleting is always
 * last, whatever order the items come in.
 */
export function More({ items, of }: { items: MenuItem[]; /** What it's for, when a page has several: read out, not shown. */ of?: string }) {
  const label = of ? `More for ${of}` : "More";
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const id = useId();
  const sorted = [...items.filter((i) => !i.danger), ...items.filter((i) => i.danger)];

  useEffect(() => {
    if (!open) return;
    root.current?.querySelector<HTMLElement>("[role=menuitem]")?.focus();
    const outside = (e: Event) => {
      if (!root.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("pointerdown", outside);
    return () => document.removeEventListener("pointerdown", outside);
  }, [open]);

  if (items.length === 0) return null;

  function close() {
    setOpen(false);
    root.current?.querySelector<HTMLElement>("[aria-haspopup]")?.focus();
  }
  function keys(e: KeyboardEvent) {
    const all = [...(root.current?.querySelectorAll<HTMLElement>("[role=menuitem]") ?? [])];
    const at = all.indexOf(document.activeElement as HTMLElement);
    const to = { ArrowDown: (at + 1) % all.length, ArrowUp: (at - 1 + all.length) % all.length, Home: 0, End: all.length - 1 }[e.key];
    if (e.key === "Escape") {
      e.stopPropagation();
      close();
    } else if (e.key === "Tab") setOpen(false);
    else if (to !== undefined) {
      e.preventDefault();
      all[to]?.focus();
    }
  }
  return (
    <div className="menu" ref={root}>
      <button type="button" className="button" aria-haspopup="menu" aria-expanded={open} aria-controls={open ? id : undefined} aria-label={of && label} onClick={() => setOpen(!open)}>
        More
      </button>
      {open && (
        <div className="menu-list" role="menu" id={id} aria-label={label} onKeyDown={keys}>
          {sorted.map((i) => {
            const cls = i.danger ? "menu-item menu-item--danger" : "menu-item";
            if (i.to && !i.reason)
              return (
                <Link key={i.label} className={cls} role="menuitem" tabIndex={-1} to={i.to} onClick={() => setOpen(false)}>
                  {i.label}
                </Link>
              );
            return (
              <button
                key={i.label}
                type="button"
                className={cls}
                role="menuitem"
                tabIndex={-1}
                aria-disabled={i.reason ? true : undefined}
                onClick={() => {
                  if (i.reason) return;
                  close();
                  i.onSelect?.();
                }}
              >
                {i.label}
                {i.reason && <span className="menu-reason">{i.reason}</span>}
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}

/**
 * Actions is a page's one action bar: the main action first, at most two
 * more beside it, the rest under More (spec 035 item 35).
 */
export function Actions({ main, others, more = [] }: { main?: ReactNode; others?: ReactNode; more?: MenuItem[] }) {
  return (
    <>
      {main}
      {others}
      <More items={more} />
    </>
  );
}
