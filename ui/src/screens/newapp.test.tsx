// Spec 035 T011, journey 1: from a new Project to a running app (J1-1 to J1-7).
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";
import { forgetShared } from "../api/shared";
import type { Condition } from "../api/types";
import { formatRequest, type ApiRequest } from "../components/ApiEquivalent";
import { overviewOf } from "../test-overview";

const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
const at = "2026-12-26T09:00:00Z";
const meta = (id: string, name: string, kind: string, owner?: [string, string]) => ({ id, name, kind, createdAt: at, updatedAt: at, resourceVersion: 1, ownerRefs: owner ? [{ kind: owner[0], id: owner[1] }] : [] });
type Doc = { metadata: ReturnType<typeof meta>; spec: Record<string, any>; status: Record<string, any> };
const doc = (id: string, name: string, kind: string, owner?: [string, string], spec = {}, status = {}): Doc => ({ metadata: meta(id, name, kind, owner), spec, status });
const ready = (status: Condition["status"], reason: string, message = ""): Condition => ({ type: "Ready", status, reason, message, lastTransitionTime: at });

/** A small server: it keeps what's created, and answers with it. */
let made: Record<"projects" | "environments" | "applications" | "components" | "deployments", Doc[]>;
let sent: ApiRequest[];
let refuse: (r: ApiRequest) => Response | undefined;
let perms: (scope: string) => unknown;
let extra: Record<string, unknown>;
/** What the images' registries say. */
let images: Record<string, unknown>;
const kinds = { projects: "Project", environments: "Environment", applications: "Application", components: "Component", deployments: "Deployment" } as const;
const of = (list: Doc[], owner: string) => list.filter((d) => d.metadata.ownerRefs.some((o) => o.id === owner));

function answer(url: string, method: string, body: any): Response {
  const [, kind, id, part] = /^\/v1\/(\w+)(?:\/([^/?]+))?(?:\/(\w+))?/.exec(url) ?? [];
  const list = made[kind as keyof typeof made];
  if (method === "POST" && list) {
    const created = doc(`${kind!.slice(0, 3)}-${body.metadata.name}`, body.metadata.name, kinds[kind as keyof typeof made], undefined, body.spec);
    created.metadata.ownerRefs = body.metadata.ownerRefs ?? [];
    list.push(created);
    return json(201, created);
  }
  if (method === "PUT") {
    const d = list!.find((x) => x.metadata.id === id)!;
    d.spec = body.spec;
    return json(200, d);
  }
  if (url in extra) return json(200, extra[url]);
  if (url === "/v1/session") return json(200, { actor: "person:pat", method: "session" });
  if (url.startsWith("/v1/authorization/permissions?scope=")) return json(200, { permissions: perms(decodeURIComponent(url.split("=")[1]!)) });
  if (kind === "projects" && part === "overview") {
    const p = made.projects.find((x) => x.metadata.id === id)!;
    const apps = of(made.applications, id!);
    const comps = apps.flatMap((a) => of(made.components, a.metadata.id));
    return json(200, overviewOf(p, of(made.environments, id!), apps, comps, made.deployments));
  }
  if (part?.startsWith("imagePorts")) {
    const image = decodeURIComponent(url.split("image=")[1]!);
    return json(200, images[image] ?? { state: "unreadable", ports: [] });
  }
  if (part === "runtime") return json(200, { objects: [] });
  if (list && id && !part) {
    const found = list.find((d) => d.metadata.id === id);
    return found ? json(200, found) : json(404, { title: "not found", status: 404 });
  }
  if (list && !id) return json(200, url.includes("ownerId=") ? of(list, url.split("ownerId=")[1]!) : list);
  return json(200, url === "/v1/readiness" ? {} : []);
}

beforeEach(() => {
  made = { projects: [], environments: [], applications: [], components: [], deployments: [] };
  sent = [];
  extra = {};
  images = {};
  refuse = () => undefined;
  perms = () => [{ actions: ["*"], dataActions: ["*"] }];
  vi.stubGlobal("scrollTo", () => {});
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      const body = init.body ? JSON.parse(init.body as string) : undefined;
      if (method !== "GET") sent.push({ method, path: url, body } as ApiRequest);
      return (method !== "GET" && refuse(sent.at(-1)!)) || answer(url, method, body);
    }),
  );
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
const open = async (path: string) => {
  window.history.replaceState(null, "", path);
  render(<App />);
  await screen.findByRole("main");
};
/** Closes the tab, so the next one starts afresh. */
const close = () => {
  cleanup();
  forgetShared();
};
const here = () => window.location.pathname + window.location.search;
const main = () => within(screen.getByRole("main"));
const type = async (label: string | RegExp, value: string) => fireEvent.change(await main().findByLabelText(label), { target: { value } });
const press = async (name: string) => fireEvent.click(await main().findByRole("button", { name }));
const text = (el: Element | null) => el!.textContent!;

/** A Project with its environments, made already. */
function shop(...envs: string[]) {
  made.projects.push(doc("p1", "shop", "Project", undefined, envs.length > 1 ? { pipeline: { paths: envs.slice(1).map((e, i) => ({ from: envs[i], to: [e] })) } } : {}));
  made.environments.push(...envs.map((e) => doc(e, e, "Environment", ["Project", "p1"])));
}
const newApp = "/projects/p1/applications/new";

describe("a first app", () => {
  it("goes from nothing to running in two short forms, never asking twice", async () => {
    await open("/projects/new");
    await type("Name", "shop");
    expect(main().getAllByRole("listitem").map(text)).toEqual(["development", "production"]);
    await press("Create project");
    await waitFor(() => expect(here()).toBe("/projects/pro-shop/applications/new"));
    const project = sent.at(-1)!;
    expect(project).toMatchObject({ method: "PUT", body: { spec: { pipeline: { paths: [{ from: "env-development", to: ["env-production"] }] } } } });

    expect(await main().findByText("It starts in development.")).toBeTruthy();
    expect(main().queryByLabelText("Project")).toBeNull();
    expect(main().queryByLabelText("Application")).toBeNull();
    await type("Name", "web");
    await type("Image", "nginx:1.27");
    await type("Port", "80");
    sent = [];
    const shown = text(main().getByText(/POST \/v1\/applications/));
    await press("Create and deploy");
    await waitFor(() => expect(here()).toBe("/projects/pro-shop/applications/app-shop/components/com-web?env=env-development"));
    expect(sent.map((r) => `${r.method} ${r.path}`)).toEqual(["POST /v1/applications", "POST /v1/components", "POST /v1/deployments"]);
    expect(sent[1]!.body).toMatchObject({ metadata: { ownerRefs: [{ kind: "Application", id: "app-shop" }] }, spec: { image: "nginx:1.27", ports: [{ name: "http", port: 80, expose: true }] } });
    // What was sent is what was shown, with the new IDs filled in.
    expect(formatRequest(sent)).toBe(shown.replace("{id of the application}", "app-shop").replace("{id of the app}", "com-web"));

    const steps = await screen.findByRole("list", { name: "Getting it running" });
    expect(within(steps).getAllByRole("listitem").map(text)).toEqual(["Created: done", "Starting: in progress", "Running: not reached"]);
    made.deployments[0]!.status = { release: "r1", conditions: [ready("True", "Deployed")], endpoints: [{ name: "http", url: "http://web.test" }] };
    await waitFor(() => expect(within(steps).getAllByRole("listitem").map(text)).toEqual(["Created: done", "Starting: done", "Running: done"]), { timeout: 9_000 });
    expect(screen.getByText("web is running.")).toBeTruthy();
    expect(screen.getByRole("link", { name: "web.test" }).getAttribute("href")).toBe("http://web.test");
  }, 15_000);

  it("lets the environments be changed before the Project is made", async () => {
    await open("/projects/new");
    await type("Name", "shop");
    await type(/^Add another/, "staging");
    fireEvent.keyDown(main().getByLabelText(/^Add another/), { key: "Enter" });
    expect(main().getAllByRole("listitem").map(text)).toEqual(["development", "staging", "production"]);
    await type(/^Add another/, "staging");
    await press("Add");
    expect(main().getByText("staging is already there.")).toBeTruthy();
    await type(/^Add another/, "");
    await press("Remove development");
    await press("Create project");
    await waitFor(() => expect(here()).toContain("/applications/new"));
    expect(made.environments.map((e) => e.metadata.name)).toEqual(["staging", "production"]);
  });

  it("carries on from what was made when a step fails", async () => {
    let fail = true;
    refuse = (r) => (fail && r.path === "/v1/environments" && (r.body as Doc).metadata.name === "production" ? json(503, { title: "store busy", status: 503 }) : undefined);
    await open("/projects/new");
    await type("Name", "shop");
    await press("Create project");
    expect(await main().findByText(/^shop was created, but it isn't finished/)).toBeTruthy();
    expect((main().getByLabelText("Name") as HTMLInputElement).disabled).toBe(true);
    expect(main().queryByRole("button", { name: "Remove development" })).toBeNull();
    fail = false;
    await press("Try again");
    await waitFor(() => expect(here()).toBe("/projects/pro-shop/applications/new"));
    expect(made.projects).toHaveLength(1);
    expect(made.environments.map((e) => e.metadata.name)).toEqual(["development", "production"]);
  });

  it("isn't stopped by the platform writing the new Project's status meanwhile", async () => {
    let first = true;
    refuse = (r) => {
      if (r.method !== "PUT" || !first) return undefined;
      first = false;
      made.projects[0]!.metadata.resourceVersion++;
      return json(409, { title: "resource version conflict", status: 409 });
    };
    await open("/projects/new");
    await type("Name", "shop");
    await press("Create project");
    await waitFor(() => expect(here()).toBe("/projects/pro-shop/applications/new"));
    expect(made.projects[0]!.spec.pipeline.paths).toHaveLength(1);
  });

  // J1-7
  it("keeps at least one environment, and says when there's none to run in", async () => {
    await open("/projects/new");
    await type("Name", "shop");
    await press("Remove development");
    await press("Remove production");
    await press("Create project");
    expect(main().getByText("Keep at least one environment.")).toBeTruthy();
    expect(sent).toEqual([]);
    close();

    shop();
    await open(newApp);
    expect(await main().findByText(/shop has no environments/)).toBeTruthy();
    expect(main().getByRole("link", { name: "Add an environment" }).getAttribute("href")).toBe("/projects/p1/settings");
    await type("Name", "web");
    await type("Image", "nginx");
    await press("Create app");
    await waitFor(() => expect(here()).toBe("/projects/p1/applications/app-shop/components/com-web"));
    expect(made.deployments).toEqual([]);
  });
});

describe("a new app", () => {
  // J1-1, J1-2
  it.each([
    ["ErrImagePull: rpc error: code = NotFound desc = not found", 'ImagePullBackOff: Back-off pulling image "nginx:nope": not found', "The image nginx:nope doesn't exist."],
    ["a private image", 'ErrImagePull: failed to pull image "reg.test/x:1": 401 Unauthorized', "The image reg.test/x:1 can't be downloaded without signing in to its registry."],
  ])("says at once that its image can't be had: %s", async (_what, message, said) => {
    shop("dev");
    made.applications.push(doc("a1", "shop", "Application", ["Project", "p1"]));
    made.components.push(doc("web", "web", "Component", ["Application", "a1"], { image: "x" }));
    made.deployments.push(doc("d1", "web", "Deployment", ["Environment", "dev"], { component: "web" }, { rollingOut: "r1", conditions: [ready("False", "Progressing")] }));
    extra["/v1/deployments/d1/runtime"] = { objects: [{ kind: "Pod", name: "web-1-a", health: "Progressing", message }] };
    await open("/projects/p1/applications/a1/components/web?env=dev");
    const box = await screen.findByRole("region", { name: "What's wrong" });
    expect(within(box).getByText(said)).toBeTruthy();
    expect(within(box).getByRole("link", { name: "Change the image" }).getAttribute("href")).toBe("/projects/p1/applications/a1/components/web/configuration?env=dev");
    expect(within(screen.getByRole("list", { name: "Getting it running" })).getByText("Starting").textContent).toBe("Starting: failed");
  });

  it("shows a repository's build as a step, and leads to the one that failed", async () => {
    shop("dev");
    made.applications.push(doc("a1", "shop", "Application", ["Project", "p1"]));
    const built = (message: string) => ({ conditions: [{ ...ready("False", "WaitingForBuild", message), type: "Built" }] });
    made.components.push(doc("web", "web", "Component", ["Application", "a1"], { image: "", source: { repository: "https://git.test/x.git" } }, built("waiting for build b1 (Building)")));
    made.deployments.push(doc("d1", "web", "Deployment", ["Environment", "dev"], { component: "web" }, { conditions: [ready("False", "WaitingForComponent")] }));
    const page = "/projects/p1/applications/a1/components/web?env=dev";
    await open(page);
    const steps = async () => within(await screen.findByRole("list", { name: "Getting it running" })).getAllByRole("listitem").map(text);
    expect(await steps()).toEqual(["Created: done", "Building: in progress", "Starting: not reached", "Running: not reached"]);
    close();
    made.components[0]!.status = built("the last build, b1, failed: exit 1; start a new build");
    await open(page);
    expect((await steps())[1]).toBe("Building: failed");
    expect(screen.getByRole("link", { name: "See the build" }).getAttribute("href")).toBe("/projects/p1/applications/a1/components/web/builds?env=dev");
  });

  // J1-3
  it("may keep its port inside, and then says it has no address", async () => {
    shop("dev");
    await open(newApp);
    await type("Name", "worker");
    await type("Image", "worker:1");
    // An app needs a port, so an empty one is asked for.
    await type("Port", "");
    await press("Create and deploy");
    expect(main().getByText("Enter a port from 1 to 65535.")).toBeTruthy();
    expect(sent).toEqual([]);
    await type("Port", "9000");
    fireEvent.click(main().getByLabelText(/^Open to the internet/));
    await press("Create and deploy");
    await screen.findByRole("list", { name: "Getting it running" });
    expect(made.components[0]!.spec).toEqual({ image: "worker:1", ports: [{ name: "http", port: 9000 }] });
    made.deployments[0]!.status = { release: "r1", conditions: [ready("True", "Deployed")] };
    expect(await screen.findByText(/It has no address, because no port is open/, undefined, { timeout: 9_000 })).toBeTruthy();
  }, 15_000);

  // J1-4
  it("refuses a name that's taken, or not allowed, before sending anything", async () => {
    shop("dev");
    made.applications.push(doc("a1", "storefront", "Application", ["Project", "p1"]));
    made.components.push(doc("web", "web", "Component", ["Application", "a1"], { image: "x" }));
    await open(newApp);
    await type("Name", "web");
    await type("Image", "nginx");
    await press("Create and deploy");
    expect(await main().findByText("There's already an app named web here.")).toBeTruthy();
    await type("Name", "Not Valid");
    expect(main().getByText(/Use lowercase letters/)).toBeTruthy();
    expect(main().getByText(/One field needs attention/)).toBeTruthy();
    await type("Name", "api");
    await type("Group", "new");
    await type("Group name", "storefront");
    expect(main().getByText("There's already a group named storefront here.")).toBeTruthy();
    expect(sent).toEqual([]);
    close();

    await open("/projects/new");
    await waitFor(() => expect(vi.mocked(fetch).mock.calls.some(([u]) => u === "/v1/projects")).toBe(true));
    await type("Name", "shop");
    await press("Create project");
    expect(await main().findByText("There's already a project named shop.")).toBeTruthy();
    expect(sent).toEqual([]);
  });

  // J1-5
  it("keeps the app when only deploying it failed, and offers that step again", async () => {
    shop("dev");
    let fail = true;
    refuse = (r) => (fail && r.path === "/v1/deployments" ? json(409, { title: "package needed", status: 409, detail: "the application platform isn't ready" }) : undefined);
    await open(newApp);
    await type("Name", "web");
    await type("Image", "nginx");
    await press("Create and deploy");
    expect(await main().findByRole("heading", { name: "web isn't deployed yet" })).toBeTruthy();
    expect(main().getByText("the application platform isn't ready")).toBeTruthy();
    expect(main().getByRole("link", { name: "Open web" }).getAttribute("href")).toBe("/projects/p1/applications/app-shop/components/com-web");
    fail = false;
    await press("Deploy again");
    await waitFor(() => expect(here()).toContain("/components/com-web?env=dev"));
    expect(made.components).toHaveLength(1);
  });

  it("says on its own page what's left, when the tab was closed before that", async () => {
    shop("dev");
    made.applications.push(doc("a1", "shop", "Application", ["Project", "p1"]));
    made.components.push(doc("web", "web", "Component", ["Application", "a1"], { image: "x" }));
    await open("/projects/p1/applications/a1/components/web");
    expect(await main().findByRole("heading", { name: "Not running in dev yet" })).toBeTruthy();
    expect(await main().findByRole("button", { name: "Deploy to dev" })).toBeTruthy();
  });

  it("doesn't make a second application when the app itself was refused", async () => {
    shop("dev");
    let fail = true;
    refuse = (r) => (fail && r.path === "/v1/components" ? json(400, { title: "validation failed", status: 400, detail: "no such image name" }) : undefined);
    await open(newApp);
    await type("Name", "web");
    await type("Image", "nginx");
    await press("Create and deploy");
    expect(await main().findByText("no such image name")).toBeTruthy();
    fail = false;
    await press("Create and deploy");
    await waitFor(() => expect(here()).toContain("/components/com-web"));
    expect(made.applications).toHaveLength(1);
  });

  // J1-6
  it("is only created by someone who may not deploy, and says so first", async () => {
    shop("dev");
    perms = (scope) => (scope === "Environment/dev" ? [{ actions: ["*/read"] }] : [{ actions: ["*"] }]);
    await open(newApp);
    expect(await main().findByText(/^Your roles don't allow deploying to dev\./)).toBeTruthy();
    await type("Name", "web");
    await type("Image", "nginx");
    await press("Create app");
    await waitFor(() => expect(here()).toBe("/projects/p1/applications/app-shop/components/com-web"));
    expect(made.deployments).toEqual([]);
  });

  it("starts where new versions do, whatever environment is looked at", async () => {
    shop("dev", "prod");
    await open(`${newApp}?env=prod`);
    expect(await main().findByText("It starts in dev.")).toBeTruthy();
    expect(main().queryByLabelText("Deploy to")).toBeNull();
  });

  it("goes in the application it's made from, without asking", async () => {
    shop("dev");
    made.applications.push(doc("a1", "storefront", "Application", ["Project", "p1"]), doc("a2", "billing", "Application", ["Project", "p1"]));
    await open("/projects/p1/applications/a2/components/new");
    await type("Name", "invoices");
    expect(main().queryByLabelText("Application")).toBeNull();
    await type("Image", "x:1");
    await type("Port", "9000");
    await press("Create and deploy");
    await waitFor(() => expect(here()).toContain("/applications/a2/components/com-invoices"));
  });

  it("can be built from a repository, with a warning while builds aren't ready", async () => {
    shop("dev");
    extra["/v1/readiness"] = { build: { ready: false, reason: "NotInstalled", since: at } };
    extra["/v1/secrets"] = [doc("s1", "git-token", "Secret")];
    await open(newApp);
    await type("Start from", "source");
    expect(await main().findByText(/Building needs the .* package, which isn't installed/)).toBeTruthy();
    await type("Name", "web");
    await type("Repository", "https://github.com/org/web.git");
    await main().findAllByRole("option", { name: "git-token" });
    await type("Credential", "s1");
    fireEvent.click(main().getByLabelText("Build each new commit"));
    await press("Create and deploy");
    await waitFor(() => expect(made.components).toHaveLength(1));
    expect(made.components[0]!.spec).toMatchObject({ image: "", source: { repository: "https://github.com/org/web.git", credentialSecret: "s1", autoBuild: true } });
  });

  it("takes a link to a folder, pasted from the browser, and says what it builds", async () => {
    shop("dev");
    extra["/v1/readiness"] = { build: { ready: true, reason: "Ready", since: at } };
    await open(newApp);
    await type("Start from", "source");
    await type("Name", "web");
    await type("Repository", "https://github.com/org/samples/tree/main/webapp");
    expect((main().getByLabelText("Repository") as HTMLInputElement).value).toBe("https://github.com/org/samples");
    expect(main().getByText("Builds the folder webapp, branch main.")).toBeTruthy();
    await press("Create and deploy");
    await waitFor(() => expect(made.components).toHaveLength(1));
    expect(made.components[0]!.spec.source).toEqual({ repository: "https://github.com/org/samples", branch: "main", path: "webapp" });
  });

  it("reads a repository's port from its image when none is given", async () => {
    shop("dev");
    await open(newApp);
    await type("Start from", "source");
    expect((main().getByLabelText("Port") as HTMLInputElement).value).toBe("");
    await type("Name", "web");
    await type("Repository", "https://github.com/org/web.git");
    await press("Create and deploy");
    await waitFor(() => expect(made.components).toHaveLength(1));
    expect(made.components[0]!.spec).toMatchObject({ ports: [{ name: "http", port: 0, expose: true }] });
  });

  it("makes a plain website, without a port typed for something else", async () => {
    shop("dev");
    await open(newApp);
    await type("Port", "3000");
    await type("Start from", "website");
    expect(main().queryByLabelText("Port")).toBeNull();
    await type("Name", "web");
    await type("Repository", "https://github.com/org/site");
    await type("Home page (optional)", "home.html");
    await press("Create and deploy");
    await waitFor(() => expect(made.components).toHaveLength(1));
    expect(made.components[0]!.spec).toMatchObject({ image: "", source: { repository: "https://github.com/org/site", homePage: "home.html" }, ports: [{ name: "http", port: 0, expose: true }] });
  });

  it("fills in a known image's port, and never over one a person wrote", async () => {
    shop("dev");
    await open(newApp);
    const port = () => (main().getByLabelText("Port") as HTMLInputElement).value;
    await main().findByLabelText("Port");
    expect(port()).toBe("");
    await type("Image", "nginx:1.27");
    expect(port()).toBe("80");
    expect(main().getByText("The usual one for this image.")).toBeTruthy();
    await type("Image", "ghcr.io/org/api@sha256:abc");
    expect(port()).toBe("");
    await type("Port", "9000");
    await type("Image", "docker.io/library/nginx");
    expect(port()).toBe("9000");
  });

  it("reads the port from the image itself, before anything is deployed", async () => {
    shop("dev");
    images = { "org/api:2": { state: "read", ports: [3000] }, "org/two:1": { state: "read", ports: [81, 8443] }, "org/none:1": { state: "read", ports: [] }, "org/gone:1": { state: "notFound", ports: [] } };
    await open(newApp);
    const port = () => (main().getByLabelText("Port") as HTMLInputElement).value;
    await type("Name", "api");
    await type("Image", "org/api:2");
    expect((main().getByRole("button", { name: "Reading the image…" }) as HTMLButtonElement).disabled).toBe(true);
    await waitFor(() => expect(port()).toBe("3000"), { timeout: 3000 });
    expect(main().getByText("The image says 3000.")).toBeTruthy();
    await type("Image", "org/two:1");
    expect(await main().findByText("The image lists 81, 8443.", undefined, { timeout: 3000 })).toBeTruthy();
    await waitFor(() => expect(port()).toBe("81"));
    await type("Image", "org/two:1 ");
    expect(port()).toBe("81");
    await type("Image", "org/none:1");
    expect(await main().findByText("The image doesn't say which port it listens on.", undefined, { timeout: 3000 })).toBeTruthy();
    expect(port()).toBe("");
    await type("Image", "org/gone:1");
    expect(await main().findByText("Its registry has no such image or tag.", undefined, { timeout: 3000 })).toBeTruthy();
    expect(main().getByText("The port the app listens on.")).toBeTruthy();
    await type("Port", "9000");
    await type("Image", "org/api:2");
    await main().findByText("The image says 3000.", undefined, { timeout: 3000 });
    expect(port()).toBe("9000");
    await press("Create and deploy");
    await waitFor(() => expect(made.components[0]?.spec).toMatchObject({ ports: [{ port: 9000 }] }));
  }, 20_000);

  it("asks for a group only under Advanced", async () => {
    shop("dev");
    made.applications.push(doc("a1", "shop", "Application", ["Project", "p1"]), doc("a2", "billing", "Application", ["Project", "p1"]));
    await open(newApp);
    expect((await main().findByLabelText("Group")).closest("details")!.querySelector("summary")!.textContent).toBe("Advanced");
    await type("Name", "web");
    await type("Image", "nginx");
    await press("Create and deploy");
    await waitFor(() => expect(here()).toContain("/applications/a1/components/com-web"));
  });

  it("opens Advanced when what's wrong is in there", async () => {
    shop("dev");
    await open(newApp);
    await type("Name", "web");
    await type("Image", "x");
    fireEvent.click(await main().findByRole("button", { name: "Add variable" }));
    fireEvent.change(main().getAllByLabelText("Name")[1]!, { target: { value: "1bad" } });
    await press("Create and deploy");
    await waitFor(() => expect(main().getByText("Advanced").closest("details")!.open).toBe(true));
    expect(main().getByText(/Use letters, digits and underscores/)).toBeTruthy();
    expect(sent).toEqual([]);
  });

  it("offers templates in the same place", async () => {
    shop("dev");
    extra["/v1/templates"] = [doc("t1", "web-server", "Template", undefined, { displayName: "Web server" })];
    await open(newApp);
    await type("Start from", "template");
    expect((await main().findByRole("link", { name: "Web server" })).getAttribute("href")).toBe("/projects/p1/applications/new?template=t1");
    expect(main().queryByLabelText("Name")).toBeNull();
  });
});

describe("outside a Project", () => {
  it("asks which one first, and makes nothing without one", async () => {
    await open("/applications/new");
    expect(await main().findByText("No projects yet")).toBeTruthy();
    expect(main().getByRole("link", { name: "New project" })).toBeTruthy();
    close();
    shop("dev");
    await open("/applications/new");
    fireEvent.click(await main().findByRole("link", { name: "shop" }));
    expect(here()).toBe(newApp);
  });

  it("doesn't add to an application that has none", async () => {
    made.applications.push(doc("loose", "loose", "Application"));
    await open("/applications/loose/components/new");
    expect(await main().findByText("Not in a project")).toBeTruthy();
    expect(main().queryByRole("textbox")).toBeNull();
  });
});

describe("an Application's pages", () => {
  beforeEach(() => {
    shop("dev");
    made.applications.push(doc("a1", "storefront", "Application", ["Project", "p1"]), doc("a2", "billing", "Application", ["Project", "p1"]));
    made.components.push(doc("web", "web", "Component", ["Application", "a1"], { image: "x" }), doc("inv", "invoices", "Component", ["Application", "a2"], { image: "x" }));
    made.deployments.push(doc("d1", "web", "Deployment", ["Environment", "dev"], { component: "web" }, { conditions: [ready("False", "DeployFailed")] }));
  });

  it("shows only its own apps on the board, and what's wrong with them", async () => {
    await open("/projects/p1/applications/a1");
    const board = await main().findByRole("table", { name: /Which version/ });
    expect(within(board).getAllByRole("rowheader").map(text)).toEqual(["web"]);
    expect(main().getByRole("link", { name: /^web is failing in dev/ })).toBeTruthy();
    expect((await main().findByRole("link", { name: "New app" })).getAttribute("href")).toBe("/projects/p1/applications/a1/components/new");
  });

  it("are only a column of the Project's one list of apps", async () => {
    await open("/projects/p1/applications");
    const rows = within(await main().findByRole("table")).getAllByRole("row").slice(1).map(text);
    expect(rows).toEqual(["invoicesNot deployedbilling", expect.stringMatching(/^web.*failing.*storefront$/)]);
    expect(main().getByText("Apps in the same group can call each other.")).toBeTruthy();
    const menu = within(screen.getAllByRole("navigation").find((n) => within(n).queryByRole("link", { name: "Apps" }))!);
    expect(menu.getByRole("link", { name: "Apps" }).getAttribute("aria-current")).toBe("page");
  });
});
