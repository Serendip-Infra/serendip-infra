// Spec 035 T005: one menu that switches, the environment that stays, and
// the quick menu (criteria 22 and 24).
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";
import { menus, settingsTabs, type MenuKind } from "../lib/menus";
import { search } from "./QuickMenu";

const res = (id: string, name: string, kind: string, owner?: [string, string], spec: object = {}) => ({
  metadata: { id, name, kind, ownerRefs: owner ? [{ kind: owner[0], id: owner[1] }] : [], labels: {}, annotations: {}, generation: 1, resourceVersion: 1, createdAt: "2026-12-01T00:00:00Z", updatedAt: "2026-12-01T00:00:00Z" },
  spec,
  status: { conditions: [] },
});
const shop = res("p1", "shop", "Project", undefined, { pipeline: { paths: [{ from: "dev", to: ["prod"] }] } });
const envs = [res("prod", "production", "Environment", ["Project", "p1"]), res("dev", "development", "Environment", ["Project", "p1"])];
const app = res("a1", "storefront", "Application", ["Project", "p1"]);
const api = res("c1", "api", "Component", ["Application", "a1"]);
let docs: Record<string, unknown>;
let actions: string[];
beforeEach(() => {
  actions = ["*"];
  docs = {
    "/v1/setup": { state: "done" },
    "/v1/session": { actor: "person:pat", method: "session" },
    "/v1/projects": [shop, res("p2", "blog", "Project")],
    "/v1/projects/p1": shop,
    "/v1/projects/p2": res("p2", "blog", "Project"),
    "/v1/environments?ownerId=p1": envs,
    "/v1/applications": [app],
    "/v1/applications/a1": app,
    "/v1/components": [api],
    "/v1/components/c1": api,
    "/v1/nodes": [],
  };
  vi.spyOn(console, "error").mockImplementation(() => {});
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      if (url.startsWith("/v1/authorization/permissions")) return new Response(JSON.stringify({ scope: "/", permissions: [{ actions }] }));
      return new Response(JSON.stringify(docs[url] ?? []));
    }),
  );
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});
const go = (path: string) => {
  window.history.replaceState(null, "", path);
  render(<App />);
};
const here = () => window.location.pathname + window.location.search;
const menu = () => screen.findByRole("navigation", { name: "Menu" });
const comp = "/projects/p1/applications/a1/components/c1";

describe("the menus", () => {
  it("have the order the spec gives, everywhere", () => {
    const words = (k: MenuKind) => menus[k].map((g) => g.map((e) => e.label).join(", "));
    expect(words("platform")).toEqual(["Home, Projects", "Alerts, Incidents, Approvals, Activity", "Nodes, Packages, Backup, Costs, Templates", "Settings"]);
    expect(words("project")).toEqual(["Overview, Activity", "Apps, Secrets, Volumes", "Alerts, Incidents, Delivery, Costs", "Settings"]);
    expect(words("component")).toEqual(["Overview, Activity", "Deployments, Builds", "Logs, Metrics, Traces, Network, Alerts, Costs", "Terminal, Settings"]);
    for (const kind of ["project", "application", "component"] as const) expect(words(kind)[0]).toBe("Overview, Activity");
    // What's rarely changed is under Settings.
    const tabs = (k: MenuKind) => settingsTabs[k]?.map((e) => e.label).join(", ");
    expect(tabs("project")).toBe("General, Access control");
    expect(tabs("component")).toBe("General, Configuration, Secrets, Volumes, Access control");
    for (const kind of Object.keys(menus) as MenuKind[]) expect(menus[kind].at(-1)!.at(-1)!.label).toBe("Settings");
  });

  it("give the same thing the same name and icon in every menu", () => {
    const icons = new Map<string, string>();
    for (const e of Object.values(menus).flat(2)) {
      if (e.label === "Overview" || e.label === "Projects") continue;
      expect(icons.get(e.label) ?? e.icon, e.label).toBe(e.icon);
      icons.set(e.label, e.icon);
    }
  });

  it("switch: a Project's replaces the platform's, with the way back at its top", async () => {
    go("/projects/p1");
    const m = await menu();
    expect(await within(m).findByRole("link", { name: "Overview", current: "page" })).toBeTruthy();
    expect(within(m).getByRole("link", { name: "All projects" }).getAttribute("href")).toBe("/projects");
    expect(within(m).queryByRole("link", { name: "Nodes" })).toBeNull();
    fireEvent.click(within(m).getByRole("link", { name: "All projects" }));
    expect(await within(m).findByRole("link", { name: "Projects", current: "page" })).toBeTruthy();
    expect(within(m).getByRole("link", { name: "Nodes" })).toBeTruthy();
    expect(screen.getAllByRole("navigation", { name: "Menu" })).toHaveLength(1);
  });

  it("stay while its pages change, and only list pages that exist", async () => {
    go(comp);
    const m = await menu();
    fireEvent.click(await within(m).findByRole("link", { name: "Logs" }));
    expect(here()).toBe(`${comp}/logs`);
    expect(await within(m).findByRole("link", { name: "Logs", current: "page" })).toBeTruthy();
    expect(within(m).queryByRole("link", { name: "Terminal" })).toBeNull();
    expect(await within(m).findByRole("link", { name: "shop" })).toBeTruthy(); // one step back to the Project
  });

  it("keep Settings current on each of its tabs, and nowhere else", async () => {
    go(`${comp}/configuration`);
    const m = await menu();
    expect(await within(m).findByRole("link", { name: "Settings", current: "page" })).toBeTruthy();
    const tabs = screen.getByRole("navigation", { name: "Settings" });
    expect(within(tabs).getByRole("link", { name: "Configuration", current: "page" })).toBeTruthy();
    fireEvent.click(within(tabs).getByRole("link", { name: "General" }));
    expect(here()).toBe(`${comp}/settings`);
    expect(await screen.findByRole("heading", { name: "App settings" })).toBeTruthy();
    fireEvent.click(within(m).getByRole("link", { name: "Logs" }));
    await waitFor(() => expect(screen.queryByRole("navigation", { name: "Settings" })).toBeNull());
  });

  it("have the whole path above, each step a link", async () => {
    go(`${comp}/logs`);
    const path = await screen.findByRole("navigation", { name: "Breadcrumb" });
    await within(path).findByText("api");
    expect(within(path).getAllByRole("link").map((a) => [a.textContent, a.getAttribute("href")])).toEqual([
      ["Projects", "/projects"],
      ["shop", "/projects/p1"],
      ["api", comp],
    ]);
  });

  it("name an app's group on the group's own pages only", async () => {
    docs["/v1/applications/a1"] = res("a1", "shop", "Application", ["Project", "p1"]);
    const crumbs = async () => within(await screen.findByRole("navigation", { name: "Breadcrumb" })).getAllByRole("link").map((a) => a.textContent);
    go(comp);
    await waitFor(async () => expect(await crumbs()).toEqual(["Projects", "shop", "api"]));
    cleanup();
    go("/projects/p1/applications/a1");
    await waitFor(async () => expect(await crumbs()).toEqual(["Projects", "shop", "shop"]));
  });

  it("open and close on a small screen", async () => {
    go("/projects");
    const button = await screen.findByRole("button", { name: "Menu" });
    expect(button.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(button);
    expect(button.getAttribute("aria-expanded")).toBe("true");
    expect((await menu()).contains(document.activeElement)).toBe(true);
    fireEvent.keyDown(document, { key: "Escape" });
    expect(button.getAttribute("aria-expanded")).toBe("false");
    expect(document.activeElement).toBe(button);
    fireEvent.click(button);
    fireEvent.click(document.querySelector(".side-veil")!); // a tap beside it
    expect(button.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(button);
    fireEvent.click(within(await menu()).getByRole("link", { name: "Home" }));
    await waitFor(() => expect(button.getAttribute("aria-expanded")).toBe("false"));
    fireEvent.click(button);
    fireEvent.click(within(await menu()).getByRole("link", { name: "Home" })); // the page that's open already
    expect(button.getAttribute("aria-expanded")).toBe("false");
  });

  it("closes when the window is made wide again, leaving nothing over the page", async () => {
    let changed = () => {};
    const narrow = { matches: true, addEventListener: (_: string, fn: () => void) => (changed = fn), removeEventListener: () => {} };
    vi.stubGlobal("matchMedia", () => narrow);
    go("/projects");
    const button = await screen.findByRole("button", { name: "Menu" });
    fireEvent.click(button);
    expect(document.querySelector(".side-veil")).toBeTruthy();
    narrow.matches = false;
    act(() => changed());
    expect(button.getAttribute("aria-expanded")).toBe("false");
    expect(document.querySelector(".side-veil")).toBeNull();
  });
});

describe("the environment switch", () => {
  const box = async () => (await within(await menu()).findByLabelText("Environment")) as HTMLSelectElement;

  it("offers all, then each in the order releases move", async () => {
    go("/projects/p1");
    expect([...(await box()).options].map((o) => o.text)).toEqual(["All environments", "development", "production"]);
  });

  it("is picked once, kept while moving around, and part of the address", async () => {
    go("/projects/p1");
    fireEvent.change(await box(), { target: { value: "prod" } });
    expect(here()).toBe("/projects/p1?env=prod");
    fireEvent.click(within(await menu()).getByRole("link", { name: "Costs" }));
    expect(here()).toBe("/projects/p1/costs?env=prod");
    expect((await box()).value).toBe("prod");
    fireEvent.change(await box(), { target: { value: "" } });
    expect(here()).toBe("/projects/p1/costs");
  });

  it("is what a shared link says", async () => {
    go(`${comp}/logs?env=dev`);
    expect((await box()).value).toBe("dev");
    const links = within(await menu()).getAllByRole("link").map((a) => a.getAttribute("href")!).filter((h) => h.startsWith("/projects/p1"));
    expect(links.length).toBeGreaterThan(3);
    for (const h of links) expect(h).toContain("env=dev");
  });

  it("says when a page covers all environments anyway", async () => {
    go("/projects/p1/secrets?env=dev");
    expect(await screen.findByText("This page covers all environments.")).toBeTruthy();
    cleanup();
    go("/projects/p1/access?env=dev"); // this one follows it
    await screen.findByRole("heading", { level: 1 });
    await box();
    expect(screen.queryByText("This page covers all environments.")).toBeNull();
  });

  it("moves to another Project in one step, on the same page, without its environment", async () => {
    go("/projects/p1/costs?env=dev");
    fireEvent.change(await within(await menu()).findByLabelText("Project"), { target: { value: "p2" } });
    expect(here()).toBe("/projects/p2/costs");
  });
});

describe("the quick menu", () => {
  const open = async () => {
    await menu();
    fireEvent.keyDown(document, { key: "k", ctrlKey: true });
    return (await screen.findByRole("combobox", { name: /Go to/ })) as HTMLInputElement;
  };
  const options = () => screen.queryAllByRole("option").map((o) => o.textContent);

  it("reaches an app's logs from anywhere, by typing", async () => {
    go("/");
    const input = await open();
    await waitFor(() => {
      fireEvent.change(input, { target: { value: "api logs" } });
      expect(options()).toEqual(["api logsshop"]);
    });
    fireEvent.keyDown(input, { key: "Enter" });
    expect(here()).toBe(`${comp}/logs`);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("moves with the arrows, around the ends", async () => {
    go("/");
    const input = await open();
    fireEvent.change(input, { target: { value: "settings" } });
    const chosen = () => screen.getAllByRole("option").findIndex((o) => o.getAttribute("aria-selected") === "true");
    const n = screen.getAllByRole("option").length;
    expect(n).toBeGreaterThan(2);
    fireEvent.keyDown(input, { key: "ArrowUp" });
    expect(chosen()).toBe(n - 1);
    fireEvent.keyDown(input, { key: "ArrowDown" });
    expect(chosen()).toBe(0);
    expect(input.getAttribute("aria-activedescendant")).toBe(screen.getAllByRole("option")[0]!.id);
  });

  it("offers to create only what the caller may", async () => {
    actions = ["*/read"];
    go("/");
    const input = await open();
    fireEvent.change(input, { target: { value: "shop" } });
    await waitFor(() => expect(options().length).toBeGreaterThan(0)); // the Projects are in
    fireEvent.change(input, { target: { value: "new project" } });
    expect(options()).toEqual([]);
    expect(screen.getByText("Nothing by that name.")).toBeTruthy();
  });

  it("never opens over a question", async () => {
    go("/");
    await menu();
    const d = document.body.appendChild(document.createElement("dialog"));
    d.setAttribute("open", "");
    fireEvent.keyDown(document, { key: "k", ctrlKey: true });
    expect(screen.queryByRole("combobox")).toBeNull();
    d.remove();
  });

  it("puts what starts with the word first", () => {
    const i = (label: string) => ({ label, hint: "", to: "/" });
    expect(search([i("shop api"), i("api"), i("blog")], "api").map((x) => x.label)).toEqual(["api", "shop api"]);
  });
});
