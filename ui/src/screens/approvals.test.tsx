import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";
import { formatRequest } from "../components/ApiEquivalent";
import type { Approval } from "../api/types";
import { decidedAt } from "./Approvals";

// Spec 019 T010: deleting through approvals, the Secrets page and the
// Approvals page.

const json = (status: number, body: unknown, headers: Record<string, string> = {}) =>
  new Response(body === undefined ? null : JSON.stringify(body), { status, headers: { "Content-Type": "application/json", ...headers } });

let calls: Array<{ url: string; init: RequestInit }>;

type Handler = (url: string, init: RequestInit) => Response | undefined;

function mockFetch(routes: Record<string, unknown>, handler: Handler = () => undefined) {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      calls.push({ url, init });
      const handled = handler(url, init);
      if (handled) return handled;
      if (url in routes && (init.method ?? "GET") === "GET") return json(200, routes[url]);
      // The Application's cost and insights cards (spec 030) aren't under test here.
      if (url.startsWith("/v1/costs") || url.startsWith("/v1/insights/delivery")) return json(404, { title: "not found", status: 404 });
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
  createdAt: "2026-10-19T00:00:00Z",
  updatedAt: "2026-10-19T00:00:00Z",
  resourceVersion: 1,
});

const app = { metadata: meta("app1", "storefront", "Application"), spec: {}, status: {} };
const comp = { metadata: meta("c1", "web", "Component", [{ kind: "Application", id: "app1" }]), spec: { image: "nginx:1.27" }, status: {} };
const secret = {
  metadata: meta("s1", "db-password", "Secret", [{ kind: "Application", id: "app1" }]),
  spec: { path: "storefront/db" },
  status: { conditions: [{ type: "Reachable", status: "True", reason: "ValueExists", lastTransitionTime: "2026-10-19T00:00:00Z" }] },
};

/** Asked an hour ago, and good for another day. */
const hours = (n: number) => new Date(Date.now() + n * 3_600_000).toISOString();
const pendingApproval = {
  metadata: meta("ap1", "delete Component/web", "Approval"),
  spec: { action: { verb: "delete", target: { kind: "Component", id: "c1" } }, reason: "retired" },
  status: {
    phase: "Pending",
    requestedBy: { actor: "agent:am-dev/agent-1", principal: { type: "agent", id: "am-dev/agent-1" }, sponsor: "sub-owner" },
    requestedAt: hours(-1),
    expiresAt: hours(23),
    targetName: "web",
    blastRadius: [{ kind: "Component", id: "c1", name: "web" }],
    conditions: [{ type: "Decided", status: "False", reason: "AwaitingDecision", lastTransitionTime: "2026-10-19T00:00:00Z" }],
  },
};

beforeEach(() => {
  goTo("/");
  vi.stubGlobal("scrollTo", () => {});
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("deleting through an approval", () => {
  it("confirms a component's delete with what it removes and the request, then shows its approval", async () => {
    goTo("/applications/app1/components/c1");
    mockFetch(
      {
        "/v1/session": { actor: "person:pat", method: "session" },
        [perms("Component/c1")]: owner,
        "/v1/components/c1": comp,
        "/v1/applications/app1": app,
        // Its Deployments go with it (bug #402); other dependents don't.
        "/v1/graph/Component/c1/children": [],
        "/v1/graph/Component/c1/dependents": [
          { Kind: "Deployment", ID: "d1" },
          { Kind: "Component", ID: "c2" },
        ],
        "/v1/deployments/d1": { metadata: { id: "d1", name: "web-dev", kind: "Deployment" }, spec: { component: "c1" } },
      },
      (url, init) => (init.method === "DELETE" ? json(204, undefined, { "Serendip-Approval-Id": "ap9" }) : url === "/v1/approvals/ap9" ? json(404, { title: "resource not found", status: 404 }) : undefined),
    );
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: "More" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "Delete app" }));

    const confirm = await screen.findByRole("dialog", { name: /^Delete [\w ]+ web\?$/ });
    const table = await within(confirm).findByRole("table");
    expect(await within(table).findByText("web-dev")).toBeTruthy();
    expect(within(table).queryByText("c2")).toBeNull();
    expect(within(confirm).getByText(/can't be undone/)).toBeTruthy();
    expect(within(confirm).getByText("DELETE /v1/components/c1?cascade=true")).toBeTruthy();
    expect(calls.some((c) => c.init.method === "DELETE")).toBe(false); // nothing until confirmed

    // Something goes with it, so the name is asked for; anything else won't do.
    const button = within(confirm).getByRole("button", { name: "Delete app" }) as HTMLButtonElement;
    const box = within(confirm).getByRole("textbox", { name: "Type web to confirm" });
    expect(button.disabled).toBe(true);
    fireEvent.change(box, { target: { value: "we" } });
    expect(button.disabled).toBe(true);
    fireEvent.change(box, { target: { value: "web" } });
    fireEvent.click(button);
    await waitFor(() => expect(window.location.pathname).toBe("/approvals/ap9"));
    const del = calls.filter((c) => c.init.method === "DELETE");
    expect(del.map((c) => c.url)).toEqual(["/v1/components/c1?cascade=true"]);
  });

  it("lists everything an application's cascade removes, and says Secrets' values are erased", async () => {
    goTo("/applications/app1");
    mockFetch(
      {
        "/v1/session": { actor: "person:pat", method: "session" },
        [perms("Application/app1")]: owner,
        "/v1/applications/app1": app,
        "/v1/components/c1": comp,
        "/v1/secrets/s1": secret,
        "/v1/graph/Application/app1/children": [
          { Kind: "Component", ID: "c1" },
          { Kind: "Secret", ID: "s1" },
        ],
      },
      () => undefined,
    );
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: "More" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "Delete application" }));
    const confirm = await screen.findByRole("dialog", { name: /^Delete [\w ]+ storefront\?$/ });
    const table = await within(confirm).findByRole("table");
    for (const name of ["web", "db-password"]) expect(within(table).getByText(name)).toBeTruthy();
    expect(within(confirm).getByText(/secret's value is erased too/)).toBeTruthy();
    expect(within(confirm).getByText("DELETE /v1/applications/app1?cascade=true")).toBeTruthy();
  });

  it("shows a Reader the delete disabled, with the reason", async () => {
    goTo("/applications/app1/components/c1");
    mockFetch({ "/v1/session": { actor: "person:pat", method: "session" }, [perms("Component/c1")]: reader, "/v1/components/c1": comp, "/v1/applications/app1": app });
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: "More" }));
    await screen.findByText("Your roles here don't allow deleting this app.");
    expect(screen.getByRole("menuitem", { name: /^Delete app/ }).getAttribute("aria-disabled")).toBe("true");
  });
});

describe("secrets", () => {
  it("lists secrets with their owner and value state, and never reads a value", async () => {
    goTo("/secrets");
    mockFetch({ "/v1/session": { actor: "person:pat", method: "session" }, "/v1/secrets": [secret], "/v1/applications": [app] });
    render(<App />);
    expect(await screen.findByRole("link", { name: "db-password" })).toBeTruthy();
    expect(screen.getByText("storefront/db")).toBeTruthy();
    expect(await screen.findByRole("link", { name: "storefront" })).toBeTruthy();
    expect(screen.getByText("Value stored")).toBeTruthy();
    expect(calls.some((c) => c.url.includes("/value"))).toBe(false);
  });

  it("deletes a secret from its page, never reading its value", async () => {
    goTo("/secrets/s1");
    mockFetch(
      { "/v1/session": { actor: "person:pat", method: "session" }, [perms("Secret/s1")]: owner, "/v1/secrets/s1": secret, "/v1/applications": [app], "/v1/applications/app1": app },
      // The approval page it lands on gets a real answer, not the default [].
      (url, init) =>
        init.method === "DELETE"
          ? json(204, undefined, { "Serendip-Approval-Id": "ap7" })
          : url === "/v1/approvals/ap7"
            ? json(404, { title: "not found", status: 404 })
            : undefined,
    );
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: "More" }));
    await waitFor(() => expect(screen.getByRole("menuitem", { name: /^Delete secret/ }).getAttribute("aria-disabled")).toBeNull());
    fireEvent.click(screen.getByRole("menuitem", { name: "Delete secret" }));
    const confirm = await screen.findByRole("dialog", { name: /^Delete [\w ]+ db-password\?$/ });
    expect(await within(confirm).findByText(/value is erased/)).toBeTruthy();
    // Nothing else goes with it: no table and no name to type.
    expect(within(confirm).queryByRole("table")).toBeNull();
    expect(within(confirm).queryByRole("textbox")).toBeNull();
    fireEvent.click(within(confirm).getByRole("button", { name: "Delete secret" }));
    await waitFor(() => expect(window.location.pathname).toBe("/approvals/ap7"));
    expect(calls.some((c) => c.url.includes("/value"))).toBe(false);
  });
});

describe("approvals", () => {
  const signedIn = { "/v1/session": { actor: "person:pat", method: "session" }, [perms("Component/c1")]: owner };
  const project = { metadata: meta("p1", "shop", "Project"), spec: {}, status: {} };

  it("lists what's waiting first, says so in the menu, and shows one beside the list", async () => {
    goTo("/approvals");
    const inShop = { ...pendingApproval, status: { ...pendingApproval.status, ownerChain: [{ kind: "Application", id: "app1" }, { kind: "Project", id: "p1" }] } };
    mockFetch({ ...signedIn, "/v1/approvals/ap1": inShop, "/v1/applications/app1": app, "/v1/projects/p1": project }, (url) => (url.startsWith("/v1/approvals?phase=Pending") ? json(200, [inShop]) : undefined));
    render(<App />);
    const waiting = await screen.findByRole("region", { name: "Waiting" });
    expect(await screen.findByRole("link", { name: "Approvals, 1 waiting" })).toBeTruthy();
    fireEvent.click(await within(waiting).findByRole("button", { name: "Delete app web" }));
    const panel = await screen.findByRole("complementary", { name: "Request" });
    // Who asks, why, where and what goes with it, before the decision.
    expect(within(panel).getByText("am-dev/agent-1, an AI agent, for sub-owner")).toBeTruthy();
    expect(within(panel).getByText("retired")).toBeTruthy();
    expect(await within(panel).findByText("shop / storefront")).toBeTruthy();
    expect(within(panel).getByText("Nothing else goes with it.")).toBeTruthy();
    await waitFor(() => expect((within(panel).getByRole("button", { name: "Approve" }) as HTMLButtonElement).disabled).toBe(false));
  });

  it("lets a person allowed the delete approve, with a comment, sending what it shows", async () => {
    goTo("/approvals/ap1");
    mockFetch({ ...signedIn, "/v1/approvals/ap1": pendingApproval }, (_url, init) =>
      init.method === "POST" ? json(200, { ...pendingApproval, status: { ...pendingApproval.status, phase: "Approved" } }) : undefined,
    );
    render(<App />);
    // Disabled until the caller's access is known, then offered.
    await waitFor(() => expect((screen.getByRole("button", { name: "Approve" }) as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(screen.getByRole("button", { name: "Approve" }));
    const confirm = await screen.findByRole("group", { name: "Confirm approving" });
    fireEvent.change(within(confirm).getByLabelText("Comment"), { target: { value: "checked with the team" } });
    const shown = within(confirm).getByText(/POST \/v1\/approvals\/ap1\/approve/).textContent;
    fireEvent.click(within(confirm).getByRole("button", { name: "Approve" }));
    await waitFor(() => expect(calls.some((c) => c.init.method === "POST")).toBe(true));
    const post = calls.find((c) => c.init.method === "POST")!;
    expect(post.url).toBe("/v1/approvals/ap1/approve");
    expect(JSON.parse(post.init.body as string)).toEqual({ comment: "checked with the team" });
    expect(shown).toBe(formatRequest({ method: "POST", path: "/v1/approvals/ap1/approve", body: { comment: "checked with the team" } }));
  });

  it("says why it failed, in the server's words", async () => {
    goTo("/approvals/ap1");
    const message = "the target changed since the request, so nothing was deleted: it's at version 3";
    mockFetch({ ...signedIn, "/v1/approvals/ap1": { ...pendingApproval, status: { ...pendingApproval.status, phase: "Failed", conditions: [{ type: "Executed", status: "False", reason: "StaleTarget", message, lastTransitionTime: hours(0) }] } } });
    render(<App />);
    expect(await screen.findByText("The target changed since the request, so nothing was deleted: it's at version 3.")).toBeTruthy();
  });

  it("says what isn't cleaned up yet after a delete, and that it goes on (J10-4)", async () => {
    goTo("/approvals/ap1");
    const conditions = [{ type: "CleanedUp", status: "False", reason: "Pending", message: "erasing secret db-password's value: the secrets store isn't ready", lastTransitionTime: hours(0) }];
    mockFetch({ ...signedIn, "/v1/approvals/ap1": { ...pendingApproval, status: { ...pendingApproval.status, phase: "Executed", conditions } } });
    render(<App />);
    expect(await screen.findByText(/It's deleted, but not everything it left behind is cleaned up yet: erasing secret db-password's value.*Serendip keeps trying\./)).toBeTruthy();
    expect(screen.getByText("Done, cleaning up")).toBeTruthy();
  });

  // The checks of journey 6 (testdata/t001-checks.md).
  it("never offers the requester their own decision (J6-1)", async () => {
    goTo("/approvals/ap1");
    mockFetch({ ...signedIn, "/v1/session": { actor: "agent:am-dev/agent-1", method: "bearer" }, "/v1/approvals/ap1": pendingApproval });
    render(<App />);
    expect(await screen.findByText("You asked for this, so someone else decides it.")).toBeTruthy();
    expect((screen.getByRole("button", { name: "Approve" }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.queryByRole("button", { name: "Reject" })).toBeNull();
  });

  it("says someone else decided first, and who (J6-2)", async () => {
    goTo("/approvals/ap1");
    let decided = false;
    const rejected = { ...pendingApproval, status: { ...pendingApproval.status, phase: "Rejected", decision: { by: { actor: "person:sam" }, at: hours(0), comment: "still used" } } };
    mockFetch(signedIn, (url, init) => {
      if (init.method === "POST") return (decided = true), json(409, { title: "conflict", status: 409, detail: "the approval is Rejected; only a pending approval can be decided" });
      return url === "/v1/approvals/ap1" ? json(200, decided ? rejected : pendingApproval) : undefined;
    });
    render(<App />);
    await waitFor(() => expect((screen.getByRole("button", { name: "Approve" }) as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(screen.getByRole("button", { name: "Approve" }));
    fireEvent.click(within(screen.getByRole("group", { name: "Confirm approving" })).getByRole("button", { name: "Approve" }));
    expect(await screen.findByText("Someone else decided first.")).toBeTruthy();
    expect(screen.getByText(/Rejected by sam/)).toBeTruthy();
    expect(screen.getByText("still used")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Approve" })).toBeNull();
  });

  it("offers nothing once it ran out, even before the server has marked it (J6-3)", async () => {
    goTo("/approvals/ap1");
    mockFetch({ ...signedIn, "/v1/approvals/ap1": { ...pendingApproval, status: { ...pendingApproval.status, requestedAt: hours(-25), expiresAt: hours(-1) } } });
    render(<App />);
    expect(await screen.findByText(/Nobody decided in time/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Approve" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Reject" })).toBeNull();
  });

  it("says what's new in it since it was asked for, and holds the approval (J6-4)", async () => {
    goTo("/approvals/ap1");
    mockFetch({
      ...signedIn,
      "/v1/approvals/ap1": pendingApproval,
      "/v1/graph/Component/c1/dependents": [{ Kind: "Deployment", ID: "d1" }],
      "/v1/deployments/d1": { metadata: meta("d1", "web-production", "Deployment"), spec: { component: "c1" }, status: {} },
    });
    render(<App />);
    expect(await screen.findByText(/It holds more now than when it was asked for/)).toBeTruthy();
    expect(screen.getByRole("list", { name: "New since it was asked for" }).textContent).toBe("1 deployment: web-production");
    await waitFor(() => expect((screen.getByRole("button", { name: "Reject" }) as HTMLButtonElement).disabled).toBe(false));
    expect((screen.getByRole("button", { name: "Approve" }) as HTMLButtonElement).disabled).toBe(true);
  });
});

describe("decidedAt", () => {
  const base = { status: { requestedAt: "2026-11-14T14:59:14Z" } } as unknown as Approval;
  const with_ = (at: string | undefined) => ({ ...base, status: { ...base.status, decision: { byPolicy: true, at } } }) as unknown as Approval;
  it("is the decision's time when it has one", () => {
    expect(decidedAt(with_("2026-11-14T15:00:00Z"))).toBe("2026-11-14T15:00:00Z");
  });
  it("is the request's time for a policy decision stored without one (year 1)", () => {
    expect(decidedAt(with_("0001-01-01T00:00:00Z"))).toBe("2026-11-14T14:59:14Z");
    expect(decidedAt(with_(undefined))).toBe("2026-11-14T14:59:14Z");
  });
});
