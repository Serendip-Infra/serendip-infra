import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";
import { forgetShared } from "../api/shared";
import { changedExpense, expenseBody, relinked } from "./Costs";
import { budgetBody } from "./costs/Budgets";
import { verdict } from "./costs/Report";
import { money } from "../lib/money";

// Spec 030 T023 and spec 035 T013: the cost screens. The month's answer
// comes first, choosing a part shows only that, and what changes a number's
// meaning stays beside it (journey J9's checks).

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

/** Six days of December: every part's days add up to the answer's. */
const day = (d: number, amount: number) => ({ day: `2026-12-0${d}`, usage: { cpuCoreHours: amount, memoryGiBHours: 2 * amount }, amount, cpu: amount / 2, memory: amount / 2 });
const app = (id: string, name: string, first: number, last: number, extra: Record<string, unknown> = {}) => ({ id, kind: "Component", name, usage: { requested: { cpuCoreHours: first + last, memoryGiBHours: 2 } }, cost: { amount: first + last, cpu: (first + last) / 2, memory: (first + last) / 2, label: "entered" }, days: [day(1, first), day(6, last)], ...extra });
const report = (over: Record<string, unknown> = {}) => ({
  ...answer("Project/p1", "component"),
  cost: { amount: 15, cpu: 7.5, memory: 7.5, label: "entered" },
  groups: [app("web", "web", 8, 4), app("api", "api", 2, 1)],
  days: [day(1, 10), day(6, 5)],
  coverage: { hours: 126, observedHours: 126, pricedHours: 126, pricedShare: 1 },
  forecast: { quality: "complete", until: "2026-12-31", label: "estimated", total: 60, observed: 15, estimatedGaps: 0, projected: 45, projectionOnly: 60 },
  ...over,
});
const inProject = {
  "/v1/projects": [{ metadata: meta("p1", "shop", "Project"), spec: {}, status: {} }],
  "/v1/environments": [
    { metadata: meta("e1", "development", "Environment", [{ kind: "Project", id: "p1" }]), spec: {}, status: {} },
    { metadata: meta("e2", "production", "Environment", [{ kind: "Project", id: "p1" }]), spec: {}, status: {} },
  ],
};
const budget = (amount: number, id = "b1") => ({ metadata: meta(id, `monthly-${id}`, "Budget", [{ kind: "Project", id: "p1" }]), spec: { amount, thresholds: [{ percent: 80, type: "actual" }] }, status: { month: "2026-12", spend: 15 } });
const open = (path: string, routes: Record<string, unknown>, perms?: Perms) => {
  forgetShared();
  mockFetch({ ...inProject, ...routes }, perms);
  goTo(path);
  return render(<App />);
};
const figure = () => document.querySelector(".figure")!.textContent;
const costRequests = () => urls.filter((u) => u.startsWith("/v1/costs?"));

describe("a Project's costs", () => {
  it("answers first: the month, where it's heading, and the budget", async () => {
    open("/projects/p1/costs", { "/v1/costs": report(), "/v1/budgets": [budget(50), budget(90, "b2")] });
    await screen.findByText("Will pass the budget by 10.00 EUR");
    expect(figure()).toBe("15.00 EUR");
    expect(screen.getByText("Expected by December 31").nextElementSibling!.textContent).toBe("60.00 EUR");
    expect(screen.getByText("Lowest of 2 budgets").nextElementSibling!.textContent).toBe("50.00 EUR");
    expect(screen.getByRole("img", { name: /Running total, EUR: 6 days, 15.00 EUR so far, budget 50.00 EUR, 60.00 EUR expected/ })).toBeTruthy();
    // The largest first, each with its amount.
    expect(within(screen.getByRole("list", { name: "Where it goes" })).getAllByRole("button").map((b) => b.textContent)).toEqual(["web12.00 EUR", "api3.00 EUR"]);
    expect(costRequests()).toEqual(["/v1/costs?scope=Project%2Fp1&groupBy=component&partDays=true&forecast=true"]);
    expect(screen.getByRole("link", { name: "Change budget" }).getAttribute("href")).toBe("/projects/p1/settings");
  });

  it("shows only the part that's chosen, in the address, and everything again", async () => {
    open("/projects/p1/costs", { "/v1/costs": report(), "/v1/budgets": [budget(50)] });
    fireEvent.click(await screen.findByRole("button", { name: /^api/ }));
    expect(figure()).toBe("3.00 EUR");
    expect(window.location.search).toBe("?only=api");
    expect(screen.getByText("December so far, only api")).toBeTruthy();
    expect(screen.getByRole("img", { name: /Running total, api, EUR: 6 days, 3.00 EUR so far\./ })).toBeTruthy();
    // The budget and the forecast are the whole Project's.
    expect(screen.queryByText("Budget")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Show everything" }));
    expect(figure()).toBe("15.00 EUR");
  });

  it("splits it by environment or by kind, and per day", async () => {
    open("/projects/p1/costs", {
      "/v1/costs": report(),
      "/v1/costs?scope=Project%2Fp1&groupBy=environment&partDays=true&forecast=true": report({ groupBy: "environment", groups: [app("e1", "development", 1, 1), app("e2", "production", 9, 4)] }),
    });
    fireEvent.click(await screen.findByRole("button", { name: "By environment" }));
    expect(await screen.findByRole("button", { name: /^production/ })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "By kind" }));
    expect(await screen.findByRole("button", { name: /^CPU7.50 EUR/ })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Per day" }));
    expect(screen.getByRole("img", { name: /Per day, EUR: 6 days, highest 10.00 EUR/ })).toBeTruthy();
    expect(window.location.search).toBe("?by=kind&view=day");
  });

  it("follows the environment switch, without the Project's budget", async () => {
    open("/projects/p1/costs?env=e1", { "/v1/costs": report({ scope: "Environment/e1" }), "/v1/budgets": [budget(50)] });
    await screen.findByText("Where it goes");
    expect(costRequests()).toEqual(["/v1/costs?scope=Environment%2Fe1&groupBy=component&partDays=true&forecast=true"]);
    expect(screen.queryByText("Budget")).toBeNull();
    expect(screen.queryByRole("button", { name: "By environment" })).toBeNull();
    expect(screen.queryByText("This page covers all environments.")).toBeNull();
  });

  it("J9-1: with no prices, shows use and says so, never 0", async () => {
    const groups = [app("web", "web", 8, 4, { cost: undefined }), app("api", "api", 2, 1, { cost: undefined })];
    open("/projects/p1/costs", { "/v1/costs": report({ cost: undefined, forecast: undefined, groups, moneyNote: "No expenses are recorded, so this is units only.", usage: { requested: { cpuCoreHours: 15, memoryGiBHours: 30 } } }), "/v1/budgets": [budget(50)] });
    expect(await screen.findByText(/No prices for this period, so this shows CPU use, not money/)).toBeTruthy();
    expect(figure()).toBe("15.0 core-hours");
    expect(screen.getByRole("button", { name: /^web12.0 core-h/ })).toBeTruthy();
    expect(screen.queryByText(/budget/i, { selector: ".status" })).toBeNull();
    expect(screen.queryByRole("button", { name: "By kind" })).toBeNull();
    expect(screen.queryByText(/0\.00/)).toBeNull();
  });

  it("J9-2: with part of the month not measured, says at least", async () => {
    open("/projects/p1/costs", { "/v1/costs": report({ coverage: { hours: 126, observedHours: 26.5, pricedHours: 20.6, pricedShare: 0.16 }, forecast: { quality: "insufficient", until: "2026-12-31", label: "unavailable" } }) });
    expect(await screen.findByText("December so far. Measured for 26.5 of 126 hours")).toBeTruthy();
    expect(figure()).toBe("At least 15.00 EUR");
    expect(screen.getByText("Too early to say")).toBeTruthy();
  });

  it("J9-3: with no budget, offers one only to who may set it", async () => {
    open("/projects/p1/costs", { "/v1/costs": report() });
    expect(await screen.findByRole("link", { name: "Set a budget" })).toBeTruthy();
    expect(screen.queryByText("Budget")).toBeNull();
    cleanup();
    open("/projects/p1/costs", { "/v1/costs": report() }, [{ actions: ["*/read"] }]);
    await screen.findByText("Where it goes");
    expect(screen.queryByRole("link", { name: "Set a budget" })).toBeNull();
  });

  it("J9-4: over budget already", async () => {
    open("/projects/p1/costs", { "/v1/costs": report(), "/v1/budgets": [budget(12)] });
    expect(await screen.findByText("Over budget by 3.00 EUR")).toBeTruthy();
    const f = (v: number) => String(v);
    expect(verdict(5, 10, 10, f)).toEqual(["ok", "Within budget"]);
    expect(verdict(5, undefined, 10, f)).toEqual(["ok", "Under budget so far"]);
  });

  it("J9-5: on the month's first day, before and after its first hour, with last month one click away", async () => {
    const first = { from: "2026-12-01T00:00:00Z", to: "2026-12-01T00:00:00Z", groups: [], days: [], cost: undefined };
    open("/projects/p1/costs", { "/v1/costs": report(first) });
    expect(await screen.findByText("December has just begun: costs show up after its first hour.")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Last month" }));
    await waitFor(() => expect(costRequests().at(-1)).toMatch(/&partDays=true&from=\d{4}-\d\d-01&to=\d{4}-\d\d-\d\d$/));
    cleanup();
    open("/projects/p1/costs", { "/v1/costs": report({ to: "2026-12-01T05:00:00Z", groups: [app("web", "web", 0.2, 0, { days: [day(1, 0.2)] })], days: [day(1, 0.2)], cost: { amount: 0.2, label: "entered" } }) });
    expect(await screen.findByRole("img", { name: /1 day, 0.20 EUR so far/ })).toBeTruthy();
  });

  it("J9-6 and J9-7: one app costing nearly everything, and twenty of them", async () => {
    const groups = Array.from({ length: 20 }, (_, i) => app(`c${i}`, `app-${i}`, i === 0 ? 900 : 0.004, 0));
    open("/projects/p1/costs", { "/v1/costs": report({ groups }) });
    expect(await screen.findByRole("button", { name: /^app-00/ }).catch(() => screen.getByRole("button", { name: /^app-0900.00 EUR/ }))).toBeTruthy();
    expect(screen.getByRole("button", { name: /^app-10.00400 EUR/ })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Show all 20" }));
    expect(within(screen.getByRole("list", { name: "Where it goes" })).getAllByRole("button").length).toBe(20);
  });
});

it("an app's costs are split by environment, and choosing one is the switch", async () => {
  open("/projects/p1/applications/a1/components/c1/costs", {
    "/v1/components/c1": { metadata: meta("c1", "web", "Component", [{ kind: "Application", id: "a1" }]), spec: {}, status: {} },
    "/v1/applications/a1": { metadata: meta("a1", "store", "Application", [{ kind: "Project", id: "p1" }]), spec: {}, status: {} },
    "/v1/costs": report({ groupBy: "environment", groups: [app("e1", "development", 1, 1), app("e2", "production", 9, 4)] }),
  });
  fireEvent.click(await screen.findByRole("button", { name: /^production13.00 EUR/ }));
  expect(window.location.search).toBe("?env=e2");
  expect(costRequests()[0]).toBe("/v1/costs?scope=Application%2Fa1&groupBy=environment&component=c1&partDays=true&forecast=true");
  await waitFor(() => expect(figure()).toBe("13.00 EUR"));
  fireEvent.click(screen.getByRole("button", { name: "By kind" }));
  expect(await screen.findByRole("button", { name: /^Memory/ })).toBeTruthy();
  expect(figure()).toBe("13.00 EUR");
});

describe("/costs", () => {
  const root = (over: Record<string, unknown> = {}) =>
    report({
      scope: "/",
      groupBy: "project",
      cost: { amount: 40, label: "estimated" },
      groups: [app("p1", "shop", 10, 5)],
      lines: { platform: { usage, cost: { amount: 20, label: "entered" }, days: [day(1, 20)] }, idle: { usage, cost: { amount: 0, label: "entered" } }, shared: { cost: { amount: 5, label: "entered" }, days: [day(6, 5)] } },
      categories: [{ category: "computeHardware", records: 1, amount: 30, days: [day(1, 30)] }, { category: "internet", records: 0, noneRecorded: true, amount: 0 }],
      electricityEstimated: 10,
      electricityEstimatedDays: [day(6, 10)],
      days: [day(1, 30), day(6, 10)],
      ...over,
    });

  it("shows Projects and the platform's own lines, or the kinds of cost", async () => {
    open("/costs", { "/v1/costs": root() });
    const list = await screen.findByRole("list", { name: "Where it goes" });
    expect(within(list).getAllByRole("button").map((b) => b.textContent)).toEqual(["Serendip and its platform20.00 EUR", "shop15.00 EUR", "Shared costs5.00 EUR"]);
    fireEvent.click(screen.getByRole("button", { name: /^Shared costs/ }));
    expect(figure()).toBe("5.00 EUR");
    fireEvent.click(screen.getByRole("button", { name: "By kind" }));
    expect(await screen.findByRole("button", { name: /^Electricity, estimated10.00 EUR/ })).toBeTruthy();
    expect(figure()).toBe("40.00 EUR");
    // How it's worked out, one step away.
    expect(screen.getByText("Storage has no cost of its own.")).toBeTruthy();
    expect(screen.getByText("partly estimated")).toBeTruthy();
    expect(screen.getAllByText(/GET \/v1\/costs\?scope=%2F/).length).toBeGreaterThan(0);
  });

  it("says why apps have no cost when only a shared one was entered", async () => {
    const shared = { platform: { usage, cost: { amount: 0, label: "entered" } }, shared: { cost: { amount: 5, label: "entered" }, days: [day(6, 5)] } };
    const { unmount } = open("/costs", { "/v1/costs": root({ groups: [app("p1", "shop", 0, 0)], lines: shared, coverage: { hours: 126, observedHours: 126, pricedHours: 0, pricedShare: 0 } }) });
    expect(await screen.findByText(/No machine has a price for this period/)).toBeTruthy();
    unmount();
    open("/costs", { "/v1/costs": root() });
    await screen.findByRole("list", { name: "Where it goes" });
    expect(screen.queryByText(/No machine has a price/)).toBeNull();
  });

  it("has its machines, expenses, budgets and prices one step away", async () => {
    open("/costs", { "/v1/costs": root(), "/v1/costs/nodes": { nodes: [], storageNote: "", labels: {} } });
    expect((await screen.findByRole("link", { name: "Expenses" })).getAttribute("href")).toBe("/costs?tab=expenses");
    fireEvent.click(screen.getByRole("button", { name: "More" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "By machine" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Costs by machine" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "Costs", current: false })).toBeTruthy();
  });

  it("points an Owner to the prices when there are none", async () => {
    open("/costs", { "/v1/costs": root({ cost: undefined, forecast: undefined }) });
    expect((await screen.findByRole("link", { name: "Enter what it costs" })).getAttribute("href")).toBe("/costs?tab=expenses");
  });

  it("shows a budget's month in a line, its forecast's parts and what was sent", async () => {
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
    expect(screen.getByText("Will pass the budget by 561.88 EUR")).toBeTruthy();
    expect(screen.getByText(/20.00 EUR measured \+ 100.00 EUR for hours not measured \+ 600.00 EUR for the rest/)).toBeTruthy();
    expect(screen.getByText(/80% spent at 2026-12-06 07:00/)).toBeTruthy();
    expect(screen.getByText("ch1: sent at 2026-12-06 07:00")).toBeTruthy();
    // A Project's budget isn't a platform budget.
    expect(screen.queryByRole("heading", { name: "shop" })).toBeNull();
  });

  it("offers expenses to an Owner at / only", async () => {
    mockFetch({}, contributor);
    goTo("/costs?tab=expenses");
    render(<App />);
    await screen.findByText("No expenses yet");
    await waitFor(() => expect(screen.getByText("Only an Owner of the platform enters or changes expenses.")).toBeTruthy());
    expect((screen.getByRole("button", { name: "Add expense" }) as HTMLButtonElement).disabled).toBe(true);
  });
});

it("a Project's budget is changed in its settings, keeping what the form doesn't show", async () => {
  const b = { ...budget(50), spec: { amount: 50, thresholds: [{ percent: 80, type: "actual" }], channelIds: ["gone"], later: "kept" } };
  open("/projects/p1/settings", { "/v1/projects/p1": { metadata: meta("p1", "shop", "Project"), spec: {}, status: {} }, "/v1/budgets": [b] });
  const options = await screen.findByRole("button", { name: "More for monthly-b1" });
  await waitFor(() => expect((screen.getByRole("button", { name: "Add another" }) as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(options);
  fireEvent.click(screen.getByRole("menuitem", { name: "Change" }));
  const amount = screen.getByLabelText("Amount a month");
  fireEvent.change(amount, { target: { value: "" } });
  fireEvent.click(screen.getByRole("button", { name: "Save budget" }));
  expect(await screen.findByText("Enter an amount above 0.")).toBeTruthy();
  fireEvent.change(amount, { target: { value: "75" } });
  fireEvent.click(screen.getByRole("button", { name: "Save budget" }));
  const sent = () => vi.mocked(fetch).mock.calls.find(([, init]) => init?.method === "PUT");
  await waitFor(() => expect(sent()).toBeTruthy());
  expect(sent()![0]).toBe("/v1/budgets/b1");
  expect(JSON.parse(String(sent()![1]!.body)).spec).toEqual({ amount: 75, thresholds: [{ percent: 80, type: "actual" }], channelIds: ["gone"], later: "kept" });
});

it("an old link to a Project's Costs tab still opens them", async () => {
  open("/projects/p1?tab=costs", { "/v1/costs": report() });
  await screen.findByText("Where it goes");
  expect(window.location.pathname).toBe("/projects/p1/costs");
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

describe("changing an expense", () => {
  const today = "2026-12-28";
  const a = { uid: "uid-a", name: "attic" }, b = { uid: "uid-b", name: "cellar" };
  const linkA = { nodeName: "attic", nodeUID: "uid-a", from: "2026-11-01" };

  it("moves it to another machine from today, and leaves the past", () => {
    expect(relinked([linkA], a, "2026-11-01", today)).toEqual([linkA]);
    expect(relinked([linkA], b, "2026-11-01", today)).toEqual([{ ...linkA, until: today }, { nodeName: "cellar", nodeUID: "uid-b", from: today }]);
    expect(relinked([linkA], undefined, "2026-11-01", today)).toEqual([{ ...linkA, until: today }]);
    // Under way since today: it can end tomorrow at the earliest.
    expect(relinked([{ ...linkA, from: today }], b, today, today)).toEqual([{ ...linkA, from: today, until: "2026-12-29" }, { nodeName: "cellar", nodeUID: "uid-b", from: "2026-12-29" }]);
    // Not begun: nothing to keep.
    expect(relinked([{ ...linkA, from: "2027-01-01" }], b, "2027-01-01", today)).toEqual([{ nodeName: "cellar", nodeUID: "uid-b", from: "2027-01-01" }]);
    // One that ends later is waited for.
    expect(relinked([{ ...linkA, until: "2027-02-01" }], b, "2026-11-01", today)).toEqual([{ ...linkA, until: "2027-02-01" }, { nodeName: "cellar", nodeUID: "uid-b", from: "2027-02-01" }]);
    expect(relinked([], a, "2026-11-01", today)).toEqual([{ nodeName: "attic", nodeUID: "uid-a", from: today }]);
  });

  it("keeps its version, and drops what its new type doesn't have", () => {
    const was = { metadata: meta("e1", "laptop", "Expense"), spec: { type: "asset" as const, category: "computeHardware", amount: 744, lifetimeMonths: 36, from: "2026-11-01", nodeLinks: [linkA] }, status: {} };
    const f = { name: "old-laptop", type: "oneOff", category: "computeHardware", amount: "700", lifetimeMonths: "36", salvage: "5", from: "2026-11-01", until: "", description: "", node: "uid-a" };
    expect(changedExpense(was, f, [a], today)).toEqual({ metadata: { ...was.metadata, name: "old-laptop" }, spec: { type: "oneOff", category: "computeHardware", amount: 700, from: "2026-11-01", nodeLinks: [linkA] } });
  });
});
