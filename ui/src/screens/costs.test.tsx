import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";
import { budgetBody, expenseBody, money } from "./Costs";

// Spec 030 T023: the cost screens. Every figure has its label, the notes
// the API gives are shown, and each section shows its request.

const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
type Perms = Array<{ actions: string[]; notActions?: string[] }>;
const owner: Perms = [{ actions: ["*"] }];
/** Contributor: everything but access management, expenses and the insights settings at / (plan decision 18). */
const contributor: Perms = [{ actions: ["*"], notActions: ["serendip/authorization/*", "serendip/expenses/*", "serendip/insightssettings/write"] }];

let urls: string[];
function mockFetch(routes: Record<string, unknown>, perms: Perms = owner) {
  urls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      urls.push(url);
      if (url.startsWith("/v1/authorization/permissions?scope=")) return json(200, { scope: "", permissions: perms });
      if (url in routes) return json(200, routes[url]);
      const path = url.split("?")[0]!;
      if (path in routes) return json(200, routes[path]);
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
const usage = { requested: { cpuCoreHours: 12, memoryGiBHours: 24 } };
const answer = (scope: string, groupBy: string, extra: Record<string, unknown> = {}) => ({
  scope,
  from: "2026-12-01T00:00:00Z",
  to: at,
  groupBy,
  currency: "EUR",
  usage,
  cost: { amount: 126, label: "entered", partial: true },
  groups: [{ id: "p1", kind: "Project", name: "shop", usage: { ...usage, overcommitted: true }, cost: { amount: 8.35, label: "entered" } }],
  days: [
    { day: "2026-12-05", usage: { cpuCoreHours: 6, memoryGiBHours: 12 }, amount: 24 },
    { day: "2026-12-06", usage: { cpuCoreHours: 6, memoryGiBHours: 12 }, amount: 6 },
  ],
  coverage: { hours: 126, observedHours: 26.5, pricedHours: 20.6, pricedShare: 0.16 },
  policy: { name: "cpuMemoryWeight", cpuWeightPercent: 50, memoryWeightPercent: 50, note: "An allocation policy." },
  storageNote: "Storage has no cost of its own.",
  labels: {},
  ...extra,
});

describe("the form bodies", () => {
  it("formats amounts without hiding tiny ones", () => {
    expect(money(126, "EUR")).toBe("126.00 EUR");
    expect(money(0.004)).toBe("0.00400");
  });

  it("sends only the fields an expense's type has", () => {
    const nodes = [{ uid: "uid-a", name: "node-a" }];
    const asset = expenseBody({ name: "laptop", type: "asset", category: "computeHardware", amount: "744", lifetimeMonths: "36", salvage: "", from: "2026-12-01", until: "", node: "uid-a" }, nodes);
    expect(asset.spec).toEqual({ type: "asset", category: "computeHardware", amount: 744, lifetimeMonths: 36, from: "2026-12-01", nodeLinks: [{ nodeName: "node-a", nodeUID: "uid-a", from: "2026-12-01" }] });
    const oneOff = expenseBody({ name: "fix", type: "oneOff", category: "maintenance", amount: "20", lifetimeMonths: "36", from: "2026-12-02", until: "2026-12-09", node: "" }, nodes);
    expect(oneOff.spec).toEqual({ type: "oneOff", category: "maintenance", amount: 20, from: "2026-12-02" });
  });

  it("owns a Project's budget by the Project", () => {
    expect(budgetBody("shop", "50", [{ percent: "80", type: "actual" }], ["ch1"], "p1")).toEqual({
      metadata: { name: "shop", ownerRefs: [{ kind: "Project", id: "p1" }] },
      spec: { amount: 50, thresholds: [{ percent: 80, type: "actual" }], channelIds: ["ch1"] },
    });
    expect(budgetBody("all", "10", [{ percent: "100", type: "forecast" }], []).metadata).toEqual({ name: "all" });
  });
});

describe("/costs", () => {
  it("shows the total with its label, the lines, the notes and the request", async () => {
    mockFetch({
      "/v1/costs?scope=%2F": answer("/", "project", {
        moneyNote: "Part of the period is unpriced.",
        lines: { platform: { cost: { amount: 8.35, label: "entered" } }, unobservedHours: { cost: { amount: 109.75, label: "entered" } } },
        categories: [{ category: "computeHardware", records: 1, amount: 126 }, { category: "internet", records: 0, noneRecorded: true, amount: 0 }],
      }),
    });
    goTo("/costs");
    render(<App />);
    const total = await screen.findByRole("heading", { name: "Total platform operating cost this month" });
    const section = total.closest("section")!;
    expect(within(section).getByText("126.00 EUR")).toBeTruthy();
    expect(within(section).getAllByText("(entered, partly priced)").length).toBeGreaterThan(0);
    expect(screen.getByText("Part of the period is unpriced.")).toBeTruthy();
    expect(screen.getByText("Storage has no cost of its own.")).toBeTruthy();
    expect(screen.getByText("Unobserved hours")).toBeTruthy();
    expect(screen.getByText("none recorded")).toBeTruthy();
    expect(screen.getByText(/node overcommitted/)).toBeTruthy();
    expect(screen.getByRole("img", { name: /Cost per day, EUR, 2 days, highest 24.00 EUR/ })).toBeTruthy();
    expect(screen.getAllByText(/GET \/v1\/costs\?scope=%2F/).length).toBeGreaterThan(0);
  });

  it("says units only, never 0, without expenses", async () => {
    const units = answer("/", "project");
    delete (units as Record<string, unknown>).cost;
    (units.groups[0] as Record<string, unknown>).cost = undefined;
    mockFetch({ "/v1/costs?scope=%2F": { ...units, moneyNote: "No expenses are recorded, so this is units only." } });
    goTo("/costs");
    render(<App />);
    expect(await screen.findByText("No expenses are recorded, so this is units only.")).toBeTruthy();
    expect(screen.getAllByText("no cost (units only)").length).toBeGreaterThan(0);
    expect(screen.getByRole("img", { name: /CPU requested per day/ })).toBeTruthy();
  });

  it("shows a budget's spend, forecast parts, quality and crossings", async () => {
    mockFetch({
      "/v1/budgets": [
        {
          metadata: meta("b1", "platform", "Budget"),
          spec: { amount: 158.125, thresholds: [{ percent: 80, type: "actual" }], channelIds: ["ch1"] },
          status: {
            month: "2026-12",
            spend: 127,
            quality: "partial",
            forecast: { observed: 20, estimatedGaps: 100, projected: 600, total: 720, projectionOnly: 620 },
            notified: [{ month: "2026-12", threshold: { percent: 80, type: "actual" }, at: "2026-12-06T07:00:00Z", value: 127 }],
            deliveries: [{ channelId: "ch1", event: "thresholdCrossed", state: "sent", at: "2026-12-06T07:00:00Z" }],
          },
        },
        { metadata: meta("b2", "shop", "Budget", [{ kind: "Project", id: "p1" }]), spec: { amount: 1, thresholds: [{ percent: 50, type: "actual" }] }, status: { spend: 0 } },
      ],
      "/v1/insights/settings": { metadata: meta("s", "insights", "InsightsSettings"), spec: { currency: "EUR" }, status: {} },
    });
    goTo("/costs?tab=budgets");
    render(<App />);
    expect(await screen.findByText("Spent at least 127.00 EUR of 158.13 EUR, forecast 720.00 EUR by the month's end")).toBeTruthy();
    expect(screen.getByText(/720.00 EUR = 20.00 EUR observed \+ 100.00 EUR estimated gaps \+ 600.00 EUR projected/)).toBeTruthy();
    expect(screen.getByText(/80% actual at 2026-12-06 07:00/)).toBeTruthy();
    expect(screen.getByText("ch1: sent at 2026-12-06 07:00")).toBeTruthy();
    // A Project's budget isn't a platform budget.
    expect(screen.queryByRole("heading", { name: "shop" })).toBeNull();
  });

  it("offers expenses to an Owner at / only", async () => {
    mockFetch({}, contributor);
    goTo("/costs?tab=expenses");
    render(<App />);
    await screen.findByText("No expenses yet");
    await waitFor(() => expect(screen.getByText("Only an Owner at / enters expenses.")).toBeTruthy());
    expect((screen.getByRole("button", { name: "Add expense" }) as HTMLButtonElement).disabled).toBe(true);
  });
});

it("a Project's Costs tab reads its scope, grouped by Environment", async () => {
  mockFetch({
    "/v1/projects/p1": { metadata: meta("p1", "shop", "Project"), spec: {}, status: {} },
    "/v1/insights/settings": { metadata: meta("s", "insights", "InsightsSettings"), spec: { currency: "EUR" }, status: {} },
    "/v1/costs?scope=Project%2Fp1&groupBy=environment": answer("Project/p1", "environment", { groups: [{ id: "e1", kind: "Environment", name: "development", usage, cost: { amount: 3, label: "entered" } }] }),
  });
  goTo("/projects/p1?tab=costs");
  render(<App />);
  expect(await screen.findByText("development")).toBeTruthy();
  expect(urls).toContain("/v1/budgets?ownerId=p1");
  expect(screen.getByRole("link", { name: "Costs", current: "page" })).toBeTruthy();
});

it("switching an expense to Asset sends the category the form shows", async () => {
  mockFetch({});
  goTo("/costs?tab=expenses");
  render(<App />);
  // Guarded shows a disabled placeholder while it checks access, then the
  // real button.
  const add = await waitFor(() => {
    const b = screen.getByRole("button", { name: "Add expense" }) as HTMLButtonElement;
    expect(b.disabled).toBe(false);
    return b;
  });
  fireEvent.click(add);
  const type = (await screen.findByLabelText("Type")) as HTMLSelectElement;
  fireEvent.change(type, { target: { value: "asset" } });
  const category = screen.getByLabelText("Category") as HTMLSelectElement;
  expect(category.value).toBe("computeHardware");
  const form = screen.getByRole("form", { name: "New expense" });
  expect(within(form).getByText(/"category": "computeHardware"/)).toBeTruthy();
});
