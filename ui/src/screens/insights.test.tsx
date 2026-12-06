import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";
import { duration, projectLimitations, rate } from "./Insights";

// Spec 030 T024: delivery insights. Each number names its records, the
// limitations are always listed, and a Project's Applications sit side by
// side with no total.

const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
function mockFetch(routes: Record<string, unknown>) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      if (url.startsWith("/v1/authorization/permissions?scope=")) return json(200, { scope: "", permissions: [{ actions: ["*"] }] });
      if (url in routes) return json(200, routes[url]);
      if (url.startsWith("/v1/costs")) return json(404, { title: "not found", status: 404 });
      if (url === "/v1/insights/settings") return json(200, { metadata: { id: "s", name: "insights" }, spec: {}, status: {} });
      return json(200, []);
    }),
  );
}
const goTo = (path: string) => window.history.replaceState(null, "", path);
beforeEach(() => vi.stubGlobal("scrollTo", () => {}));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const at = "2026-12-06T06:00:00Z";
const meta = (id: string, name: string, kind: string, ownerRefs?: Array<{ kind: string; id: string }>) => ({ id, name, kind, createdAt: at, updatedAt: at, resourceVersion: 1, ...(ownerRefs ? { ownerRefs } : {}) });
const limitations = [
  { code: "environment", text: "Measured in production, the pipeline's last Environment (defaulted); it may not be production." },
  { code: "noHotfix", text: "No hotfix detection or rework rate." },
];
const insight = (id: string, name: string, extra: Record<string, unknown> = {}) => ({
  application: { id, name },
  limitations,
  deploymentFrequency: { deploymentDays: 4, days: [], perWeek: 0.9, medianBetweenSeconds: 86400, perComponent: [{ component: { id: "c1", name: "web" }, deploys: 5 }], records: ["rec-000001"] },
  leadTime: { count: 2, valuesSeconds: [600, 7200], records: ["rec-000001"], withoutCommit: ["rec-000002"] },
  rolloutFailureRate: { failed: 1, settled: 4, rate: 0.25, label: "deploys that failed or missed the deadline", failures: [{ record: "rec-000003", failureAt: "2026-12-05T10:00:00Z", selfRecovered: true, toReadySeconds: 300 }] },
  changeFailRate: { failed: 0, settled: 4, rate: 0, label: "interventions Serendip sees only", records: [], unresolved: [] },
  settled: [],
  superseded: [],
  inProgress: [],
  recovery: { recovered: [], open: [], note: "From the failure to the next Ready deploy." },
  incidentResolution: { medianSeconds: 1800, resolved: ["i1"], open: [] },
  context: { label: "Context, not failures.", deploys: {} },
  records: [
    { id: "rec-000001", deployment: "d1", component: { id: "c1", name: "web" }, release: "r-7", kind: "newRelease", source: "live", outcome: "ready", requestedAt: "2026-12-05T09:00:00Z", readyAt: "2026-12-05T09:02:00Z", build: { id: "b1", link: "/v1/builds/b1" }, counted: true },
    { id: "rec-000002", deployment: "d1", component: { id: "c1", name: "web" }, kind: "initial", source: "audit", outcome: "unknown", requestedAt: "2026-11-20T09:00:00Z", counted: false, notCounted: "rebuilt from the audit log" },
  ],
  incidents: [{ id: "i1", number: 7, title: "web failing", openedAt: at, resolvedAt: at, link: "/v1/incidents/i1" }],
  ...extra,
});

describe("formatting", () => {
  it("says durations in words and rates with their counts", () => {
    expect(duration(45)).toBe("45 s");
    expect(duration(7200)).toBe("2 h");
    expect(duration(3 * 86400 + 3600)).toBe("3 d 1 h");
    expect(duration(undefined)).toBe("none yet");
    expect(rate(1, 4, 0.25)).toBe("1 of 4 (25%)");
    expect(rate(0, 0, undefined)).toBe("no settled deploys");
  });
});

it("an Application's card shows each number's evidence and every limitation", async () => {
  mockFetch({
    "/v1/applications/app1": { metadata: meta("app1", "storefront", "Application", [{ kind: "Project", id: "p1" }]), spec: {}, status: {} },
    "/v1/insights/delivery?application=app1": { scope: "Application/app1", from: at, to: at, environment: { id: "e2", name: "production", chosen: false }, applications: [insight("app1", "storefront")] },
  });
  goTo("/applications/app1");
  render(<App />);
  const card = (await screen.findByRole("heading", { name: "Delivery insights, last 30 days" })).closest("section")!;
  expect(await within(card).findByText(/defaulted to the pipeline's last Environment/)).toBeTruthy();
  expect(within(card).getByText("No hotfix detection or rework rate.")).toBeTruthy();
  expect(within(card).getByText(/10 min, 2 h \(fewer than 5, so each is listed\)/)).toBeTruthy();
  expect(within(card).getByText(/1 without a commit time/)).toBeTruthy();
  expect(within(card).getByText("1 of 4 (25%)")).toBeTruthy();
  expect(within(card).getByText(/Ready by itself in 5 min/)).toBeTruthy();
  // Evidence: a record link jumps to its row; an Incident opens its page.
  const link = within(card).getAllByRole("link", { name: "000001" })[0]!;
  expect(link.getAttribute("href")).toBe("#app1-rec-000001");
  expect(card.querySelector("#app1-rec-000001")).toBeTruthy();
  // Clicking it opens the collapsed evidence, in any browser.
  expect(card.querySelector("details")!.open).toBe(false);
  fireEvent.click(link);
  expect(card.querySelector("details")!.open).toBe(true);
  expect(within(card).getByRole("link", { name: "INC-7" }).getAttribute("href")).toBe("/incidents/i1");
  expect(within(card).getByText("no: rebuilt from the audit log")).toBeTruthy();
  // Criterion 29: a failure links its record, and a Build opens its Component's builds.
  expect(within(card).getByRole("link", { name: "000003" }).getAttribute("href")).toBe("#app1-rec-000003");
  expect(within(card).getByRole("link", { name: "b1" }).getAttribute("href")).toBe("/applications/app1/components/c1?tab=builds");
  expect(within(card).getByText(/GET \/v1\/insights\/delivery\?application=app1/)).toBeTruthy();
  // An Incident during a release is context, said in words, with a count.
  expect(within(card).getByText("none")).toBeTruthy();
  expect(within(card).getByText(/Context only, never counted as a failure/)).toBeTruthy();
});

// An answer that isn't an insights document (a test double once answered
// every route with []) shows the card's error, not a crashed page.
it("an answer without applications shows the card's error", async () => {
  mockFetch({
    "/v1/applications/app1": { metadata: meta("app1", "storefront", "Application", [{ kind: "Project", id: "p1" }]), spec: {}, status: {} },
  });
  goTo("/applications/app1");
  render(<App />);
  const card = (await screen.findByRole("heading", { name: "Delivery insights, last 30 days" })).closest("section")!;
  expect(await within(card).findByText("Couldn't load the delivery insights")).toBeTruthy();
});

it("a Project's Insights tab puts its Applications side by side, with no total", async () => {
  mockFetch({
    "/v1/projects/p1": { metadata: meta("p1", "shop", "Project"), spec: {}, status: {} },
    "/v1/insights/delivery?project=p1": {
      scope: "Project/p1",
      from: at,
      to: at,
      environment: { id: "e2", name: "production", chosen: false },
      applications: [insight("app1", "storefront"), insight("app2", "admin", { changeFailRate: { failed: 1, settled: 2, rate: 0.5, label: "", records: ["rec-000001"], unresolved: [] } })],
    },
  });
  goTo("/projects/p1?tab=insights");
  render(<App />);
  const table = await screen.findByRole("table");
  const rows = within(table).getAllByRole("row");
  expect(rows).toHaveLength(3); // the header and one row per Application
  expect(within(rows[2]!).getByText("1 of 2 (50%)")).toBeTruthy();
  expect(within(table).queryByText(/total/i)).toBeNull();
  expect(screen.getByText(/There is no Project total/)).toBeTruthy();
  expect(screen.getByText("No hotfix detection or rework rate.")).toBeTruthy();
});

it("a Project lists shared limitations once and the rest under their Application", () => {
  const a = insight("app1", "storefront", { limitations: [limitations[1]!] });
  const b = insight("app2", "admin", { limitations: [limitations[1]!, { code: "noCommit", text: "2 deploys have no commit time." }] });
  expect(projectLimitations([a, b] as never)).toEqual([
    { code: "noHotfix", text: "No hotfix detection or rework rate." },
    { code: "app2-noCommit", text: "admin: 2 deploys have no commit time." },
  ]);
});
