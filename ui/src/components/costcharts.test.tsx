import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { DailyBars } from "./CostCharts";

afterEach(cleanup);

const days = (n: number) => Array.from({ length: n }, (_, i) => ({ day: `2026-12-${String(i + 1).padStart(2, "0")}`, value: i + 1 }));

// A kept selection past the end (a new month's poll has fewer days) is
// clamped, never read past the end.
it("survives the days shrinking under a selection", () => {
  const fmt = (v: number) => v.toFixed(2);
  const { rerender } = render(<DailyBars id="d" title="Cost per day" days={days(20)} format={fmt} />);
  const svg = screen.getByRole("img");
  fireEvent.keyDown(svg, { key: "End" });
  expect(screen.getByText("2026-12-20: 20.00")).toBeTruthy();
  rerender(<DailyBars id="d" title="Cost per day" days={days(1)} format={fmt} />);
  expect(screen.getByText(/2026-12-01: 1.00/)).toBeTruthy();
});
