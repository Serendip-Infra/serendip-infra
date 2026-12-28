import { useEffect, useRef, type ReactNode } from "react";
import { withQuery } from "../lib/oldAddresses";
import { currentLocation, Link, navigate, useLocation } from "../lib/router";
import { nextSort, sorted, sortingOf, type SortColumns, type Sorting } from "../lib/sort";
import { Icon } from "./Icon";
import { scrollable } from "../lib/scrollable";

/** Shows id beside the list being looked at, or closes the panel. It's in the address (?item=), so it can be sent, and Back undoes it. */
export function openItem(id: string | undefined) {
  const { path, query: q } = currentLocation();
  if (id) q.set("item", id);
  else q.delete("item");
  navigate(withQuery(path, q));
}

/** Narrows the list by a filter kept in the address, "" for none. The panel closes: its item may not be in the list any more. */
export function narrow(filter: string, value: string) {
  const { path, query: q } = currentLocation();
  if (value) q.set(filter, value);
  else q.delete(filter);
  q.delete("item");
  navigate(withQuery(path, q), { replace: true });
}

export interface ItemRow {
  id: string;
  title: ReactNode;
  /** One muted line under the title. */
  detail?: ReactNode;
  /** The other columns, under headings after the first. */
  cells: ReactNode[];
}

/** useSorted puts items in the order chosen by a heading. It's in the address (?sort=), so a link shows the same. Only for a list that's all here: half of one, sorted, misleads. */
export function useSorted<T>(items: T[], columns: SortColumns<T>, usual: Sorting): { list: T[]; sort: ItemSort } {
  const now = sortingOf(useLocation().query.get("sort"), columns, usual);
  const choose = (heading: string) => {
    const { path, query: q } = currentLocation();
    q.set("sort", nextSort(heading, now, columns));
    navigate(withQuery(path, q), { replace: true });
  };
  return { list: sorted(items, now, columns), sort: { now, headings: Object.keys(columns), choose } };
}

export interface ItemSort {
  now: Sorting;
  /** Those that can be sorted by. */
  headings: string[];
  choose: (heading: string) => void;
}

/** ItemTable lists what a side panel shows: the whole row opens it, and the title in it is the button. */
export function ItemTable({ caption, headings, rows, current, sort }: { caption: string; headings: string[]; rows: ItemRow[]; current: string | undefined; sort?: ItemSort }) {
  return (
    <div className="table-wrap" ref={scrollable}>
      <table className="table">
        <caption className="visually-hidden">{caption}</caption>
        <thead>
          <tr>
            {headings.map((h) => (
              <th key={h} scope="col" aria-sort={sort?.now.heading === h ? (sort.now.desc ? "descending" : "ascending") : undefined}>
                {sort?.headings.includes(h) ? (
                  <button type="button" className="sort-button" onClick={() => sort.choose(h)}>
                    {h}
                    <span aria-hidden="true" className="sort-mark">
                      {sort.now.heading === h ? (sort.now.desc ? "↓" : "↑") : "↕"}
                    </span>
                  </button>
                ) : (
                  h
                )}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => (
            <tr key={r.id} className="row-link" aria-current={r.id === current ? "true" : undefined} onClick={() => openItem(r.id)}>
              <td>
                <button type="button" className="link-button" aria-pressed={r.id === current}>
                  {r.title}
                </button>
                {r.detail && <span className="cell-detail">{r.detail}</span>}
              </td>
              {r.cells.map((c, i) => (
                <td key={i}>{c}</td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** WithPanel lays a list and its side panel out: the list stays visible, except on a small screen. */
export function WithPanel({ panel, fill = false, children }: { panel: ReactNode; /** It takes the height that's left, and what's inside scrolls. */ fill?: boolean; children: ReactNode }) {
  return (
    <div className={`with-panel${panel ? " with-panel--open" : ""}${fill ? " with-panel--fill" : ""}`}>
      <div className="section">{children}</div>
      {panel}
    </div>
  );
}

/**
 * SidePanel is a quick look at one row of a list, with the previous and the
 * next in reach (spec 035 item 40). The item is in the address, so it can be
 * shared; fullPage opens the same thing as a page. Escape closes it, and
 * focus goes back to where it was.
 */
export function SidePanel({
  label,
  at,
  total,
  onMove,
  onClose,
  fullPage,
  children,
}: {
  label: string;
  /** Position in the list, from 0; -1 when the list shown doesn't hold it. */
  at: number;
  /** 0 when it's about the page and not one of a list. */
  total: number;
  onMove: (to: number) => void;
  onClose: () => void;
  fullPage?: string;
  children: ReactNode;
}) {
  const ref = useRef<HTMLElement>(null);
  const close = useRef(onClose);
  close.current = onClose;
  useEffect(() => {
    const from = document.activeElement;
    ref.current?.focus({ preventScroll: true });
    const esc = (e: KeyboardEvent) => {
      if (e.key === "Escape" && !document.querySelector("dialog[open]")) close.current();
    };
    document.addEventListener("keydown", esc);
    return () => {
      document.removeEventListener("keydown", esc);
      if (from instanceof HTMLElement && from.isConnected) from.focus({ preventScroll: true });
    };
  }, []);
  return (
    <aside className="side-panel" aria-label={label} tabIndex={-1} ref={ref}>
      <div className="side-panel-head">
        {total === 0 ? (
          <h2 className="section-title">{label}</h2>
        ) : (
          at >= 0 && (
            <span>
              {at + 1} of {total}
            </span>
          )
        )}
        <span className="push" />
        {total > 0 && (
          <>
            <button type="button" className="icon-button" aria-label="Previous" disabled={at <= 0} onClick={() => onMove(at - 1)}>
              <Icon name="previous" size={18} />
            </button>
            <button type="button" className="icon-button" aria-label="Next" disabled={at < 0 || at >= total - 1} onClick={() => onMove(at + 1)}>
              <Icon name="next" size={18} />
            </button>
          </>
        )}
        {fullPage && (
          <Link to={fullPage} className="icon-button" aria-label="Open as a page">
            <Icon name="open" size={18} />
          </Link>
        )}
        <button type="button" className="icon-button" aria-label="Close" onClick={onClose}>
          <Icon name="close" size={18} />
        </button>
      </div>
      <div className="side-panel-body">{children}</div>
    </aside>
  );
}
