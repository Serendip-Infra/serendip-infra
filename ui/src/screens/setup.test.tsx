import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";
import type { SetupOptions } from "../api/setup";
import { failureSubject, initialDraft, normalizeCode, pageOfField, passwordError, progressKind, usernameError, wizardState } from "../lib/setup";

// Spec 033 T014: the console's setup wizard, its restore pages, Finish
// setting up, and App's setup check.

const json = (status: number, body: unknown, headers: Record<string, string> = {}) =>
  new Response(body === undefined ? null : JSON.stringify(body), { status, headers: { "Content-Type": "application/json", ...headers } });

type Call = { url: string; init: RequestInit };
let calls: Call[];
const CODE = "ABCD2345EFGH";

type Handler = (url: string, init: RequestInit) => Response | undefined;

function mockFetch(handle: Handler) {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      calls.push({ url, init });
      const r = handle(url, init);
      if (r) return r;
      if (url.startsWith("/v1/authorization/permissions?scope=")) return json(200, { scope: "/", permissions: [{ actions: ["*"] }] });
      if (url === "/v1/platformbackup/policy" || url === "/v1/platform/restore") return json(404, { title: "not found", status: 404 });
      return json(200, []);
    }),
  );
}

const auth = (c: Call) => new Headers(c.init.headers).get("Authorization");
const setupCall = (c: Call) => (auth(c) === `Setup ${CODE}` ? c : undefined);
const bodyOf = (path: string, method = "POST") => {
  const c = calls.filter((x) => x.url === path && (x.init.method ?? "GET") === method).at(-1);
  return c?.init.body ? JSON.parse(c.init.body as string) : undefined;
};
const open = (path: string) => {
  window.history.replaceState(null, "", path);
  render(<App />);
};
const click = async (name: string | RegExp) => fireEvent.click(await screen.findByRole("button", { name }));

beforeEach(() => {
  vi.stubGlobal("scrollTo", () => {});
  sessionStorage.clear();
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const options: SetupOptions = {
  machine: {
    nodes: [{ name: "t470", ready: true, controlPlane: true, cpuMillicores: 4000, memoryMiB: 16000, allocatableMiB: 15000, diskGiB: 200, os: "Ubuntu 24.04", arch: "amd64" }],
    profile: { name: "edge-1", minNodes: 1, summary: "One machine.", lacks: ["no high availability", "no replicated storage", "no VMs"], recommendedPackages: ["secretfiles"] },
    // Shown as it comes (T017): where the machines fall short of the profile.
    notes: ["Only 1 of these machines runs the Kubernetes control plane."],
  },
  capabilities: [
    {
      name: "networking",
      title: "Networking",
      chosenAt: "bootstrap",
      default: "cilium",
      found: "cilium",
      change: "chosen when the machine was installed (serendip-agent bootstrap); changing it is a reinstall",
      providers: [{ name: "cilium", availability: "built", choosable: true, recommended: true, summary: "eBPF networking" }],
    },
    {
      name: "storage",
      title: "Storage",
      chosenAt: "setup",
      default: "local-path",
      recommendation: "One machine: its own disk.",
      providers: [
        { name: "local-path", availability: "built", choosable: true, recommended: true },
        { name: "rook-ceph", availability: "planned", choosable: false, recommended: false },
      ],
    },
  ],
  packages: [
    { name: "secretfiles", capability: "secretfiles", requirements: { idleMemoryMiB: 40 }, recommended: true, fit: { name: "secretfiles", tickable: true, ticked: true } },
    {
      name: "replicatedstorage",
      capability: "replicatedstorage",
      requirements: { idleMemoryMiB: 900 },
      recommended: false,
      fit: { name: "replicatedstorage", tickable: false, ticked: false, reason: "it needs at least 3 machines" },
    },
  ],
  fit: { estimate: true, allocatableMiB: 15000, platformMiB: 5000, packagesMiB: 40, appsMiB: 9960, headroomMiB: 2048, fits: true },
};

const review = (password: "chosen" | "generated", failures: Array<{ field: string; reason: string }> = []) => ({
  ok: failures.length === 0,
  choices: { profile: "edge-1", providers: { networking: "cilium", storage: "local-path" }, packages: ["secretfiles"], adminUsername: "ops" },
  password,
  fit: options.fit,
  failures,
});

describe("setup helpers", () => {
  it("normalises a typed code as the server does", () => {
    expect(normalizeCode(" abcd-2345 efgh ")).toBe(CODE);
  });
  it("starts from the recommended providers and the ticked packages, leaving bootstrap's to the server", () => {
    expect(initialDraft(options)).toEqual({ providers: { storage: "local-path" }, packages: ["secretfiles"], admin: { username: "admin", generate: false } });
  });
  it("names the capability a failure is about", () => {
    expect(failureSubject("providers.compute", { compute: "Compute" })).toBe("Compute");
    expect(failureSubject("providers.other", {})).toBe("other");
    expect(failureSubject("admin.password", {})).toBeUndefined();
  });
  it("puts a failure on its page", () => {
    expect(pageOfField("providers.storage")).toBe("capabilities");
    expect(pageOfField("packages")).toBe("packages");
    expect(pageOfField("admin.password")).toBe("admin");
    expect(pageOfField("machine")).toBe("machine");
    expect(pageOfField("other")).toBe("review");
  });
  it("checks the administrator as the server does", () => {
    expect(usernameError("ops")).toBeUndefined();
    expect(usernameError("")).toBeUndefined();
    expect(usernameError("Ops")).toMatch(/Lowercase/);
    expect(usernameError("ab")).toMatch(/3 to 32/);
    expect(passwordError("short", "short")).toMatch(/12/);
    expect(passwordError("a-long-password", "a-long-passwore")).toMatch(/differ/);
    expect(passwordError("a-long-password", "a-long-password")).toBeUndefined();
  });
  it("maps progress and states", () => {
    expect(progressKind({ name: "x", ready: true })).toBe("ok");
    expect(progressKind({ name: "x", ready: false, reason: "SetupFailed" })).toBe("error");
    expect(progressKind({ name: "x", ready: false, reason: "SettingUp" })).toBe("progress");
    expect(wizardState("installed")).toBe(false);
    expect(wizardState("restoring")).toBe(true);
  });
});

describe("the wizard", () => {
  it("shows the wizard, not sign-in, on a new install, and asks for the code", async () => {
    mockFetch((url, init) => {
      if (url === "/v1/setup" && !auth({ url, init })) return json(200, { state: "notSetUp" });
      if (url === "/v1/session") return json(401, { title: "unauthorized", status: 401 });
      if (url === "/v1/setup/session") return setupCall({ url, init }) ? json(200, { state: "notSetUp", actor: "setup" }) : json(401, { title: "unauthorized", status: 401 });
      if (url === "/v1/setup/options") return json(200, options);
      return undefined;
    });
    open("/projects");
    expect(await screen.findByRole("heading", { name: "Set up Serendip" })).toBeTruthy();
    expect(screen.queryByRole("link", { name: "Sign in" })).toBeNull();

    fireEvent.change(screen.getByLabelText("Setup code"), { target: { value: "wrong" } });
    await click("Continue");
    expect(await screen.findByText("That code isn't this install's setup code.")).toBeTruthy();
    // A refused code never ends a session that isn't there, and isn't kept.
    expect(sessionStorage.getItem("serendip-setup-code")).toBeNull();

    fireEvent.change(screen.getByLabelText("Setup code"), { target: { value: "abcd-2345-efgh" } });
    await click("Continue");
    expect(await screen.findByRole("heading", { name: "The machine" })).toBeTruthy();
    expect(sessionStorage.getItem("serendip-setup-code")).toBe(CODE);
    const opts = calls.find((c) => c.url === "/v1/setup/options")!;
    expect(auth(opts)).toBe(`Setup ${CODE}`);
    // The code is never in a URL or the request shown.
    expect(calls.some((c) => c.url.includes(CODE))).toBe(false);
    expect(document.body.textContent).not.toContain(CODE);
  });

  it("clears a cookie left by an earlier install when the code is refused for it", async () => {
    let cookie = true;
    mockFetch((url, init) => {
      if (url === "/v1/setup" && !auth({ url, init })) return json(200, { state: "notSetUp" });
      if (url === "/auth/logout") {
        cookie = false;
        return json(200, { location: "/" });
      }
      if (url === "/v1/setup/session") return cookie ? json(401, { title: "unauthorized", status: 401 }) : json(200, { state: "notSetUp", actor: "setup" });
      if (url === "/v1/setup/options") return json(200, options);
      return undefined;
    });
    open("/");
    fireEvent.change(await screen.findByLabelText("Setup code"), { target: { value: CODE } });
    await click("Continue");
    expect(await screen.findByRole("heading", { name: "The machine" })).toBeTruthy();
    // Signed out before the code is sent, and the code sent once.
    expect(calls.map((c) => c.url).filter((u) => u === "/auth/logout" || u === "/v1/setup/session")).toEqual(["/auth/logout", "/v1/setup/session"]);
  });

  it("sends a wrong code once, so it counts once against the lockout", async () => {
    mockFetch((url, init) => {
      if (url === "/v1/setup" && !auth({ url, init })) return json(200, { state: "notSetUp" });
      if (url === "/auth/logout") return json(200, { location: "/" });
      if (url === "/v1/setup/session") return json(401, { title: "unauthorized", status: 401 });
      return undefined;
    });
    open("/");
    fireEvent.change(await screen.findByLabelText("Setup code"), { target: { value: "wrong" } });
    await click("Continue");
    expect(await screen.findByText("That code isn't this install's setup code.")).toBeTruthy();
    expect(calls.filter((c) => c.url === "/v1/setup/session")).toHaveLength(1);
  });

  it("goes from the machine to confirm with a generated password, shown once", async () => {
    sessionStorage.setItem("serendip-setup-code", CODE);
    let state = "notSetUp";
    mockFetch((url, init) => {
      if (url === "/v1/setup" && !auth({ url, init })) return json(200, { state });
      if (!url.startsWith("/v1/setup/")) return undefined;
      if (!setupCall({ url, init })) return json(401, { title: "unauthorized", status: 401 });
      if (url === "/v1/setup/session") return json(200, { state, actor: "setup" });
      if (url === "/v1/setup/options") return json(200, options);
      if (url === "/v1/setup/review") {
        const d = JSON.parse(init.body as string);
        return json(200, review(d.admin.generate ? "generated" : "chosen"));
      }
      if (url === "/v1/setup/confirm") {
        state = "installing";
        return json(200, { state, choices: review("generated").choices, password: "Gen3rated-Passw0rd-xy" });
      }
      if (url === "/v1/setup/progress")
        return json(200, {
          state,
          progress: { capabilities: [{ name: "secrets", ready: false, reason: "SetupFailed", message: "attempt 2 failed, retrying in 20s" }, { name: "storage", ready: true, reason: "Ready" }], packages: [] },
        });
      return undefined;
    });
    open("/");
    // The machine: what was found, the profile and what it lacks.
    expect(await screen.findByRole("heading", { name: "The machine" })).toBeTruthy();
    expect(screen.getByText("t470 (control plane)")).toBeTruthy();
    expect(screen.getByText("no replicated storage")).toBeTruthy();
    expect(screen.getByText("Only 1 of these machines runs the Kubernetes control plane.")).toBeTruthy();
    await click("Next");
    // Start fresh is the default.
    expect(await screen.findByRole("heading", { name: "Start fresh or restore" })).toBeTruthy();
    await click("Next");
    // Capabilities: found at bootstrap, recommended, and not built.
    expect(await screen.findByRole("heading", { name: "Platform services" })).toBeTruthy();
    expect(screen.getByText(/^Chosen when the machine was installed/)).toBeTruthy();
    expect(screen.getByText("One machine: its own disk.")).toBeTruthy();
    // One possible provider is a line, not a choice; what can't run here is still listed.
    expect(screen.getByText("local-path")).toBeTruthy();
    expect(screen.queryByRole("radio")).toBeNull();
    expect(screen.getByText("rook-ceph")).toBeTruthy();
    expect(screen.getByText("Not available in this version.")).toBeTruthy();
    await click("Next");
    // Packages: ticked when they fit; one that can't, can't be ticked, and says why.
    expect(await screen.findByRole("heading", { name: "Optional packages" })).toBeTruthy();
    expect((screen.getByRole("checkbox", { name: /Secrets as files/ }) as HTMLInputElement).checked).toBe(true);
    expect(screen.queryByRole("checkbox", { name: /Replicated storage/ })).toBeNull();
    expect(screen.getByText("Replicated storage")).toBeTruthy();
    expect(screen.getByText("Can't be chosen: it needs at least 3 machines.")).toBeTruthy();
    await click("Next");
    // Domain and certificates: a server without the choice keeps localhost.
    expect(await screen.findByRole("heading", { name: "Domain and certificates" })).toBeTruthy();
    expect(screen.getByText(/HTTPS can't be chosen here/)).toBeTruthy();
    await click("Next");
    // The administrator: a chosen name and a generated password.
    expect(await screen.findByRole("heading", { name: "The first administrator" })).toBeTruthy();
    fireEvent.change(screen.getByLabelText("Username"), { target: { value: "ops" } });
    fireEvent.click(screen.getByRole("radio", { name: /Let Serendip generate one/ }));
    await click("Next");
    // Review, then confirm.
    expect(await screen.findByRole("heading", { name: "Review" })).toBeTruthy();
    expect(await screen.findByText("Generated, shown once when setup starts")).toBeTruthy();
    // A step already done leads back to it, with what was chosen kept.
    await click("Back to Packages");
    expect((await screen.findByRole("checkbox", { name: /Secrets as files/ }) as HTMLInputElement).checked).toBe(true);
    for (const n of ["Domain and certificates", "The first administrator", "Review"]) {
      await click("Next");
      await screen.findByRole("heading", { name: n });
    }
    await screen.findByText("Generated, shown once when setup starts");
    await click("Set up Serendip");
    expect(bodyOf("/v1/setup/confirm")).toEqual({ providers: { storage: "local-path" }, packages: ["secretfiles"], admin: { username: "ops", generate: true } });
    expect(await screen.findByText("Gen3rated-Passw0rd-xy")).toBeTruthy();
    await click("I've saved it");
    // Progress, with the backend's reason for the code's holder (criterion 11).
    expect(await screen.findByRole("heading", { name: "Installing Serendip" })).toBeTruthy();
    expect(await screen.findByText("Attempt 2 failed, retrying in 20s.")).toBeTruthy();
    expect(screen.getByText("Failed, retrying")).toBeTruthy();
    expect(screen.getByRole("status").textContent).toContain("1 of 2 services are ready");
    expect(screen.queryByText("Gen3rated-Passw0rd-xy")).toBeNull();
  });

  it("asks only where there's a choice, and sends the one picked", async () => {
    sessionStorage.setItem("serendip-setup-code", CODE);
    const two = { ...options, capabilities: options.capabilities.map((c) => (c.name === "storage" ? { ...c, providers: [...c.providers, { name: "nfs", availability: "built" as const, choosable: true, recommended: false }] } : c)) };
    mockFetch((url, init) => {
      if (url === "/v1/setup" && !auth({ url, init })) return json(200, { state: "notSetUp" });
      if (url === "/v1/setup/session") return json(200, { state: "notSetUp", actor: "setup" });
      if (url === "/v1/setup/options") return json(200, two);
      if (url === "/v1/setup/review") return json(200, review("chosen"));
      return undefined;
    });
    open("/");
    for (const h of ["The machine", "Start fresh or restore"]) {
      await screen.findByRole("heading", { name: h });
      await click("Next");
    }
    const title = await screen.findByRole("heading", { name: "Platform services" });
    expect(document.activeElement).toBe(title); // a new step is read out from its title
    expect((screen.getByRole("radio", { name: "local-path (recommended)" }) as HTMLInputElement).checked).toBe(true);
    fireEvent.click(screen.getByRole("radio", { name: "nfs" }));
    await click("Next");
    await screen.findByRole("heading", { name: "Optional packages" });
    await waitFor(() => expect(bodyOf("/v1/setup/review").providers).toEqual({ storage: "nfs" }));
  });

  it("never shows a chosen password, and sends a review failure back to its page", async () => {
    sessionStorage.setItem("serendip-setup-code", CODE);
    mockFetch((url, init) => {
      if (url === "/v1/setup" && !auth({ url, init })) return json(200, { state: "notSetUp" });
      if (url === "/v1/setup/session") return json(200, { state: "notSetUp", actor: "setup" });
      if (url === "/v1/setup/options") return json(200, options);
      if (url === "/v1/setup/review") {
        const d = JSON.parse(init.body as string);
        return json(200, review("chosen", d.admin.username === "ops" ? [] : [{ field: "admin.username", reason: "that name is reserved" }]));
      }
      return undefined;
    });
    open("/");
    for (const h of ["The machine", "Start fresh or restore", "Platform services", "Optional packages", "Domain and certificates"]) {
      await screen.findByRole("heading", { name: h });
      await click("Next");
    }
    await screen.findByRole("heading", { name: "The first administrator" });
    fireEvent.change(screen.getByLabelText("Username"), { target: { value: "root" } });
    fireEvent.change(screen.getByLabelText("Password"), { target: { value: "correct-horse-battery" } });
    await click("Next");
    // The two passwords differ: it stays.
    expect(await screen.findByText("The two passwords differ.")).toBeTruthy();
    fireEvent.change(screen.getByLabelText("The password again"), { target: { value: "correct-horse-battery" } });
    await click("Next");
    await screen.findByRole("heading", { name: "Review" });
    expect(await screen.findByText(/that name is reserved/)).toBeTruthy();
    expect((screen.getByRole("button", { name: "Set up Serendip" }) as HTMLButtonElement).disabled).toBe(true);
    // The request shown hides the password; the one sent has it.
    expect(document.body.textContent).not.toContain("correct-horse-battery");
    expect(document.body.textContent).toContain('"password": "(hidden)"');
    expect(bodyOf("/v1/setup/review").admin.password).toBe("correct-horse-battery");
    await click("Change the first administrator");
    expect(await screen.findByRole("heading", { name: "The first administrator" })).toBeTruthy();
  });

  it("goes to sign-in once installed, and forgets the code", async () => {
    sessionStorage.setItem("serendip-setup-code", CODE);
    let polls = 0;
    mockFetch((url, init) => {
      if (url === "/v1/setup" && !auth({ url, init })) return json(200, { state: polls > 0 ? "installed" : "installing" });
      if (url === "/v1/setup/session") return json(200, { state: "installing", actor: "setup" });
      if (url === "/v1/setup/progress") {
        polls++;
        // The code stops working at installed.
        return json(401, { title: "unauthorized", status: 401 });
      }
      return undefined;
    });
    open("/");
    const link = (await screen.findByRole("link", { name: "Sign in" })) as HTMLAnchorElement;
    expect(link.getAttribute("href")).toBe("/auth/login?return=%2Fsetup%2Ffinish");
    expect(sessionStorage.getItem("serendip-setup-code")).toBeNull();
  });

  it("shows the progress without the code, without the backends' words", async () => {
    mockFetch((url, init) => {
      if (url === "/v1/setup" && !auth({ url, init }))
        return json(200, { state: "installing", progress: { capabilities: [{ name: "identity", ready: false, reason: "SettingUp" }], packages: [{ name: "secretfiles", ready: true, reason: "Ready" }] } });
      return undefined;
    });
    open("/");
    expect(await screen.findByRole("heading", { name: "Installing Serendip" })).toBeTruthy();
    expect(await screen.findByText("Secrets as files (package)")).toBeTruthy();
    expect(screen.getByText("Installing")).toBeTruthy();
    expect(calls.some((c) => c.url === "/v1/setup/progress")).toBe(false);
  });
});

describe("the restore", () => {
  const look = {
    install: "inst-old",
    vault: "s3 https://s3.example.com/serendip",
    backups: [
      { id: "pb-2", madeAt: "2026-12-20T03:00:00Z" },
      { id: "pb-1", madeAt: "2026-12-19T03:00:00Z" },
    ],
    chosen: { id: "pb-2", madeAt: "2026-12-20T03:00:00Z", parts: ["secrets", "identity", "host"], versions: { format: 1, storeSchema: 18, secrets: "2.3", identity: "0.9" }, counts: { projects: 3 } },
    canRestore: true,
  };

  it("goes on from a restore cut short: kit, backup, the word, the steps", async () => {
    sessionStorage.setItem("serendip-setup-code", CODE);
    let started = false;
    mockFetch((url, init) => {
      if (url === "/v1/setup" && !auth({ url, init })) return json(200, { state: "restoring" });
      if (url === "/v1/setup/session") return json(200, { state: "restoring", actor: "setup" });
      if (url === "/v1/setup/restore" && (init.method ?? "GET") === "GET")
        return json(
          200,
          started
            ? { status: "running", backup: "pb-1", steps: [{ number: "4", name: "fetch", title: "Fetch the parts", status: "done", lines: ["fetched host"] }, { number: "5", name: "keys", title: "Open the keys", status: "running" }] }
            : { status: "cutShort", backup: "pb-2", error: "serendipd stopped" },
        );
      if (url === "/v1/setup/restore/look") {
        const b = JSON.parse(init.body as string);
        return json(200, b.backup === "pb-1" ? { ...look, chosen: { id: "pb-1", madeAt: "2026-12-19T03:00:00Z" }, canRestore: false, refusals: ["its store schema is newer than this serendipd's"] } : look);
      }
      if (url === "/v1/setup/restore" && init.method === "POST") {
        started = true;
        return json(200, { status: "running", backup: "pb-2", steps: [] });
      }
      return undefined;
    });
    open("/");
    expect(await screen.findByText(/A restore was cut short \(backup pb-2\): serendipd stopped/)).toBeTruthy();
    fireEvent.change(screen.getByLabelText("Recovery kit"), { target: { value: "SERENDIP-KIT-1 secret-material-xyz" } });
    await click("Find the backups");
    expect(await screen.findByRole("heading", { name: "Choose the backup" })).toBeTruthy();
    expect(bodyOf("/v1/setup/restore/look")).toEqual({ kit: "SERENDIP-KIT-1 secret-material-xyz" });
    expect(screen.getByText("Store schema")).toBeTruthy();
    // An older one that can't be restored here says why, and can't go on.
    fireEvent.click(screen.getByRole("radio", { description: /pb-1/ }));
    expect(await screen.findByText("its store schema is newer than this serendipd's")).toBeTruthy();
    expect((screen.getByRole("button", { name: "Next" }) as HTMLButtonElement).disabled).toBe(true);
    fireEvent.click(screen.getByRole("radio", { description: /pb-2/ }));
    await waitFor(() => expect((screen.getByRole("button", { name: "Next" }) as HTMLButtonElement).disabled).toBe(false));
    await click("Next");
    expect(await screen.findByRole("heading", { name: "Confirm the restore" })).toBeTruthy();
    const restore = screen.getByRole("button", { name: "Restore" }) as HTMLButtonElement;
    expect(restore.disabled).toBe(true);
    fireEvent.change(screen.getByLabelText("Type restore to confirm"), { target: { value: "restore" } });
    expect(restore.disabled).toBe(false);
    fireEvent.click(restore);
    expect(await screen.findByRole("heading", { name: "Restoring" })).toBeTruthy();
    expect(bodyOf("/v1/setup/restore")).toEqual({ kit: "SERENDIP-KIT-1 secret-material-xyz", backup: "pb-2", confirm: "restore" });
    const steps = await screen.findByRole("list", { name: "Restore steps" });
    expect(await within(steps).findByText("fetched host")).toBeTruthy();
    // The kit is never shown back.
    expect(document.body.textContent).not.toContain("secret-material-xyz");
  });
});

describe("finish setting up", () => {
  const signedIn = (url: string): Response | undefined => {
    if (url === "/v1/session") return json(200, { actor: "person:ops" });
    if (url === "/v1/setup") return json(200, { state: "installed" });
    if (url === "/v1/insights/settings") return json(200, { metadata: { id: "s", name: "insights", kind: "InsightsSettings", resourceVersion: 1 }, spec: { cpuWeightPercent: 50 }, status: {} });
    if (url === "/v1/availability") return json(200, {});
    return undefined;
  };

  it("says setup isn't finished on every page while installed", async () => {
    mockFetch(signedIn);
    open("/projects");
    expect(await screen.findByRole("link", { name: "Finish setting up" })).toBeTruthy();
  });

  it("finishes with the backup skipped by the second click", async () => {
    mockFetch((url, init) => {
      if (url === "/v1/setup/finish" && init.method === "POST") return json(200, { state: "done" });
      return signedIn(url);
    });
    const assign = vi.fn();
    window.history.replaceState(null, "", "/setup/finish");
    vi.stubGlobal("location", { ...window.location, pathname: "/setup/finish", search: "", assign });
    render(<App />);
    expect(await screen.findByRole("heading", { name: "Finish setting up" }, { timeout: 5000 })).toBeTruthy();
    // The backup is recommended: its form starts open.
    expect(await screen.findByRole("group", { name: "Set up backups" })).toBeTruthy();
    const finish = (await screen.findByRole("button", { name: "Finish setup" })) as HTMLButtonElement;
    expect(finish.disabled).toBe(true);
    await click("Skip the backup");
    expect(await screen.findByText(/nothing backs Serendip up/)).toBeTruthy();
    expect(finish.disabled).toBe(true);
    await click("Skip it anyway");
    await waitFor(() => expect(finish.disabled).toBe(false));
    fireEvent.click(finish);
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/"));
    expect(calls.some((c) => c.url === "/v1/setup/finish" && c.init.method === "POST")).toBe(true);
  });

  it("saves the currency through the cost settings", async () => {
    mockFetch((url, init) => {
      if (url === "/v1/insights/settings" && init.method === "PUT") return json(200, JSON.parse(init.body as string));
      return signedIn(url);
    });
    open("/setup/finish");
    fireEvent.change(await screen.findByRole("textbox", { name: "Currency" }, { timeout: 5000 }), { target: { value: "lkr" } });
    await click("Save currency");
    expect(await screen.findByText("Currency saved.")).toBeTruthy();
    expect(bodyOf("/v1/insights/settings", "PUT").spec).toEqual({ cpuWeightPercent: 50, currency: "LKR" });
  });
});
