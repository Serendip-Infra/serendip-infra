// Spec 035 item 50: addresses say names, and IDs always open.
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";
import { forgetShared } from "../api/shared";
import { overviewOf } from "../test-overview";
import { forgetNames, inward, outward } from "./names";
import { nameAddresses } from "./router";

const uid = (n: number) => `01a2b58c-ecbf-7a06-9e2c-${String(n).padStart(12, "0")}`;
const [shop, twinA, twinB, dev, odd, prodA, prodB, main, side, web, api1, api2] = Array.from({ length: 12 }, (_, i) => uid(i + 1)) as string[];
const at = "2026-12-27T09:00:00Z";
const res = (id: string, name: string, kind: string, owner?: [string, string], spec = {}) => ({ metadata: { id, name, kind, createdAt: at, updatedAt: at, resourceVersion: 1, ownerRefs: owner ? [{ kind: owner[0], id: owner[1] }] : [] }, spec, status: {} });

let projects: ReturnType<typeof res>[];
let envs: ReturnType<typeof res>[];
const groups = [res(main!, "shop", "Application", ["Project", shop!]), res(side!, "side", "Application", ["Project", shop!])];
const comps = [res(web!, "web", "Component", ["Application", main!], { image: "x" }), res(api1!, "api", "Component", ["Application", main!], { image: "x" }), res(api2!, "api", "Component", ["Application", side!], { image: "x" })];

beforeEach(() => {
  forgetShared();
  projects = [res(shop!, "shop", "Project"), res(twinA!, "twin", "Project"), res(twinB!, "twin", "Project")];
  envs = [res(dev!, "development", "Environment", ["Project", shop!]), res(odd!, "settings", "Environment", ["Project", shop!]), res(prodA!, "prod", "Environment", ["Project", shop!]), res(prodB!, "prod", "Environment", ["Project", shop!])];
  vi.stubGlobal("scrollTo", () => {});
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
      if (url === "/v1/session") return json(200, { actor: "person:pat", method: "session" });
      if (url.startsWith("/v1/authorization/permissions")) return json(200, { permissions: [{ actions: ["*"], dataActions: ["*"] }] });
      if (url === "/v1/projects") return json(200, projects);
      if (url === `/v1/projects/${shop}/overview`) return json(200, overviewOf(projects[0]!, envs, groups, comps, []));
      if (url.startsWith("/v1/environments?ownerId=")) return json(200, envs);
      const one = [...projects, ...groups, ...comps].find((x) => url.endsWith(`/${x.metadata.id}`));
      return one ? json(200, one) : json(url.startsWith("/v1/projects/") ? 404 : 200, []);
    }),
  );
  nameAddresses();
});
afterEach(() => {
  cleanup();
  forgetNames();
  vi.unstubAllGlobals();
});
const open = async (path: string) => {
  window.history.replaceState(null, "", path);
  render(<App />);
  await screen.findByRole("main");
};
const bar = () => window.location.pathname + window.location.search;
const app = (group: string, comp: string) => `/projects/${shop}/applications/${group}/components/${comp}`;

describe("addresses with names", () => {
  it("open what they say, first thing", async () => {
    await open("/projects/shop/development/apps/web/configuration");
    expect(await screen.findByRole("heading", { name: "Configuration" })).toBeTruthy();
    expect(await screen.findByRole("option", { name: "development", selected: true })).toBeTruthy();
    expect(bar()).toBe("/projects/shop/development/apps/web/configuration");
    const tabs = within(screen.getByRole("navigation", { name: "Settings" }));
    fireEvent.click(tabs.getByRole("link", { name: "Volumes" }));
    expect(bar()).toBe("/projects/shop/development/apps/web/volumes");
    await waitFor(() => expect(tabs.getByRole("link", { name: "Volumes" }).getAttribute("href")).toBe("/projects/shop/development/apps/web/volumes"));
    fireEvent.change(screen.getByLabelText("Environment"), { target: { value: "" } });
    expect(bar()).toBe("/projects/shop/apps/web/volumes");
  });

  it("replace an old address with IDs, which still opens", async () => {
    await open(`${app(main!, web!)}/configuration?env=${dev}`);
    expect(await screen.findByRole("heading", { name: "Configuration" })).toBeTruthy();
    await waitFor(() => expect(bar()).toBe("/projects/shop/development/apps/web/configuration"));
  });

  it("lead back to the same page, both ways", async () => {
    await open("/projects/shop");
    await screen.findByRole("table", { name: /Which version/ });
    for (const [inside, shown] of [
      [`/projects/${shop}`, "/projects/shop"],
      [`/projects/${shop}?env=${dev}`, "/projects/shop/development"],
      [`/projects/${shop}/costs?month=last&env=${dev}`, "/projects/shop/development/costs?month=last"],
      [`/projects/${shop}/applications`, "/projects/shop/apps"],
      [`/projects/${shop}/applications/new?env=${dev}`, "/projects/shop/development/apps/new"],
      [`/projects/${shop}/applications/${side}/topology`, "/projects/shop/groups/side/topology"],
      [`/projects/${shop}/applications/${side}/components/new`, "/projects/shop/groups/side/apps/new"],
      [`${app(main!, web!)}/builds/b1#log`, "/projects/shop/apps/web/builds/b1#log"],
      // Two apps called api: each says its group.
      [app(main!, api1!), `/projects/shop/groups/${main && "shop"}/apps/api`],
      [app(side!, api2!), "/projects/shop/groups/side/apps/api"],
      // Two projects, or two environments, of one name, and one named like a page: IDs.
      [`/projects/${twinA}/costs`, `/projects/${twinA}/costs`],
      [`/projects/${shop}?env=${prodB}`, `/projects/shop/${prodB}`],
      [`/projects/${shop}?env=${odd}`, `/projects/shop/${odd}`],
      // Not something with a name.
      ["/projects/new", "/projects/new"],
      ["/costs?scope=/", "/costs?scope=/"],
    ] as const) {
      expect(outward(inside)).toBe(shown);
      expect(inward(shown)).toBe(inside.replace("month=last&env=" + dev, `month=last&env=${dev}`));
    }
  });

  it("say when nothing, or more than one thing, has the name", async () => {
    await open("/projects/nothing-here/costs");
    expect(await screen.findByText("Page not found")).toBeTruthy();
    cleanup();
    await open("/projects/shop/nowhere/apps/web");
    expect(await screen.findByText("Page not found")).toBeTruthy();
    cleanup();
    await open("/projects/twin");
    expect(await screen.findByText("More than one thing has this name")).toBeTruthy();
  });

  it("follow a rename, and Back still works", async () => {
    await open("/projects/shop/development");
    await screen.findByRole("heading", { name: "shop, development" });
    envs[0]!.metadata.name = "dev";
    cleanup();
    forgetShared();
    render(<App />); // reads the overview again
    await waitFor(() => expect(bar()).toBe("/projects/shop/dev"));
    expect(inward("/projects/shop/development")).toBe(`/projects/${shop}?env=${dev}`);
  });
});
