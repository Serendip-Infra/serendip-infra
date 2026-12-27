import { useRef, useState, type KeyboardEvent, type PointerEvent } from "react";
import { ChartTable } from "./ChartTable";
import { niceScale, TIP_H, TIP_W, tooltip, useWidth } from "./MetricChart";

// What happened over a period (spec 035 T014): a bar for each week's count,
// or a dot for each thing that happened and how long it took. Nothing is
// averaged here: a dot is one deploy. Plain SVG from the design tokens; one
// series on one axis, so the title names it.

const H = 200;
const PAD = { top: 18, right: 16, bottom: 24, left: 56 };

export interface ChartEvent {
  key: string;
  /** When, in ms; a bar covers from here to `until`. */
  t: number;
  until?: number;
  value: number;
  /** What it says when read: "3 days", "2 h 5 min". */
  reads: string;
  /** Whose or when it is: "Week of 5 October", "web, 5 October". */
  at: string;
}

// Times run from seconds to weeks, so their axis steps the way people say
// them: one slow deploy can't press all the others flat. Dots have no
// baseline to mislead with; bars, which do, always count from 0.
const steps: Array<[number, string]> = [
  [1, "1 s"],
  [10, "10 s"],
  [60, "1 min"],
  [600, "10 min"],
  [3_600, "1 h"],
  [6 * 3_600, "6 h"],
  [86_400, "1 day"],
  [7 * 86_400, "1 week"],
  [30 * 86_400, "30 days"],
  [365 * 86_400, "1 year"],
];

/** The axis: its ticks, and how far up a value is, 0 to 1. */
function axis(values: number[], unit: "count" | "seconds"): { ticks: Array<[number, string]>; up: (v: number) => number } {
  const peak = Math.max(...values);
  if (unit === "count") {
    const step = Math.max(1, Math.ceil(niceScale(peak).step));
    const n = Math.ceil(peak / step);
    return { ticks: Array.from({ length: n + 1 }, (_, i) => [i * step, String(i * step)]), up: (v) => v / (n * step) };
  }
  const least = Math.min(...values);
  let lo = steps.filter(([s]) => s <= least).length - 1;
  let hi = steps.findIndex(([s]) => s >= peak);
  if (hi < 0) hi = steps.length - 1;
  lo = Math.max(0, Math.min(lo, hi - 1));
  hi = Math.max(hi, lo + 1);
  const ticks = steps.slice(lo, hi + 1);
  const from = Math.log(ticks[0]![0]);
  const span = Math.log(ticks[ticks.length - 1]![0]) - from;
  return { ticks, up: (v) => Math.min(1, Math.max(0, (Math.log(Math.max(v, 1)) - from) / span)) };
}

const r = (v: number) => Math.round(v * 10) / 10;
const dayOf = (t: number) => new Date(t).toLocaleDateString(undefined, { day: "numeric", month: "short", timeZone: "UTC" });

/** events are in time order. unit says what the axis counts: whole things, or seconds. */
export function EventChart({ title, events, from, to, unit, empty }: { title: string; events: ChartEvent[]; from: number; to: number; unit: "count" | "seconds"; /** Said in place of a chart with nothing on it. */ empty: string }) {
  const [active, setActive] = useState<number>();
  const box = useRef<HTMLDivElement>(null);
  const W = useWidth(box);
  const peak = Math.max(0, ...events.map((e) => e.value));
  if (events.length === 0 || peak === 0) return <p className="state-body">{empty}</p>;

  const { ticks, up } = axis(
    events.map((e) => e.value),
    unit,
  );
  const plotW = Math.max(40, W - PAD.left - PAD.right);
  const base = H - PAD.bottom;
  const x = (t: number) => PAD.left + ((t - from) / (to - from)) * plotW;
  const y = (v: number) => base - up(v) * (base - PAD.top);
  const mid = (e: ChartEvent) => x(e.until === undefined ? e.t : (e.t + e.until) / 2);
  const last = events.length - 1;
  const cur = active === undefined ? undefined : Math.min(active, last);
  const marks = Math.max(2, Math.min(5, Math.floor(plotW / 110)));

  const pick = (e: PointerEvent<SVGSVGElement>) => {
    const b = e.currentTarget.getBoundingClientRect();
    const px = ((e.clientX - b.left) / (b.width || W)) * W;
    const py = ((e.clientY - b.top) / (b.height || H)) * H;
    // The nearest across; of dots at about the same time, the nearest down too.
    let best = 0;
    let far = Infinity;
    events.forEach((v, i) => {
      const d = Math.abs(mid(v) - px) + (v.until === undefined ? Math.abs(y(v.value) - py) / 4 : 0);
      if (d < far) [best, far] = [i, d];
    });
    setActive(best);
  };
  const key = (e: KeyboardEvent<SVGSVGElement>) => {
    if (e.key === "Escape") return setActive(undefined);
    const i = cur ?? last;
    const to = { ArrowLeft: cur === undefined ? i : i - 1, ArrowRight: i + 1, Home: 0, End: last }[e.key];
    if (to === undefined) return;
    e.preventDefault();
    setActive(Math.min(last, Math.max(0, to)));
  };
  const now = cur === undefined ? undefined : events[cur]!;
  const tip = now && tooltip(mid(now), y(now.value), PAD.left, PAD.left + plotW, 4, base);

  return (
    <figure className="chart" aria-label={title}>
      <div ref={box} className="chart-box">
        <svg className="chart-svg" viewBox={`0 0 ${W} ${H}`} width={W} height={H} role="img" aria-label={`${title}, ${dayOf(from)} to ${dayOf(to - 1)}. Use the arrow keys to read each one.`} tabIndex={0} onPointerMove={pick} onPointerLeave={() => setActive(undefined)} onBlur={() => setActive(undefined)} onKeyDown={key}>
          {ticks.map(([v, words]) => (
            <g key={v}>
              <line className="chart-grid" x1={PAD.left} x2={PAD.left + plotW} y1={r(y(v))} y2={r(y(v))} />
              <text className="chart-axis" x={PAD.left - 8} y={r(y(v))} textAnchor="end" dominantBaseline="middle">
                {words}
              </text>
            </g>
          ))}
          {Array.from({ length: marks }, (_, i) => (
            <text key={i} className="chart-axis" x={r(PAD.left + (plotW * i) / (marks - 1))} y={H - 6} textAnchor={i === 0 ? "start" : i === marks - 1 ? "end" : "middle"}>
              {dayOf(Math.min(to - 1, from + ((to - from) * i) / (marks - 1)))}
            </text>
          ))}
          {events.map((e, i) => {
            const off = cur !== undefined && cur !== i;
            if (e.until === undefined) return <circle key={e.key} className={off ? "chart-dot chart-dot--off" : "chart-dot"} cx={r(mid(e))} cy={r(y(e.value))} r={cur === i ? 6 : 5} />;
            if (e.value <= 0) return null;
            const w = Math.max(1, Math.min(32, x(e.until) - x(e.t) - 2));
            const h = Math.max(base - y(e.value), 1);
            return <path key={e.key} className={off ? "chart-bar chart-bar--off" : "chart-bar"} d={barPath(mid(e) - w / 2, base, w, h, Math.min(4, w / 2, h))} />;
          })}
          {now && tip && (
            <g className="chart-hover" aria-hidden="true">
              <rect className="chart-tip" x={tip.x} y={tip.y} width={TIP_W} height={TIP_H} rx={4} />
              <text className="chart-tip-value" x={tip.x + 10} y={tip.y + 18}>
                {now.reads}
              </text>
              <text className="chart-tip-label" x={tip.x + 10} y={tip.y + 35}>
                {now.at.length > 22 ? `${now.at.slice(0, 21)}…` : now.at}
              </text>
            </g>
          )}
        </svg>
      </div>
      <p className="visually-hidden" aria-live="polite">
        {now ? `${now.at}: ${now.reads}` : ""}
      </p>
      <ChartTable title={title} first="When (UTC)" rows={events.map((e) => ({ key: e.key, at: e.at, value: e.reads }))} />
    </figure>
  );
}

/** Weeks as bars with no axis, for a table's row: its numbers are written beside it. */
export function Spark({ values, max }: { values: number[]; max: number }) {
  return (
    <svg className="spark" viewBox={`0 0 ${values.length * 4} 20`} preserveAspectRatio="none" aria-hidden="true">
      {values.map((v, i) => v > 0 && <rect key={i} className="chart-bar" x={i * 4 + 0.5} width={3} y={20 - Math.max(2, (v / max) * 20)} height={Math.max(2, (v / max) * 20)} />)}
    </svg>
  );
}

/** A bar from the baseline with its top corners rounded by r. */
export function barPath(x: number, base: number, w: number, h: number, r: number): string {
  const t = base - h;
  return `M${x},${base}V${t + r}Q${x},${t} ${x + r},${t}H${x + w - r}Q${x + w},${t} ${x + w},${t + r}V${base}Z`;
}
