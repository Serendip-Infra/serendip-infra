import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { forgetShared } from "../api/shared";
import { App } from "../App";
import { matches } from "../lib/permissions";
import { blockOf, blockText, noSuchAction, withAction } from "../lib/roles";
import { exampleVersion, versionDocument } from "../lib/template";
import type { Capability, Provider } from "../api/types";
import { changeRefusal } from "./DefaultProviders";

// Spec 035 T035, criterion 19: custom roles, default providers, a machine's
// credential and template versions, by someone who may and someone who may not.

const json = (status: number, body: unknown, headers = {}) => new Response(body === undefined ? null : JSON.stringify(body), { status, headers: { "Content-Type": "application/json", ...headers } });

let calls: Array<{ url: string; method: string; body: unknown }>;

/** GETs answer from routes; anything else from answer, else 200 with its own body. */
function serve(granted: string[], routes: Record<string, unknown>, answer?: (method: string, url: string) => Response | undefined) {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
      calls.push({ url, method, body });
      if (method !== "GET") return answer?.(method, url) ?? (method === "DELETE" ? new Response(null, { status: 204 }) : json(200, body ?? {}));
      if (url === "/v1/session") return json(200, { actor: "person:pat", method: "session" });
      if (url.startsWith("/v1/authorization/permissions?scope=")) return json(200, { scope: "/", permissions: [{ actions: granted }] });
      if (url in routes) return json(200, routes[url]);
      if (url.startsWith("/v1/costs") || url.startsWith("/v1/insights/delivery")) return json(404, { title: "not found", status: 404 });
      return json(200, url === "/v1/readiness" || url === "/v1/alerts/summary" ? {} : []);
    }),
  );
}
const sent = (method: string) => calls.filter((c) => c.method === method);
const goTo = (path: string) => window.history.replaceState(null, "", path);
const type = (label: string | RegExp, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
const press = (name: string | RegExp) => fireEvent.click(screen.getByRole("button", { name }));

beforeEach(() => {
  goTo("/");
  vi.stubGlobal("scrollTo", () => {});
});
afterEach(() => {
  cleanup();
  forgetShared();
  vi.unstubAllGlobals();
});

const at = "2026-12-28T10:00:00Z";
const meta = (id: string, name: string, kind: string, more = {}) => ({ id, name, kind, createdAt: at, updatedAt: at, resourceVersion: 3, ...more });
const owner = ["*"];
const reader = ["*/read"];

describe("custom roles", () => {
  const custom = {
    metadata: meta("r1", "Operator", "RoleDefinition"),
    spec: { roleName: "Operator", permissions: [{ actions: ["*/read"] }, { actions: ["serendip/components/*"], notActions: ["serendip/components/delete"] }], assignableScopes: [{ kind: "Project", id: "p1" }] },
    status: {},
    builtIn: false,
  };
  const builtIn = { metadata: { id: "r-reader", name: "Reader", kind: "RoleDefinition" }, spec: { roleName: "Reader", description: "Reads.", permissions: [{ actions: ["*/read"], notActions: ["serendip/components/logs/read"] }] }, status: {}, builtIn: true };
  const routes = {
    "/v1/authorization/roleDefinitions": [builtIn, custom],
    "/v1/authorization/roleDefinitions/r1": custom,
    "/v1/authorization/actions": [{ name: "serendip/components/write" }, { name: "serendip/components/delete" }, { name: "serendip/components/logs/read" }, { name: "serendip/secrets/value/read", data: true }],
    "/v1/projects": [{ metadata: meta("p1", "shop", "Project"), spec: {}, status: {} }, { metadata: meta("p2", "blog", "Project"), spec: {}, status: {} }],
  };

  it("makes one from another role, for the projects chosen", async () => {
    serve(owner, routes);
    goTo("/access");
    render(<App />);
    await waitFor(() => expect(screen.getByRole("button", { name: "New role" }).hasAttribute("disabled")).toBe(false));
    press("New role");
    press("Make role");
    expect(await screen.findByText("Enter a name.")).toBeTruthy();
    expect(screen.getByText("Choose at least one.")).toBeTruthy();
    expect(screen.getByText("Add at least one action.")).toBeTruthy();
    expect(sent("POST")).toHaveLength(0);

    type("Name", "Shop helper");
    type("Start from", "r-reader");
    await screen.findByRole("option", { name: "secrets/value/read (the values)" });
    type("Add an action", "serendip/components/write");
    type("Add an action", "serendip/secrets/value/read");
    fireEvent.click(await screen.findByLabelText("The whole project shop"));
    press("Make role");
    await waitFor(() => expect(sent("POST")).toHaveLength(1));
    expect(sent("POST")[0]).toMatchObject({
      url: "/v1/authorization/roleDefinitions",
      body: {
        spec: {
          roleName: "Shop helper",
          permissions: [{ actions: ["*/read", "serendip/components/write"], notActions: ["serendip/components/logs/read"], dataActions: ["serendip/secrets/value/read"] }],
          assignableScopes: [{ kind: "Project", id: "p1" }],
        },
      },
    });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("changes one as it is now, each part on its own, and says a refusal", async () => {
    serve(owner, routes, (method) => (method === "PUT" ? json(403, { title: "forbidden", status: 403, detail: "the role is in use" }) : undefined));
    goTo("/access");
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: "More for Operator" }));
    await waitFor(() => expect(screen.getByRole("menuitem", { name: "Change role" })).toBeTruthy());
    fireEvent.click(screen.getByRole("menuitem", { name: "Change role" }));
    expect(await screen.findByText("Everyone who has this role gets the change at once.")).toBeTruthy();
    expect(calls.some((c) => c.url === "/v1/authorization/roleDefinitions/r1")).toBe(true);
    const parts = [1, 2].map((n) => within(screen.getByRole("group", { name: `Permissions, part ${n}` })));
    fireEvent.change(parts[1]!.getByLabelText("It may"), { target: { value: "serendip/components/wrte" } });
    expect(await screen.findByText(/^No action is called/)).toBeTruthy();
    press("Save role");
    expect(await screen.findByText(/the role is in use/)).toBeTruthy();
    expect(sent("PUT")[0]).toMatchObject({
      url: "/v1/authorization/roleDefinitions/r1",
      body: { metadata: { resourceVersion: 3 }, spec: { permissions: [{ actions: ["*/read"] }, { actions: ["serendip/components/wrte"], notActions: ["serendip/components/delete"] }] } },
    });
  });

  it("deletes one, and says why when someone still has it", async () => {
    serve(owner, routes, () => json(409, { title: "conflict", status: 409, detail: "The role is still assigned." }));
    goTo("/access");
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: "More for Operator" }));
    await waitFor(() => expect(screen.getByRole("menuitem", { name: "Delete role" })).toBeTruthy());
    fireEvent.click(screen.getByRole("menuitem", { name: "Delete role" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Delete role" }).hasAttribute("disabled")).toBe(false));
    press("Delete role");
    expect(await screen.findByText(/The role is still assigned\./)).toBeTruthy();
    expect(sent("DELETE")[0]!.url).toBe("/v1/authorization/roleDefinitions/r1");
  });

  it("says why to someone who may not", async () => {
    serve(reader, routes);
    goTo("/access");
    render(<App />);
    expect(await screen.findByText("Your roles here don't allow making a role.")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "More for Operator" }));
    expect(await screen.findByText("Your roles don't allow changing it everywhere it can be given.")).toBeTruthy();
    expect(screen.getByText("Your roles don't allow deleting it everywhere it can be given.")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "More for Reader" })).toBeNull();
  });

  it("keeps a block's lists as they were", () => {
    const p = { actions: ["a", "b"], notDataActions: ["c"] };
    expect(blockOf(blockText(p))).toEqual(p);
    expect(withAction(blockText(p), { name: "d", data: true })).toEqual({ dataActions: "d" });
    const known = [{ name: "serendip/secrets/value/read", data: true }, { name: "serendip/secrets/read" }];
    expect(noSuchAction({ actions: ["*/read", "serendip/secrets/value/read"], dataActions: ["serendip/secrets/value/*"] }, known)).toEqual(["serendip/secrets/value/read"]);
    const typed = { notActions: ["serendip/nodes/agent/*", "serendip/secrts/read"] };
    expect(noSuchAction(typed, known, new Set(["serendip/nodes/agent/*"]))).toEqual(["serendip/secrts/read"]);
    expect(matches("*/read", "serendip/secrets/read")).toBe(true);
  });
});

describe("default providers", () => {
  const cap = (name: string, spec: object) => ({ metadata: meta(`c-${name}`, name, "Capability"), spec: { required: true, title: name, ...spec }, status: {} }) as unknown as Capability;
  const prov = (name: string, spec: object = {}) => ({ metadata: meta(`v-${name}`, name, "Provider"), spec, status: {} }) as unknown as Provider;
  const providers = [prov("k3s"), prov("rke2", { availability: "planned" }), prov("bao", { summary: "Runs in the cluster" }), prov("mine")];
  const compute = cap("Kubernetes", { chosenAt: "bootstrap", default: "k3s", providers: ["k3s", "mine"] });
  const only = cap("Gateway", { default: "k3s", providers: ["k3s", "rke2"] });
  const secrets = cap("Secrets", { default: "bao", providers: ["bao", "mine"] });
  const routes = { "/v1/packages": [], "/v1/provider-instances": [], "/v1/capabilities": [compute, only, secrets], "/v1/providers": providers };

  it("changes one that has another built", async () => {
    expect(changeRefusal(compute, providers)).toBe("Chosen when the cluster was made.");
    expect(changeRefusal(only, providers)).toBe("Nothing else is built yet.");
    serve(owner, routes);
    goTo("/packages");
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: "Change the default for Secrets" }));
    expect(screen.getByText("rke2 (planned)")).toBeTruthy();
    expect(screen.getByText(/Nothing is installed, moved or stopped/)).toBeTruthy();
    press("Change default");
    await waitFor(() => expect(sent("PUT")).toEqual([{ method: "PUT", url: "/v1/capabilities/Secrets/default", body: { provider: "mine" } }]));
  });

  it("says why to someone who may not", async () => {
    serve(reader, routes);
    goTo("/packages");
    render(<App />);
    expect(await screen.findByText("Your roles don't allow changing it.")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Change the default for Secrets" })).toBeNull();
  });
});

describe("a machine's credential", () => {
  const node = (phase: string) => ({ metadata: meta("n1", "attic", "Node"), spec: { role: "worker" }, status: { phase } });

  it("is revoked, and says so when there was none", async () => {
    serve(owner, { "/v1/nodes/n1": node("Joined") }, () => json(200, { revoked: false }));
    goTo("/nodes/n1");
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: "More" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "Revoke credential" }));
    expect(screen.getByText(/This can't be undone/)).toBeTruthy();
    press("Revoke credential");
    await waitFor(() => expect(sent("POST")).toMatchObject([{ url: "/v1/nodes/n1/revokeCredential" }]));
    expect(await screen.findByText("It had no credential to revoke")).toBeTruthy();
  });

  it("can't be, on the machine that runs the control plane", async () => {
    const n = node("Joined");
    serve(owner, { "/v1/nodes/n1": { ...n, status: { ...n.status, primary: true } } });
    goTo("/nodes/n1");
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: "More" }));
    expect(within(screen.getByRole("menuitem", { name: /Revoke credential/ })).getByText(/couldn't join again/)).toBeTruthy();
  });

  it("isn't offered for one that's gone, and says why to someone who may not", async () => {
    serve(reader, { "/v1/nodes/n1": node("Failed") });
    goTo("/nodes/n1");
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: "More" }));
    await waitFor(() => expect(within(screen.getByRole("menuitem", { name: /Revoke credential/ })).getByText("Your roles at the platform don't allow this.")).toBeTruthy());
    cleanup();
    forgetShared();
    serve(owner, { "/v1/nodes/n1": node("Removed") });
    render(<App />);
    await screen.findByRole("heading", { name: "attic" });
    expect(screen.queryByRole("button", { name: "More" })).toBeNull();
  });
});

describe("template versions", () => {
  const T = "t1";
  const tpl = (more = {}) => ({ metadata: meta(T, "web-app", "Template"), spec: {}, status: {}, ...more });
  const version = { metadata: meta("v1", "1.0", "TemplateVersion"), spec: { template: T, version: "1.0", body: { components: [{ name: "web", image: "nginx:1.27" }] } }, status: {}, latest: true };
  const routes = { "/v1/templates": [tpl()], [`/v1/templates/${T}`]: tpl(), [`/v1/templates/${T}/versions`]: [version] };

  it("makes a template, then publishes a version from the latest", async () => {
    serve(owner, { ...routes, "/v1/projects": [{ metadata: meta("p1", "shop", "Project"), spec: {}, status: {} }] }, (method, url) => (method === "POST" && url === "/v1/templates" ? json(201, tpl()) : undefined));
    goTo("/templates");
    render(<App />);
    await waitFor(() => expect(screen.getByRole("button", { name: "New template" }).hasAttribute("disabled")).toBe(false));
    press("New template");
    type("Name", "web-app");
    await screen.findByRole("option", { name: "Only shop" });
    type("Belongs to", "p1");
    press("Make template");
    await waitFor(() => expect(sent("POST")[0]).toMatchObject({ url: "/v1/templates", body: { metadata: { name: "web-app", ownerRefs: [{ kind: "Project", id: "p1" }] } } }));

    await waitFor(() => expect(screen.getByRole("button", { name: "Publish version" }).hasAttribute("disabled")).toBe(false));
    press("Publish version");
    const dialog = within(await screen.findByRole("dialog"));
    const text = () => dialog.getByLabelText("Parameters and apps, as JSON") as HTMLTextAreaElement;
    expect(JSON.parse(text().value)).toEqual({ body: version.spec.body });
    fireEvent.change(dialog.getByLabelText("Version"), { target: { value: "1.0" } });
    fireEvent.click(dialog.getByRole("button", { name: "Publish version" }));
    expect(dialog.getByText("That version is published already. Choose another.")).toBeTruthy();
    fireEvent.change(dialog.getByLabelText("Version"), { target: { value: "1.1" } });
    fireEvent.change(text(), { target: { value: "{" } });
    expect(dialog.getByText(/It isn't valid JSON/)).toBeTruthy();
    expect(sent("POST")).toHaveLength(1);
    fireEvent.change(text(), { target: { value: JSON.stringify({ body: { components: [{ name: "api" }] } }) } });
    fireEvent.click(dialog.getByRole("button", { name: "Publish version" }));
    await waitFor(() => expect(sent("POST")[1]).toMatchObject({ url: `/v1/templates/${T}/versions`, body: { metadata: { name: "1.1" }, spec: { body: { components: [{ name: "api" }] } } } }));
  });

  it("deletes a version", async () => {
    serve(owner, routes);
    goTo(`/templates/${T}`);
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: "More for version 1.0" }));
    await waitFor(() => expect(screen.getByRole("menuitem", { name: "Delete version" })).toBeTruthy());
    fireEvent.click(screen.getByRole("menuitem", { name: "Delete version" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Delete version" }).hasAttribute("disabled")).toBe(false));
    press("Delete version");
    await waitFor(() => expect(sent("DELETE").map((c) => c.url)).toEqual([`/v1/templates/${T}/versions/1.0`]));
  });

  it("says why to someone who may not, and that a built-in can't change", async () => {
    serve(reader, routes);
    goTo("/templates");
    render(<App />);
    expect(await screen.findByText("Your roles don't allow making a template.")).toBeTruthy();
    cleanup();
    forgetShared();
    goTo(`/templates/${T}`);
    render(<App />);
    expect(await screen.findByText("Your roles don't allow publishing a version.")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "More for version 1.0" }));
    expect(await screen.findByText("Your roles don't allow deleting a version.")).toBeTruthy();
    cleanup();
    forgetShared();
    serve(owner, { ...routes, [`/v1/templates/${T}`]: tpl({ builtIn: true }) });
    render(<App />);
    expect(await screen.findByText("It comes with Serendip, so it can't change.")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "More for version 1.0" })).toBeNull();
  });

  it("reads what was written", () => {
    expect(versionDocument(exampleVersion).spec?.body.components).toHaveLength(1);
    expect(versionDocument("[]").problem).toMatch(/needs a body/);
    expect(versionDocument('{"body":{"components":[]},"version":"2"}').problem).toBe("Only parameters and body go here, not version.");
  });
});

describe("small changes", () => {
  const menu = async (label: string, item: string) => {
    fireEvent.click(await screen.findByRole("button", { name: label }));
    await waitFor(() => expect(screen.getByRole("menuitem", { name: item }).getAttribute("aria-disabled")).not.toBe("true"));
    fireEvent.click(screen.getByRole("menuitem", { name: item }));
    return within(await screen.findByRole("dialog"));
  };
  const change = (d: ReturnType<typeof within>, label: string, value: string) => fireEvent.change(d.getByLabelText(label), { target: { value } });

  const expense = { metadata: meta("e1", "internet", "Expense"), spec: { type: "recurring", category: "internet", amount: 30, from: "2026-11-01", nodeLinks: [{ nodeName: "gone", nodeUID: "u9", from: "2026-11-01" }] }, status: {} };

  it("changes an expense, whose machine may be gone", async () => {
    serve(owner, { "/v1/expenses": [expense] });
    goTo("/costs?tab=expenses");
    render(<App />);
    const d = await menu("More for internet", "Change expense");
    expect((d.getByLabelText("Node") as HTMLSelectElement).value).toBe("u9");
    change(d, "Amount a month", "35");
    expect(d.getByText(/Past months change too/)).toBeTruthy();
    fireEvent.click(d.getByRole("button", { name: "Save expense" }));
    await waitFor(() => expect(sent("PUT")[0]).toMatchObject({ url: "/v1/expenses/e1", body: { metadata: { resourceVersion: 3 }, spec: { ...expense.spec, amount: 35 } } }));
  });

  const template = { metadata: meta("t1", "web-app", "Template"), spec: { displayName: "Web app" }, status: {} };
  it("changes a template's name and what it says", async () => {
    serve(owner, { "/v1/templates/t1": template });
    goTo("/templates/t1");
    render(<App />);
    const d = await menu("More", "Edit template");
    change(d, "Name", "Site!");
    fireEvent.click(d.getByRole("button", { name: "Save template" }));
    expect(sent("PUT")).toEqual([]);
    change(d, "Name", "site");
    change(d, "What it makes (optional)", "A website.");
    fireEvent.click(d.getByRole("button", { name: "Save template" }));
    await waitFor(() => expect(sent("PUT")[0]).toMatchObject({ url: "/v1/templates/t1", body: { metadata: { name: "site", resourceVersion: 3 }, spec: { displayName: "Web app", description: "A website." } } }));
  });

  const secret = { metadata: meta("s1", "db", "Secret"), spec: { path: "db" }, status: { conditions: [] } };
  it("renames a secret, once more past a status change, and says when the name is taken", async () => {
    let n = 0;
    serve(owner, { "/v1/secrets/s1": secret }, (method) => {
      if (method !== "PUT") return undefined;
      n++;
      if (n === 1) return json(409, { title: "a Secret named mail already exists there", status: 409 });
      return n === 2 ? json(409, { title: "resource version conflict", status: 409 }) : undefined;
    });
    goTo("/secrets/s1");
    render(<App />);
    const d = await menu("More", "Rename secret");
    change(d, "Name", "mail");
    fireEvent.click(d.getByRole("button", { name: "Save name" }));
    expect(await d.findByText("There's already a secret of this name here.")).toBeTruthy();
    expect(sent("PUT")).toHaveLength(1);
    change(d, "Name", "database");
    fireEvent.click(d.getByRole("button", { name: "Save name" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(sent("PUT")).toHaveLength(3);
    expect(sent("PUT")[2]).toMatchObject({ url: "/v1/secrets/s1", body: { metadata: { name: "database" }, spec: { path: "db" } } });
  });

  it("says why to someone who may not", async () => {
    serve(reader, { "/v1/secrets/s1": secret, "/v1/templates/t1": template, "/v1/expenses": [expense] });
    for (const [path, reason] of [["/secrets/s1", "Your roles here don't allow renaming this secret."], ["/templates/t1", "Your roles don't allow changing it."]] as const) {
      goTo(path);
      render(<App />);
      fireEvent.click(await screen.findByRole("button", { name: "More" }));
      expect(await screen.findByText(reason)).toBeTruthy();
      cleanup();
      forgetShared();
    }
    goTo("/costs?tab=expenses");
    render(<App />);
    expect(await screen.findByText("Only an Owner of the platform enters or changes expenses.")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "More for internet" })).toBeNull();
  });
});
