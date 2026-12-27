import { describe, expect, it } from "vitest";
import { bars, findLine, levelOf, lineKey, merge, plain, telling, toEntries } from "./logs";

const T = Date.parse("2026-12-27T10:00:00Z");
const l = (ms: number, line: string, instance = "a") => ({ time: new Date(T + ms).toISOString(), instance, line });

describe("levelOf", () => {
  it.each([
    ["Error: connect ECONNREFUSED", "error"],
    ["2026/12/27 09:27:37 [error] 35#35: *2 open() failed", "error"],
    ['{"level":50,"msg":"boom"}', "error"],
    ['{"severity":"WARNING","msg":"slow"}', "warn"],
    ["time=x level=warn msg=slow", "warn"],
    ["TypeError: x is not a function", "error"],
    ["E1227 10:00:00.0 1 main.go:1] lost", "error"],
    ['10.0.0.1 - - [x] "GET /error-page HTTP/1.1" 200 615 "-" "-"', ""],
    ['10.0.0.1 - - [x] "GET / HTTP/1.1" 502 150 "-" "-"', "error"],
    ["0 errors, 0 warnings", ""],
    ["Listening on 8080", ""],
  ])("%s", (line, level) => expect(levelOf(line)).toBe(level));

  it("reads a line without its terminal colours", () => {
    expect(plain("\u001b[31mERROR\u001b[0m x")).toBe("ERROR x");
    expect(levelOf("\u001b[31mERROR\u001b[0m x")).toBe("error");
  });
});

describe("toEntries", () => {
  it("keeps a stack trace as one entry, for each instance, and leaves empty lines out", () => {
    const got = toEntries([l(0, "Error: stock"), l(1, "other", "b"), l(2, "    at check (/app/a.js:1)"), l(3, ""), l(4, "    at main"), l(5, "next")]);
    expect(got.map((e) => [e.text, e.more.length])).toEqual([["Error: stock", 2], ["other", 0], ["next", 0]]);
  });

  it("gives the same entry for the same line, until more belongs to it", () => {
    const first = l(0, "Error: x");
    const a = toEntries([first])[0];
    expect(toEntries([first])[0]).toBe(a);
    expect(toEntries([first, l(1, "  at y")])[0]).not.toBe(a);
  });
});

describe("merge", () => {
  it("shows a line that's stored and live once, at the time the app wrote it", () => {
    const got = merge([l(400, "one"), l(900, "old only")], [l(0, "one"), l(1000, "new")]);
    expect(got.map((x) => [x.line, Date.parse(x.time) - T])).toEqual([["one", 0], ["old only", 900], ["new", 1000]]);
  });

  it("keeps the same words said twice, and by two instances", () => {
    expect(merge([l(300, "tick"), l(1300, "tick")], [l(1000, "tick")]).length).toBe(2);
    expect(merge([l(300, "tick", "b")], [l(0, "tick", "a")]).length).toBe(2);
  });
});

it("counts lines and errors in equal parts, and leaves out what's outside", () => {
  const e = (at: number, level: "" | "error") => ({ at, level });
  const got = bars([e(-1, ""), e(0, ""), e(49, "error"), e(50, ""), e(100, "error"), e(101, "")], 0, 100, 2);
  expect(got.map((b) => [b.lines, b.errors])).toEqual([[2, 1], [2, 1]]);
});

it("finds a linked line again by its stored time, and says nothing for one that's gone", () => {
  const key = lineKey(toEntries([l(0, "Error: secret-looking words")])[0]!);
  expect(key).not.toContain("secret");
  const later = toEntries([l(400, "Error: secret-looking words"), l(500, "else")]);
  expect(findLine(later, key)).toBe(later[0]);
  expect(findLine(later, `${T}-zzz`)).toBeUndefined();
  expect(findLine(later, "nonsense")).toBeUndefined();
});

it("quotes the failing instance's different errors, and its last words when it has none", () => {
  const all = toEntries([l(0, "Error: old version", "old"), l(1, "Error: try 1", "new"), l(2, "Error: try 2", "new"), l(3, "Error: no database", "new")]);
  expect(telling(all, ["new"]).map((e) => e.text)).toEqual(["Error: try 2", "Error: no database"]);
  expect(telling(all, ["gone"]).length).toBe(3);
  expect(telling(toEntries([l(0, "starting"), l(1, "bye")])).map((e) => e.text)).toEqual(["starting", "bye"]);
});
