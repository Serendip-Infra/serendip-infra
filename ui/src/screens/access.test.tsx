import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { forgetShared } from "../api/shared";
import { App } from "../App";
import { formatRequest } from "../components/ApiEquivalent";
import { allows, matches, parseScopeParam, scopeParam } from "../lib/permissions";

const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

let calls: Array<{ url: string; init: RequestInit }>;

function mockFetch(routes: Record<string, unknown>, fallback: (url: string, init: RequestInit) => Response = () => json(200, [])) {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      calls.push({ url, init });
      const key = `${init.method ?? "GET"} ${url}`;
      if (key in routes) return json(200, routes[key]);
      if (url in routes && (init.method ?? "GET") === "GET") return json(200, routes[url]);
      // Spec 030's cost and insights answers are objects, not lists: a
      // page that shows them gets 404 here unless a test names the route.
      if (url.startsWith("/v1/costs") || url.startsWith("/v1/insights/delivery")) return json(404, { title: "not found", status: 404 });
      return fallback(url, init);
    }),
  );
}

const goTo = (path: string) => window.history.replaceState(null, "", path);

beforeEach(() => {
  goTo("/");
  vi.stubGlobal("scrollTo", () => {});
});
afterEach(() => {
  cleanup();
  forgetShared();
  vi.unstubAllGlobals();
});

const session = { actor: "person:pat", method: "session" };
const reader = { scope: "/", permissions: [{ actions: ["*/read"] }] };
const owner = { scope: "/", permissions: [{ actions: ["*"] }] };
const perms = (scope: string) => `/v1/authorization/permissions?scope=${encodeURIComponent(scope)}`;

const app = { metadata: { id: "app1", name: "storefront", kind: "Application", createdAt: "2026-10-18T00:00:00Z", updatedAt: "2026-10-18T00:00:00Z", resourceVersion: 1 }, spec: {}, status: {} };
const comp = {
  metadata: { id: "c1", name: "web", kind: "Component", ownerRefs: [{ kind: "Application", id: "app1" }], createdAt: "2026-10-18T00:00:00Z", updatedAt: "2026-10-18T00:00:00Z", resourceVersion: 1 },
  spec: { image: "nginx:1.27" },
  status: {},
};

const roles = [
  { metadata: { id: "r-owner", name: "Owner", kind: "RoleDefinition" }, spec: { roleName: "Owner", permissions: [{ actions: ["*"] }] }, status: {}, builtIn: true },
  { metadata: { id: "r-reader", name: "Reader", kind: "RoleDefinition" }, spec: { roleName: "Reader", permissions: [{ actions: ["*/read"] }] }, status: {}, builtIn: true },
  {
    metadata: { id: "r-secrets", name: "Secrets User", kind: "RoleDefinition" },
    spec: { roleName: "Secrets User", permissions: [{ actions: ["serendip/secrets/read"], dataActions: ["serendip/secrets/value/read"] }] },
    status: {},
    builtIn: true,
  },
];

describe("permission matching", () => {
  it("mirrors the server's wildcard rules", () => {
    expect(matches("*/read", "serendip/components/read")).toBe(true);
    expect(matches("serendip/*", "SERENDIP/Components/Write")).toBe(true);
    expect(matches("serendip/components/read", "serendip/components/write")).toBe(false);
    expect(matches("*/read", "serendip/components/write")).toBe(false);
  });

  it("subtracts notActions within a block and keeps data actions separate", () => {
    const contributor = [{ actions: ["*"], notActions: ["serendip/authorization/*/write"] }];
    expect(allows(contributor, "serendip/components/write")).toBe(true);
    expect(allows(contributor, "serendip/authorization/roleAssignments/write")).toBe(false);
    expect(allows([{ actions: ["*"] }], "serendip/secrets/value/read", true)).toBe(false);
    // Another block still grants what one block excludes: roles add up.
    expect(allows([...contributor, { actions: ["serendip/authorization/roleAssignments/write"] }], "serendip/authorization/roleAssignments/write")).toBe(true);
  });

  it("round-trips scopes", () => {
    expect(scopeParam({})).toBe("/");
    expect(scopeParam({ kind: "Component", id: "c1" })).toBe("Component/c1");
    expect(parseScopeParam("Component/c1")).toEqual({ kind: "Component", id: "c1" });
    expect(parseScopeParam("/")).toEqual({});
    expect(parseScopeParam("bad")).toBeUndefined();
    expect(parseScopeParam("a/b/c")).toBeUndefined();
  });
});

describe("permission-aware controls", () => {
  it("shows a Reader no create, edit or delete controls", async () => {
    mockFetch({ "/v1/session": session, [perms("/")]: reader, [perms("Application/app1")]: reader, [perms("Component/c1")]: reader, "/v1/applications": [app], "/v1/applications/app1": app, "/v1/components/c1": comp });
    goTo("/applications");
    render(<App />);
    await screen.findByRole("link", { name: "storefront" });
    await waitFor(() => expect(calls.some((c) => c.url === perms("/"))).toBe(true));
    expect(screen.queryByRole("link", { name: "New app" })).toBeNull();
    cleanup();

    goTo("/applications/app1");
    render(<App />);
    await screen.findByRole("heading", { name: "storefront" });
    await waitFor(() => expect(calls.some((c) => c.url === perms("Application/app1"))).toBe(true));
    expect(screen.queryByRole("link", { name: "New app" })).toBeNull();
    cleanup();

    goTo("/applications/app1/components/c1");
    render(<App />);
    await screen.findByRole("heading", { name: "web" });
    // Delete is an action on what's on screen: shown disabled, with why
    // (ui/DESIGN.md, spec 019).
    fireEvent.click(await screen.findByRole("button", { name: "More" }));
    await screen.findByText("Your roles here don't allow deleting this app.");
    expect(screen.getByRole("menuitem", { name: /^Delete app/ }).getAttribute("aria-disabled")).toBe("true");
    cleanup();

    // Its configuration is there to read, and not as a form.
    goTo("/applications/app1/components/c1/edit");
    render(<App />);
    expect(await screen.findByText("Your roles here don't allow changing this app.")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull();
  });

  it("offers an Owner the same controls", async () => {
    mockFetch({ "/v1/session": session, [perms("/")]: owner, [perms("Component/c1")]: owner, "/v1/applications": [app], "/v1/applications/app1": app, "/v1/components/c1": comp });
    goTo("/applications");
    render(<App />);
    expect(await screen.findByRole("link", { name: "New app" })).toBeTruthy();
    cleanup();
    goTo("/applications/app1/components/c1/edit");
    render(<App />);
    expect(await screen.findByRole("button", { name: "Save changes" })).toBeTruthy();
  });

  it("keeps controls disabled while access is unknown", async () => {
    mockFetch({ "/v1/session": session, "/v1/applications/app1": app, "/v1/components/c1": comp }, (url) =>
      url.startsWith("/v1/authorization/permissions") ? json(503, { title: "not ready", status: 503 }) : json(200, []),
    );
    goTo("/applications/app1/components/c1");
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: "More" }));
    expect(screen.getByRole("menuitem", { name: /^Delete app/ }).getAttribute("aria-disabled")).toBe("true");
    cleanup();
    goTo("/applications/app1/components/c1/edit");
    render(<App />);
    expect(await screen.findByText(/Your access couldn't be checked/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull();
  });
});

describe("access control", () => {
  const scope = "Application/app1";
  const assignments = [
    {
      metadata: { id: "ra1", name: "x", kind: "RoleAssignment" },
      spec: { principal: { type: "person", id: "sub-ann" }, roleDefinitionId: "r-reader", scope: { kind: "Application", id: "app1" } },
      status: {},
    },
    { metadata: { id: "ra2", name: "x", kind: "RoleAssignment" }, spec: { principal: { type: "group", id: "platform" }, roleDefinitionId: "r-owner", scope: {} }, status: {}, inherited: true },
    {
      metadata: { id: "ra3", name: "x", kind: "RoleAssignment" },
      spec: { principal: { type: "apiKey", id: "ci" }, roleDefinitionId: "r-secrets", scope: { kind: "Project", id: "p1" } },
      status: {},
      inherited: true,
    },
  ];
  const principals = [{ type: "person", id: "sub-ann", displayName: "ann", groups: ["platform"], firstSeen: "2026-10-18T00:00:00Z", lastSeen: "2026-10-18T00:00:00Z" }];
  const routes = (p: unknown) => ({
    "/v1/session": session,
    [perms(scope)]: p,
    [`/v1/authorization/roleAssignments?scope=${encodeURIComponent(scope)}`]: assignments,
    "/v1/authorization/roleDefinitions": roles,
    "/v1/authorization/principals": principals,
    "/v1/applications/app1": app,
  });

  const open = (p: unknown, fallback?: (url: string, init: RequestInit) => Response, extra: Record<string, unknown> = {}) => {
    mockFetch({ ...routes(p), "/v1/projects/p1": { metadata: { id: "p1", name: "shop", kind: "Project" }, spec: {}, status: {} }, ...extra }, fallback);
    goTo(`/access?scope=${encodeURIComponent(scope)}`);
    render(<App />);
  };
  const posting = (url: string, init: RequestInit) => (init.method === "POST" && url === "/v1/authorization/roleAssignments" ? json(201, assignments[0]) : json(200, []));
  const give = async () => {
    // Disabled until the caller's permissions are known.
    await waitFor(() => expect((screen.getByRole("button", { name: "Give access" }) as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(screen.getByRole("button", { name: "Give access" }));
    return screen.findByRole("form", { name: "Give access" });
  };
  const check = async () => {
    fireEvent.click(await screen.findByRole("button", { name: "Check access" }));
    return screen.findByRole("form", { name: "Check access" });
  };
  const sent = () => JSON.parse(calls.find((c) => c.init.method === "POST")!.init.body as string);

  // J7-2: access from above says where it was given, and links there.
  it("says where each role was given, and links to where an inherited one is changed", async () => {
    open(reader);
    const rows = within(await screen.findByRole("table")).getAllByRole("row").slice(1);
    expect(await within(rows[0]!).findByText("Application storefront")).toBeTruthy();
    expect(await within(rows[0]!).findByText("ann")).toBeTruthy();
    expect(within(rows[1]!).getByRole("link", { name: "The whole platform" }).getAttribute("href")).toBe("/access?scope=%2F");
    expect((await within(rows[2]!).findByRole("link", { name: "The whole project shop" })).getAttribute("href")).toMatch(/Project%2Fp1|\/projects\/p1\/access/);
    expect(screen.getByText("A role given higher up is changed or removed there.")).toBeTruthy();
    // The name tells ann apart, so her identifier isn't shown; a name two people share is.
    expect(within(rows[0]!).queryByText("sub-ann")).toBeNull();
    cleanup();
    forgetShared();
    open(reader, undefined, { "/v1/authorization/principals": [...principals, { ...principals[0]!, id: "sub-ann2" }] });
    expect(await screen.findByText("sub-ann")).toBeTruthy();
    expect(await screen.findByText("Roles here apply to application storefront and everything in it.")).toBeTruthy();
    // A Reader can't give access, is told so, and gets no remove control.
    expect(await screen.findByText("Your roles here don't allow giving access.")).toBeTruthy();
    expect(screen.queryByRole("button", { name: /^Remove/ })).toBeNull();
  });

  it("sends exactly the request it shows, and says what it will do first", async () => {
    open(owner, posting);
    const form = await give();
    fireEvent.change(within(form).getByLabelText("Person"), { target: { value: "sub-bob" } });
    // No role is chosen for the person: the first in the list is Owner.
    fireEvent.click(within(form).getByRole("button", { name: "Give access" }));
    expect(within(form).getByText("Choose a role.")).toBeTruthy();
    expect(calls.some((c) => c.init.method === "POST")).toBe(false);
    fireEvent.change(within(form).getByLabelText("Role"), { target: { value: "r-reader" } });
    fireEvent.change(within(form).getByLabelText("Why (optional)"), { target: { value: "on call" } });
    await waitFor(() => expect(within(form).getByRole("status").textContent).toBe("sub-bob will be Reader in application storefront."));
    const shown = within(form).getByText(/POST \/v1\/authorization\/roleAssignments/).textContent ?? "";
    fireEvent.click(within(form).getByRole("button", { name: "Give access" }));
    expect(await screen.findByText("sub-bob is now Reader in application storefront")).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(sent()).toEqual({ metadata: {}, spec: { principal: { type: "person", id: "sub-bob" }, roleDefinitionId: "r-reader", scope: { kind: "Application", id: "app1" }, description: "on call" } });
    expect(shown).toBe(formatRequest({ method: "POST", path: "/v1/authorization/roleAssignments", body: sent() }));
  });

  // J7-1: the wrong scope chosen by accident.
  it("in a Project, names every environment it reaches, or gives access in only one", async () => {
    const env = (id: string, name: string) => ({ metadata: { id, name, kind: "Environment", ownerRefs: [{ kind: "Project", id: "p1" }] }, spec: {}, status: {} });
    const at = "/v1/authorization/roleAssignments?scope=Project%2Fp1";
    mockFetch(
      { ...routes(owner), [perms("Project/p1")]: owner, [at]: [], "/v1/projects/p1": { metadata: { id: "p1", name: "shop", kind: "Project" }, spec: {}, status: {} }, "/v1/environments?ownerId=p1": [env("e1", "development"), env("e2", "production")] },
      posting,
    );
    goTo("/projects/p1/access");
    render(<App />);
    expect(await screen.findByText("Roles here apply to the whole project shop and everything in it.")).toBeTruthy();
    const form = await give();
    fireEvent.change(within(form).getByLabelText("Person"), { target: { value: "ann" } });
    fireEvent.change(within(form).getByLabelText("Role"), { target: { value: "r-reader" } });
    expect(within(form).getByRole("status").textContent).toBe("ann will be Reader in the whole project shop, every environment included: development, production.");
    fireEvent.change(within(form).getByLabelText("Where"), { target: { value: "e1" } });
    expect(within(form).getByRole("status").textContent).toBe("ann will be Reader in development.");
    fireEvent.click(within(form).getByRole("button", { name: "Give access" }));
    expect(await screen.findByText("ann is now Reader in development")).toBeTruthy();
    expect(sent().spec.scope).toEqual({ kind: "Environment", id: "e1" });
  });

  // The walk of T039: access given in one environment looked like none.
  it("in a Project, lists, checks and removes what was given in one environment, and says so when it's given again", async () => {
    const env = (id: string, name: string) => ({ metadata: { id, name, kind: "Environment", ownerRefs: [{ kind: "Project", id: "p1" }] }, spec: {}, status: {} });
    const inDev = { metadata: { id: "ra9", name: "x", kind: "RoleAssignment" }, spec: { principal: { type: "group", id: "testers" }, roleDefinitionId: "r-reader", scope: { kind: "Environment", id: "e1" } }, status: {} };
    const at = (s: string) => `/v1/authorization/roleAssignments?scope=${encodeURIComponent(s)}`;
    const serve = (dev: () => Response) =>
      mockFetch(
        { ...routes(owner), [perms("Project/p1")]: owner, [at("Project/p1")]: [assignments[1]], "/v1/projects/p1": { metadata: { id: "p1", name: "shop", kind: "Project" }, spec: {}, status: {} }, "/v1/environments?ownerId=p1": [env("e1", "development"), env("e2", "production")] },
        (url, init) =>
          url === at("Environment/e1") ? dev() : init.method === "POST" ? json(409, { title: "conflict", status: 409, detail: "assignment ra9 already grants this role to this principal at Environment/e1" }) : init.method === "DELETE" ? new Response(null, { status: 204 }) : json(200, []),
      );
    serve(() => json(200, [inDev, assignments[1]]));
    goTo("/projects/p1/access");
    render(<App />);
    expect(await screen.findByText("Only development")).toBeTruthy();
    // The platform's is given above both, and listed once.
    expect(within(screen.getByRole("table")).getAllByRole("row")).toHaveLength(3);

    const ask = await check();
    fireEvent.change(within(ask).getByLabelText("Of"), { target: { value: "group" } });
    fireEvent.change(within(ask).getByLabelText("Name"), { target: { value: "testers" } });
    fireEvent.click(within(ask).getByRole("button", { name: "Check" }));
    expect((await screen.findByText(/only in part of it/)).textContent).toBe("testers has no role in the whole project shop, only in part of it:");
    expect(within(screen.getByRole("dialog")).getByRole("listitem").textContent).toBe("Reader, given directly, only in development");
    fireEvent.click(within(ask).getByRole("button", { name: "Close" }));

    const form = await give();
    fireEvent.change(within(form).getByLabelText("To"), { target: { value: "group" } });
    fireEvent.change(within(form).getByLabelText("Group"), { target: { value: "testers" } });
    fireEvent.change(within(form).getByLabelText("Role"), { target: { value: "r-reader" } });
    fireEvent.change(within(form).getByLabelText("Where"), { target: { value: "e1" } });
    fireEvent.click(within(form).getByRole("button", { name: "Give access" }));
    expect(await within(form).findByText("testers is already Reader in development.")).toBeTruthy();
    fireEvent.click(within(form).getByRole("button", { name: "Cancel" }));

    fireEvent.click(await screen.findByRole("button", { name: "Remove Reader from testers in development" }));
    expect(screen.getByRole("dialog").textContent).toContain("They lose it in development and everything in it");
    fireEvent.click(screen.getByRole("button", { name: "Remove access" }));
    expect(await screen.findByText("testers is no longer Reader in development")).toBeTruthy();

    cleanup();
    forgetShared();
    serve(() => json(403, { title: "forbidden", status: 403 }));
    render(<App />);
    expect(await screen.findByText("Roles given in one environment couldn't be read, so they aren't listed.")).toBeTruthy();
  });

  // J7-4: giving oneself more. The server decides; the page says it's you, and why not.
  it("says when it's you, and shows why the server refused", async () => {
    open(owner, (_url, init) => (init.method === "POST" ? json(403, { title: "forbidden", status: 403, detail: "policy: forbidden: your delegation doesn't allow this role or principal type, granting to yourself or your own groups" }) : json(200, [])), { "/v1/session": { actor: "person:ann", method: "session" } });
    const form = await give();
    await waitFor(() => expect(form.querySelector('datalist option[value="ann"]')).toBeTruthy());
    fireEvent.change(within(form).getByLabelText("Person"), { target: { value: "ann" } });
    fireEvent.change(within(form).getByLabelText("Role"), { target: { value: "r-owner" } });
    expect(await within(form).findByText("This is you. The change is recorded under your name.")).toBeTruthy();
    fireEvent.click(within(form).getByRole("button", { name: "Give access" }));
    expect(await within(form).findByText(/granting to yourself or your own groups/)).toBeTruthy();
    expect(screen.getByRole("dialog")).toBeTruthy();
  });

  it("takes a person's name and sends their identifier", async () => {
    open(owner, posting);
    const form = await give();
    // Suggestions lead with the name; the identifier is the second label.
    await waitFor(() => expect(form.querySelector('datalist option[value="ann"]')?.getAttribute("label")).toBe("sub-ann"));
    fireEvent.change(within(form).getByLabelText("Person"), { target: { value: "ann" } });
    expect(within(form).getByText("sub-ann", { selector: ".mono" })).toBeTruthy();
    fireEvent.change(within(form).getByLabelText("Role"), { target: { value: "r-reader" } });
    expect(within(form).getByText((_, el) => el?.tagName === "PRE").textContent).toContain('"id": "sub-ann"');
    fireEvent.click(within(form).getByRole("button", { name: "Give access" }));
    await screen.findByText("ann is now Reader in application storefront");
    expect(sent().spec.principal).toEqual({ type: "person", id: "sub-ann" });
  });

  it("removes a role given here, after asking, and never one given above", async () => {
    open(owner, (_url, init) => (init.method === "DELETE" ? new Response(null, { status: 204 }) : json(200, [])));
    const table = await screen.findByRole("table");
    await waitFor(() => expect(within(table).getAllByRole("button", { name: /^Remove/ })).toHaveLength(1));
    expect(within(table).queryByRole("button", { name: "Remove Owner from platform" })).toBeNull();
    fireEvent.click(await within(table).findByRole("button", { name: "Remove Reader from ann" }));
    const ask = screen.getByRole("dialog", { name: "Remove Reader from ann?" });
    expect(within(ask).getByText("DELETE /v1/authorization/roleAssignments/ra1")).toBeTruthy();
    expect(calls.some((c) => c.init.method === "DELETE")).toBe(false);
    fireEvent.click(within(ask).getByRole("button", { name: "Remove access" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(calls.filter((c) => c.init.method === "DELETE").map((c) => c.url)).toEqual(["/v1/authorization/roleAssignments/ra1"]);
  });

  // J7-3: the last Owner.
  it("says why the last Owner can't be removed, and what to do", async () => {
    open(owner, (_url, init) => (init.method === "DELETE" ? json(409, { title: "conflict", status: 409, detail: `policy: forbidden: the last Owner at "/" can't be removed` }) : json(200, [])));
    fireEvent.click(await screen.findByRole("button", { name: "Remove Reader from ann" }));
    fireEvent.click(screen.getByRole("button", { name: "Remove access" }));
    expect(await screen.findByText("This is the last Owner of the whole platform. Make someone else Owner first.")).toBeTruthy();
  });

  it("gives a role to an agent with someone to answer for it, offering only roles it may hold", async () => {
    open(owner, posting, { "/v1/authorization/roleDefinitions": roles.map((r) => ({ ...r, assignableToAgents: r.metadata.id !== "r-owner" })) });
    const form = await give();
    fireEvent.change(within(form).getByLabelText("To"), { target: { value: "agent" } });
    const role = within(form).getByLabelText("Role");
    await waitFor(() => expect(within(role).getByRole("option", { name: "Reader" })).toBeTruthy());
    expect(within(role).queryByRole("option", { name: "Owner" })).toBeNull();
    fireEvent.change(within(form).getByLabelText("Agent"), { target: { value: "am-dev/agent-1" } });
    fireEvent.change(role, { target: { value: "r-reader" } });
    // Nobody answers for it: refused before anything is sent.
    fireEvent.click(within(form).getByRole("button", { name: "Give access" }));
    expect(await within(form).findByText("An agent needs a person who answers for it.")).toBeTruthy();
    expect(calls.some((c) => c.init.method === "POST")).toBe(false);
    fireEvent.change(within(form).getByLabelText("Who answers for it"), { target: { value: "ann" } });
    fireEvent.click(within(form).getByRole("button", { name: "Give access" }));
    await screen.findByText("am-dev/agent-1 is now Reader in application storefront");
    expect(sent().spec.principal).toEqual({ type: "agent", id: "am-dev/agent-1", sponsor: { type: "person", id: "sub-ann" } });
  });

  it("suggests people from the identity provider, not only those who signed in", async () => {
    open(owner, () => json(200, { source: "live", truncated: false, items: [] }), { "/v1/authorization/directory?type=person&q=car": { source: "live", truncated: true, items: [{ type: "person", id: "sub-carol", displayName: "carol" }] } });
    const form = await give();
    fireEvent.change(within(form).getByLabelText("Person"), { target: { value: "car" } });
    await waitFor(() => expect(form.querySelector('datalist option[value="carol"]')?.getAttribute("label")).toBe("sub-carol"));
    expect(within(form).getByText("More match: type more of the name.")).toBeTruthy();
  });

  it("says when suggestions only come from sign-ins", async () => {
    open(owner, (url) => (url.startsWith("/v1/authorization/directory") ? json(200, { source: "signedIn", truncated: false, items: [{ type: "person", id: "sub-ann", displayName: "ann" }] }) : json(200, [])));
    const form = await give();
    expect(await within(form).findByText(/only people and groups who have signed in are suggested/)).toBeTruthy();
  });

  it("checks a person's access through their groups, and says how fresh those are", async () => {
    open(reader);
    const form = await check();
    await waitFor(() => expect(form.querySelector('datalist option[value="ann"]')).toBeTruthy());
    fireEvent.change(within(form).getByLabelText("Name"), { target: { value: "ann" } });
    fireEvent.click(within(form).getByRole("button", { name: "Check" }));
    const items = (await within(screen.getByRole("dialog")).findAllByRole("listitem")).map((x) => x.textContent);
    expect(items).toEqual(["Reader, given directly, in application storefront", "Owner, through the group platform, at The whole platform"]);
    expect(screen.getByRole("dialog").textContent).toMatch(/The identity provider can't be asked, so their groups come from ann's last sign-in \(.+\): platform\./);
    expect(screen.getByText("The exact actions")).toBeTruthy();
  });

  it("reads a person's groups live when it can", async () => {
    open(reader, undefined, { "/v1/authorization/principals/person/sub-ann/groups": { source: "live", groups: [{ id: "g-1", name: "platform" }, { id: "g-2", name: "t018-readers" }] } });
    const form = await check();
    await waitFor(() => expect(form.querySelector('datalist option[value="ann"]')).toBeTruthy());
    fireEvent.change(within(form).getByLabelText("Name"), { target: { value: "ann" } });
    fireEvent.click(within(form).getByRole("button", { name: "Check" }));
    expect(await screen.findByText("Groups, read just now: platform, t018-readers.")).toBeTruthy();
  });

  it("says when nobody by that name exists, and that they have no role", async () => {
    open(reader, (url) => (url.endsWith("/groups") ? json(404, { title: "not found", status: 404 }) : json(200, [])));
    const form = await check();
    fireEvent.change(within(form).getByLabelText("Name"), { target: { value: "sub-gone" } });
    fireEvent.click(within(form).getByRole("button", { name: "Check" }));
    expect(await screen.findByText(/identity provider has no such person/)).toBeTruthy();
    expect(screen.getByText(/has no role in application storefront/)).toBeTruthy();
  });

  it("asks nothing about groups for an agent", async () => {
    open(reader);
    const form = await check();
    fireEvent.change(within(form).getByLabelText("Of"), { target: { value: "agent" } });
    fireEvent.change(within(form).getByLabelText("Name"), { target: { value: "am-dev/agent-1" } });
    fireEvent.click(within(form).getByRole("button", { name: "Check" }));
    expect(await screen.findByText(/An agent has no groups/)).toBeTruthy();
    expect(calls.some((c) => c.url.includes("/groups"))).toBe(false);
  });

  it("refuses a malformed scope", async () => {
    mockFetch({ "/v1/session": session });
    goTo("/access?scope=nonsense");
    render(<App />);
    expect(await screen.findByRole("heading", { name: /not found|no such page/i })).toBeTruthy();
  });
});
