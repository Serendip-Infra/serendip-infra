import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../../App";
import { shownFor } from "../../components/SecretPeek";
import { leave } from "../../lib/passwordAgain";
import { forgetShared } from "../../api/shared";
import { gotBy, mayBeBehind, nameProblem, reaches, variablesOf, withVariable, type Variable } from "../../lib/variables";
import { overviewOf } from "../../test-overview";

// An app's Variables page (spec 035 T053): plain and secret ones in one
// list, each saved by itself on what's stored at that moment.

const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
const at = "2026-12-28T10:00:00Z";
const meta = (id: string, name: string, kind: string, owner?: [string, string]) => ({ id, name, kind, createdAt: at, updatedAt: at, resourceVersion: 4, ...(owner ? { ownerRefs: [{ kind: owner[0], id: owner[1] }] } : {}) });
const project = { metadata: meta("p1", "shop", "Project"), spec: { pipeline: { paths: [{ from: "e1", to: ["e2"] }] } }, status: {} };
const envs = [
  { metadata: meta("e1", "development", "Environment", ["Project", "p1"]), spec: {}, status: {} },
  { metadata: meta("e2", "production", "Environment", ["Project", "p1"]), spec: {}, status: {} },
];
const app = { metadata: meta("app1", "storefront", "Application", ["Project", "p1"]), spec: {}, status: {} };
const api = { metadata: meta("c2", "api", "Component", ["Application", "app1"]), spec: { image: "api:1" }, status: {} };
const web = {
  metadata: meta("c1", "web", "Component", ["Application", "app1"]),
  spec: {
    image: "nginx:1.27",
    ports: [{ name: "http", port: 80 }],
    env: { LOG_LEVEL: "info", EMPTY: "" } as Record<string, string>,
    secretEnv: [{ env: "DB_PASSWORD", secret: "s1", key: "password" }, { env: "MAIL_KEY", secret: "s2", key: "value" }],
    dependencies: [{ component: "c2", port: "http", env: "API_URL" }],
  },
  status: {},
};
const dev = { metadata: meta("d1", "web", "Deployment", ["Environment", "e1"]), spec: { component: "c1", overrides: { env: { LOG_LEVEL: "debug" }, config: { replicas: 2 } } }, status: { release: "web-2" } };
const prod = { metadata: meta("d2", "web", "Deployment", ["Environment", "e2"]), spec: { component: "c1", release: "web-1", overrides: { secretEnv: [{ env: "DB_PASSWORD", secret: "s1", key: "production" }] } }, status: { release: "web-1" } };
const db = { metadata: meta("s1", "db", "Secret", ["Project", "p1"]), spec: { path: "db" }, status: {} };
const mail = { metadata: meta("s2", "MAIL_KEY", "Secret", ["Project", "p1"]), spec: { path: "MAIL_KEY" }, status: {} };
const elsewhere = { metadata: meta("s3", "elsewhere", "Secret", ["Project", "p9"]), spec: { path: "x" }, status: {} };
const made = { metadata: meta("s9", "API_TOKEN", "Secret", ["Project", "p1"]), spec: { path: "API_TOKEN" }, status: {} };

const page = "/projects/p1/applications/app1/components/c1/variables";
const typed = "hunter2-first\nhunter2-second";
const officer = { actions: ["*"], dataActions: ["serendip/secrets/value/*"] };

let calls: Array<{ url: string; method: string; body: string | undefined }>;
/** gets answers a GET first, by how often its address was asked for. */
function serve({ permissions = [officer], gets, write }: { permissions?: unknown[]; gets?: (url: string) => unknown; write?: (url: string, method: string) => Response | undefined } = {}) {
  calls = [];
  const docs: Record<string, unknown> = {
    "/v1/session": { actor: "person:pat", method: "session" },
    "/v1/applications": [app],
    "/v1/applications/app1": app,
    "/v1/components": [web, api],
    "/v1/components/c1": web,
    "/v1/projects": [project],
    "/v1/projects/p1": project,
    "/v1/projects/p1/overview": overviewOf(project, envs, [app], [web, api], [dev, prod]),
    "/v1/environments": envs,
    "/v1/environments?ownerId=p1": envs,
    "/v1/deployments": [dev, prod],
    "/v1/deployments/d1": dev,
    "/v1/deployments/d2": prod,
    "/v1/secrets": [db, mail, elsewhere],
    "/v1/readiness": {},
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      const method = init.method ?? "GET";
      calls.push({ url, method, body: init.body as string | undefined });
      if (method !== "GET") return write?.(url, method) ?? json(200, url.startsWith("/v1/secrets") ? made : web);
      if (url.startsWith("/v1/authorization/permissions?scope=")) return json(200, { scope: "/", permissions });
      return json(200, gets?.(url) ?? docs[url] ?? []);
    }),
  );
}
const writes = () => calls.filter((c) => c.method !== "GET").map((c) => `${c.method} ${c.url}`);
const sentPut = () => JSON.parse(calls.filter((c) => c.method === "PUT").at(-1)!.body!);
const open = async (path = page) => {
  window.history.replaceState(null, "", path);
  render(<App />);
  return screen.findByRole("list", { name: "Variables" });
};
const rows = () => within(screen.getByRole("list", { name: "Variables" })).getAllByRole("listitem").map((r) => r.textContent!.replace(/•+/, "").trim());
const choose = async (of: string, item: string) => {
  fireEvent.click(screen.getByRole("button", { name: `More for ${of}` }));
  fireEvent.click(await screen.findByRole("menuitem", { name: item }));
  return screen.findByRole("dialog");
};
const add = async () => {
  fireEvent.click(await screen.findByRole("button", { name: "Add variable" }));
  return screen.findByRole("dialog");
};
const type = (box: HTMLElement, label: string, value: string) => fireEvent.change(within(box).getByLabelText(label), { target: { value } });
const press = (box: HTMLElement, name: string) => fireEvent.click(within(box).getByRole("button", { name }));
const closed = () => waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

beforeEach(() => vi.stubGlobal("scrollTo", () => {}));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("a saved secret's eye", () => {
  const value = "/v1/secrets/s2/value";
  const locked = () => json(403, { type: "urn:serendip:problem:confirm-sign-in", title: "sign in again to see this", detail: "Your password wasn't confirmed. Try again." });
  /** Answers the value's GET with each of these in turn. */
  const answers = (...list: Array<() => Response>) => {
    const inner = fetch as unknown as (url: string, init: RequestInit) => Promise<Response>;
    vi.stubGlobal("fetch", (url: string, init: RequestInit) => (url === value && (init.method ?? "GET") === "GET" ? (calls.push({ url, method: "GET", body: undefined }), Promise.resolve(list.shift()!())) : inner(url, init)));
  };
  const plain = () => json(200, { data: { value: "hunter2" } });
  const eye = () => screen.findByRole("button", { name: "Show the value of MAIL_KEY" });
  const went = vi.spyOn(leave, "to").mockImplementation(() => {});
  beforeEach(() => {
    forgetShared();
    sessionStorage.clear();
    went.mockClear();
  });

  it("asks for the password, then shows the value for 30 seconds and keeps it nowhere", async () => {
    serve();
    answers(locked, plain);
    await open();
    fireEvent.click(await eye());
    await waitFor(() => expect(went).toHaveBeenCalledTimes(1));
    expect(went.mock.calls[0]![0]).toBe(`/auth/confirm?return=${encodeURIComponent(page)}`);
    // Back from the password page.
    cleanup();
    await open();
    expect(await screen.findByText("hunter2")).toBeTruthy();
    expect(JSON.stringify({ ...sessionStorage, ...localStorage })).not.toContain("hunter2");
    expect(sessionStorage).toHaveLength(0);
    expect(window.location.href).not.toContain("hunter2");
    fireEvent.click(screen.getByRole("button", { name: "Hide the value of MAIL_KEY" }));
    expect(screen.queryByText("hunter2")).toBeNull();
    // Opening the page again shows nothing by itself.
    cleanup();
    await open();
    await eye();
    expect(calls.filter((c) => c.url === value)).toHaveLength(2);
  });

  it("names the keys there are when the variable asks for another", async () => {
    serve();
    answers(() => json(200, { data: { user: "ana", password: "hunter2" } }));
    await open();
    fireEvent.click(await eye());
    expect((await screen.findByRole("alert")).textContent).toBe('No key "value" in this secret. It has "user", "password".');
    expect(document.body.textContent).not.toContain("hunter2");
  });

  it("shows the only part when it's called something else", async () => {
    serve();
    answers(() => json(200, { data: { password: "hunter2" } }));
    await open();
    fireEvent.click(await eye());
    expect(await screen.findByText("hunter2")).toBeTruthy();
  });

  it("says where the app can't be updated for want of the key, and Edit shows the key", async () => {
    const missing = { type: "SecretEnvDelivered", status: "False", reason: "SecretKeyNotFound", message: 'Secret s2 has no key "value" (for MAIL_KEY)', lastTransitionTime: at };
    const broken = { ...dev, status: { ...dev.status, conditions: [missing] } };
    serve({ gets: (url) => (url === "/v1/deployments" ? [broken, prod] : undefined) });
    await open();
    // One short status, and the reason once it's asked for.
    expect(await screen.findAllByText("Wrong key")).toHaveLength(1);
    expect(screen.queryByText(/can't be updated/)).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Fix MAIL_KEY" }));
    const box = await screen.findByRole("dialog");
    expect(within(box).getByText(/web can't be updated in development/)).toBeTruthy();
    expect((within(box).getByLabelText("Key") as HTMLInputElement).value).toBe("value");
    expect(within(box).getByLabelText("Key").closest("details")?.open).not.toBe(false);
  });

  it("forgets a trip that was given up", async () => {
    serve();
    answers(locked);
    await open();
    fireEvent.click(await eye());
    await waitFor(() => expect(went).toHaveBeenCalled());
    // Back on the page as it was, the eye works.
    await waitFor(async () => expect(((await eye()) as HTMLButtonElement).disabled).toBe(false));
    cleanup();
    const now = vi.spyOn(Date, "now").mockReturnValue(Date.now() + 6 * 60_000);
    try {
      await open();
      await eye();
      expect(calls.filter((c) => c.url === value)).toHaveLength(1);
    } finally {
      now.mockRestore();
    }
  });

  it("hides it by itself", async () => {
    serve();
    answers(plain);
    await open();
    const button = await eye();
    vi.useFakeTimers();
    try {
      fireEvent.click(button);
      await vi.waitFor(() => expect(screen.getByText("hunter2")).toBeTruthy());
      act(() => void vi.advanceTimersByTime(shownFor - 1000));
      expect(screen.queryByText("hunter2")).toBeTruthy();
      act(() => void vi.advanceTimersByTime(1000));
      expect(screen.queryByText("hunter2")).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it("says when the password wasn't confirmed, and doesn't go round in circles", async () => {
    serve();
    answers(locked, locked);
    await open();
    fireEvent.click(await eye());
    await waitFor(() => expect(went).toHaveBeenCalledTimes(1));
    cleanup();
    await open();
    expect((await screen.findByRole("alert")).textContent).toBe("Your password wasn't confirmed. Try again.");
    expect(went).toHaveBeenCalledTimes(1);
  });

  it("is only there for someone whose role lets them see it", async () => {
    serve({ permissions: [{ actions: ["*"] }] });
    await open();
    await screen.findByRole("button", { name: "Show the value of LOG_LEVEL in development" });
    expect(screen.queryByRole("button", { name: "Show the value of MAIL_KEY" })).toBeNull();
  });
});

describe("the Variables page", () => {
  it("lists plain and secret ones together, with where each is for, and reads no value", async () => {
    serve();
    await open();
    await waitFor(() =>
      expect(rows()).toEqual([
        "API_URLSet by Serendip: api's addressEverywhere",
        "DB_PASSWORDSaved secret dbKey passwordEverywhere else",
        "DB_PASSWORDSaved secret dbKey productionOnly production",
        "EMPTYEmptyEverywhere",
        "LOG_LEVELEverywhere else",
        "LOG_LEVELOnly development",
        "MAIL_KEYEverywhere",
      ]),
    );
    expect(screen.queryByRole("button", { name: "More for API_URL" })).toBeNull();
    // A plain value shows once its eye is pressed.
    fireEvent.click(screen.getAllByRole("button", { name: "Show the value of LOG_LEVEL" })[0]!);
    expect(rows()).toContain("LOG_LEVELinfoEverywhere else");
    fireEvent.click(screen.getByRole("button", { name: "Hide the value of LOG_LEVEL" }));
    expect(screen.queryByText("info")).toBeNull();
    expect(within(screen.getByRole("main")).getByRole("link", { name: "Secrets" }).getAttribute("href")).toBe("/projects/p1/secrets");
    type(document.body, "Find a variable", "log");
    expect(rows()).toHaveLength(2);
    type(document.body, "Find a variable", "zzz");
    expect(screen.getByText("No variable has that in its name.")).toBeTruthy();
    expect(calls.some((c) => c.url.includes("/value"))).toBe(false);
  });

  it("shows what an environment really gets, and says when it may run an older version", async () => {
    serve();
    await open(`${page}?env=e2`);
    expect(rows()).toEqual(["API_URLSet by Serendip: api's addressEverywhere", "DB_PASSWORDSaved secret dbKey productionOnly production", "EMPTYEmptyEverywhere", "LOG_LEVELEverywhere", "MAIL_KEYEverywhere"]);
    expect(screen.getByText(/production may run an older version/)).toBeTruthy();
  });

  it("opens from the old Secrets address", async () => {
    serve();
    await open(page.replace("variables", "secrets"));
    await waitFor(() => expect(window.location.pathname).toMatch(/\/variables$/));
  });

  it("adds a plain one on what's stored now, and leaves the rest of the app alone", async () => {
    // Someone changed the image since the page was read.
    const newer = { ...web, metadata: { ...web.metadata, resourceVersion: 9 }, spec: { ...web.spec, image: "nginx:2" } };
    serve({ gets: (url) => (url === "/v1/components/c1" && calls.filter((c) => c.url === url).length > 1 ? newer : undefined) });
    await open();
    const box = await add();
    expect(within(box).getByText("Restarts it in development. Reaches production when you promote a version there.")).toBeTruthy();
    type(box, "Name", "MODE");
    type(box, "Value", "fast");
    press(box, "Save");
    await closed();
    expect(writes()).toEqual(["PUT /v1/components/c1"]);
    expect(sentPut()).toEqual({ ...newer, spec: { ...newer.spec, env: { ...web.spec.env, MODE: "fast" } } });
  });

  it("adds a secret: made and stored first, then given to the app, and its value shows nowhere", async () => {
    serve();
    await open();
    const box = await add();
    type(box, "Name", "API_TOKEN");
    fireEvent.click(within(box).getByRole("checkbox", { name: /^Secret/ }));
    press(box, "Save");
    expect(within(box).getByText("Enter the value.")).toBeTruthy();
    expect(writes()).toEqual([]);
    type(box, "Value", typed);
    expect(within(box).getByLabelText("Value").className).toContain("input--concealed");
    for (const pre of document.querySelectorAll("pre")) expect(pre.textContent).not.toContain("hunter2");
    press(box, "Save");
    await closed();
    expect(writes()).toEqual(["POST /v1/secrets", "POST /v1/secrets/s9/value", "PUT /v1/components/c1"]);
    expect(sentPut().spec.secretEnv).toContainEqual({ env: "API_TOKEN", secret: "s9", key: "value" });
    for (const c of calls) {
      expect(c.url).not.toContain("hunter2");
      if (!c.url.endsWith("/value")) expect(c.body ?? "").not.toContain("hunter2");
      expect(c.method === "GET" && c.url.includes("/value")).toBe(false);
    }
    expect(document.body.innerHTML).not.toContain("hunter2");
  });

  it("says when the secret is saved but the app wasn't, and doesn't make a second one", async () => {
    let refuse = true;
    serve({ write: (url) => (url === "/v1/components/c1" && refuse ? json(403, { title: "forbidden", detail: "you may not read its value" }) : undefined) });
    await open();
    const box = await add();
    type(box, "Name", "API_TOKEN");
    fireEvent.click(within(box).getByRole("checkbox", { name: /^Secret/ }));
    type(box, "Value", typed);
    press(box, "Save");
    expect(await within(box).findByText("The secret is saved, but web doesn't get it yet.")).toBeTruthy();
    expect(within(box).getByText("you may not read its value")).toBeTruthy();
    refuse = false;
    press(box, "Save");
    await closed();
    expect(writes().filter((w) => w === "POST /v1/secrets")).toHaveLength(1);
  });

  it("uses a saved secret, offering only those of this Project", async () => {
    serve();
    await open();
    const box = await add();
    type(box, "Name", "DB_USER");
    await within(box).findByRole("option", { name: "Saved secret: db" });
    expect(within(box).queryByRole("option", { name: "Saved secret: elsewhere" })).toBeNull();
    type(box, "Value from", "s1");
    expect(within(box).queryByLabelText("Value")).toBeNull();
    type(box, "Key", "user");
    press(box, "Save");
    await closed();
    expect(sentPut().spec.secretEnv.at(-1)).toEqual({ env: "DB_USER", secret: "s1", key: "user" });
  });

  it("gives one environment another value, of the same kind, and keeps its other settings", async () => {
    serve();
    await open();
    const box = await choose("LOG_LEVEL", "Different value in one environment");
    // Development has its own already.
    expect(within(box).getAllByRole("option").map((x) => x.textContent)).toEqual(expect.arrayContaining(["Only production"]));
    expect(within(box).queryByRole("option", { name: "Only development" })).toBeNull();
    expect(within(box).getByText("Restarts it in production.")).toBeTruthy();
    type(box, "Value", "warn");
    press(box, "Save");
    await closed();
    expect(writes()).toEqual(["PUT /v1/deployments/d2"]);
    expect(sentPut().spec).toEqual({ ...prod.spec, overrides: { ...prod.spec.overrides, env: { LOG_LEVEL: "warn" } } });
  });

  it("edits one there is, and refuses when someone changed it meanwhile", async () => {
    let now: unknown = dev;
    serve({ gets: (url) => (url === "/v1/deployments/d1" ? now : undefined) });
    await open();
    let box = await choose("LOG_LEVEL in development", "Edit");
    expect(within(box).getByLabelText<HTMLTextAreaElement>("Value").value).toBe("debug");
    type(box, "Value", "trace");
    press(box, "Save");
    await closed();
    expect(sentPut().spec.overrides).toEqual({ config: { replicas: 2 }, env: { LOG_LEVEL: "trace" } });
    now = { ...dev, spec: { ...dev.spec, overrides: { env: { LOG_LEVEL: "error" } } } };
    box = await choose("LOG_LEVEL in development", "Edit");
    press(box, "Save");
    expect(await within(box).findByText(/Someone changed it meanwhile/)).toBeTruthy();
    expect(writes()).toHaveLength(1);
  });

  it("sends the change once more when a status write came in between", async () => {
    let first = true;
    serve({ write: (_url, method) => (method === "PUT" && first ? ((first = false), json(409, { title: "resource version conflict" })) : undefined) });
    await open();
    const box = await choose("EMPTY", "Edit");
    type(box, "Value", "x");
    press(box, "Save");
    await closed();
    expect(writes()).toEqual(["PUT /v1/components/c1", "PUT /v1/components/c1"]);
  });

  it("removes one after asking, and says what stays", async () => {
    serve();
    await open();
    const box = await choose("DB_PASSWORD", "Remove");
    expect(within(box).getByText("production keeps its own value.")).toBeTruthy();
    // Production runs an older version, which still asks for it.
    expect(within(box).getByText(/Its secret stays, as production may still use it/)).toBeTruthy();
    press(box, "Remove");
    await closed();
    expect(sentPut().spec.secretEnv).toEqual([{ env: "MAIL_KEY", secret: "s2", key: "value" }]);
  });

  it("offers to delete the secret of a removed one, only when nothing else uses it", async () => {
    let uses: unknown[] = [];
    serve({ gets: (url) => (url === "/v1/graph/Secret/s1/dependents" ? uses : undefined) });
    await open();
    press(await choose("DB_PASSWORD in production", "Remove"), "Remove");
    const box = await screen.findByRole("dialog", { name: "Delete secret db?" });
    expect(within(box).getByText("DB_PASSWORD is gone from web. Nothing else you can see uses its secret.")).toBeTruthy();
    expect(writes()).toEqual(["PUT /v1/deployments/d2"]);
    await waitFor(() => expect(within(box).getByRole<HTMLButtonElement>("button", { name: "Delete secret" }).disabled).toBe(false));
    press(box, "Delete secret");
    await closed();
    expect(writes()).toEqual(["PUT /v1/deployments/d2", "DELETE /v1/secrets/s1"]);
    uses = [{ Kind: "Component", ID: "c1" }];
    press(await choose("DB_PASSWORD in production", "Remove"), "Remove");
    await waitFor(() => expect(calls.filter((c) => c.url.endsWith("/dependents"))).toHaveLength(2));
    await closed();
    expect(writes()).toHaveLength(3);
  });

  it("is only to read for someone who can't change the app", async () => {
    serve({ permissions: [{ actions: ["*/read"] }] });
    await open();
    expect(await screen.findByText("Your roles here don't allow changing this app.")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "More for LOG_LEVEL" }));
    expect(screen.getByRole("menuitem", { name: /^Edit/ }).getAttribute("aria-disabled")).toBe("true");
    expect(screen.queryByRole("menuitem", { name: "Replace value" })).toBeNull();
  });

  it("offers only saved secrets to someone who may not set values", async () => {
    serve({ permissions: [{ actions: ["*"] }] });
    await open();
    const box = await add();
    expect(within(box).getByText(/Only a Secrets Officer can set a value/)).toBeTruthy();
    expect(within(box).getByRole<HTMLInputElement>("checkbox", { name: /^Secret/ }).disabled).toBe(true);
  });
});

describe("the app's other forms", () => {
  it("keep its variables as they're stored", async () => {
    serve();
    window.history.replaceState(null, "", page.replace("variables", "configuration"));
    const { unmount } = render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(writes()).toEqual(["PUT /v1/components/c1"]));
    expect(sentPut().spec).toMatchObject({ env: web.spec.env, secretEnv: web.spec.secretEnv, dependencies: web.spec.dependencies });
    unmount();
    serve();
    window.history.replaceState(null, "", page.replace("variables", "deployments/d2/configure"));
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(writes()).toEqual(["PUT /v1/deployments/d2"]));
    expect(sentPut().spec.overrides.secretEnv).toEqual(prod.spec.overrides.secretEnv);
  });
});

describe("the rules", () => {
  const all = variablesOf(web as never, [dev, prod] as never);
  const find = (name: string, at?: string) => all.find((v) => v.name === name && v.at === at);
  it.each<[string, string, boolean, string | undefined, Variable | undefined, RegExp | undefined]>([
    ["a new name", "NEW", false, undefined, undefined, undefined],
    ["a bad name", "1X", false, undefined, undefined, /letters, digits/],
    ["one that's there", "EMPTY", false, undefined, undefined, /in the list already/],
    ["itself", "EMPTY", false, undefined, find("EMPTY"), undefined],
    ["a dependency's, everywhere", "API_URL", false, undefined, undefined, /Serendip sets this one/],
    ["a dependency's, as a secret in one environment", "API_URL", true, "d1", undefined, /Serendip sets this one/],
    ["a dependency's, plain in one environment", "API_URL", false, "d1", undefined, undefined],
    ["a secret one, plain in one environment", "MAIL_KEY", false, "d1", undefined, /a secret everywhere/],
    ["a plain one, secret in one environment", "EMPTY", true, "d1", undefined, /a plain value everywhere/],
    ["a plain one made secret while an environment has its own", "LOG_LEVEL", true, undefined, find("LOG_LEVEL"), /a plain value in one environment/],
  ])("%s", (_what, name, secret, place, was, want) => {
    const got = nameProblem(name, secret, place, all, was);
    if (want) expect(got).toMatch(want);
    else expect(got).toBeUndefined();
  });

  it("move a variable between kinds, and leave nothing empty behind", () => {
    expect(withVariable({ image: "x", env: { A: "1" } } as object, { name: "A", held: { plain: "1" } }, { name: "A", held: { secret: "s", key: "value" } })).toEqual({ image: "x", secretEnv: [{ env: "A", secret: "s", key: "value" }] });
    expect(withVariable({ env: { A: "1" } }, { name: "A", held: { plain: "1" } }, undefined)).toEqual({});
  });

  it("say where a change goes, and who may be behind", () => {
    const place = (id: string, follows: boolean, release: string) => ({ id, env: { id, name: id }, follows, release });
    const places = [place("dev", true, "r2"), place("prod", false, "r1")];
    expect(reaches(undefined, [])).toBe("It gets this when it's first deployed.");
    expect(reaches("prod", places)).toBe("Restarts it in prod.");
    expect(mayBeBehind(places[1]!, places)).toBe(true);
    expect(mayBeBehind(places[0]!, places)).toBe(false);
    expect(mayBeBehind(place("prod", false, "r2"), places)).toBe(false);
    expect(gotBy(all, undefined).every((v) => !v.at)).toBe(true);
  });
});
