import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";
import { overviewOf } from "../test-overview";
import { sortErrors, splitParameters, templateRequest } from "../lib/template";

// Spec 027: the template gallery, a template's page, creating from one
// (preview, errors by field, create), and provenance on the Application.

const json = (status: number, body: unknown) => new Response(body === undefined ? null : JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

let calls: Array<{ url: string; init: RequestInit }>;

function mockFetch(routes: Record<string, unknown>, other?: (url: string, init: RequestInit) => Response | undefined) {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      calls.push({ url, init });
      const method = init.method ?? "GET";
      const answer = other?.(url, init);
      if (answer) return answer;
      if (url === "/v1/session") return json(200, { actor: "person:admin", method: "session" });
      if (url.startsWith("/v1/authorization/permissions?scope=")) return json(200, { scope: "/", permissions: [{ actions: ["*"] }] });
      if (method === "GET" && url in routes) return json(200, routes[url]);
      return json(200, url === "/v1/readiness" || url === "/v1/alerts/summary" ? {} : []);
    }),
  );
}

const goTo = (path: string) => window.history.replaceState(null, "", path);
const posts = () => calls.filter((c) => c.init.method === "POST");

beforeEach(() => {
  goTo("/");
  vi.stubGlobal("scrollTo", () => {});
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const at = "2026-11-28T10:00:00Z";
const meta = (id: string, name: string, kind: string, ownerRefs?: Array<{ kind: string; id: string }>) => ({ id, name, kind, createdAt: at, updatedAt: at, resourceVersion: 1, ...(ownerRefs ? { ownerRefs } : {}) });
const ready = { conditions: [{ type: "Ready", status: "True", reason: "BuiltIn", lastTransitionTime: at }] };

const T1 = "0190d1c0-0027-7000-8000-000000000002";
const tpl = { metadata: meta(T1, "service-from-source", "Template"), spec: { displayName: "Service from source", description: "Built from Git." }, status: ready, builtIn: true };
const version = {
  metadata: meta("v1", "1.0", "TemplateVersion", [{ kind: "Template", id: T1 }]),
  spec: {
    template: T1,
    version: "1.0",
    parameters: {
      type: "object",
      required: ["repository"],
      properties: {
        repository: { type: "string", title: "Repository" },
        port: { type: "integer", title: "Port", default: 8080, minimum: 1, maximum: 65535 },
        credentialSecret: { type: "string", title: "Credential Secret", "x-serendip-ref": "Secret" },
      },
    },
    body: { requires: ["builds"], components: [{ name: "service" }] },
  },
  status: ready,
  builtIn: true,
  latest: true,
};
const project = { metadata: meta("p1", "shop", "Project"), spec: {}, status: {} };
const env = { metadata: meta("e1", "development", "Environment", [{ kind: "Project", id: "p1" }]), spec: {}, status: {} };
const secret = { metadata: meta("s1", "git-cred", "Secret"), spec: { path: "x" }, status: {} };

const routes = {
  "/v1/templates": [tpl],
  [`/v1/templates/${T1}`]: tpl,
  [`/v1/templates/${T1}/versions`]: [version],
  "/v1/projects": [project],
  "/v1/projects/p1": project,
  "/v1/projects/p1/overview": overviewOf(project, [env], [], [], []),
  "/v1/secrets": [secret],
};

describe("lib/template", () => {
  it("splits Secret parameters from the rest", () => {
    const { plain, secrets } = splitParameters(version.spec.parameters);
    expect(Object.keys(plain!.properties!)).toEqual(["repository", "port"]);
    expect(plain!.required).toEqual(["repository"]);
    expect(secrets).toEqual([{ name: "credentialSecret", label: "Credential Secret", required: false, description: undefined }]);
  });

  it("sorts a problem's errors onto parameters, request fields and the rest", () => {
    const out = sortErrors([
      { field: "parameters.port", detail: "at most 65535" },
      { field: "parameters.port", detail: "an integer" },
      { field: "project", detail: "required" },
      { field: "components[service].image", detail: "bad" },
      { field: "parameters", detail: "unknown parameter x" },
    ]);
    expect(out.params).toEqual({ port: "at most 65535; an integer" });
    expect(out.request).toEqual({ project: "required" });
    expect(out.other.map((e) => e.field)).toEqual(["components[service].image", "parameters"]);
  });

  it("leaves empty choices out of the request", () => {
    const base = { version: "", project: "p1", target: "new" as const, applicationName: "shop", application: "a9", prefix: "", environment: "" };
    expect(templateRequest(base, {})).toEqual({ project: "p1", applicationName: "shop" });
    expect(templateRequest({ ...base, target: "existing" }, { port: 80 })).toEqual({ project: "p1", application: "a9", parameters: { port: 80 } });
  });
});

describe("templates screens", () => {
  it("lists the gallery", async () => {
    goTo("/templates");
    mockFetch(routes);
    render(<App />);
    expect(await screen.findByRole("link", { name: "Service from source" })).toBeTruthy();
    expect(screen.getByText(/built in/)).toBeTruthy();
  });

  it("shows a template's versions and parameters", async () => {
    goTo(`/applications/templates/${T1}`);
    mockFetch(routes);
    render(<App />);
    expect(await screen.findByText("(latest)", { exact: false })).toBeTruthy();
    expect(screen.getByText("repository: string, required")).toBeTruthy();
    expect(screen.getByText("port: integer, default 8080")).toBeTruthy();
    expect(screen.getByText("credentialSecret: a Secret, optional")).toBeTruthy();
    expect(screen.getByText(/Needs the builds package/)).toBeTruthy();
    expect(screen.getByRole("link", { name: "Use template" }).getAttribute("href")).toBe(`/templates/${T1}/create`);
  });

  it("previews, shows the server's errors by field, then creates", async () => {
    goTo(`/applications/templates/${T1}/create`); // an old address: it asks which project
    let fail = true;
    mockFetch({ ...routes, "/v1/readiness": { build: { ready: true } }, "/v1/applications/a1": { metadata: meta("a1", "shop", "Application", [{ kind: "Project", id: "p1" }]), spec: {}, status: {} } }, (url, init) => {
      if (init.method !== "POST") return undefined;
      if (url.endsWith("/preview") && fail) {
        return json(400, {
          title: "validation failed",
          status: 400,
          errors: [
            { field: "parameters.repository", detail: "must be an https:// or SSH URL" },
            { field: "project", detail: "required: the Project a new Application goes in" },
            { field: "components[service].ports[0]", detail: "port clash" },
          ],
        });
      }
      if (url.endsWith("/preview")) {
        return json(200, {
          application: { metadata: meta("new:Application/shop", "shop", "Application"), spec: {}, status: {} },
          components: [{ metadata: meta("new:Component/service", "service", "Component"), spec: { image: "", source: { repository: "https://git.example/app.git" }, ports: [{ name: "http", port: 8080, expose: true }] }, status: {} }],
          deployments: [{ metadata: meta("new:Deployment/service", "service", "Deployment", [{ kind: "Environment", id: "e1" }]), spec: { component: "new:Component/service" }, status: {} }],
        });
      }
      if (url.endsWith("/create")) return json(201, { application: { metadata: meta("a1", "shop", "Application"), spec: {}, status: {} }, components: [], deployments: [] });
      return undefined;
    });
    render(<App />);

    // A required parameter left empty is caught before anything is sent.
    fireEvent.click(await screen.findByRole("link", { name: "shop" }));
    await screen.findByLabelText("Repository");
    expect(window.location.pathname + window.location.search).toBe(`/projects/p1/applications/new?template=${T1}`);
    expect(within(screen.getByRole("main")).queryByLabelText("Project")).toBeNull();
    await waitFor(() => expect(calls.some((c) => c.url === "/v1/readiness")).toBe(true));
    expect(screen.queryByText(/needs the builds package/)).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Preview" }));
    expect(await screen.findByText("Enter Repository.")).toBeTruthy();
    expect(posts()).toHaveLength(0);

    fireEvent.change(screen.getByLabelText("Repository"), { target: { value: "not a url" } });
    fireEvent.click(screen.getByRole("button", { name: "Preview" }));
    expect(await screen.findByText("must be an https:// or SSH URL")).toBeTruthy();
    expect(screen.getByLabelText("Repository").getAttribute("aria-invalid")).toBe("true");
    expect(screen.getByText("required: the Project a new Application goes in")).toBeTruthy();
    expect(screen.getByText("components[service].ports[0]")).toBeTruthy();
    // Defaults are sent as shown.
    expect(JSON.parse(posts()[0]!.init.body as string)).toEqual({ version: "1.0", parameters: { repository: "not a url", port: 8080 }, project: "p1", applicationName: "shop", environment: "e1" });

    fail = false;
    fireEvent.change(screen.getByLabelText("Repository"), { target: { value: "https://git.example/app.git" } });
    await screen.findByRole("option", { name: "git-cred" });
    fireEvent.change(screen.getByLabelText("Credential Secret (optional)"), { target: { value: "s1" } });
    fireEvent.click(screen.getByRole("button", { name: "Preview" }));
    expect(await screen.findByText("What this creates")).toBeTruthy();
    expect(screen.getByText("built from https://git.example/app.git; ports http 8080 (exposed)")).toBeTruthy();
    expect(screen.getByText("to development, latest release")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "Create and deploy" }));
    await waitFor(() => expect(window.location.pathname).toBe("/projects/p1/applications/a1"));
    const sent = JSON.parse(posts().find((c) => c.url.endsWith("/create"))!.init.body as string);
    expect(sent).toEqual({
      version: "1.0",
      parameters: { repository: "https://git.example/app.git", port: 8080, credentialSecret: "s1" },
      project: "p1",
      applicationName: "shop",
      environment: "e1",
    });
  });

  it("shows a missing package's refusal as it is", async () => {
    goTo(`/projects/p1/applications/new?template=${T1}`);
    mockFetch(routes, (_url, init) =>
      init.method === "POST" ? json(409, { title: "package needed", status: 409, detail: "this template needs the builds package: it isn't installed" }) : undefined,
    );
    render(<App />);
    fireEvent.change(await screen.findByLabelText("Repository"), { target: { value: "https://git.example/app.git" } });
    fireEvent.click(screen.getByRole("button", { name: "Create and deploy" }));
    expect(await screen.findByText("this template needs the builds package: it isn't installed")).toBeTruthy();
    expect(screen.getByText(/needs the builds package, which isn't ready here/)).toBeTruthy();
  });

  it("shows provenance on the Application page", async () => {
    goTo("/projects/p1/applications/a1");
    const app = {
      metadata: meta("a1", "shop", "Application", [{ kind: "Project", id: "p1" }]),
      spec: { createdFrom: { template: T1, templateName: "service-from-source", version: "1.0", versionId: "v1", by: "person:admin", at, parameters: { repository: "x" } } },
      status: ready,
    };
    mockFetch({ ...routes, "/v1/applications/a1": app });
    render(<App />);
    const link = await screen.findByRole("link", { name: /^Created from service-from-source 1\.0 by admin on / });
    expect(link.getAttribute("href")).toBe(`/templates/${T1}`);
  });
});
