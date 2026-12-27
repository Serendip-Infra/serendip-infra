import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";
import { CheckReport, RecordsTable } from "./HTTPSForm";
import type { HTTPSView, SetupHTTPSOptions } from "../api/https";
import type { SetupOptions } from "../api/setup";
import type { ConditionStatus } from "../api/types";

// Spec 034 T016: Settings › Domain and certificates, the certificate
// banner, and the wizard's "Domain and certificates" page.

const json = (status: number, body: unknown) => new Response(body === undefined ? null : JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

type Call = { url: string; init: RequestInit };
let calls: Call[];
type Handler = (url: string, init: RequestInit) => Response | Promise<Response> | undefined;

function mockFetch(handle: Handler, perms: Array<{ actions: string[] }> = [{ actions: ["*"] }]) {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      calls.push({ url, init });
      const r = await handle(url, init);
      if (r) return r;
      if (url.startsWith("/v1/authorization/permissions?scope=")) return json(200, { scope: "/", permissions: perms });
      if (url === "/v1/setup") return json(200, { state: "done" });
      if (url === "/v1/session") return json(200, { actor: "person:admin", method: "session" });
      if (url === "/v1/platform/restore" || url === "/v1/platformbackup/policy") return json(404, { title: "not found", status: 404 });
      if (url === "/v1/alerts/summary") return json(200, { firing: {} });
      return json(200, []);
    }),
  );
}
/** Hides or shows the tab, as a person switching tabs does: a poll runs again on showing. */
function setHidden(hidden: boolean) {
  Object.defineProperty(document, "hidden", { configurable: true, get: () => hidden });
  document.dispatchEvent(new Event("visibilitychange"));
}
const last = (path: string, method: string) => calls.filter((c) => c.url === path && (c.init.method ?? "GET") === method).at(-1);
const bodyOf = (path: string, method: string) => {
  const c = last(path, method);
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

const at = "2026-12-25T06:30:08Z";
const later = "2027-03-25T06:30:05Z";
const cond = (type: string, status: ConditionStatus, reason: string, message = "") => ({ type, status, reason, message, lastTransitionTime: at });
const certConds = (expiring = false) => [
  cond("Ready", "True", "Served", "served"),
  cond("Renewing", "False", "NotIssuing", "not issuing"),
  cond("RenewalFailed", "False", "NotFailing", "no failure"),
  cond("Expired", "False", "InDate", "in date"),
  cond("Expiring", expiring ? "True" : "False", expiring ? "Expiring" : "InDate", expiring ? "12 days left and not renewing" : "not near its end"),
];
const SHA = "dc32672baecf878582bef214990c90db4a9506b048d658426231a826b7213af8";
const CA_PEM = "-----BEGIN CERTIFICATE-----\nAAECAw==\n-----END CERTIFICATE-----\n";

const formOptions = {
  combinations: { localhost: [""], addressName: ["internalCA"], ownDomain: ["internalCA", "acme", "imported"] },
  dnsProviders: [
    { name: "cloudflare", title: "Cloudflare", tested: true, fields: [{ name: "apiToken", secret: true, required: true, description: "An API token with Zone - DNS - Edit." }] },
    { name: "route53", title: "Amazon Route 53", tested: false, fields: [{ name: "region" }] },
  ],
  acmeDirectories: [
    { name: "Let's Encrypt", url: "https://acme-v02.api.letsencrypt.org/directory" },
    { name: "Let's Encrypt (staging)", url: "https://acme-staging-v02.api.letsencrypt.org/directory", staging: true },
  ],
  addresses: ["192.168.1.22"],
  addressesFrom: "primaryNode",
  addressNames: ["192-168-1-22.sslip.io"],
} satisfies SetupHTTPSOptions extends infer T ? Omit<T, "recommended" | "recommendedWithDomain"> : never;

const view = (over: Partial<HTTPSView> = {}): HTTPSView => ({
  spec: { domainSource: "ownDomain", domain: "t034.test", certificateSource: "internalCA" },
  generation: 5,
  updatedBy: "person:admin",
  updatedAt: at,
  status: {
    observedGeneration: 5,
    conditions: [
      cond("Ready", "True", "Ready", "https://t034.test/ is served"),
      cond("CertificatesReady", "True", "Applied", "the certificates for t034.test and *.t034.test are issued"),
      cond("ConsoleListening", "True", "Applied", "the console listens over TLS for t034.test"),
      cond("GatewayReady", "True", "Applied", "the gateway serves https on 443 and redirects 80"),
      cond("AppsReady", "True", "Applied", "apps are served over https under t034.test"),
      cond("IdentityReady", "False", "Switching", "moving sign-in to https://identity.t034.test"),
      cond("SingleNodeEndpoints", "True", "OneMachine", "3 Nodes, the names point at one"),
      cond("PublicDNSName", "False", "OwnName", "t034.test is a name the operator controls"),
    ],
    certificates: [
      { name: "serendip-wildcard", dnsNames: ["*.t034.test"], source: "internalCA", sha256: "bf69", issuer: "CN=Serendip internal CA", notBefore: at, notAfter: later, renewalTime: "2027-02-23T06:30:05Z", conditions: certConds(true) },
      { name: "serendip-console", dnsNames: ["t034.test"], source: "internalCA", sha256: SHA, notBefore: at, notAfter: later, renewalTime: "2027-02-23T06:30:05Z", conditions: certConds() },
    ],
  },
  options: { ...formOptions, records: [{ name: "t034.test", type: "A", values: ["192.168.1.22"] }, { name: "*.t034.test", type: "A", values: ["192.168.1.22"] }] },
  ...over,
});

const report = {
  domain: "lab.example.com",
  ok: false,
  nodeAddresses: ["192.168.1.22"],
  addressesFrom: "primaryNode",
  records: [
    { name: "lab.example.com", type: "A", values: ["192.168.1.22"] },
    { name: "*.lab.example.com", type: "A", values: ["192.168.1.22"] },
  ],
  checks: [
    { name: "name", target: "lab.example.com", result: "Failed", message: "lab.example.com doesn't resolve: the record is missing" },
    { name: "dnsCredentials", result: "Passed", message: "the token can see the zone" },
  ],
};

function settingsRoutes(v: HTTPSView, extra?: Handler): Handler {
  return (url, init) => {
    const r = extra?.(url, init);
    if (r) return r;
    const method = init.method ?? "GET";
    if (url === "/v1/platform/https" && method === "GET") return json(200, v);
    if (url === "/v1/platform/https" && method === "PUT") return json(202, v);
    if (url === "/v1/platform/https/check") return json(200, report);
    if (url === "/v1/platform/https/ca") return json(200, { certificate: CA_PEM, sha256: SHA });
    if (url === "/v1/platform/certificates") return json(200, { certificates: v.status.certificates, generation: v.generation, observedGeneration: 5 });
    return undefined;
  };
}

describe("Settings › Domain and certificates", () => {
  it("shows the setting, each step, the certificates and the CA to trust", async () => {
    mockFetch(settingsRoutes(view()));
    open("/settings/domain");
    expect(await screen.findByRole("link", { name: "https://t034.test/" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "Domain and certificates", current: "page" })).toBeTruthy();
    // Each step in its words; a switch in progress says what happens.
    const steps = screen.getByRole("table", { name: "Steps" });
    const row = (t: string) => within(steps).getByText(t).closest("tr") as HTMLElement;
    expect(within(row("The gateway")).getByText("Ready")).toBeTruthy();
    expect(within(row("Sign-in")).getByText("In progress")).toBeTruthy();
    expect(within(row("Sign-in")).getByText(/Everyone signs in again/)).toBeTruthy();
    // An informational condition that holds is said; one that doesn't isn't.
    expect(screen.getByText(/If that machine stops, the console, sign-in and every app can't be reached/)).toBeTruthy();
    expect(screen.queryByText(/This name depends on sslip.io/)).toBeNull();
    // The certificates, the expiring one first in trouble.
    // (Their own request: under a loaded test run it can answer after the setting's.)
    const certs = await screen.findByRole("table", { name: "Certificates" });
    const wild = (await within(certs).findByText("*.t034.test")).closest("tr") as HTMLElement;
    expect(within(wild).getByText("Expiring")).toBeTruthy();
    expect(within(wild).getByText(/12 days left/)).toBeTruthy();
    // The CA that signed it (a staging CA says so in its name).
    expect(within(wild).getByText(/CN=Serendip internal CA/)).toBeTruthy();
    expect(within(certs).getByText("Served")).toBeTruthy();
    // The stored domain's records.
    expect(screen.getByRole("table", { name: "DNS records to make" })).toBeTruthy();
    // The internal CA: its fingerprint as the API gives it, and the CLI's sign-in.
    expect(await screen.findByText(`serendip login --server https://t034.test --ca-sha256 ${SHA}`)).toBeTruthy();
    expect(screen.getAllByText(SHA).length).toBeGreaterThan(0);
    for (const os of ["Windows (Edge, Chrome)", "macOS (Safari, Chrome)", "Linux (the system and Chrome)", "Firefox (every system)", "Android", "iPhone and iPad"]) expect(screen.getByText(os)).toBeTruthy();
    expect(screen.getByText(/--ssl-no-revoke/)).toBeTruthy();
    // The banner isn't repeated on the page that shows the certificates.
    expect(screen.queryByText(/near its end and not renewing/)).toBeNull();
  });

  it("downloads the CA as DER, whose file hash is the fingerprint", async () => {
    const blobs: Blob[] = [];
    vi.stubGlobal("URL", Object.assign(URL, { createObjectURL: (b: Blob) => (blobs.push(b), "blob:x"), revokeObjectURL: () => {} }));
    mockFetch(settingsRoutes(view()));
    open("/settings/domain");
    await click("Download the CA (.cer)");
    expect(blobs).toHaveLength(1);
    expect([...new Uint8Array(await blobs[0]!.arrayBuffer())]).toEqual([0, 1, 2, 3]);
  });

  it("switches to ACME with a DNS token it never shows, after a check", async () => {
    mockFetch(settingsRoutes(view()));
    open("/settings/domain");
    await click("Change the domain or certificates");
    const form = await screen.findByRole("form", { name: "Change the domain and certificates" });
    fireEvent.change(within(form).getByLabelText("Domain"), { target: { value: "lab.example.com" } });
    fireEvent.click(within(form).getByRole("radio", { name: /A public CA by ACME/ }));
    fireEvent.change(within(form).getByLabelText("Directory"), { target: { value: "https://acme-staging-v02.api.letsencrypt.org/directory" } });
    // It asks for the DNS account's guards (plan, network safety).
    expect(within(form).getByText(/two-factor sign-in on it, a token that edits DNS in this one zone only, and a CAA record/)).toBeTruthy();
    // Untested providers say so.
    expect(within(form).getByRole("option", { name: "Amazon Route 53 (supported, not tested here)" })).toBeTruthy();
    fireEvent.change(within(form).getByLabelText("DNS provider"), { target: { value: "cloudflare" } });
    // Saving without the token is refused before anything is sent.
    fireEvent.click(within(form).getByRole("button", { name: "Save" }));
    expect(await within(form).findByText("Some fields need attention. Nothing was sent.")).toBeTruthy();
    expect(last("/v1/platform/https", "PUT")).toBeUndefined();
    fireEvent.change(within(form).getByLabelText("apiToken"), { target: { value: "cf-secret-token" } });
    // The check: the records to make, and what failed.
    fireEvent.click(within(form).getByRole("button", { name: "Check" }));
    expect(await within(form).findByText(/doesn't resolve: the record is missing/)).toBeTruthy();
    expect(within(form).getByText("*.lab.example.com")).toBeTruthy();
    expect(bodyOf("/v1/platform/https/check", "POST").acme.dns.credentials).toEqual({ apiToken: "cf-secret-token" });
    // A new domain says what it restarts and that everyone signs in again.
    expect(within(form).getByText(/restarts every app and the gateway's proxy once, and moves sign-in to identity.lab.example.com/)).toBeTruthy();
    fireEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(last("/v1/platform/https", "PUT")).toBeTruthy());
    expect(bodyOf("/v1/platform/https", "PUT")).toEqual({
      domainSource: "ownDomain",
      domain: "lab.example.com",
      certificateSource: "acme",
      acme: { directory: "https://acme-staging-v02.api.letsencrypt.org/directory", dns: { provider: "cloudflare", credentials: { apiToken: "cf-secret-token" } } },
      generation: 5,
    });
    // The token is in no page text and no request shown.
    expect(document.body.textContent).not.toContain("cf-secret-token");
  });

  it("lists what clients must update from the change's answer, until done", async () => {
    const updates = [
      { client: "signIn", action: "Everyone signs in again, once: sign-in moves to https://identity.t035.test, and tokens issued before stop working." },
      { client: "cli", action: "On each machine with the CLI: serendip login --server https://t035.test --ca-sha256 " + SHA },
      { client: "agents", action: "Nothing: agents reach serendipd at its agent address, not the domain, and the channel keeps the internal CA." },
    ];
    mockFetch(settingsRoutes(view(), (url, init) => (url === "/v1/platform/https" && init.method === "PUT" ? json(202, { ...view(), clientUpdates: updates }) : undefined)));
    open("/settings/domain");
    await click("Change the domain or certificates");
    const form = await screen.findByRole("form", { name: "Change the domain and certificates" });
    fireEvent.change(within(form).getByLabelText("Domain"), { target: { value: "t035.test" } });
    fireEvent.click(within(form).getByRole("button", { name: "Save" }));
    const list = await screen.findByRole("region", { name: "What to update now" });
    expect(within(list).getByText("The CLI")).toBeTruthy();
    expect(within(list).getByText(updates[1]!.action)).toBeTruthy();
    expect(within(list).getByText("Agents")).toBeTruthy();
    fireEvent.click(within(list).getByRole("button", { name: "Done" }));
    expect(screen.queryByRole("region", { name: "What to update now" })).toBeNull();
  });

  it("says a change of certificates alone restarts nothing", async () => {
    mockFetch(settingsRoutes(view()));
    open("/settings/domain");
    await click("Change the domain or certificates");
    const form = await screen.findByRole("form", { name: "Change the domain and certificates" });
    fireEvent.click(within(form).getByRole("radio", { name: /A public CA by ACME/ }));
    expect(within(form).getByText(/Changing only the certificates restarts no app, and sign-in stays at identity.t034.test/)).toBeTruthy();
    expect(within(form).queryByText(/restarts every app/)).toBeNull();
    // A new domain does restart them.
    fireEvent.change(within(form).getByLabelText("Domain"), { target: { value: "T035.test" } });
    expect(within(form).getByText(/restarts every app and the gateway's proxy once, and moves sign-in to identity.t035.test/)).toBeTruthy();
  });

  it("saves against the generation it opened on: a change saved meanwhile is a conflict, never overwritten", async () => {
    let gen = 5;
    mockFetch(
      settingsRoutes(view(), (url, init) => {
        if (url !== "/v1/platform/https") return undefined;
        if ((init.method ?? "GET") === "GET") return json(200, view({ generation: gen }));
        const sent = JSON.parse(String(init.body)) as { generation?: number };
        return sent.generation === gen ? json(202, view({ generation: gen + 1 })) : json(409, { title: "conflict", status: 409, detail: "the setting changed since: read it again" });
      }),
    );
    open("/settings/domain");
    await click("Change the domain or certificates");
    const form = await screen.findByRole("form", { name: "Change the domain and certificates" });
    // Someone else saves, and the page polls again (the tab comes back into view).
    gen = 6;
    const gets = () => calls.filter((c) => c.url === "/v1/platform/https" && (c.init.method ?? "GET") === "GET").length;
    const before = gets();
    setHidden(true);
    setHidden(false);
    await waitFor(() => expect(gets()).toBeGreaterThan(before));
    await screen.findByText("Applying the change");
    fireEvent.click(within(form).getByRole("button", { name: "Save" }));
    expect(await within(form).findByText(/the setting changed since: read it again/)).toBeTruthy();
    expect(bodyOf("/v1/platform/https", "PUT").generation).toBe(5);
    Reflect.deleteProperty(document, "hidden");
  });

  it("drops a check's answer once the form has changed", async () => {
    let answer: (r: Response) => void = () => {};
    mockFetch(settingsRoutes(view(), (url) => (url === "/v1/platform/https/check" ? new Promise<Response>((res) => (answer = res)) : undefined)));
    open("/settings/domain");
    await click("Change the domain or certificates");
    const form = await screen.findByRole("form", { name: "Change the domain and certificates" });
    fireEvent.click(within(form).getByRole("button", { name: "Check" }));
    await waitFor(() => expect(last("/v1/platform/https/check", "POST")).toBeTruthy());
    // The domain changes while the check for t034.test is out.
    fireEvent.change(within(form).getByLabelText("Domain"), { target: { value: "lab.example.com" } });
    answer(json(200, report));
    await new Promise((r) => setTimeout(r, 50));
    expect(within(form).queryByText(/doesn't resolve: the record is missing/)).toBeNull();
    expect((within(form).getByRole("button", { name: "Check" }) as HTMLButtonElement).disabled).toBe(false);
  });

  it("keeps a stored DNS token when it's left empty", async () => {
    const acme = view({
      spec: { domainSource: "ownDomain", domain: "lab.example.com", certificateSource: "acme", acme: { directory: formOptions.acmeDirectories[0]!.url, dns: { provider: "cloudflare", credentials: { apiToken: "<set>" } } } },
    });
    mockFetch(settingsRoutes(acme));
    open("/settings/domain");
    await click("Change the domain or certificates");
    const form = await screen.findByRole("form", { name: "Change the domain and certificates" });
    expect(within(form).getByText(/Stored: leave it empty to keep it/)).toBeTruthy();
    fireEvent.change(within(form).getByLabelText("Account email"), { target: { value: "ops@example.com" } });
    fireEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(last("/v1/platform/https", "PUT")).toBeTruthy());
    expect(bodyOf("/v1/platform/https", "PUT").acme).toEqual({ directory: formOptions.acmeDirectories[0]!.url, email: "ops@example.com", dns: { provider: "cloudflare", credentials: { apiToken: "<set>" } } });
  });

  it("uploads a certificate with a key it never shows, and removes one through its approval", async () => {
    const imported = { secretName: "serendip-imported", sha256: "aa11", names: ["t034.test", "*.t034.test"], issuer: "Example CA", notBefore: at, notAfter: later, importedBy: "person:admin", importedAt: at };
    let deleted = false;
    mockFetch(
      settingsRoutes(view({ imported }), (url, init) => {
        if (url === "/v1/platform/certificates/imported" && init.method === "PUT") return json(200, { certificates: [], generation: 6, observedGeneration: 5 });
        if (url === "/v1/platform/certificates/imported" && init.method === "DELETE") {
          deleted = true;
          return new Response(null, { status: 204, headers: { "Serendip-Approval-Id": "ap1" } });
        }
        return undefined;
      }),
    );
    open("/settings/domain");
    expect(await screen.findByText("Example CA")).toBeTruthy();
    await click("Replace it");
    const form = await screen.findByRole("form", { name: "Upload a certificate" });
    const key = "-----BEGIN PRIVATE KEY-----\nSECRETKEYBYTES\n-----END PRIVATE KEY-----";
    fireEvent.change(within(form).getByLabelText("Certificate, PEM"), { target: { value: "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----" } });
    fireEvent.change(within(form).getByLabelText("Private key, PEM"), { target: { value: key } });
    expect(within(form).getByText(/"key": "\(hidden\)"/)).toBeTruthy();
    fireEvent.click(within(form).getByRole("button", { name: "Upload" }));
    await waitFor(() => expect(last("/v1/platform/certificates/imported", "PUT")).toBeTruthy());
    expect(bodyOf("/v1/platform/certificates/imported", "PUT")).toMatchObject({ key, generation: 5 });
    await waitFor(() => expect(screen.queryByRole("form", { name: "Upload a certificate" })).toBeNull());
    expect(document.body.textContent).not.toContain("SECRETKEYBYTES");
    // Removing goes through DeleteConfirm: it names the certificate, then sends the DELETE.
    await click("More for the uploaded certificate");
    const remove = screen.getByRole("menuitem", { name: /^Remove certificate/ });
    await waitFor(() => expect(remove.getAttribute("aria-disabled")).toBeNull());
    fireEvent.click(remove);
    expect(await screen.findByText(/Delete uploaded certificate t034.test, \*.t034.test\?/)).toBeTruthy();
    await click("Delete uploaded certificate");
    await waitFor(() => expect(deleted).toBe(true));
  });

  it("doesn't offer removing the uploaded certificate while it's the source", async () => {
    const imported = { secretName: "serendip-imported", sha256: "aa11", names: ["t034.test", "*.t034.test"], notBefore: at, notAfter: later, importedAt: at };
    mockFetch(settingsRoutes(view({ imported, spec: { domainSource: "ownDomain", domain: "t034.test", certificateSource: "imported" } })));
    open("/settings/domain");
    await click("More for the uploaded certificate");
    const remove = screen.getByRole("menuitem", { name: /^Remove certificate/ });
    expect(remove.getAttribute("aria-disabled")).toBe("true");
    expect(within(remove).getByText(/choose other certificates first/)).toBeTruthy();
  });

  it("offers a Reader no change", async () => {
    mockFetch(settingsRoutes(view()), [{ actions: ["*/read"] }]);
    open("/settings/domain");
    const change = (await screen.findByRole("button", { name: "Change the domain or certificates" })) as HTMLButtonElement;
    await waitFor(() => expect(change.disabled).toBe(true));
  });
});

describe("the certificate banner", () => {
  // Home says it among what needs a person (home.test.tsx).
  it("says on every page but Home that a certificate is near its end, and links to the settings", async () => {
    mockFetch(settingsRoutes(view()));
    open("/projects");
    expect(await screen.findByText(/The certificate serendip-wildcard is near its end and not renewing/)).toBeTruthy();
    expect(screen.getAllByRole("link", { name: "Domain and certificates" })[0]!.getAttribute("href")).toBe("/settings/domain");
  });

  it("says nothing to someone who can't read the certificates", async () => {
    mockFetch((url) => (url === "/v1/platform/certificates" ? json(403, { title: "forbidden", status: 403 }) : undefined));
    open("/");
    await waitFor(() => expect(calls.some((c) => c.url === "/v1/platform/certificates")).toBe(true));
    expect(screen.queryByText(/certificate/i)).toBeNull();
  });
});

// ---- The wizard's page ----

const CODE = "ABCD2345EFGH";
const setupOptions: SetupOptions = {
  machine: { nodes: [{ name: "l480", ready: true, controlPlane: true, cpuMillicores: 8000, memoryMiB: 7700, allocatableMiB: 7500, diskGiB: 120 }] },
  capabilities: [],
  packages: [],
  fit: { estimate: true, allocatableMiB: 7500, platformMiB: 4000, packagesMiB: 0, appsMiB: 3500, headroomMiB: 1024, fits: true },
  https: {
    ...formOptions,
    recommended: { domainSource: "addressName", domain: "192-168-1-22.sslip.io", certificateSource: "internalCA" },
    recommendedWithDomain: { domainSource: "ownDomain", certificateSource: "acme", acme: { directory: formOptions.acmeDirectories[0]!.url, dns: { provider: "" } } },
  },
};

describe("the wizard's Domain and certificates page", () => {
  it("starts on the recommended choice, checks with the setup code, and lists the choice in review", async () => {
    sessionStorage.setItem("serendip-setup-code", CODE);
    let state = "notSetUp";
    mockFetch((url, init) => {
      const auth = new Headers(init.headers).get("Authorization");
      if (url === "/v1/setup" && !auth) return json(200, { state });
      if (!url.startsWith("/v1/setup/")) return url === "/v1/platform/https/ca" ? json(200, { certificate: CA_PEM, sha256: SHA }) : undefined;
      if (auth !== `Setup ${CODE}`) return json(401, { title: "unauthorized", status: 401 });
      if (url === "/v1/setup/session") return json(200, { state, actor: "setup" });
      if (url === "/v1/setup/options") return json(200, setupOptions);
      if (url === "/v1/setup/https/check") return json(200, { ...report, domain: "192-168-1-22.sslip.io", ok: true, records: undefined, checks: [{ name: "name", target: "192-168-1-22.sslip.io", result: "Passed", message: "resolves to 192.168.1.22" }] });
      const https = { domainSource: "addressName", domain: "192-168-1-22.sslip.io", certificateSource: "internalCA" };
      if (url === "/v1/setup/review") return json(200, { ok: true, choices: { profile: "edge-1", providers: {}, packages: [], adminUsername: "admin", https }, password: "chosen", fit: setupOptions.fit, failures: [] });
      if (url === "/v1/setup/confirm") {
        state = "installing";
        return json(200, { state, choices: { adminUsername: "admin", https } });
      }
      if (url === "/v1/setup/progress") return json(200, { state: "installed" });
      return undefined;
    });
    open("/");
    for (const h of ["The machine", "Start fresh or restore", "Platform services", "Optional packages"]) {
      await screen.findByRole("heading", { name: h });
      await click("Next");
    }
    expect(await screen.findByRole("heading", { name: "Domain and certificates" })).toBeTruthy();
    // The recommended choice starts selected.
    expect((screen.getByRole("radio", { name: /An address name for this machine \(recommended\)/ }) as HTMLInputElement).checked).toBe(true);
    expect((screen.getByRole("radio", { name: /Serendip's internal CA \(recommended\)/ }) as HTMLInputElement).checked).toBe(true);
    expect(screen.getByRole("radio", { name: /Your own domain \(recommended if you have one\)/ })).toBeTruthy();
    // Nothing runs yet: it says where sign-in will be, and what a later change restarts.
    expect(screen.getByText(/Sign-in will be at identity.192-168-1-22.sslip.io. Changing the domain later/)).toBeTruthy();
    await click("Check");
    expect(await screen.findByText("resolves to 192.168.1.22")).toBeTruthy();
    expect(bodyOf("/v1/setup/https/check", "POST")).toEqual({ domainSource: "addressName", domain: "192-168-1-22.sslip.io", certificateSource: "internalCA" });
    await click("Next");
    await screen.findByRole("heading", { name: "The first administrator" });
    fireEvent.change(screen.getByLabelText("Password"), { target: { value: "correct-horse-battery" } });
    fireEvent.change(screen.getByLabelText("The password again"), { target: { value: "correct-horse-battery" } });
    await click("Next");
    await screen.findByRole("heading", { name: "Review" });
    expect(await screen.findByText("https://192-168-1-22.sslip.io/, serendip's internal CA")).toBeTruthy();
    expect(bodyOf("/v1/setup/review", "POST").https).toEqual({ domainSource: "addressName", domain: "192-168-1-22.sslip.io", certificateSource: "internalCA" });
    await click("Set up Serendip");
    // Installed: the new address, and the CA with its fingerprint.
    expect(await screen.findByRole("heading", { name: "The platform's address" })).toBeTruthy();
    expect(screen.getByText("https://192-168-1-22.sslip.io/")).toBeTruthy();
    expect(await screen.findByText(`serendip login --server https://192-168-1-22.sslip.io --ca-sha256 ${SHA}`)).toBeTruthy();
  });

  it("sends an own domain on ACME with its token, hiding the token in the request shown", async () => {
    sessionStorage.setItem("serendip-setup-code", CODE);
    mockFetch((url, init) => {
      const auth = new Headers(init.headers).get("Authorization");
      if (url === "/v1/setup" && !auth) return json(200, { state: "notSetUp" });
      if (url === "/v1/setup/session") return json(200, { state: "notSetUp", actor: "setup" });
      if (url === "/v1/setup/options") return json(200, setupOptions);
      if (url === "/v1/setup/review")
        return json(200, { ok: false, choices: { providers: {}, packages: [] }, password: "chosen", fit: setupOptions.fit, failures: [{ field: "https", reason: "acme.dns.provider: the token is refused" }] });
      return undefined;
    });
    open("/");
    for (const h of ["The machine", "Start fresh or restore", "Platform services", "Optional packages"]) {
      await screen.findByRole("heading", { name: h });
      await click("Next");
    }
    await screen.findByRole("heading", { name: "Domain and certificates" });
    fireEvent.click(screen.getByRole("radio", { name: /Your own domain/ }));
    fireEvent.change(screen.getByLabelText("Domain"), { target: { value: "lab.serendipinfra.com" } });
    fireEvent.click(screen.getByRole("radio", { name: /A public CA by ACME/ }));
    fireEvent.change(screen.getByLabelText("DNS provider"), { target: { value: "cloudflare" } });
    // Next stays until the token is given.
    await click("Next");
    expect(await screen.findByText("Required.")).toBeTruthy();
    fireEvent.change(screen.getByLabelText("apiToken"), { target: { value: "cf-wizard-token" } });
    expect(screen.getByText(/"apiToken": "\(hidden\)"/)).toBeTruthy();
    await click("Next");
    await screen.findByRole("heading", { name: "The first administrator" });
    fireEvent.change(screen.getByLabelText("Password"), { target: { value: "correct-horse-battery" } });
    fireEvent.change(screen.getByLabelText("The password again"), { target: { value: "correct-horse-battery" } });
    await click("Next");
    await screen.findByRole("heading", { name: "Review" });
    expect(bodyOf("/v1/setup/review", "POST").https).toEqual({
      domainSource: "ownDomain",
      domain: "lab.serendipinfra.com",
      certificateSource: "acme",
      acme: { directory: formOptions.acmeDirectories[0]!.url, dns: { provider: "cloudflare", credentials: { apiToken: "cf-wizard-token" } } },
    });
    // A refusal names the page and goes back to it.
    expect(await screen.findByText(/Domain and certificates: acme.dns.provider: the token is refused/)).toBeTruthy();
    expect(document.body.textContent).not.toContain("cf-wizard-token");
    await click("Change domain and certificates");
    expect(await screen.findByRole("heading", { name: "Domain and certificates" })).toBeTruthy();
  });
});

// Spec 034 T019: the records leave the machine's public address out and say so.
describe("RecordsTable and public addresses", () => {
  afterEach(cleanup);
  const rec = (values: string[]) => [{ name: "lab.example.com", type: "A", values }];

  it("names none without a public address", () => {
    render(<RecordsTable records={rec(["192.168.1.22"])} />);
    expect(screen.queryByRole("note")).toBeNull();
  });

  it("says a public address is left out", () => {
    render(<RecordsTable records={rec(["192.168.1.22"])} publicAddresses={["2606:4700::6810:1"]} />);
    const note = screen.getByRole("note");
    expect(note.textContent).toContain("Public address left out");
    expect(note.textContent).toContain("2606:4700::6810:1");
    expect(note.textContent).toContain("reachable from the internet");
  });

  it("warns when the only addresses are public", () => {
    render(<RecordsTable records={[...rec(["1.1.1.1"]), { name: "lab.example.com", type: "CAA", values: ['0 issue "letsencrypt.org"'] }]} publicAddresses={["1.1.1.1"]} />);
    expect(screen.getByRole("note").textContent).toContain("Only public addresses");
  });
});

// A report with no failure but a warning says so, not "Every check passed".
describe("CheckReport's header", () => {
  afterEach(cleanup);
  const base = { ok: true, nodeAddresses: ["192.168.1.22"], addressesFrom: "primaryNode" };
  it("says every check passed when none warns", () => {
    render(<CheckReport report={{ ...base, checks: [{ name: "name", target: "lab.example.com", result: "Passed", message: "ok" }] }} />);
    expect(screen.getByRole("status").textContent).toBe("Every check passed");
  });
  it("points at the warnings when one warns", () => {
    render(<CheckReport report={{ ...base, checks: [{ name: "name", target: "lab.example.com", result: "Warning", message: "a public address" }] }} />);
    expect(screen.getByRole("status").textContent).toBe("No check failed; see the warnings");
  });
});
