import { useEffect, useRef, useState, type KeyboardEvent } from "react";
import type { Bar } from "../../lib/logs";

const clock = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
const day = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
/** "14:02", with its day when that isn't today. */
export const shortTime = (at: number) => (new Date(at).toDateString() === new Date().toDateString() ? clock : day).format(at);

const count = (n: number, one: string) => `${n.toLocaleString()} ${one}${n === 1 ? "" : "s"}`;

/**
 * LineBars is how much an app logged over a time, with the errors in it.
 * Choosing a bar shows only that part, and choosing it again shows all.
 * One stop for the Tab key; the arrows go through it, and each bar says
 * its own numbers. A part that wasn't read yet is marked, never shown as 0.
 */
export function LineBars({ bars, readFrom, chosen, now, onChoose }: { bars: Bar[]; /** Older parts weren't read. */ readFrom: number; chosen: { from: number; to: number } | undefined; /** The right end is now. */ now: boolean; onChoose: (b: Bar | undefined) => void }) {
  const box = useRef<HTMLDivElement>(null);
  const [at, setAt] = useState(bars.length - 1);
  useEffect(() => setAt((i) => Math.min(i, bars.length - 1)), [bars.length]);
  const top = Math.max(4, ...bars.map((b) => b.lines));
  const inside = (b: Bar) => chosen !== undefined && b.to > chosen.from + 1 && b.from < chosen.to - 1;
  function keys(e: KeyboardEvent) {
    const to = { ArrowLeft: at - 1, ArrowRight: at + 1, Home: 0, End: bars.length - 1 }[e.key];
    if (to === undefined || to < 0 || to >= bars.length) return;
    e.preventDefault();
    setAt(to);
    (box.current?.children[to] as HTMLElement | undefined)?.focus();
  }
  return (
    <div className="line-bars">
      <div className="line-bars-plot" role="group" aria-label="Lines over time" ref={box} onKeyDown={keys}>
        {bars.map((b, i) => {
          const unread = b.to <= readFrom;
          const say = `${shortTime(b.from)}: ${unread ? "not read yet" : `${count(b.lines, "line")}${b.errors > 0 ? `, ${count(b.errors, "error")}` : ""}`}`;
          return (
            <button key={i} type="button" title={say} aria-label={say} aria-pressed={inside(b)} aria-disabled={unread || undefined} tabIndex={i === at ? 0 : -1} className={unread ? "line-bar line-bar--unread" : "line-bar"} onClick={() => (setAt(i), !unread && onChoose(inside(b) ? undefined : b))}>
              {b.errors > 0 && <span className="line-bar-errors" style={{ height: `${(b.errors / top) * 100}%` }} />}
              <span className="line-bar-lines" style={{ height: `${((b.lines - b.errors) / top) * 100}%` }} />
            </button>
          );
        })}
      </div>
      <div className="line-bars-axis" aria-hidden="true">
        <span>{shortTime(bars[0]!.from)}</span>
        <span className="line-bars-key">
          <span>Lines</span>
          <span>Errors</span>
        </span>
        <span>{now ? "now" : shortTime(bars.at(-1)!.to)}</span>
      </div>
    </div>
  );
}
