import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";
import { withPromotion } from "./Projects";

// Bug #401: the console creates Projects and their Environments, and
// extends a Project's pipeline when an Environment is promoted from
// another.

const json = (status: number, body: unknown) => new Response(body === undefined ? null : JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

let calls: Array<{ url: string; init: RequestInit }>;

function mockFetch(routes: Record<string, unknown>, handler: (url: string, init: RequestInit) => Response | undefined = () => undefined) {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      calls.push({ url, init });
      const handled = handler(url, init);
      if (handled) return handled;
      if (url in routes && (init.method ?? "GET") === "GET") return json(200, routes[url]);
      return json(200, []);
    }),
  );
}

const goTo = (path: string) => window.history.replaceState(null, "", path);
const perms = (scope: string) => `/v1/authorization/permissions?scope=${encodeURIComponent(scope)}`;
const owner = { scope: "/", permissions: [{ actions: ["*"] }] };
const reader = { scope: "/", permissions: [{ actions: ["*/read"] }] };
const meta = (id: string, name: string, kind: string, ownerRefs?: Array<{ kind: string; id: string }>) => ({
  id,
  name,
  kind,
  ...(ownerRefs ? { ownerRefs } : {}),
  createdAt: "2026-11-29T00:00:00Z",
  updatedAt: "2026-11-29T00:00:00Z",
  resourceVersion: 3,
});
const session = { actor: "person:pat", method: "session" };
const project = { metadata: meta("p1", "shop", "Project"), spec: {}, status: {} };
const dev = { metadata: meta("e1", "development", "Environment", [{ kind: "Project", id: "p1" }]), spec: {}, status: {} };

beforeEach(() => {
  goTo("/");
  vi.stubGlobal("scrollTo", () => {});
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("projects", () => {
  it("creates a project and opens it", async () => {
    goTo("/projects");
    const p9 = { ...project, metadata: meta("p9", "shop", "Project") };
    mockFetch({ "/v1/session": session, [perms("/")]: owner, "/v1/projects": [], "/v1/projects/p9": p9 }, (url, init) =>
      url === "/v1/projects" && init.method === "POST" ? json(201, p9) : undefined,
    );
    render(<App />);
    expect(await screen.findByText("No projects yet")).toBeTruthy();
    fireEvent.click(screen.getAllByRole("link", { name: /Create (a )?project/ })[0]!);

    const name = await screen.findByLabelText(/^Name/);
    fireEvent.change(name, { target: { value: "Bad Name" } });
    fireEvent.click(screen.getByRole("button", { name: "Create project" }));
    expect(calls.some((c) => c.init.method === "POST")).toBe(false); // refused before sending

    fireEvent.change(name, { target: { value: "shop" } });
    expect(screen.getByText(/POST \/v1\/projects/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Create project" }));
    await waitFor(() => expect(window.location.pathname).toBe("/projects/p9"));
    const post = calls.find((c) => c.init.method === "POST")!;
    expect(JSON.parse(String(post.init.body))).toEqual({ metadata: { name: "shop" }, spec: {} });
  });

  it("hides creating from a reader", async () => {
    goTo("/projects");
    mockFetch({ "/v1/session": session, [perms("/")]: reader, "/v1/projects": [project] });
    render(<App />);
    expect(await screen.findByRole("link", { name: "shop" })).toBeTruthy();
    expect(screen.queryByRole("link", { name: "Create project" })).toBeNull();
  });

  it("adds an environment promoted from another, extending the pipeline", async () => {
    goTo("/projects/p1");
    mockFetch(
      {
        "/v1/session": session,
        [perms("Project/p1")]: owner,
        "/v1/projects/p1": project,
        "/v1/environments?ownerId=p1": [dev],
        "/v1/applications?ownerId=p1": [],
      },
      (url, init) => (url === "/v1/environments" && init.method === "POST" ? json(201, { metadata: meta("e2", "production", "Environment"), spec: {}, status: {} }) : undefined),
    );
    render(<App />);
    const form = await screen.findByRole("form", { name: "Add environment" });
    fireEvent.change(within(form).getByLabelText(/^Name/), { target: { value: "production" } });
    fireEvent.change(within(form).getByLabelText(/Promoted from/), { target: { value: "e1" } });
    fireEvent.click(within(form).getByRole("button", { name: "Add environment" }));

    await waitFor(() => expect(calls.some((c) => c.init.method === "PUT")).toBe(true));
    const post = calls.find((c) => c.init.method === "POST")!;
    expect(JSON.parse(String(post.init.body))).toEqual({ metadata: { name: "production", ownerRefs: [{ kind: "Project", id: "p1" }] }, spec: {} });
    const put = calls.find((c) => c.init.method === "PUT")!;
    expect(put.url).toBe("/v1/projects/p1");
    const sent = JSON.parse(String(put.init.body));
    expect(sent.metadata.resourceVersion).toBe(3);
    expect(sent.spec.pipeline).toEqual({ paths: [{ from: "e1", to: ["e2"] }] });
  });

  it("says when the environment was made but the pipeline wasn't changed", async () => {
    goTo("/projects/p1");
    mockFetch(
      { "/v1/session": session, [perms("Project/p1")]: owner, "/v1/projects/p1": project, "/v1/environments?ownerId=p1": [dev], "/v1/applications?ownerId=p1": [] },
      (url, init) =>
        url === "/v1/environments" && init.method === "POST"
          ? json(201, { metadata: meta("e2", "production", "Environment"), spec: {}, status: {} })
          : init.method === "PUT"
            ? json(409, { title: "resource version conflict", status: 409 })
            : undefined,
    );
    render(<App />);
    const form = await screen.findByRole("form", { name: "Add environment" });
    fireEvent.change(within(form).getByLabelText(/^Name/), { target: { value: "production" } });
    fireEvent.change(within(form).getByLabelText(/Promoted from/), { target: { value: "e1" } });
    fireEvent.click(within(form).getByRole("button", { name: "Add environment" }));
    expect(await within(form).findByText(/was created, but the pipeline wasn't changed/)).toBeTruthy();
  });

  it("points a new application at projects when there are none", async () => {
    goTo("/applications/new");
    mockFetch({ "/v1/session": session, [perms("/")]: owner, "/v1/projects": [] });
    render(<App />);
    expect(await screen.findByRole("link", { name: "Create a project" })).toBeTruthy();
  });
});

describe("withPromotion", () => {
  it("adds a step, merges into an existing one, and doesn't repeat", () => {
    expect(withPromotion(undefined, "a", "b")).toEqual([{ from: "a", to: ["b"] }]);
    expect(withPromotion([{ from: "a", to: ["b"] }], "a", "c")).toEqual([{ from: "a", to: ["b", "c"] }]);
    expect(withPromotion([{ from: "a", to: ["b"] }], "a", "b")).toEqual([{ from: "a", to: ["b"] }]);
    const before = [{ from: "a", to: ["b"] }];
    withPromotion(before, "a", "c");
    expect(before).toEqual([{ from: "a", to: ["b"] }]); // not changed in place
  });
});
