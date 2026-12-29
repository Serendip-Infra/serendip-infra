import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { PartBars, SpendChart } from "./CostCharts";

afterEach(cleanup);

const fmt = (v: number) => v.toFixed(2);
const days = (n: number) => Array.from({ length: n }, (_, i) => ({ day: `2026-12-${String(i + 1).padStart(2, "0")}`, value: i + 1 }));

it("reads each day with the arrow keys, as a running total or a day's own", () => {
  const { rerender } = render(<SpendChart title="Spend" days={days(4)} view="total" monthDays={31} format={fmt} />);
  const svg = screen.getByRole("img", { name: /10.00 so far/ });
  fireEvent.keyDown(svg, { key: "ArrowLeft" });
  expect(screen.getByText("December 4, so far: 10.00")).toBeTruthy();
  fireEvent.keyDown(svg, { key: "Home" });
  expect(screen.getByText("December 1, so far: 1.00")).toBeTruthy();
  fireEvent.keyDown(svg, { key: "Escape" });
  expect(screen.queryByText(/so far: /)).toBeNull();
  rerender(<SpendChart title="Spend" days={days(4)} view="day" monthDays={31} format={fmt} />);
  fireEvent.keyDown(screen.getByRole("img"), { key: "End" });
  expect(screen.getByText("December 4: 4.00")).toBeTruthy();
});

// A new month's poll has fewer days: a kept selection is clamped.
it("survives the days shrinking under a selection", () => {
  const { rerender } = render(<SpendChart title="Spend" days={days(20)} view="day" monthDays={31} format={fmt} />);
  fireEvent.keyDown(screen.getByRole("img"), { key: "End" });
  rerender(<SpendChart title="Spend" days={days(1)} view="day" monthDays={31} format={fmt} />);
  expect(screen.getByText("December 1: 1.00")).toBeTruthy();
});

it("draws the first day as a point, and a day without a figure as nothing", () => {
  const { container, rerender } = render(<SpendChart title="Spend" days={days(1)} view="total" monthDays={31} expected={40} budget={30} format={fmt} />);
  expect(container.querySelectorAll(".chart-dot").length).toBe(1);
  expect(container.innerHTML).not.toContain("NaN");
  expect(screen.getByRole("img", { name: /1 day, 1.00 so far, budget 30.00, 40.00 expected/ })).toBeTruthy();
  rerender(<SpendChart title="Spend" days={[{ day: "2026-12-01", value: 2 }, { day: "2026-12-02", value: undefined }, { day: "2026-12-03", value: 0 }]} view="day" monthDays={31} format={fmt} />);
  expect(container.querySelectorAll("path.chart-bar").length).toBe(1);
  expect(within(screen.getByRole("table", { hidden: true })).getByText("not recorded")).toBeTruthy();
});

it("leaves out a budget line that would press the spend flat", () => {
  const { container } = render(<SpendChart title="Spend" days={days(3)} view="total" monthDays={31} budget={1000} format={fmt} />);
  expect(container.querySelector(".chart-ref")).toBeNull();
});

it("shows the largest eight of many, the rest on request, and never hides the chosen one", () => {
  const parts = Array.from({ length: 20 }, (_, i) => ({ id: `c${i}`, name: `app-${i}`, value: 20 - i }));
  const onChoose = vi.fn();
  const { rerender } = render(<PartBars label="Apps" parts={parts} chosen={undefined} onChoose={onChoose} format={fmt} />);
  expect(screen.getAllByRole("listitem").length).toBe(8);
  fireEvent.click(screen.getByRole("button", { name: /app-0/ }));
  expect(onChoose).toHaveBeenCalledWith("c0");
  rerender(<PartBars label="Apps" parts={parts} chosen="c15" onChoose={onChoose} format={fmt} />);
  fireEvent.click(screen.getByRole("button", { name: /app-15/, pressed: true }));
  expect(onChoose).toHaveBeenLastCalledWith(undefined);
  rerender(<PartBars label="Apps" parts={parts} chosen={undefined} onChoose={onChoose} format={fmt} />);
  fireEvent.click(screen.getByRole("button", { name: "Show all 20" }));
  expect(screen.getAllByRole("listitem").length).toBe(20);
});
