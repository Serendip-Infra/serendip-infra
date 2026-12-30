// Spec 035 T008: a Project's Overview (the board, or one environment) and
// its Settings (environments, their order, delete).
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { forgetShared } from "../../api/shared";
import { App } from "../../App";
import type { Environment } from "../../api/types";
import { orderEnvironments } from "../../lib/pipeline";
import { inARow, moveTo, orderProblem, pathsOf, rowsOf, takeFrom, type Order } from "../../lib/promotion";

const at = "2026-12-26T09:00:00Z";
const meta = (id: string, name: string, owner?: [string, string]) => ({ id, name, ownerRefs: owner ? [{ kind: owner[0], id: owner[1] }] : [], resourceVersion: 3, createdAt: at, updatedAt: at });
const ready = (status: string, reason: string, message = "") => ({ type: "Ready", status, reason, message, lastTransitionTime: at });
const run = (component: string, environment: string, version: number | undefined, r: object | null) => ({ id: `${component}-${environment}`, name: component, component, environment, ...(version ? { release: `${component}-r${version}`, version, releasedAt: at } : {}), ready: r });

const envs = [
  { id: "dev", name: "development" },
  { id: "stg", name: "staging" },
  { id: "prod", name: "production" },
];
const overview = {
  id: "p1",
  name: "shop",
  environments: envs,
  applications: [{ id: "a1", name: "storefront" }],
  components: [
    { id: "web", name: "web", application: "a1" },
    { id: "api", name: "api", application: "a1" },
  ],
  deployments: [
    run("web", "dev", 14, ready("True", "Deployed")),
    run("web", "stg", 13, ready("Unknown", "Progressing")),
    run("api", "dev", 31, ready("False", "DeployFailed", "It stops right after starting")),
    run("api", "stg", undefined, null),
  ],
  attention: { firingAlerts: 0, openIncidents: 0, alerts: [] as object[], incidents: [] as object[] },
};
const pipeline = { paths: [{ from: "dev", to: ["stg"] }, { from: "stg", to: ["prod"] }] };

let docs: Record<string, unknown>;
let calls: Array<{ url: string; method: string; body: unknown }>;
let answer: (url: string, method: string) => Response | undefined;
const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status });

beforeEach(() => {
  calls = [];
  answer = () => undefined;
  const project = { metadata: meta("p1", "shop"), spec: { pipeline }, status: { conditions: [ready("True", "Ready")] } };
  docs = {
    "/v1/setup": { state: "done" },
    "/v1/session": { actor: "person:pat", method: "session" },
    "/v1/projects": [project],
    "/v1/projects/p1": project,
    "/v1/projects/p1/overview": structuredClone(overview),
    "/v1/environments?ownerId=p1": envs.map((e) => ({ metadata: meta(e.id, e.name, ["Project", "p1"]), spec: {}, status: { availability: "single-instance", conditions: [] } })),
    "/v1/volumes?ownerId=dev": [{ metadata: meta("v1", "data", ["Environment", "dev"]), spec: { sizeBytes: 1 }, status: {} }],
    "/v1/costs?scope=Environment%2Fdev": { currency: "EUR", cost: { amount: 3.2, label: "entered" } },
  };
  vi.stubGlobal("scrollTo", () => {});
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      calls.push({ url, method, body: init.body ? JSON.parse(String(init.body)) : undefined });
      const own = answer(url, method);
      if (own) return own;
      if (url.startsWith("/v1/authorization/permissions")) return json(200, { scope: "/", permissions: [{ actions: ["*"] }] });
      return json(200, docs[url] ?? []);
    }),
  );
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
const open = (path: string) => {
  window.history.replaceState(null, "", path);
  render(<App />);
};
const main = () => within(screen.getByRole("main"));
const title = (name: string) => screen.findByRole("heading", { level: 1, name });
const onlyRead = () => {
  answer = (url) => (url.startsWith("/v1/authorization/permissions") ? json(200, { scope: "/", permissions: [{ actions: ["*/read"] }] }) : undefined);
};

describe("the board", () => {
  it("shows every app in every environment, in the order versions move, in words too", async () => {
    open("/projects/p1");
    await title("shop");
    const board = main().getByRole("table");
    expect(within(board).getAllByRole("columnheader").map((h) => h.textContent)).toEqual(["App", "development", "staging", "production"]);
    const cells = (name: string) => within(within(board).getByRole("rowheader", { name }).closest("tr")!).getAllByRole("cell").map((c) => c.querySelector("a")?.getAttribute("aria-label") ?? c.textContent);
    expect(cells("web")).toEqual(["web in development: version 14, running", "web in staging: version 13, in progress", "web in production: not deployed"]);
    expect(cells("api")).toEqual(["api in development: version 31, failing", "api in staging: requested", "api in production: not deployed"]);
    expect(within(board).getByRole("link", { name: /web in staging/ }).getAttribute("href")).toBe("/projects/p1/applications/a1/components/web?env=stg");
    expect(within(board).getByRole("link", { name: "staging" }).getAttribute("href")).toBe("/projects/p1?env=stg");
  });

  it("sets production apart, and only when it's marked", async () => {
    docs["/v1/projects/p1/overview"] = { ...overview, environments: [envs[0], { id: "prod", name: "live", production: true }] };
    open("/projects/p1");
    await title("shop");
    expect(main().getByRole("link", { name: /^live ?\(production\)$/ }).querySelector(".env-production")).toBeTruthy();
    expect(main().getByRole("link", { name: "development" }).querySelector(".env-production")).toBeNull();
  });

  it("says what's wrong above it, naming the environment", async () => {
    docs["/v1/projects/p1/overview"] = {
      ...overview,
      attention: {
        firingAlerts: 2,
        openIncidents: 1,
        alerts: [
          { id: "al1", severity: "critical", summary: "api keeps restarting", component: "api", environment: "dev", incident: "i1", startedAt: at },
          { id: "al2", severity: "warning", summary: "web is slow", component: "web", environment: "stg", startedAt: at },
        ],
        incidents: [{ id: "i1", number: 4, title: "api is down", severity: "high", status: "new", openedAt: at }],
      },
    };
    open("/projects/p1");
    await title("shop");
    const rows = within(main().getAllByRole("list")[0]!).getAllByRole("link");
    expect(rows.map((r) => r.querySelector(".need-title")!.textContent)).toEqual(["api is failing in development", "api is down", "web is slow"]);
    // The platform's own message is on the app's page, not here.
    expect(rows[0]!.textContent).not.toContain("It stops right after starting");
  });

  it("lists every app once, whatever group it's in", async () => {
    docs["/v1/projects/p1/overview"] = { ...overview, applications: [...overview.applications, { id: "a2", name: "billing" }] };
    open("/projects/p1");
    await title("shop");
    expect(main().queryByText("storefront")).toBeNull();
    expect(main().queryByText("billing")).toBeNull();
    cleanup();
    open("/projects/p1/applications");
    await screen.findByRole("main");
    expect((await main().findByRole("link", { name: "billing" })).getAttribute("href")).toBe("/projects/p1/applications/a2");
  });

  it("starts an empty project with an environment", async () => {
    docs["/v1/projects/p1/overview"] = { ...overview, environments: [], applications: [], components: [], deployments: [] };
    open("/projects/p1");
    expect(await screen.findByText("No environments yet")).toBeTruthy();
fireEvent.click(await main().findByRole("button", { name: "Add environment" }));
    expect(await screen.findByRole("form", { name: "Add environment" })).toBeTruthy();
  });

  it("then asks for an app, once", async () => {
    docs["/v1/projects/p1/overview"] = { ...overview, applications: [], components: [], deployments: [] };
    open("/projects/p1");
    expect(await screen.findByText("No apps yet")).toBeTruthy();
    expect(await main().findAllByRole("link", { name: "New app" })).toHaveLength(1);
  });

  it("says when the Project itself isn't in place", async () => {
    docs["/v1/projects"] = [{ metadata: meta("p1", "shop"), spec: {}, status: { conditions: [ready("False", "EnsureFailed", "The platform refused its pipeline")] } }];
    open("/projects/p1");
    await title("shop");
    expect(await main().findByText(/The platform refused its pipeline/)).toBeTruthy();
  });

  it("adds an environment beside the last one, and the switch has it at once", async () => {
    open("/projects/p1");
    await title("shop");
    fireEvent.click(await main().findByRole("button", { name: "Add environment" }));
    const form = await screen.findByRole("form", { name: "Add environment" });
    fireEvent.change(within(form).getByLabelText(/^Name/), { target: { value: "canary" } });
    const made = { metadata: meta("e4", "canary", ["Project", "p1"]), spec: {}, status: {} };
    answer = (url, method) => {
      if (method === "PUT") return json(200, {});
      if (method !== "POST" || url !== "/v1/environments") return undefined;
      docs["/v1/environments?ownerId=p1"] = [...(docs["/v1/environments?ownerId=p1"] as object[]), made];
      return json(201, made);
    };
    fireEvent.click(within(form).getByRole("button", { name: "Add environment" }));
    expect(await within(screen.getByLabelText("Environment")).findByRole("option", { name: "canary" })).toBeTruthy();
  });

  it("offers a reader nothing they can't do, and says why delete isn't possible", async () => {
    onlyRead();
    open("/projects/p1");
    await title("shop");
    expect(main().queryByRole("link", { name: "New app" })).toBeNull();
    expect(main().queryByRole("button", { name: "Add environment" })).toBeNull();
    cleanup();
    open("/projects/p1/settings");
    expect((await screen.findByRole("button", { name: "Delete project" }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByText("Your roles here don't allow deleting this project.")).toBeTruthy();
    expect((screen.getByLabelText("Name") as HTMLInputElement).readOnly).toBe(true);
    expect(screen.queryByRole("button", { name: "Save name" })).toBeNull();
  });
});

describe("one environment", () => {
  it("shows what runs there and what it means, and every link stays in it", async () => {
    open("/projects/p1?env=dev");
    await title("shop, development");
    const rows = within(main().getByRole("table")).getAllByRole("row").slice(1);
    expect(rows.map((r) => within(r).getAllByRole("cell").slice(0, 3).map((c) => c.textContent))).toEqual([
      ["api", "Failing", "v31"],
      ["web", "Running", "v14"],
    ]);
    expect(main().getByRole("link", { name: "web" }).getAttribute("href")).toBe("/projects/p1/applications/a1/components/web?env=dev");
    expect(await main().findByText("Stops: no protection")).toBeTruthy();
    expect(await main().findByText("3.20 EUR")).toBeTruthy();
    expect(main().getByRole("link", { name: /^api is failing/ }).textContent).not.toContain("in development");
    expect(screen.queryByText("This page covers all environments.")).toBeNull();
  });

  it("has its own settings at hand", async () => {
    open("/projects/p1?env=dev");
    await title("shop, development");
    fireEvent.click(await main().findByRole("button", { name: "More" }));
    expect(main().getByRole("menuitem", { name: /Delete environment/ })).toBeTruthy();
    fireEvent.click(main().getByRole("menuitem", { name: /Environment settings/ }));
    expect(await screen.findByRole("dialog", { name: "Edit development" })).toBeTruthy();
  });

  it("says when nothing runs there", async () => {
    open("/projects/p1?env=prod");
    await title("shop, production");
    expect(main().getByText("Nothing runs in production yet")).toBeTruthy();
    fireEvent.click(main().getByRole("link", { name: "See all environments" }));
    await title("shop");
  });

  it("is all there is for someone who can read only that one", async () => {
    docs["/v1/projects"] = [];
    const { name: _hidden, ...rest } = overview;
    docs["/v1/projects/p1/overview"] = { ...rest, environments: [envs[0]], deployments: overview.deployments.filter((d) => d.environment === "dev") };
    open("/projects/p1");
    await title("Shared with you");
    expect(within(main().getByRole("table")).getAllByRole("columnheader")).toHaveLength(2);
    expect(main().queryByRole("button", { name: "More" })).toBeNull();
  });
});

describe("a Project's settings", () => {
  it("adds an environment after the last one, and puts it in the order", async () => {
    answer = (url, method) => (method === "POST" && url === "/v1/environments" ? json(201, { metadata: meta("e4", "canary"), spec: {}, status: {} }) : method === "PUT" ? json(200, {}) : undefined);
    open("/projects/p1/settings");
    fireEvent.click(await screen.findByRole("button", { name: "Add environment" }));
    const form = screen.getByRole("form", { name: "Add environment" });
    fireEvent.change(within(form).getByLabelText(/^Name/), { target: { value: "canary" } });
    expect((within(form).getByLabelText("Promote from") as HTMLSelectElement).value).toBe("prod");
    fireEvent.click(within(form).getByRole("button", { name: "Add environment" }));
    await waitFor(() => expect(screen.queryByRole("form", { name: "Add environment" })).toBeNull());
    expect(calls.find((c) => c.method === "POST")!.body).toEqual({ metadata: { name: "canary", ownerRefs: [{ kind: "Project", id: "p1" }] }, spec: {} });
    const put = calls.find((c) => c.method === "PUT")!;
    expect(put.url).toBe("/v1/projects/p1");
    expect(put.body).toMatchObject({ metadata: { resourceVersion: 3 }, spec: { pipeline: { paths: [...pipeline.paths, { from: "prod", to: ["e4"] }] } } });
  });

  it("says when the environment was added but the order wasn't changed, and doesn't add it twice", async () => {
    answer = (url, method) => (method === "POST" && url === "/v1/environments" ? json(201, { metadata: meta("e4", "canary"), spec: {}, status: {} }) : method === "PUT" ? json(409, { title: "resource version conflict", status: 409 }) : undefined);
    open("/projects/p1/settings");
    fireEvent.click(await screen.findByRole("button", { name: "Add environment" }));
    const form = screen.getByRole("form", { name: "Add environment" });
    fireEvent.change(within(form).getByLabelText(/^Name/), { target: { value: "canary" } });
    fireEvent.click(within(form).getByRole("button", { name: "Add environment" }));
    expect(await within(form).findByText(/was added, but the order wasn't changed/)).toBeTruthy();
    expect(within(form).queryByRole("button", { name: "Add environment" })).toBeNull();
  });

  const froms = () => within(screen.getByRole("list", { name: "Environments" })).getAllByRole("listitem").map((r) => [within(r).queryByRole("combobox"), r] as const).map(([f, r]) => (f ? `${(f as HTMLSelectElement).selectedOptions[0]!.textContent}` : r.textContent!.includes("start here") ? "start" : "none"));
  const names = () => screen.getAllByRole("button", { name: /^Move / }).map((b) => b.getAttribute("aria-label")!.slice(5));

  it("changes the order with the arrow keys, and each field follows", async () => {
    answer = (_url, method) => (method === "PUT" ? json(200, {}) : undefined);
    open("/projects/p1/settings");
    await screen.findByRole("form", { name: "Promotion order" });
    const grip = await screen.findByRole("button", { name: "Move production" });
    expect(screen.queryByRole("button", { name: "Save order" })).toBeNull(); // nothing to save yet
    expect([names(), froms()]).toEqual([["development", "staging", "production"], ["start", "development", "staging"]]);
    fireEvent.keyDown(grip, { key: "ArrowUp" });
    expect([names(), froms()]).toEqual([["development", "production", "staging"], ["start", "development", "production"]]);
    expect(screen.getByText("production: 2 of 3. Versions come from development.")).toBeTruthy();
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Move production" }));
    fireEvent.click(screen.getByRole("button", { name: "Save order" }));
    await waitFor(() => expect(calls.find((c) => c.method === "PUT")?.body).toMatchObject({ spec: { pipeline: { paths: [{ from: "dev", to: ["prod"] }, { from: "prod", to: ["stg"] }] } } }));
  });

  it("changes the order by dragging, live, and Escape puts it back", async () => {
    vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue({ height: 60 } as DOMRect);
    open("/projects/p1/settings");
    const grip = await screen.findByRole("button", { name: "Move development" });
    fireEvent.pointerDown(grip, { button: 0, clientY: 100 });
    fireEvent.pointerMove(window, { clientY: 125 });
    expect(froms()).toEqual(["start", "development", "staging"]); // not past the next one's middle
    fireEvent.pointerMove(window, { clientY: 140 });
    expect(froms()).toEqual(["staging", "start", "development"]); // the rows only look moved until it's dropped
    fireEvent.pointerUp(window);
    expect([names(), froms()]).toEqual([["staging", "development", "production"], ["start", "staging", "development"]]);

    fireEvent.pointerDown(screen.getByRole("button", { name: "Move production" }), { button: 0, clientY: 200 });
    fireEvent.pointerMove(window, { clientY: 0 });
    expect(froms()).toEqual(["production", "staging", "start"]);
    fireEvent.keyDown(window, { key: "Escape" });
    expect(names()).toEqual(["staging", "development", "production"]);
    fireEvent.click(screen.getByRole("button", { name: "Undo" }));
    expect(names()).toEqual(["development", "staging", "production"]);
    expect(screen.queryByRole("button", { name: "Save order" })).toBeNull();
    vi.restoreAllMocks();
  });

  it("lets one environment lead to several, by choosing where it takes from", async () => {
    answer = (_url, method) => (method === "PUT" ? json(200, {}) : undefined);
    open("/projects/p1/settings");
    fireEvent.change(await screen.findByLabelText("Promote to production from"), { target: { value: "dev" } });
    fireEvent.click(screen.getByRole("button", { name: "Save order" }));
    await waitFor(() => expect(calls.find((c) => c.method === "PUT")?.body).toMatchObject({ spec: { pipeline: { paths: [{ from: "dev", to: ["stg", "prod"] }] } } }));
  });

  it("only shows the order to someone who may not change it", async () => {
    onlyRead();
    open("/projects/p1/settings");
    expect(await screen.findByText("from staging")).toBeTruthy();
    expect(screen.queryByRole("button", { name: /^Move / })).toBeNull();
    expect(screen.queryByRole("combobox", { name: /^Promote to/ })).toBeNull();
  });

  it("says when an environment is outside the order", async () => {
    docs["/v1/projects/p1"] = { metadata: meta("p1", "shop"), spec: { pipeline: { paths: [{ from: "dev", to: ["stg"] }] } }, status: {} };
    open("/projects/p1/settings");
    expect((await screen.findByLabelText("Promote to production from") as HTMLSelectElement).selectedOptions[0]!.textContent).toBe("Choose one");
  });

  it("deletes an environment, saying what goes and where versions go then", async () => {
    docs["/v1/graph/Environment/stg/children"] = [{ Kind: "Deployment", ID: "d-stg" }];
    docs["/v1/deployments/d-stg"] = { metadata: meta("d-stg", "web") };
    answer = (_url, method) => (method === "DELETE" ? json(202, {}) : undefined);
    open("/projects/p1/settings");
    const button = await screen.findByRole("button", { name: "Delete staging" });
    await waitFor(() => expect((button as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(button);
    const dialog = await screen.findByRole("dialog", { name: "Delete environment staging?" });
    expect(await within(dialog).findByText("production will then be promoted from development.")).toBeTruthy();
    expect(await within(dialog).findByText("1 deployment")).toBeTruthy();
    const go = within(dialog).getByRole("button", { name: "Delete environment" }) as HTMLButtonElement;
    expect(dialog.closest("form")).toBeNull(); // Enter must not save the order
    expect(go.disabled).toBe(true);
    fireEvent.change(within(dialog).getByLabelText("Type staging to confirm"), { target: { value: "staging" } });
    fireEvent.click(go);
    await waitFor(() => expect(calls.find((c) => c.method === "DELETE")?.url).toBe("/v1/environments/stg?cascade=true"));
  });

  it.each([
    ["the first, with one after it", [{ from: "dev", to: ["stg"] }, { from: "stg", to: ["prod"] }], "development", "New versions will then go straight to staging."],
    ["after one you can't see", [{ from: "hidden", to: ["stg"] }, { from: "stg", to: ["prod"] }], "staging", "production will then be promoted from another environment."],
    ["the last of the order, with another outside it", [{ from: "dev", to: ["stg"] }], "staging", "No promotion order is left: new versions can then go straight to any environment."],
    ["the first, when only one of two is next", [{ from: "dev", to: ["stg", "prod"] }, { from: "prod", to: ["stg"] }], "development", "New versions will then go straight to production."],
  ])("says where versions go after deleting %s", async (_case, paths, name, text) => {
    docs["/v1/projects/p1"] = { metadata: meta("p1", "shop"), spec: { pipeline: { paths } }, status: {} };
    open("/projects/p1/settings");
    const button = await screen.findByRole("button", { name: `Delete ${name}` });
    await waitFor(() => expect((button as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(button);
    expect(await screen.findByText(text)).toBeTruthy();
  });

  it("asks for a new first environment before deleting one that leads to several", async () => {
    docs["/v1/projects/p1"] = { metadata: meta("p1", "shop"), spec: { pipeline: { paths: [{ from: "dev", to: ["stg", "prod"] }] } }, status: {} };
    open("/projects/p1/settings");
    const button = await screen.findByRole("button", { name: "Delete development" });
    await waitFor(() => expect(button.title).toBe("Several environments come right after it. First choose which one is next."));
    expect((button as HTMLButtonElement).disabled).toBe(true);
  });

  it("changes an environment, even when only its status changed meanwhile", async () => {
    let puts = 0;
    answer = (url, method) => (method === "PUT" && url === "/v1/environments/stg" ? (++puts === 1 ? json(409, { title: "resource version conflict", status: 409 }) : json(200, {})) : undefined);
    const stg = (docs["/v1/environments?ownerId=p1"] as Array<{ metadata: { id: string } }>).find((e) => e.metadata.id === "stg")!;
    docs["/v1/environments/stg"] = { ...stg, metadata: { ...stg.metadata, resourceVersion: 99 } };
    open("/projects/p1/settings");
    const button = await screen.findByRole("button", { name: "Edit staging" });
    await waitFor(() => expect((button as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(button);
    const dialog = await screen.findByRole("dialog", { name: "Edit staging" });
    const field = within(dialog).getByLabelText("Name");
    fireEvent.change(field, { target: { value: "production" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    expect(within(dialog).getByText("This project already has production.")).toBeTruthy();
    expect(puts).toBe(0);
    fireEvent.change(field, { target: { value: "acceptance" } });
    fireEvent.click(within(dialog).getByRole("checkbox", { name: /^This is production/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(puts).toBe(2));
    expect(calls.filter((c) => c.method === "PUT").at(-1)!.body).toMatchObject({ metadata: { name: "acceptance", resourceVersion: 99 }, spec: { production: true } });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("lets an Owner allow terminals in an environment, and anyone who may change it turn them off", async () => {
    const list = docs["/v1/environments?ownerId=p1"] as Array<{ metadata: { id: string }; spec: object }>;
    docs["/v1/environments?ownerId=p1"] = list.map((e) => (e.metadata.id === "stg" ? { ...e, spec: { terminals: true } } : e));
    let not: string[] = [];
    answer = (url, method) => (method === "PUT" ? json(200, {}) : url.startsWith("/v1/authorization/permissions") ? json(200, { permissions: [{ actions: ["*"], notActions: not }] }) : undefined);
    const edit = async (env: string) => {
      const button = await screen.findByRole("button", { name: `Edit ${env}` });
      await waitFor(() => expect((button as HTMLButtonElement).disabled).toBe(false));
      fireEvent.click(button);
      const dialog = await screen.findByRole("dialog", { name: `Edit ${env}` });
      return { dialog, box: within(dialog).getByRole("checkbox", { name: "Allow terminals in its apps" }) as HTMLInputElement };
    };
    open("/projects/p1/settings");
    const dev = await edit("development");
    await waitFor(() => expect(dev.box.disabled).toBe(false));
    fireEvent.click(dev.box);
    fireEvent.click(within(dev.dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls.find((c) => c.method === "PUT")).toMatchObject({ url: "/v1/environments/dev", body: { spec: { terminals: true } } }));
    cleanup();
    forgetShared();

    calls = [];
    not = ["serendip/environments/allowTerminals/action"];
    open("/projects/p1/settings");
    const again = await edit("development");
    expect(await within(again.dialog).findByText("Only an Owner can allow them.")).toBeTruthy();
    expect(again.box.disabled).toBe(true);
    fireEvent.click(within(again.dialog).getByRole("button", { name: "Cancel" }));
    const stg = await edit("staging");
    expect([stg.box.checked, stg.box.disabled]).toEqual([true, false]);
    fireEvent.click(stg.box);
    fireEvent.click(within(stg.dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls.find((c) => c.method === "PUT")).toMatchObject({ url: "/v1/environments/stg", body: { spec: { terminals: false } } }));
  });

  it("can let versions move between any environments, and go back to an order", async () => {
    answer = (_url, method) => (method === "PUT" ? json(200, {}) : undefined);
    open("/projects/p1/settings");
    fireEvent.click(await screen.findByRole("button", { name: "Between any environments" }));
    expect(screen.queryByLabelText("Promote to staging from")).toBeNull();
    expect(screen.getByText("Every environment also takes new versions directly, production too.")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Save order" }));
    await waitFor(() => expect(calls.find((c) => c.method === "PUT")?.body).toMatchObject({ spec: { pipeline: { paths: [] } } }));
    cleanup();
    forgetShared();

    docs["/v1/projects/p1"] = { metadata: meta("p1", "shop"), spec: {}, status: {} };
    docs["/v1/environments?ownerId=p1"] = (docs["/v1/environments?ownerId=p1"] as any[]).map((e) => (e.metadata.id === "prod" ? { ...e, spec: { production: true } } : e));
    open("/projects/p1/settings");
    await screen.findByText(/Every environment also takes new versions directly/);
    fireEvent.click(await screen.findByRole("button", { name: "In an order" }));
    expect(names()).toEqual(["development", "staging", "production"]); // production last
    expect(froms()).toEqual(["start", "development", "staging"]);
    fireEvent.click(screen.getByRole("button", { name: "Undo" }));
    expect(screen.getByRole("button", { name: "Between any environments" }).getAttribute("aria-pressed")).toBe("true");
  });

  it("renames the project, on what it is now, and refuses a name that's taken", async () => {
    docs["/v1/projects"] = [...(docs["/v1/projects"] as object[]), { metadata: meta("p2", "blog"), spec: {}, status: {} }];
    let refused = 0;
    answer = (_url, method) => (method !== "PUT" ? undefined : refused++ === 0 ? json(409, { title: "resource version conflict", status: 409 }) : json(200, {}));
    open("/projects/p1/settings");
    const field = await screen.findByLabelText("Name");
    const save = (await screen.findByRole("button", { name: "Save name" })) as HTMLButtonElement;
    expect(save.disabled).toBe(true);
    fireEvent.change(field, { target: { value: "blog" } });
    expect(await screen.findByText("There's already a project named blog.")).toBeTruthy();
    expect(save.disabled).toBe(true);
    fireEvent.change(field, { target: { value: "store" } });
    fireEvent.click(save);
    expect(await screen.findByText("shop is now store")).toBeTruthy();
    const puts = calls.filter((c) => c.method === "PUT");
    expect(puts.map((c) => c.url)).toEqual(["/v1/projects/p1", "/v1/projects/p1"]); // its status moved on once
    expect(puts[1]!.body).toMatchObject({ metadata: { id: "p1", name: "store" }, spec: { pipeline } });
  });

  it("deletes only once the name is typed, when other things go too", async () => {
    docs["/v1/graph/Project/p1/children"] = [{ Kind: "Environment", ID: "dev" }];
    docs["/v1/environments/dev"] = { metadata: meta("dev", "development") };
    open("/projects/p1/settings");
    fireEvent.click(await screen.findByRole("button", { name: "Delete project" }));
    const dialog = within(await screen.findByRole("dialog"));
    const typed = await dialog.findByLabelText("Type shop to confirm");
    const confirm = dialog.getByRole("button", { name: "Delete project" }) as HTMLButtonElement;
    expect(confirm.disabled).toBe(true);
    fireEvent.change(typed, { target: { value: "shop" } });
    expect(confirm.disabled).toBe(false);
    fireEvent.click(confirm);
    await waitFor(() => expect(calls.find((c) => c.method === "DELETE")?.url).toBe("/v1/projects/p1?cascade=true"));
  });
});

describe("a promotion order", () => {
  const name = (id: string) => id;
  it("keeps what it can't show, and merges steps from one environment", () => {
    expect(pathsOf({ b: ["a"], c: ["a"] }, undefined)).toEqual([{ from: "a", to: ["b", "c"] }]);
    expect(pathsOf({ b: ["a"] }, [{ from: "a", to: ["b", "hidden"] }])).toEqual([{ from: "a", to: ["hidden", "b"] }]);
    expect(pathsOf({ a: [], b: [] }, [{ from: "a", to: ["b"] }])).toEqual([]);
  });
  it("is the same list everywhere, whatever order its steps are written in", () => {
    const list = ["a", "b", "c"].map((id) => ({ metadata: meta(id, id), spec: {}, status: {} })) as unknown as Environment[];
    // c was dragged above a, which leads to b: the board said a, b, c.
    const paths = pathsOf({ a: ["c"], b: ["a"], c: [] }, [{ from: "a", to: ["b"] }], ["c", "a", "b"]);
    expect(orderEnvironments({ paths }, list).map((x) => x.env.metadata.id)).toEqual(["c", "a", "b"]);
    // Two after the same one stay as they were put.
    expect(orderEnvironments({ paths: pathsOf({ a: [], b: ["a"], c: ["a"] }, undefined, ["a", "c", "b"]) }, list).map((x) => x.env.metadata.id)).toEqual(["a", "c", "b"]);
  });
  const chain = { a: [], b: ["a"], c: ["b"] };
  const fork = { a: [], b: ["a"], c: ["a"] };
  it.each([
    ["the last one up", chain, "c", 1, { a: [], b: ["c"], c: ["a"] }],
    ["the last one to the top", chain, "c", 0, { a: ["c"], b: ["a"], c: [] }],
    ["the first one to the end", chain, "a", 2, { a: ["c"], b: [], c: ["b"] }],
    ["the middle one down", chain, "b", 2, { a: [], b: ["c"], c: ["a"] }],
    ["one of two between", fork, "c", 1, { a: [], b: ["c"], c: ["a"] }],
    ["the first of a fork to the end", fork, "a", 2, { a: ["c"], b: [], c: ["b"] }],
  ])("moves %s", (_what, from, id, to, want) => {
    const got = moveTo(from, ["a", "b", "c"], id, to);
    expect(got.order).toEqual(want);
    expect(got.rows.indexOf(id)).toBe(to);
    expect(orderProblem(got.order, name)).toBeUndefined();
  });
  it("stays an order that works, wherever anything is moved or taken from", () => {
    const ids = ["a", "b", "c", "d"];
    const starts: Order[] = [inARow(ids), { a: [], b: ["a"], c: ["a"], d: ["a"] }, { a: [], b: ["a"], c: ["b"], d: ["b"] }, { a: [], b: ["a"], c: ["a"], d: ["b", "c"] }];
    for (const order of starts)
      for (const id of ids) {
        const rows = rowsOf(order, ids);
        for (let i = 0; i < 4; i++) expect(orderProblem(moveTo(order, rows, id, i).order, name)).toBeUndefined();
        for (const from of ids.filter((x) => x !== id)) {
          const got = takeFrom(order, rows, id, from);
          expect(got.order[id]).toEqual([from]);
          // The first one can lose its place, but nothing is left without a way to it.
          expect(orderProblem(got.order, name)).toBeUndefined();
          expect([...got.rows].sort()).toEqual(ids);
        }
      }
  });
  it("has one start, and reaches every environment in it", () => {
    expect(orderProblem({ a: [], b: ["a"], c: ["a"] }, name)).toBeUndefined();
    expect(orderProblem({ a: [], b: ["a"], c: [], d: ["c"] }, name)).toBe("Only one can be first, not a and c.");
    expect(orderProblem({ a: [], b: ["a"], c: ["d"], d: ["c"] }, name)).toBe("Versions can't reach c or d.");
  });
});
