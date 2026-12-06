import { useRef, useState, type KeyboardEvent, type PointerEvent } from "react";
import { useWidth } from "./MetricChart";

// Spec 030's cost charts: plain SVG from the design tokens, no chart
// library (plan decision 22). One series each, so no legend: the title
// names it. Every value is also in words or a table. Like MetricChart,
// each draws at its box's measured width, so text keeps the token's size
// instead of scaling with the box.

const H = 160;
const PAD = { top: 12, right: 8, bottom: 22, left: 8 };

/**
 * DailyBars draws one amount per UTC day as bars anchored to the baseline
 * (4 px rounded tops, a 2 px gap between bars). Hovering a bar, or moving
 * along them with the arrow keys, names its day and value above the plot.
 * A day with no value is left empty, never drawn as 0.
 */
export function DailyBars({ id, title, days, format }: { id: string; title: string; days: Array<{ day: string; value: number | undefined }>; format: (v: number) => string }) {
  const [active, setActive] = useState<number>();
  const box = useRef<HTMLDivElement>(null);
  const W = useWidth(box);
  const values = days.map((d) => d.value ?? 0);
  const top = Math.max(...values, 0);
  if (days.length === 0 || top <= 0) {
    return (
      <figure className="chart" aria-labelledby={`${id}-title`}>
        <figcaption id={`${id}-title`} className="chart-title">
          {title}
        </figcaption>
        <p className="chart-meta">Nothing recorded in this period.</p>
      </figure>
    );
  }
  const plotW = W - PAD.left - PAD.right;
  const plotH = H - PAD.top - PAD.bottom;
  const slot = plotW / days.length;
  const barW = Math.max(slot - 2, 1);
  const base = PAD.top + plotH;
  const y = (v: number) => base - (v / top) * plotH;
  // The days can shrink under a kept selection (a new month on the next
  // poll), so the selection is clamped, never read past the end.
  const shown = Math.min(active ?? days.length - 1, days.length - 1);
  const cur = days[shown]!;

  const pick = (e: PointerEvent<SVGSVGElement>) => {
    const r = e.currentTarget.getBoundingClientRect();
    const x = ((e.clientX - r.left) / r.width) * W - PAD.left;
    setActive(Math.min(days.length - 1, Math.max(0, Math.floor(x / slot))));
  };
  const key = (e: KeyboardEvent<SVGSVGElement>) => {
    const moves: Record<string, number> = { ArrowLeft: shown - 1, ArrowRight: shown + 1, Home: 0, End: days.length - 1 };
    if (!(e.key in moves)) return;
    e.preventDefault();
    setActive(Math.min(days.length - 1, Math.max(0, moves[e.key]!)));
  };

  return (
    <figure className="chart" aria-labelledby={`${id}-title`}>
      <figcaption id={`${id}-title`} className="chart-title">
        {title}
      </figcaption>
      <p className="chart-meta" aria-live="polite">
        {cur.day}: {cur.value === undefined ? "not recorded" : format(cur.value)}
        {shown === days.length - 1 && active !== shown && " (the latest day)"}
      </p>
      <div ref={box} className="chart-box">
        <svg
          className="chart-svg"
          viewBox={`0 0 ${W} ${H}`}
          width={W}
          height={H}
          role="img"
          aria-label={`${title}, ${days.length} days, highest ${format(top)}`}
          tabIndex={0}
          onPointerMove={pick}
          onPointerLeave={() => setActive(undefined)}
          onKeyDown={key}
        >
          <line className="chart-grid" x1={PAD.left} x2={W - PAD.right} y1={base} y2={base} />
          {days.map((d, i) => {
            if (d.value === undefined || d.value <= 0) return null;
            const x = PAD.left + i * slot + 1;
            const h = base - y(d.value);
            const r = Math.min(4, barW / 2, h);
            return <path key={d.day} className={active !== undefined && i === shown ? "chart-bar chart-bar--active" : "chart-bar"} d={barPath(x, base, barW, h, r)} />;
          })}
          <text className="chart-axis" x={PAD.left} y={H - 6}>
            {days[0]!.day}
          </text>
          <text className="chart-axis" x={W - PAD.right} y={H - 6} textAnchor="end">
            {days[days.length - 1]!.day}
          </text>
        </svg>
      </div>
      <details>
        <summary>Show as a table</summary>
        <table className="table chart-table">
          <thead>
            <tr>
              <th scope="col">Day (UTC)</th>
              <th scope="col">{title}</th>
            </tr>
          </thead>
          <tbody>
            {days.map((d) => (
              <tr key={d.day}>
                <td>{d.day}</td>
                <td className="chart-num">{d.value === undefined ? "not recorded" : format(d.value)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </details>
    </figure>
  );
}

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
  const x = (v: number) => PAD.left + (v / top) * (W - PAD.left - PAD.right);
  const spendW = Math.max(x(spend) - PAD.left, spend > 0 ? 2 : 0);
  const actual = `${partial ? "at least " : ""}${format(spend)}`;
  const words = `Spent ${actual} of ${format(amount)}${forecast !== undefined ? `, forecast ${format(forecast)} by the month's end` : ""}`;
  return (
    <div ref={box} className="chart-box">
      <svg className="chart-svg" viewBox={`0 0 ${W} ${h}`} width={W} height={h} role="img" aria-labelledby={`${id}-words`}>
        <rect className="chart-track" x={PAD.left} y={14} width={W - PAD.left - PAD.right} height={12} rx={4} />
        {spendW > 0 && <rect className="chart-bar" x={PAD.left} y={14} width={spendW} height={12} rx={Math.min(4, spendW / 2)} />}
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
