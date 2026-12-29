import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";
import { overviewOf } from "../test-overview";

// Spec 026: the delivery of secret variables on the Deploy tab, and the
// encryption banner on the Secrets page. The variables themselves are in
// app/variables.test.tsx. No value is ever fetched.

const json = (status: number, body: unknown, headers: Record<string, string> = {}) =>
  new Response(body === undefined ? null : JSON.stringify(body), { status, headers: { "Content-Type": "application/json", ...headers } });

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
      if (url.startsWith("/v1/authorization/permissions?scope=")) {
        const scope = decodeURIComponent(url.slice(url.indexOf("=") + 1));
        return json(200, { scope, permissions: [{ actions: ["*"] }] });
      }
      if (method === "GET" && url in routes) return json(200, routes[url]);
      if (method === "GET" && url === "/v1/readiness") return json(200, {});
      return json(200, []);
    }),
  );
}

const goTo = (path: string) => window.history.replaceState(null, "", path);
const noValueReads = () => expect(calls.some((c) => c.url.includes("/value"))).toBe(false);
beforeEach(() => {
  goTo("/");
  vi.stubGlobal("scrollTo", () => {});
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const at = "2026-11-24T10:00:00Z";
const meta = (id: string, name: string, kind: string, ownerRefs?: Array<{ kind: string; id: string }>) => ({
  id,
  name,
  kind,
  createdAt: at,
  updatedAt: at,
  resourceVersion: 4,
  ...(ownerRefs ? { ownerRefs } : {}),
});
const ready = [{ type: "Ready", status: "True", reason: "Deployed", lastTransitionTime: at }];

const project = { metadata: meta("p1", "shop", "Project"), spec: { pipeline: { paths: [{ from: "e1", to: ["e2"] }] } }, status: {} };
const envs = [
  { metadata: meta("e1", "development", "Environment", [{ kind: "Project", id: "p1" }]), spec: {}, status: {} },
  { metadata: meta("e2", "staging", "Environment", [{ kind: "Project", id: "p1" }]), spec: {}, status: {} },
];
const app = { metadata: meta("app1", "storefront", "Application", [{ kind: "Project", id: "p1" }]), spec: {}, status: { conditions: ready } };
const comp = {
  metadata: meta("c1", "web", "Component", [{ kind: "Application", id: "app1" }]),
  spec: {
    image: "nginx:1.27",
    env: { LOG: "info" },
    secretEnv: [{ env: "DB_PASSWORD", secret: "s1", key: "password" }],
    dependencies: [{ component: "c2", port: "http", env: "API_URL" }],
  },
  status: { conditions: ready },
};
const devDeploy = {
  metadata: meta("d1", "web", "Deployment", [{ kind: "Environment", id: "e1" }]),
  spec: { component: "c1" },
  status: { conditions: [...ready, { type: "SecretEnvDelivered", status: "True", reason: "Delivered", lastTransitionTime: at }], release: "web-3" },
};
const stgDeploy = {
  metadata: meta("d2", "web", "Deployment", [{ kind: "Environment", id: "e2" }]),
  spec: { component: "c1", overrides: { env: { MODE: "staging" } } },
  status: {
    conditions: [...ready, { type: "SecretEnvDelivered", status: "False", reason: "SecretKeyNotFound", message: "key passwd isn't in Secret db", lastTransitionTime: at }],
    release: "web-3",
  },
};
const dbSecret = { metadata: meta("s1", "db", "Secret", [{ kind: "Project", id: "p1" }]), spec: { path: "db" }, status: {} };
const otherSecret = { metadata: meta("s2", "elsewhere", "Secret", [{ kind: "Project", id: "p9" }]), spec: { path: "x" }, status: {} };
const rootSecret = { metadata: meta("s3", "shared", "Secret"), spec: { path: "shared" }, status: {} };

const routes = {
  "/v1/session": { actor: "person:pat", method: "session" },
  "/v1/applications": [app],
  "/v1/applications/app1": app,
  "/v1/components/c1": comp,
  "/v1/projects/p1": project,
  "/v1/environments?ownerId=p1": envs,
  "/v1/environments/e2": envs[1],
  "/v1/deployments": [devDeploy, stgDeploy],
  "/v1/deployments/d2": stgDeploy,
  "/v1/projects/p1/overview": overviewOf(project, envs, [app], [comp], [devDeploy, stgDeploy]),
  "/v1/components/c1/schemas": { environment: { type: "object", properties: {} }, traits: {} },
  "/v1/secrets": [dbSecret, otherSecret, rootSecret],
};

describe("secret variables on a Deployment", () => {
  it("shows delivery on the Deploy tab from SecretEnvDelivered", async () => {
    goTo("/applications/app1/components/c1?tab=deploy");
    mockFetch(routes);
    render(<App />);
    expect(await screen.findByText("1 secret variable, delivered")).toBeTruthy();
    expect(screen.getByText("1 secret variable, not delivered: key passwd isn't in Secret db")).toBeTruthy();
    noValueReads();
  });
});

describe("encryption at rest on the Secrets page", () => {
  it.each([
    ["off", "on this cluster's disk aren't encrypted"],
    ["unknown", "It isn't known whether the cluster encrypts secrets at rest"],
  ])("says %s", async (state, text) => {
    goTo("/secrets");
    mockFetch({ ...routes, "/v1/secrets/status": { ready: true, encryptionAtRest: state, reason: "X", message: "because" } });
    render(<App />);
    expect(await screen.findByText(new RegExp(text))).toBeTruthy();
    noValueReads();
  });

  it.each([
    ["it's on, which its settings say", () => new Response(JSON.stringify({ ready: true, encryptionAtRest: "on", reason: "X", message: "" }))],
    ["the status can't be read", () => json(403, { title: "forbidden", status: 403 })],
  ])("shows nothing when %s", async (_why, answer) => {
    goTo("/secrets");
    mockFetch(routes, (url) => (url === "/v1/secrets/status" ? answer() : undefined));
    render(<App />);
    expect((await screen.findByRole("link", { name: "db" })).getAttribute("href")).toBe("/secrets/s1");
    await waitFor(() => expect(calls.some((c) => c.url === "/v1/secrets/status")).toBe(true));
    expect(screen.queryByText(/encrypt/)).toBeNull();
  });
});
