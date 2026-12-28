import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";
import { strayEnds, valueBody, valueErrors, valueRow } from "../lib/secretValue";

// Spec 035 T034, journey J5: secrets made and their values set in the
// console, which never reads one (criterion 20).

const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
const at = "2026-12-28T10:00:00Z";
const meta = (id: string, name: string, kind: string, ownerRefs?: Array<{ kind: string; id: string }>) => ({ id, name, kind, createdAt: at, updatedAt: at, resourceVersion: 1, ...(ownerRefs ? { ownerRefs } : {}) });
const inShop = [{ kind: "Project", id: "p1" }];
const project = { metadata: meta("p1", "shop", "Project"), spec: {}, status: {} };
const app = { metadata: meta("app1", "storefront", "Application", inShop), spec: {}, status: {} };
const web = {
  metadata: meta("c1", "web", "Component", [{ kind: "Application", id: "app1" }]),
  spec: { image: "nginx:1.27", secretEnv: [{ env: "DB_USER", secret: "s1", key: "user" }, { env: "DB_PASSWORD", secret: "s1", key: "password" }], secretFiles: { files: [{ name: "ca.pem", secret: "s1", key: "password" }] } },
  status: {},
};
const db = { metadata: meta("s1", "db", "Secret", inShop), spec: { path: "db" }, status: { conditions: [{ type: "Reachable", status: "True", reason: "ValueExists", lastTransitionTime: at }] } };
const made = { metadata: meta("s9", "api", "Secret", inShop), spec: { path: "api" }, status: {} };

const typed = "hunter2-first\nhunter2-second";
const officer = { actions: ["*"], dataActions: ["serendip/secrets/value/*"] };

let calls: Array<{ url: string; method: string; body: string | undefined }>;
function serve({ permissions = [officer], secrets = [db], write }: { permissions?: unknown[]; secrets?: unknown[]; write?: (url: string) => Response | Promise<Response> | undefined } = {}) {
  calls = [];
  const routes: Record<string, unknown> = {
    "/v1/session": { actor: "person:pat", method: "session" },
    "/v1/applications": [app],
    "/v1/applications/app1": app,
    "/v1/components": [web],
    "/v1/components/c1": web,
    "/v1/projects": [project],
    "/v1/projects/p1": project,
    "/v1/secrets": secrets,
    "/v1/secrets/s1": db,
    "/v1/secrets/s9": made,
    "/v1/readiness": {},
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      const method = init.method ?? "GET";
      calls.push({ url, method, body: init.body as string | undefined });
      if (method !== "GET") return (await write?.(url)) ?? (url === "/v1/secrets" ? json(201, made) : url.endsWith("/value") ? json(200, url.includes("s9") ? made : db) : json(200, web));
      if (url.startsWith("/v1/authorization/permissions?scope=")) return json(200, { scope: "/", permissions });
      return json(200, url in routes ? routes[url] : []);
    }),
  );
}
const writes = () => calls.filter((c) => c.method !== "GET").map((c) => `${c.method} ${c.url}`);
const valueSent = () => JSON.parse(calls.filter((c) => c.method === "POST" && c.url.endsWith("/value")).at(-1)!.body!);
const open = (path: string) => {
  window.history.replaceState(null, "", path);
  render(<App />);
};
const dialog = () => screen.findByRole("dialog");
const type = (box: HTMLElement, label: string, value: string) => fireEvent.change(within(box).getByLabelText(label), { target: { value } });
const press = (box: HTMLElement, name: string) => fireEvent.click(within(box).getByRole("button", { name }));

/** Presses New secret once the caller's permissions are known. */
async function pressNew(at: { getByRole: typeof screen.getByRole } = screen) {
  await waitFor(() => expect(at.getByRole<HTMLButtonElement>("button", { name: "New secret" }).disabled).toBe(false));
  fireEvent.click(at.getByRole("button", { name: "New secret" }));
}

/** Criterion 20: the value went out in one kind of request and is nowhere else. */
function valueStaysPut() {
  expect(calls.filter((c) => c.method === "GET" && c.url.includes("/value"))).toEqual([]);
  for (const c of calls) {
    expect(c.url).not.toContain("hunter2");
    if (!(c.method === "POST" && c.url.endsWith("/value"))) expect(c.body ?? "").not.toContain("hunter2");
  }
  expect(window.location.href).not.toContain("hunter2");
  expect(JSON.stringify(window.history.state) ?? "").not.toContain("hunter2");
  for (const store of [localStorage, sessionStorage]) expect(JSON.stringify({ ...store })).not.toContain("hunter2");
  for (const pre of document.querySelectorAll("pre")) expect(pre.textContent).not.toContain("hunter2");
}

beforeEach(() => vi.stubGlobal("scrollTo", () => {}));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("a new secret", () => {
  it("is made in the Project with a value of several lines, which shows nowhere", async () => {
    serve();
    open("/projects/p1/secrets");
    await pressNew();
    const box = await dialog();
    type(box, "Name", "api");
    type(box, "Value", typed);
    // A textarea that asks the browser not to keep or check it, shown as dots.
    const field = within(box).getByLabelText("Value");
    expect(field.tagName).toBe("TEXTAREA");
    expect(field.getAttribute("autocomplete")).toBe("off");
    expect(field.getAttribute("spellcheck")).toBe("false");
    expect(field.hasAttribute("name")).toBe(false);
    expect(field.className).toContain("input--concealed");
    expect(box.querySelector("pre")!.textContent).toContain('"value": "(hidden)"');
    valueStaysPut();
    press(box, "Create secret");
    await waitFor(() => expect(window.location.pathname).toBe("/projects/p1/secrets/s9"));
    // The old page is hidden, not gone, for as long as the next one loads.
    await waitFor(() => expect(document.body.innerHTML).not.toContain("hunter2"));
    expect(writes()).toEqual(["POST /v1/secrets", "POST /v1/secrets/s9/value"]);
    expect(JSON.parse(calls.find((c) => c.url === "/v1/secrets" && c.method === "POST")!.body!)).toEqual({ metadata: { name: "api", ownerRefs: inShop }, spec: { path: "api" } });
    expect(valueSent()).toEqual({ data: { value: typed } });
    valueStaysPut();
  });

  it("sends nothing without a value, and says at the name when the server has it already", async () => {
    serve({ write: () => json(409, { title: "already exists", detail: "taken" }) });
    open("/projects/p1/secrets");
    await pressNew();
    const box = await dialog();
    type(box, "Name", "db");
    press(box, "Create secret");
    expect(await within(box).findByText("Enter the value.")).toBeTruthy();
    expect(writes()).toEqual([]);
    type(box, "Value", typed);
    press(box, "Create secret");
    expect(await within(box).findByText("There's already a secret of this name here.")).toBeTruthy();
    expect(writes()).toEqual(["POST /v1/secrets"]);
    type(box, "Name", "db2");
    expect(within(box).queryByText("There's already a secret of this name here.")).toBeNull();
  });

  it("says when only its value failed, and then sends only the value again", async () => {
    let fail = true;
    serve({ write: (url) => (url.endsWith("/value") && fail ? json(503, { title: "service unavailable", detail: "the secrets store is sealed" }) : undefined) });
    open("/projects/p1/secrets");
    await pressNew();
    const box = await dialog();
    type(box, "Name", "api");
    type(box, "Value", typed);
    press(box, "Create secret");
    expect(await within(box).findByText("api was created, but its value wasn't stored.")).toBeTruthy();
    expect(within(box).getByText("the secrets store is sealed")).toBeTruthy();
    valueStaysPut();
    fail = false;
    press(box, "Store the value");
    await waitFor(() => expect(window.location.pathname).toBe("/projects/p1/secrets/s9"));
    expect(writes()).toEqual(["POST /v1/secrets", "POST /v1/secrets/s9/value", "POST /v1/secrets/s9/value"]);
  });

  it("can be made without a value by an Owner, who is told which role sets one", async () => {
    serve({ permissions: [{ actions: ["*"] }] });
    open("/projects/p1/secrets");
    await pressNew();
    const box = await dialog();
    expect(within(box).queryByLabelText("Value")).toBeNull();
    expect(within(box).getByText(/Only a Secrets Officer can set a value/)).toBeTruthy();
    type(box, "Name", "api");
    press(box, "Create without a value");
    await waitFor(() => expect(writes()).toEqual(["POST /v1/secrets"]));
  });

  it("isn't offered to a reader, with the reason", async () => {
    serve({ permissions: [{ actions: ["*/read"] }] });
    open("/projects/p1/secrets");
    expect(await screen.findByText("Your roles here don't allow creating a secret.")).toBeTruthy();
    expect(screen.getByRole<HTMLButtonElement>("button", { name: "New secret" }).disabled).toBe(true);
  });
});

describe("a secret file from an app's form", () => {
  const openForm = async () => {
    open("/applications/app1/components/c1/edit");
    fireEvent.click(await screen.findByRole("button", { name: "Add secret file" }));
    return dialog();
  };
  const newValue = (box: HTMLElement) => within(box).findByLabelText("Value");

  it("takes a name and a value, makes the secret behind it, and doesn't send the app's form", async () => {
    serve();
    const box = await openForm();
    expect(box.closest("form")).toBeNull();
    const field = await newValue(box);
    type(box, "File name", "API_TOKEN");
    type(box, "Value", typed);
    // Dots until its eye is pressed.
    expect(field.className).toContain("input--concealed");
    press(box, "Show value");
    expect(field.className).not.toContain("input--concealed");
    press(box, "Hide value");
    expect(field.className).toContain("input--concealed");
    press(box, "Add");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(writes()).toEqual(["POST /v1/secrets", "POST /v1/secrets/s9/value"]);
    expect(JSON.parse(calls.find((c) => c.method === "POST")!.body!)).toEqual({ metadata: { name: "API_TOKEN", ownerRefs: inShop }, spec: { path: "API_TOKEN" } });
    expect(valueSent()).toEqual({ data: { value: typed } });
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(writes()).toContain("PUT /v1/components/c1"));
    expect(JSON.parse(calls.find((c) => c.method === "PUT")!.body!).spec.secretFiles.files).toContainEqual({ name: "API_TOKEN", secret: "s9", key: "value" });
    valueStaysPut();
  });

  it("takes the next free name when one it can't see has the file's, and never asks for a second", async () => {
    let first = true;
    serve({ write: (url) => (url === "/v1/secrets" && first ? ((first = false), json(409, { title: "already exists", detail: "taken" })) : undefined) });
    const box = await openForm();
    await newValue(box);
    type(box, "File name", "API_TOKEN");
    type(box, "Value", typed);
    press(box, "Add");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(JSON.parse(calls.filter((c) => c.url === "/v1/secrets" && c.method === "POST")[1]!.body!).metadata.name).toBe("API_TOKEN-2");
    expect(await screen.findByRole("button", { name: "Edit secret file API_TOKEN" })).toBeTruthy();
  });

  it("says when one of that name is saved, and uses it or keeps a separate one", async () => {
    serve();
    let box = await openForm();
    await newValue(box);
    expect(await within(box).findByText("One already saved (1)")).toBeTruthy();
    type(box, "File name", "db");
    expect(within(box).getByText(/db is already saved/)).toBeTruthy();
    press(box, "Use the saved one");
    expect(within(box).getByLabelText<HTMLSelectElement>("Secret").value).toBe("s1");
    press(box, "Add");
    expect(await screen.findByRole("button", { name: "Edit secret file db" })).toBeTruthy();
    expect(writes()).toEqual([]);
    press(document.body, "Remove secret file db from this form");
    press(document.body, "Add secret file");
    box = await dialog();
    type(box, "File name", "db");
    type(box, "Value", typed);
    press(box, "Add");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(JSON.parse(calls.find((c) => c.method === "POST")!.body!).metadata.name).toBe("db-2");
  });

  it("isn't added when its value wasn't stored", async () => {
    serve({ write: (url) => (url.endsWith("/value") ? json(403, { title: "forbidden", detail: "no" }) : undefined) });
    const box = await openForm();
    await newValue(box);
    type(box, "File name", "API_TOKEN");
    press(box, "Add");
    expect(within(box).getByText("Enter the value.")).toBeTruthy();
    expect(writes()).toEqual([]);
    type(box, "Value", typed);
    press(box, "Add");
    await within(box).findByText("api was created, but its value wasn't stored.");
    press(box, "Cancel");
    expect(screen.queryByRole("button", { name: "Edit secret file API_TOKEN" })).toBeNull();
  });

  it("has its value replaced without leaving the form, with every key the secret's apps ask for", async () => {
    serve();
    open("/applications/app1/components/c1/edit");
    fireEvent.click(await screen.findByRole("button", { name: "Replace the value of secret file ca.pem" }));
    await screen.findByLabelText("Key 2"); // it reads what uses the secret first
    const box = await screen.findByRole("dialog", { name: "Replace the value of db" });
    expect([1, 2].map((n) => within(box).getByLabelText<HTMLInputElement>(`Key ${n}`).value)).toEqual(["user", "password"]);
    type(box, "Value 1", typed);
    type(box, "Value 2", typed);
    press(box, "Replace value");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(writes()).toEqual(["POST /v1/secrets/s1/value"]);
    valueStaysPut();
  });

  it.each([
    ["may change the app but not secrets", [{ actions: ["serendip/components/*", "*/read"] }], "Your roles here don't allow creating a secret."],
    ["may not set values", [{ actions: ["*"] }], /Only a Secrets Officer can set a value/],
  ])("takes only a secret there is from someone who %s", async (_who, permissions, reason) => {
    serve({ permissions });
    const box = await openForm();
    expect(await within(box).findByText(reason)).toBeTruthy();
    expect(within(box).queryByLabelText("Value")).toBeNull();
    expect(within(box).getByLabelText("Secret")).toBeTruthy();
    expect(screen.queryByRole("button", { name: /^Replace the value/ })).toBeNull();
  });
});

describe("replacing a value", () => {
  it("starts with the keys apps ask for, warns about one left out, and never reads the old value", async () => {
    serve();
    open("/projects/p1/secrets/s1");
    const button = await screen.findByRole<HTMLButtonElement>("button", { name: "Replace value" });
    await waitFor(() => expect(button.disabled).toBe(false));
    fireEvent.click(button);
    const box = await dialog();
    expect(within(box).getByLabelText<HTMLInputElement>("Key 1").value).toBe("user");
    expect(within(box).getByLabelText<HTMLInputElement>("Key 2").value).toBe("password");
    press(box, "Remove key user from this form");
    expect(within(box).getByText("web asks for user, which isn't here.")).toBeTruthy();
    type(box, "Value", typed);
    press(box, "Replace value");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(valueSent()).toEqual({ data: { password: typed } });
    expect(document.body.innerHTML).not.toContain("hunter2");
    valueStaysPut();
  });

  it("isn't offered without the role on values", async () => {
    serve({ permissions: [{ actions: ["*"] }] });
    open("/projects/p1/secrets/s1");
    expect(await screen.findByText(/Only a Secrets Officer can set a value/)).toBeTruthy();
    expect(screen.getByRole<HTMLButtonElement>("button", { name: "Replace value" }).disabled).toBe(true);
  });
});

describe("a value's rules", () => {
  it("finds a missing key, a repeated one and an empty value", () => {
    const [a, b, c] = [{ ...valueRow("k"), value: "1" }, { ...valueRow("k"), value: "2" }, valueRow("")];
    expect(valueErrors([a!, b!, c!])).toEqual({ [b!.rowKey]: { key: "This key is already above." }, [c!.rowKey]: { key: "Enter a key, such as password.", value: "Enter the value." } });
  });
  it("sends any key as a key, and the value exactly as typed", () => {
    expect(JSON.stringify(valueBody([{ ...valueRow("__proto__"), value: " a\n" }]))).toBe('{"data":{"__proto__":" a\\n"}}');
  });
  it.each([
    ["abc", false],
    ["abc\n", true],
    [" abc", true],
    ["-----BEGIN KEY-----\nabc\n-----END KEY-----\n", false],
  ])("says when %j has stray ends", (v, said) => expect(strayEnds(v) !== undefined).toBe(said));
});
