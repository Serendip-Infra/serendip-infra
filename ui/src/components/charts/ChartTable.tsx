import type { ReactNode } from "react";
import { scrollable } from "../../lib/scrollable";

/** The numbers a chart draws, as a table: every chart has one, so nothing is told by shape alone. */
export function ChartTable({ title, first, rows }: { title: string; first: string; rows: Array<{ key: string | number; at: ReactNode; value: string }> }) {
  return (
    <details className="chart-table">
      <summary>Show as table</summary>
      <div className="table-wrap" ref={scrollable}>
        <table className="table">
          <caption className="visually-hidden">{title}</caption>
          <thead>
            <tr>
              <th scope="col">{first}</th>
              <th scope="col">Value</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.key}>
                <td>{r.at}</td>
                <td className="chart-num">{r.value}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </details>
  );
}
