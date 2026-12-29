import { describe, expect, it } from "vitest";
import { nextSort, sorted, sortingOf, type SortColumns } from "./sort";

interface Row {
  name: string;
  at: number;
}
const columns: SortColumns<Row> = { "Who's on it": { by: (r) => r.name }, Started: { by: (r) => r.at, time: true } };
const usual = { heading: "Started", desc: true };
const rows: Row[] = [
  { name: "b", at: 2 },
  { name: "A", at: 1 },
  { name: "c10", at: 3 },
  { name: "c2", at: 3 },
];
const names = (r: Row[]) => r.map((x) => x.name).join(" ");

describe("sorting a list", () => {
  it("reads the order from the address, and the usual one from anything else", () => {
    expect(sortingOf("started", columns, usual)).toEqual({ heading: "Started", desc: false });
    expect(sortingOf("-who-s-on-it", columns, usual)).toEqual({ heading: "Who's on it", desc: true });
    for (const p of [null, "", "-", "nothing"]) expect(sortingOf(p, columns, usual)).toBe(usual);
  });

  it("starts a time at the newest and words at A, then turns round", () => {
    const byName = { heading: "Who's on it", desc: false };
    expect(nextSort("Started", byName, columns)).toBe("-started");
    expect(nextSort("Started", usual, columns)).toBe("started");
    expect(nextSort("Who's on it", usual, columns)).toBe("who-s-on-it");
    expect(nextSort("Who's on it", byName, columns)).toBe("-who-s-on-it");
  });

  it("sorts without regard to case, numbers as numbers, and keeps equal ones as they came", () => {
    expect(names(sorted(rows, { heading: "Who's on it", desc: false }, columns))).toBe("A b c2 c10");
    expect(names(sorted(rows, usual, columns))).toBe("c10 c2 b A");
    expect(names(rows)).toBe("b A c10 c2");
  });
});
