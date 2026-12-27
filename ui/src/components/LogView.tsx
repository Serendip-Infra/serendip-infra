import { Fragment, useEffect, useLayoutEffect, useMemo, useReducer, useRef, useState, type ReactNode } from "react";
import type { LogLine } from "../api/types";
import { Icon } from "./Icon";

/** A row's height before it's been measured, and how far beyond the view rows are drawn. */
const LINE = 20;
const BEYOND = 160;
/** What's drawn where the box can't be measured (tests). */
const UNMEASURED = 480;

// A row's item is the same object for as long as it's shown, so it carries
// its own key: dropping the oldest never re-draws the ones that stay.
const ids = new WeakMap<object, number>();
let nextId = 0;
function idOf(l: object): number {
  let id = ids.get(l);
  if (id === undefined) ids.set(l, (id = nextId++));
  return id;
}

/**
 * Lines draws only the rows in view of a long list (spec 035 item 45, P4),
 * so 5,000 cost what 40 do. With the newest last it starts there, and stays
 * there as more arrive, unless the person has scrolled up to read; then a
 * button counts what came since. go puts one item in view.
 */
export function Lines<T extends object>({
  items,
  row,
  label,
  following = false,
  newestLast = false,
  className = "log",
  go,
}: {
  items: T[];
  row: (item: T) => ReactNode;
  label: string;
  following?: boolean;
  newestLast?: boolean;
  className?: string;
  /** Another object each time it's asked for. */
  go?: { item: T } | undefined;
}) {
  const box = useRef<HTMLDivElement>(null);
  const above = useRef<HTMLDivElement>(null);
  const below = useRef<HTMLDivElement>(null);
  const heights = useRef(new WeakMap<T, number>());
  const [pinned, setPinned] = useState(newestLast && !go);
  const [top, setTop] = useState(0);
  const [, redraw] = useReducer((n: number) => n + 1, 0);
  // The row at the top of the view, and how far into it: what stays put
  // when rows above it are measured or dropped.
  const anchor = useRef<{ item: T; into: number } | undefined>(undefined);
  /** Where the box was last put, to tell a person's scroll from rows growing under it. */
  const put = useRef(0);
  const went = useRef<{ item: T } | undefined>(undefined);
  /** The newest when the person last was at the end. */
  const seen = useRef<T | undefined>(undefined);

  const height = box.current?.clientHeight || UNMEASURED;
  const starts = new Float64Array(items.length + 1);
  for (let i = 0; i < items.length; i++) starts[i + 1] = starts[i]! + (heights.current.get(items[i]!) ?? LINE);
  const total = starts[items.length]!;
  // Pinned to the end, the view is the end, wherever the box still is.
  const from = pinned ? Math.max(0, total - height) : Math.min(top, Math.max(0, total - height));
  const first = lineAt(starts, from - BEYOND);
  const last = Math.min(items.length, lineAt(starts, from + height + BEYOND) + 1);
  if (pinned) seen.current = items.at(-1);
  const missed = newestLast && !pinned && seen.current ? items.length - 1 - items.lastIndexOf(seen.current) : 0;

  useLayoutEffect(() => {
    const at = go && went.current !== go ? items.indexOf(go.item) : -1;
    if (!go || at < 0) return;
    went.current = go;
    anchor.current = { item: go.item, into: -height / 3 };
    setPinned(false);
    setTop(Math.max(0, starts[at]! - height / 3));
  });

  useLayoutEffect(() => {
    const el = box.current;
    if (!el || !above.current || !below.current) return;
    let changed = false;
    // The two around them only hold the place of rows that aren't drawn.
    [...el.children].slice(1, -1).forEach((r, i) => {
      const item = items[first + i];
      const h = r.getBoundingClientRect().height;
      if (!item || h <= 0 || Math.abs((heights.current.get(item) ?? LINE) - h) < 0.5) return;
      heights.current.set(item, h);
      changed = true;
    });
    if (changed) return redraw();
    above.current.style.height = `${starts[first]}px`;
    below.current.style.height = `${total - starts[last]!}px`;
    if (pinned) {
      el.scrollTop = el.scrollHeight;
      put.current = el.scrollTop;
    } else if (anchor.current) {
      const at = items.indexOf(anchor.current.item);
      const want = at < 0 ? 0 : Math.max(0, starts[at]! + anchor.current.into);
      if (Math.abs(el.scrollTop - want) > 1) el.scrollTop = want;
    }
  });

  // A new width wraps rows differently, so they're measured again.
  useEffect(() => {
    const el = box.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    let width = el.clientWidth;
    const ro = new ResizeObserver(() => {
      if (el.clientWidth !== width) heights.current = new WeakMap();
      width = el.clientWidth;
      redraw();
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, [items.length === 0]);

  // The next rows are a new read, which starts where any does.
  if (items.length === 0 && pinned !== newestLast) setPinned(newestLast);
  if (items.length === 0) return <p className="state-body">No log lines in this range.</p>;
  const list = (
    <div
      ref={box}
      className={className}
      role="log"
      // Rows drawn by scrolling aren't news.
      aria-live={following && pinned ? "polite" : "off"}
      aria-label={label}
      tabIndex={0}
      translate="no"
      onScroll={(e) => {
        const el = e.currentTarget;
        const at = lineAt(starts, el.scrollTop);
        anchor.current = items[at] && { item: items[at], into: el.scrollTop - starts[at]! };
        if (newestLast && el.scrollHeight - el.scrollTop - el.clientHeight < 24) setPinned(true);
        else if (el.scrollTop < put.current - 2) setPinned(false);
        setTop(el.scrollTop);
      }}
    >
      <div ref={above} />
      {items.slice(first, last).map((item) => (
        <Fragment key={idOf(item)}>{row(item)}</Fragment>
      ))}
      <div ref={below} />
    </div>
  );
  return (
    <div className="log-box">
      {list}
      {missed > 0 && (
        <button type="button" className="button button--primary log-jump" onClick={() => setPinned(true)}>
          {missed.toLocaleString()} new <Icon name="down" size={16} />
        </button>
      )}
    </div>
  );
}

/**
 * LogView shows workload log lines as plain text: never HTML, never
 * interpreted (a line can hold anything the workload printed).
 */
export function LogView({ lines, label, following = false, newestLast = false }: { lines: LogLine[]; label: string; following?: boolean; newestLast?: boolean }) {
  const name = useMemo(() => shortNames(lines), [lines]);
  return (
    <Lines
      items={lines}
      label={label}
      following={following}
      newestLast={newestLast}
      row={(l) => (
        <div className="log-line">
          <time dateTime={l.time} title={l.time} className="log-meta">
            {logTime(l.time)}
          </time>
          {name(l.instance) && (
            <span className="log-meta" title={l.instance}>
              {name(l.instance)}
            </span>
          )}
          <span className="log-text">{l.line}</span>
        </div>
      )}
    />
  );
}

/**
 * What tells the instances apart: nothing for a single one, else their names
 * without the parts they all start with ("5bxtp", not "web-57f8497999-5bxtp").
 * Lines of several apps name the app first ("web web-57f8-5bxtp"): that
 * stays, and only an app with several instances says which.
 */
export function shortNames(lines: Array<{ instance: string }>): (instance: string) => string {
  const split = (instance: string): [string, string[]] => {
    const at = instance.lastIndexOf(" ");
    return [instance.slice(0, at + 1), instance.slice(at + 1).split("-")];
  };
  const groups = new Map<string, Set<string>>();
  for (const l of lines) {
    const [app] = split(l.instance);
    groups.set(app, (groups.get(app) ?? new Set()).add(l.instance));
  }
  const same = new Map<string, number>();
  for (const [app, names] of groups) {
    const all = [...names].map((n) => split(n)[1]);
    let n = 0;
    if (all.length > 1) while (all.every((p) => p.length > n + 1 && p[n] === all[0]![n])) n++;
    same.set(app, all.length > 1 ? n : Infinity);
  }
  return (instance) => {
    const [app, name] = split(instance);
    return (app + name.slice(same.get(app)).join("-")).trim();
  };
}

/** The line that covers y: the last one starting at or before it. */
export function lineAt(starts: Float64Array, y: number): number {
  let lo = 0;
  let hi = Math.max(0, starts.length - 2);
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1;
    if (starts[mid]! <= y) lo = mid;
    else hi = mid - 1;
  }
  return lo;
}

/**
 * logTime is a line's time of day in the viewer's time zone, to the
 * millisecond, as the charts beside it use local time (spec 023 T013:
 * UTC here beside a local-time chart read 5½ hours apart). The full UTC
 * timestamp is the element's title.
 */
export function logTime(t: string | undefined): string {
  if (!t) return "";
  const d = new Date(t);
  if (Number.isNaN(d.getTime())) return t;
  return timeOfDay.format(d);
}
// One formatter: making one per line is what costs.
const timeOfDay = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit", second: "2-digit", fractionalSecondDigits: 3 });
