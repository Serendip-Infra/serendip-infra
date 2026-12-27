import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { forgetShared } from "../api/shared";
import type { AppInsight } from "../api/types";
import { App } from "../App";
import { EventChart } from "../components/charts/EventChart";
import { duration, eventsOf, figures, outcomeWords, projectLimitations } from "./Insights";

// Spec 035 T014: delivery as four figures and a chart, with the deploys
// behind each one step away. Spec 030's rules hold: a rate never without its
// counts, fewer than five times listed and not averaged, every limitation
// listed, and a Project's Applications side by side with no total.

const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
let asked: string[] = [];
function mockFetch(routes: Record<string, unknown>) {
  asked = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      asked.push(url);
      if (url.startsWith("/v1/authorization/permissions?scope=")) return json(200, { scope: "", permissions: [{ actions: ["*"] }] });
      // The period's first day moves with today, so it's left out of the match.
      const hit = routes[url] ?? routes[url.replace(/&from=[0-9-]+$/, "")];
      if (hit instanceof Response) return hit.clone();
      return json(200, hit ?? []);
    }),
  );
}
const goTo = (path: string) => window.history.replaceState(null, "", path);
beforeEach(() => vi.stubGlobal("scrollTo", () => {}));
afterEach(() => {
  cleanup();
  forgetShared();
  vi.unstubAllGlobals();
});

const DAY = 86_400_000;
const today = Math.floor(Date.now() / DAY) * DAY;
/** n days ago, at hour h, UTC. */
const ago = (n: number, h = 9) => new Date(today - n * DAY + h * 3_600_000).toISOString();
const at = ago(20);
const meta = (id: string, name: string, kind: string, ownerRefs?: Array<{ kind: string; id: string }>) => ({ id, name, kind, createdAt: at, updatedAt: at, resourceVersion: 1, ...(ownerRefs ? { ownerRefs } : {}) });
const limitations = [
  { code: "environment", text: "Environment production (defaulted to the pipeline's last Environment)" },
  { code: "noHotfix", text: "no hotfix detection, and no deployment rework rate" },
];
const web = { id: "c1", name: "web" };
const record = (id: string, n: number, extra: Record<string, unknown> = {}) => ({ id, deployment: "d1", component: web, release: "r", kind: "newRelease", source: "live", outcome: "ready", requestedAt: ago(n), committedAt: ago(n, 7), readyAt: ago(n), counted: true, ...extra });

const nothing: AppInsight = {
  application: { id: "app1", name: "storefront" },
  limitations,
  deploymentFrequency: { deploymentDays: 0, days: [], perWeek: 0, perComponent: [], records: [] },
  leadTime: { count: 0, records: [], withoutCommit: [] },
  rolloutFailureRate: { failed: 0, settled: 0, label: "", failures: [] },
  changeFailRate: { failed: 0, settled: 0, label: "", records: [], unresolved: [] },
  settled: [],
  superseded: [],
  inProgress: [],
  recovery: { recovered: [], open: [], note: "" },
  incidentResolution: { resolved: [], open: [] },
  context: { label: "", deploys: {} },
  records: [],
  incidents: [],
};

/** Four deploys: one worked, one image, one rolled back and recovered, one rollback. */
const little: AppInsight = {
  ...nothing,
  deploymentFrequency: { deploymentDays: 3, days: [ago(20, 0), ago(12, 0), ago(3, 0)].map((d) => d.slice(0, 10)), perWeek: 0.25, medianBetweenSeconds: 8 * 86_400, perComponent: [{ component: web, deploys: 3 }], records: ["a", "b", "c"] },
  leadTime: { count: 2, valuesSeconds: [7200, 600], records: ["a", "c"], withoutCommit: ["b"] },
  rolloutFailureRate: { failed: 1, settled: 3, rate: 0.333333, label: "", failures: [{ record: "a", failureAt: ago(20, 10), selfRecovered: true, toReadySeconds: 300 }] },
  changeFailRate: { failed: 1, settled: 3, rate: 0.333333, label: "", records: ["c"], unresolved: [] },
  settled: ["a", "b", "c"],
  recovery: { medianSeconds: 1800, recovered: [{ record: "c", from: ago(3), readyAt: ago(3, 10), seconds: 1800, by: "back" }], open: [], note: "" },
  incidentResolution: { medianSeconds: 1800, resolved: ["i1"], open: [] },
  records: [
    record("a", 20, { failed: true, build: { id: "b1", link: "/v1/builds/b1" } }),
    record("b", 12, { committedAt: undefined }),
    record("c", 3, { committedAt: ago(3, 8), rolledBackBy: "back" }),
    record("back", 3, { kind: "rollback", counted: false, notCounted: "a rollback: shown beside the counted deploys, not counted", committedAt: undefined }),
  ] as never,
  incidents: [{ id: "i1", number: 7, title: "web failing", openedAt: at, resolvedAt: at, link: "/v1/incidents/i1" }],
};

const answer = (applications: AppInsight[], chosen = false) => ({ scope: "", from: at, to: at, environment: { id: "e2", name: "production", chosen }, applications });
const theApp = { "/v1/applications/app1": { metadata: meta("app1", "storefront", "Application", [{ kind: "Project", id: "p1" }]), spec: {}, status: {} } };
async function openApp(a: AppInsight, query = "") {
  mockFetch({ ...theApp, "/v1/insights/delivery?application=app1": answer([a]) });
  goTo(`/projects/p1/applications/app1/delivery${query}`);
  render(<App />);
  await screen.findByRole("heading", { name: "Delivery" });
}
const measure = (label: string) => screen.getByRole("button", { name: new RegExp(`^${label}`) });

describe("the figures in words", () => {
  const of = (a: AppInsight) => Object.fromEntries(figures(a).map((f) => [f.show, [f.value, f.note]]));
  it("says durations plainly", () => {
    expect([45, 720, 7200, 12000, 3 * 86400 + 3600].map(duration)).toEqual(["45 s", "12 min", "2 h", "3 h 20 min", "3 d 1 h"]);
  });
  it("lists fewer than five times as a range, never as a median", () => {
    expect(of(little)).toEqual({ days: ["3", "0.3 a week"], lead: ["10 min to 2 h", "2 deploys"], failed: ["1 of 3", "33%"], recovery: ["30 min", undefined] });
  });
  it("with nothing, claims nothing", () => {
    expect(of(nothing)).toEqual({ days: ["0", undefined], lead: ["Not known", undefined], failed: ["None yet", undefined], recovery: ["Nothing to recover", undefined] });
  });
  it("says what's still failing", () => {
    const a = { ...little, changeFailRate: { failed: 0, settled: 0, label: "", records: [], unresolved: ["c"] }, recovery: { recovered: [], open: ["c"], note: "" } };
    expect(of(a).failed).toEqual(["None yet", "1 still failing"]);
    expect(of(a).recovery).toEqual(["Not yet", "1 not recovered"]);
  });
  it("words an outcome by what happened in the end", () => {
    const o = (x: Record<string, unknown>) => outcomeWords({ outcome: "ready", ...x } as never)[1];
    expect([o({}), o({ failed: true }), o({ rolledBackBy: "x" }), o({ outcome: "timedOut" }), o({ outcome: "unknown" })]).toEqual(["Worked", "Failed, then recovered", "Rolled back", "Not ready in time", "Not recorded"]);
  });
});

describe("the chart", () => {
  const from = today + DAY - 12 * 7 * DAY;
  it("counts days and failures by week, adding up to the figures", () => {
    const days = eventsOf(little, "days", from, 12);
    expect(days).toHaveLength(12);
    expect(days.reduce((n, e) => n + e.value, 0)).toBe(3);
    const failed = eventsOf(little, "failed", from, 12);
    expect(failed.reduce((n, e) => n + e.value, 0)).toBe(1);
    expect(failed[11]!.reads).toBe("1 of 1 failed");
    expect(failed[0]!.reads).toBe("No deploys");
  });
  it("draws each deploy's own time, and leaves out one with no commit time", () => {
    expect(eventsOf(little, "lead", from, 12).map((e) => [e.key, e.reads])).toEqual([
      ["a", "2 h"],
      ["c", "1 h"],
    ]);
    expect(eventsOf(little, "recovery", from, 12).map((e) => e.reads)).toEqual(["30 min"]);
  });
});

it("one slow deploy doesn't press the others flat", () => {
  const e = (key: string, value: number, i: number) => ({ key, t: today + i * DAY, value, reads: duration(value), at: key });
  const { container } = render(<EventChart title="Times" events={[e("a", 600, 0), e("b", 7200, 1), e("slow", 27 * 86_400, 2)]} from={today} to={today + 7 * DAY} unit="seconds" empty="" />);
  const [a, b, slow] = [...container.querySelectorAll("circle")].map((c) => Number(c.getAttribute("cy")));
  expect(a! - b!).toBeGreaterThan(20);
  expect(b! - slow!).toBeGreaterThan(20);
  expect([...container.querySelectorAll("g > .chart-axis")].map((t) => t.textContent)).toEqual(["10 min", "1 h", "6 h", "1 day", "1 week", "30 days"]);
});

describe("an Application's page", () => {
  it("shows four figures and charts the one chosen, in the address", async () => {
    await openApp(little);
    expect(await screen.findByText("The last 12 weeks in production")).toBeTruthy();
    expect(measure("Days with a deploy").getAttribute("aria-pressed")).toBe("true");
    expect(screen.getByRole("figure", { name: "Days with a deploy, each week" })).toBeTruthy();
    fireEvent.click(measure("Commit to running"));
    expect(window.location.search).toBe("?show=lead");
    const chart = await screen.findByRole("img", { name: /^Commit to running, each deploy/ });
    fireEvent.keyDown(chart, { key: "End" });
    expect(screen.getByText(/^web, .*: 1 h$/)).toBeTruthy();
  });

  it("lists the deploys behind a figure, then all of them", async () => {
    await openApp(little, "?show=failed");
    const table = (await screen.findByRole("columnheader", { name: "Result" })).closest("table")!;
    expect(within(table).getAllByRole("row")).toHaveLength(2);
    expect(within(table).getByText("Rolled back")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Show all 4 deploys" }));
    expect(within(table).getAllByRole("row")).toHaveLength(5);
    expect(within(table).getByText("Not counted")).toBeTruthy();
    expect(within(table).getAllByRole("link", { name: "web" })[0]!.getAttribute("href")).toBe("/projects/p1/applications/app1/components/c1/deployments");
    expect(within(table).getByRole("link", { name: "Its build" }).getAttribute("href")).toBe("/projects/p1/applications/app1/components/c1/builds");
  });

  it("keeps the other figures, every limitation and the request one step away", async () => {
    await openApp(little);
    expect(await screen.findByText(/ready by itself in 5 min/)).toBeTruthy();
    expect(screen.getByRole("link", { name: "INC-7" }).getAttribute("href")).toBe("/incidents/i1");
    expect(screen.getByText("They never count as a failed deploy.", { exact: false })).toBeTruthy();
    expect(screen.getByText("No hotfix detection, and no deployment rework rate.")).toBeTruthy();
    expect(screen.getByText(/defaulted to the pipeline's last Environment/)).toBeTruthy();
    expect(screen.getByText(/GET \/v1\/insights\/delivery\?application=app1/)).toBeTruthy();
  });

  it("with no data says so, and draws no chart", async () => {
    await openApp(nothing);
    expect(await screen.findByText("No deploys in this time")).toBeTruthy();
    expect(screen.queryByRole("figure")).toBeNull();
    expect(screen.queryByText("0%")).toBeNull();
  });

  it("with only deploys from before their times were kept, counts none and lists them", async () => {
    await openApp({ ...nothing, records: [record("old", 30, { source: "audit", outcome: "unknown", readyAt: undefined, committedAt: undefined, counted: false })] as never });
    expect(await screen.findByText("Nothing to count yet")).toBeTruthy();
    expect(screen.getByText("Not recorded")).toBeTruthy();
    expect(screen.queryByRole("figure")).toBeNull();
  });

  it("says from when it counts, if earlier deploys aren't", async () => {
    await openApp({ ...little, records: [...little.records, record("old", 40, { source: "audit", outcome: "unknown", counted: false }) as never] });
    expect(await screen.findByText(/^The last 12 weeks in production, counted from /)).toBeTruthy();
  });

  it("shows a year: 52 weeks, one request, and 50 deploys until asked for more", async () => {
    const many = Array.from({ length: 360 }, (_, i) => record(`r${i}`, i));
    const year: AppInsight = {
      ...nothing,
      deploymentFrequency: { deploymentDays: 360, days: many.map((r) => r.readyAt!.slice(0, 10)), perWeek: 6.9, perComponent: [{ component: web, deploys: 360 }], records: many.map((r) => r.id) },
      leadTime: { count: 360, medianSeconds: 7200, p90Seconds: 9000, records: many.map((r) => r.id), withoutCommit: [] },
      changeFailRate: { failed: 0, settled: 360, rate: 0, label: "", records: [], unresolved: [] },
      settled: many.map((r) => r.id),
      records: many as never,
    };
    await openApp(year, "?weeks=52");
    expect(await screen.findByText("The last year in production")).toBeTruthy();
    const first = new Date(today + DAY - 364 * DAY).toISOString().slice(0, 10);
    expect(asked.filter((u) => u.startsWith("/v1/insights/delivery"))).toEqual([`/v1/insights/delivery?application=app1&from=${first}`]);
    expect(document.querySelectorAll(".chart-svg .chart-bar").length).toBe(52);
    expect(within(measure("Commit to running")).getByText("typical of 360")).toBeTruthy();
    expect(screen.getByText("9 in 10 within 2 h 30 min")).toBeTruthy();
    const table = screen.getByRole("columnheader", { name: "Result" }).closest("table")!;
    expect(within(table).getAllByRole("row")).toHaveLength(51);
    fireEvent.click(screen.getByRole("button", { name: "Show all 360" }));
    expect(within(table).getAllByRole("row")).toHaveLength(361);
  });

  // An answer that isn't an insights document shows the error, not a crashed page.
  it("an answer without applications shows an error", async () => {
    mockFetch(theApp);
    goTo("/projects/p1/applications/app1/delivery");
    render(<App />);
    expect(await screen.findByText("Couldn't load the delivery figures")).toBeTruthy();
  });
});

describe("a Project's page", () => {
  const project = { "/v1/projects/p1": { metadata: meta("p1", "shop", "Project"), spec: {}, status: {} } };
  it("puts its Applications side by side, the most deployed first, with no total", async () => {
    const quiet = { ...nothing, application: { id: "app2", name: "admin" }, limitations: [limitations[1]!] };
    mockFetch({ ...project, "/v1/insights/delivery?project=p1": answer([quiet, little]) });
    goTo("/projects/p1?tab=insights");
    render(<App />);
    const rows = within(await screen.findByRole("table")).getAllByRole("row");
    expect(rows).toHaveLength(3);
    expect(within(rows[1]!).getByRole("link", { name: "storefront" }).getAttribute("href")).toBe("/projects/p1/applications/app1/delivery");
    expect(within(rows[1]!).getByText("1 of 3")).toBeTruthy();
    expect(within(rows[2]!).getByText("admin")).toBeTruthy();
    expect(screen.getByText("Each group of apps is measured on its own, so there's no total.")).toBeTruthy();
    expect(screen.getByText(/^Storefront: Environment production/)).toBeTruthy();
  });

  it("with one Application shows its figures at once", async () => {
    mockFetch({ ...project, "/v1/insights/delivery?project=p1": answer([little]) });
    goTo("/projects/p1/delivery");
    render(<App />);
    expect(await screen.findByRole("figure", { name: "Days with a deploy, each week" })).toBeTruthy();
  });

  it("asks which environment when nothing says which is the last, and follows the choice", async () => {
    const envs = [meta("e1", "dev", "Environment"), meta("e2", "production", "Environment")].map((metadata) => ({ metadata, spec: {}, status: {} }));
    mockFetch({
      ...project,
      "/v1/environments?ownerId=p1": envs,
      "/v1/insights/delivery?project=p1": json(400, { title: "invalid query", status: 400, detail: "environment: required: the Project has no pipeline and 2 Environments" }),
      "/v1/insights/delivery?project=p1&environment=e2": answer([little], true),
    });
    goTo("/projects/p1/delivery");
    render(<App />);
    expect(await screen.findByText("Which environment?")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "production" }));
    expect(await screen.findByText("The last 12 weeks in production")).toBeTruthy();
    expect(window.location.search).toBe("?env=e2");
  });
});

it("a Project lists shared limitations once and the rest under their Application", () => {
  const a = { ...nothing, limitations: [limitations[1]!] };
  const b = { ...nothing, application: { id: "app2", name: "admin" }, limitations: [limitations[1]!, { code: "noCommit", text: "2 deploys have no commit time" }] };
  expect(projectLimitations([a, b])).toEqual([limitations[1], { code: "app2-noCommit", text: "admin: 2 deploys have no commit time" }]);
});
