import { useRef, useState, type KeyboardEvent, type PointerEvent } from "react";
import { ChartTable } from "./ChartTable";
import { niceScale, TIP_H, TIP_W, tooltip, useWidth } from "./MetricChart";

// The cost charts (spec 030, redrawn in spec 035): plain SVG from the design
// tokens, no chart library. One series on one axis, so no legend: the title
// names it, and the budget and what's expected are named at their lines.
// Every value is also in "Show as table". Each draws at its box's measured
// width, so text keeps the token's size instead of scaling with the box.

const H = 200;
const PAD = { top: 18, right: 12, bottom: 24, left: 48 };
const PLAIN = { left: 8, right: 8 };

export interface SpendDay {
  /** The UTC day, YYYY-MM-DD. */
  day: string;
  /** Undefined when nothing was recorded that day: said so, never drawn as 0. */
  value: number | undefined;
}

/** A UTC day as people write it, "12 December". */
export const dayWords = (day: string) => new Date(`${day}T00:00:00Z`).toLocaleDateString(undefined, { day: "numeric", month: "long", timeZone: "UTC" });

/** An axis number: no more digits than it needs. */
const short = (v: number) => String(+v.toPrecision(3));

/**
 * SpendChart draws a month day by day: as spend building up towards the
 * budget, with a dotted line to where it's expected to end, or as each
 * day's own bar. Pointing at a day, or the arrow keys, reads it.
 */
export function SpendChart({ title, days, view, monthDays, budget, expected, format }: { title: string; /** The days so far, first to last. */ days: SpendDay[]; view: "total" | "day"; /** How long the month is: the axis covers all of it. */ monthDays: number; budget?: number | undefined; expected?: number | undefined; format: (v: number) => string }) {
  const [active, setActive] = useState<number>();
  const box = useRef<HTMLDivElement>(null);
  const W = useWidth(box);
  const bars = view === "day";
  const first = days.findIndex((d) => d.value !== undefined);
  let sum = 0;
  const values = days.map((d) => (bars ? (d.value ?? 0) : (sum += d.value ?? 0)));
  if (first < 0) return <p className="state-body">Nothing recorded yet.</p>;

  const peak = Math.max(...values, bars ? 0 : (expected ?? 0));
  // A budget far above what's spent would press the line flat; the figures above name it.
  const line = !bars && budget !== undefined && budget <= peak * 4 ? budget : undefined;
  const { max, step } = niceScale(Math.max(peak, line ?? 0) * 1.04);
  const n = Math.max(monthDays, days.length);
  const plotW = Math.max(40, W - PAD.left - PAD.right);
  const base = H - PAD.bottom;
  const x = (i: number) => PAD.left + plotW * (bars ? (i + 0.5) / n : n > 1 ? i / (n - 1) : 0);
  const y = (v: number) => base - (v / max) * (base - PAD.top);
  const last = days.length - 1;
  const cur = active === undefined ? undefined : Math.min(active, last);
  const barW = Math.min(24, Math.max(plotW / n - 2, 1));
  const points = values.slice(first).map((v, i) => `${r(x(first + i))},${r(y(v))}`);
  const ticks: number[] = [];
  for (let v = 0; v <= max + step / 2; v += step) ticks.push(v);
  // The first, the 10th, the 20th and the last; fewer when they'd touch.
  const marks = [0, 9, 19, n - 1].filter((i, at, all) => i < n && all.indexOf(i) === at);
  const month = new Date(`${days[0]!.day}T00:00:00Z`).toLocaleDateString(undefined, { month: "short", timeZone: "UTC" });
  const read = (i: number) => (days[i]!.value === undefined ? "not recorded" : format(values[i]!));
  const at = (i: number) => `${dayWords(days[i]!.day)}${bars ? "" : ", so far"}`;

  const pick = (e: PointerEvent<SVGSVGElement>) => {
    const b = e.currentTarget.getBoundingClientRect();
    const f = (((e.clientX - b.left) / (b.width || W)) * W - PAD.left) / plotW;
    setActive(Math.min(last, Math.max(0, bars ? Math.floor(f * n) : Math.round(f * (n - 1)))));
  };
  const key = (e: KeyboardEvent<SVGSVGElement>) => {
    if (e.key === "Escape") return setActive(undefined);
    const i = cur ?? last;
    const to = { ArrowLeft: cur === undefined ? i : i - 1, ArrowRight: i + 1, Home: 0, End: last }[e.key];
    if (to === undefined) return;
    e.preventDefault();
    setActive(Math.min(last, Math.max(0, to)));
  };
  const tip = cur !== undefined && tooltip(x(cur), y(values[cur]!), PAD.left, PAD.left + plotW, 4, base);
  const summary = `${title}: ${days.length} ${days.length === 1 ? "day" : "days"}, ${bars ? `highest ${format(peak)}` : `${format(sum)} so far${line !== undefined ? `, budget ${format(line)}` : ""}${expected !== undefined ? `, ${format(expected)} expected` : ""}`}. Use the arrow keys to read each day.`;

  return (
    <figure className="chart" aria-label={title}>
      <div ref={box} className="chart-box">
        <svg className="chart-svg" viewBox={`0 0 ${W} ${H}`} width={W} height={H} role="img" aria-label={summary} tabIndex={0} onPointerMove={pick} onPointerLeave={() => setActive(undefined)} onBlur={() => setActive(undefined)} onKeyDown={key}>
          {ticks.map((v) => (
            <g key={v}>
              <line className="chart-grid" x1={PAD.left} x2={PAD.left + plotW} y1={r(y(v))} y2={r(y(v))} />
              <text className="chart-axis" x={PAD.left - 8} y={r(y(v))} textAnchor="end" dominantBaseline="middle">
                {short(v)}
              </text>
            </g>
          ))}
          {marks.map((i) => (
            <text key={i} className="chart-axis" x={r(x(i))} y={H - 6} textAnchor={i === 0 && !bars ? "start" : i === n - 1 ? "end" : "middle"}>
              {i === 0 ? `1 ${month}` : i + 1}
            </text>
          ))}
          {bars ? (
            values.map((v, i) => {
              if (v <= 0) return null;
              const h = Math.max(base - y(v), 1);
              return <path key={i} className={cur !== undefined && cur !== i ? "chart-bar chart-bar--off" : "chart-bar"} d={barPath(x(i) - barW / 2, base, barW, h, Math.min(4, barW / 2, h))} />;
            })
          ) : (
            <>
              {points.length > 1 && <path className="chart-area" d={`M${points.join("L")}L${r(x(last))},${base}L${r(x(first))},${base}Z`} />}
              {points.length > 1 && <path className="chart-line" d={`M${points.join("L")}`} />}
              {expected !== undefined && last < n - 1 && (
                <>
                  <path className="chart-line chart-line--expected" d={`M${r(x(last))},${r(y(sum))}L${r(x(n - 1))},${r(y(expected))}`} />
                  {W >= 560 && (
                    <text className="chart-ref-label" x={r(x(n - 1))} y={r(y(expected) + (line !== undefined && expected <= line && y(expected) - y(line) < 24 ? 20 : -8))} textAnchor="end">
                      Expected {format(expected)}
                    </text>
                  )}
                </>
              )}
              {line !== undefined && (
                <>
                  <line className="chart-ref chart-ref--request" x1={PAD.left} x2={PAD.left + plotW} y1={r(y(line))} y2={r(y(line))} />
                  <text className="chart-ref-label" x={PAD.left + 6} y={r(y(line) - 6)}>
                    Budget {format(line)}
                  </text>
                </>
              )}
              {cur !== undefined && <line className="chart-crosshair" x1={r(x(cur))} x2={r(x(cur))} y1={PAD.top} y2={base} />}
              <circle className="chart-dot" cx={r(x(cur ?? last))} cy={r(y(values[cur ?? last]!))} r={5} />
            </>
          )}
          {cur !== undefined && tip && (
            <g className="chart-hover" aria-hidden="true">
              <rect className="chart-tip" x={tip.x} y={tip.y} width={TIP_W} height={TIP_H} rx={4} />
              <text className="chart-tip-value" x={tip.x + 10} y={tip.y + 18}>
                {read(cur)}
              </text>
              <text className="chart-tip-label" x={tip.x + 10} y={tip.y + 35}>
                {at(cur)}
              </text>
            </g>
          )}
        </svg>
      </div>
      <p className="visually-hidden" aria-live="polite">
        {cur === undefined ? "" : `${at(cur)}: ${read(cur)}`}
      </p>
      <ChartTable title={title} first="Day (UTC)" rows={days.map((d, i) => ({ key: d.day, at: dayWords(d.day), value: read(i) }))} />
    </figure>
  );
}

export interface Part {
  id: string;
  name: string;
  /** What qualifies the name: "deleted", or which application it's in. */
  note?: string | undefined;
  value: number;
}

const PARTS_SHOWN = 8;

/**
 * PartBars shows what a total is made of, the largest first: one bar each on
 * one scale, its amount always written. Choosing one shows only that; the
 * others fade.
 */
export function PartBars({ label, parts, chosen, onChoose, format }: { label: string; parts: Part[]; chosen: string | undefined; onChoose: (id: string | undefined) => void; format: (v: number) => string }) {
  const [all, setAll] = useState(false);
  const max = Math.max(...parts.map((p) => p.value), 0);
  const cut = !all && parts.length > PARTS_SHOWN + 1 && !parts.slice(PARTS_SHOWN).some((p) => p.id === chosen);
  const shown = cut ? parts.slice(0, PARTS_SHOWN) : parts;
  return (
    <>
      <ul className="part-bars" aria-label={label}>
        {shown.map((p) => (
          <li key={p.id}>
            <button type="button" className={chosen !== undefined && chosen !== p.id ? "part-bar part-bar--off" : "part-bar"} aria-pressed={chosen === p.id} onClick={() => onChoose(chosen === p.id ? undefined : p.id)}>
              <span className="part-name">
                {p.name}
                {p.note && <span className="field-hint"> {p.note}</span>}
              </span>
              <svg className="part-track" aria-hidden="true">
                {p.value > 0 && <rect className="chart-bar" width={`${Math.max(1, (p.value / max) * 100)}%`} height="100%" rx={4} />}
              </svg>
              <span className="part-value">{format(p.value)}</span>
            </button>
          </li>
        ))}
      </ul>
      {cut && (
        <button type="button" className="link-button" onClick={() => setAll(true)}>
          Show all {parts.length}
        </button>
      )}
    </>
  );
}

const r = (v: number) => Math.round(v * 10) / 10;

/** A bar from the baseline with its top corners rounded by r. */
function barPath(x: number, base: number, w: number, h: number, r: number): string {
  const t = base - h;
  return `M${x},${base}V${t + r}Q${x},${t} ${x + r},${t}H${x + w - r}Q${x + w},${t} ${x + w},${t + r}V${base}Z`;
}

/**
 * BudgetMeter shows a month's spend as a bar against its budget, with the
 * month-end forecast as a dashed line when there is one: one series on
 * one axis, the budget and forecast as named reference lines.
 */
export function BudgetMeter({ id, spend, forecast, amount, format, partial }: { id: string; spend: number; forecast?: number | undefined; amount: number; format: (v: number) => string; partial?: boolean }) {
  const box = useRef<HTMLDivElement>(null);
  const W = useWidth(box);
  const h = 44;
  const top = Math.max(amount, spend, forecast ?? 0) * 1.05 || 1;
  const x = (v: number) => PLAIN.left + (v / top) * (W - PLAIN.left - PLAIN.right);
  const spendW = Math.max(x(spend) - PLAIN.left, spend > 0 ? 2 : 0);
  const actual = `${partial ? "at least " : ""}${format(spend)}`;
  const words = `Spent ${actual} of ${format(amount)}${forecast !== undefined ? `, forecast ${format(forecast)} by the month's end` : ""}`;
  return (
    <div ref={box} className="chart-box">
      <svg className="chart-svg" viewBox={`0 0 ${W} ${h}`} width={W} height={h} role="img" aria-labelledby={`${id}-words`}>
        <rect className="chart-track" x={PLAIN.left} y={14} width={W - PLAIN.left - PLAIN.right} height={12} rx={4} />
        {spendW > 0 && <rect className="chart-bar" x={PLAIN.left} y={14} width={spendW} height={12} rx={Math.min(4, spendW / 2)} />}
        <line className="chart-ref" x1={x(amount)} x2={x(amount)} y1={8} y2={32} />
        <text className="chart-ref-label" x={x(amount)} y={42} textAnchor={x(amount) > W / 2 ? "end" : "start"}>
          Budget {format(amount)}
        </text>
        {forecast !== undefined && (
          <>
            <line className="chart-ref chart-ref--request" x1={x(forecast)} x2={x(forecast)} y1={8} y2={32} />
            <text className="chart-ref-label" x={x(forecast)} y={7} textAnchor={x(forecast) > W / 2 ? "end" : "start"}>
              Forecast {format(forecast)}
            </text>
          </>
        )}
      </svg>
      <p id={`${id}-words`} className="chart-meta">
        {words}
      </p>
    </div>
  );
}
