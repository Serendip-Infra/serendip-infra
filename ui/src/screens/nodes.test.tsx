import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";
import { formatRequest } from "../components/ApiEquivalent";

// Spec 031 T024: the Nodes page (join requests, machines, invitations,
// plans, availability per layer), a Node's and a plan's pages, the node
// verbs on Approvals, and the nodeHealth alert rule.

const json = (status: number, body: unknown, headers: Record<string, string> = {}) =>
  new Response(body === undefined ? null : JSON.stringify(body), { status, headers: { "Content-Type": "application/json", ...headers } });

let calls: Array<{ url: string; init: RequestInit }>;

type Perms = Array<{ actions: string[]; notActions?: string[] }>;
const owner: Perms = [{ actions: ["*"] }];
const reader: Perms = [{ actions: ["*/read"] }];

function mockFetch(routes: Record<string, unknown>, permsAt: (scope: string) => Perms = () => owner, other?: (url: string, init: RequestInit) => Response | undefined) {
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
        return json(200, { scope, permissions: permsAt(scope) });
      }
      if (method === "GET" && url in routes) return json(200, routes[url]);
      if (method === "GET" && url === "/v1/readiness") return json(200, {});
      if (method === "GET" && url === "/v1/availability") return json(200, availability);
      // Where a decided or requested approval navigates to.
      if (method === "GET" && /^\/v1\/approvals\/[^/?]+$/.test(url)) return json(200, filedJoin);
      return json(200, []);
    }),
  );
}

const goTo = (path: string) => window.history.replaceState(null, "", path);
const enabled = (name: string, root: HTMLElement | typeof screen = screen) =>
  waitFor(() => {
    const b = (root === screen ? screen.getAllByRole("button", { name }) : within(root as HTMLElement).getAllByRole("button", { name })).find((x) => !(x as HTMLButtonElement).disabled);
    if (!b) throw new Error(`no enabled ${name} button yet`);
    return b;
  });
const posts = () => calls.filter((c) => c.init.method === "POST");

beforeEach(() => {
  goTo("/");
  vi.stubGlobal("scrollTo", () => {});
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const at = "2026-12-11T10:00:00Z";
const meta = (id: string, name: string, kind: string) => ({ id, name, kind, createdAt: at, updatedAt: at, resourceVersion: 3 });
const healthy = [{ type: "Healthy", status: "True", reason: "Ready", lastTransitionTime: at }];
const gib = 1024 ** 3;

const primary = {
  metadata: meta("n1", "l480", "Node"),
  spec: { role: "controlPlane", address: "192.168.1.22" },
  status: { phase: "Joined", primary: true, cpuCores: 4, memoryBytes: 7.5 * gib, diskBytes: 128 * gib, diskType: "nvme", datastore: "embedded", conditions: healthy, lastHeartbeat: at },
};
const worker = {
  metadata: meta("n2", "t470", "Node"),
  spec: { role: "worker", address: "192.168.1.25" },
  status: { phase: "Joined", cpuCores: 4, memoryBytes: 16 * gib, conditions: healthy, lastHeartbeat: at },
};
const asking = {
  metadata: meta("n3", "zenbook", "Node"),
  spec: {},
  status: {
    phase: "Requested",
    cpuCores: 8,
    memoryBytes: 16 * gib,
    report: { os: "Ubuntu 24.04", kernel: "6.8.0", arch: "amd64", addresses: ["192.168.1.30"] },
    compatibility: [{ code: "kernel", ok: true, message: "Kernel 6.8.0 is at least 5.10" }],
    recommendation: { role: "worker", reasons: ["three control-plane members already"], address: "192.168.1.30" },
  },
};
const askingWithPlan = {
  ...asking,
  metadata: meta("n4", "desk", "Node"),
  status: { ...asking.status, recommendation: { role: "controlPlane", reasons: ["a third member makes the control plane survive losing one"], planId: "pl1", address: "192.168.1.31" } },
};
const blocked = {
  ...asking,
  metadata: meta("n5", "old", "Node"),
  status: { ...asking.status, compatibility: [{ code: "kernel", ok: false, blocking: true, message: "Kernel 4.15 is older than 5.10" }] },
};
const filedJoin = {
  metadata: meta("a1", "join Node/zenbook", "Approval"),
  spec: { action: { verb: "join", target: { kind: "Node", id: "n3" }, role: "worker", address: "192.168.1.30" } },
  status: { phase: "Pending", requestedBy: { actor: "system:reconciler" }, requestedAt: at, targetName: "zenbook" },
};
const plan = {
  metadata: meta("pl1", "ha-1", "TopologyPlan"),
  spec: {
    goal: "ha",
    inventoryVersion: "v1",
    steps: [
      { n: 1, action: "backupDatastore", why: "So a failed conversion can be undone", check: "The backup file exists" },
      { n: 2, action: "convertDatastore", why: "Members share a replicated datastore", risk: "The cluster's API stops for about a minute", check: "Every object is still there" },
      { n: 3, action: "joinControlPlane", nodeId: "n4", why: "A third member", check: "The cluster lists it Ready" },
    ],
  },
  status: { phase: "Proposed" },
};
const availability = {
  layers: [
    { layer: "clusterControlPlane", level: "single-instance", faultTolerance: 0, summary: "One control-plane member." },
    { layer: "platformServices", level: "single-instance", faultTolerance: 0, summary: "2 platform services run on one machine.", details: ["identity: 1 replica on l480"] },
    { layer: "workloads", level: "single-instance", faultTolerance: 0, summary: "Not read." },
  ],
  environment: "single-instance",
  reason: "Not every layer survives losing a machine.",
  unknown: ["workloads"],
};
const session = { actor: "person:pat", method: "session" };

describe("nodes page", () => {
  it("lists machines, join requests and availability per layer, never claiming what wasn't read", async () => {
    goTo("/nodes");
    mockFetch({ "/v1/session": session, "/v1/nodes": [primary, worker, asking] });
    render(<App />);
    const machines = await screen.findByRole("table", { name: "Machines" });
    expect(within(machines).getByText("l480")).toBeTruthy();
    expect(within(machines).getByText("4 cores, 7.5 GiB memory, 128 GiB nvme disk")).toBeTruthy();
    expect(within(machines).queryByText("zenbook")).toBeNull();
    const requests = screen.getByRole("list", { name: "Join requests" });
    expect(within(requests).getByText(/Recommended: worker \(three control-plane members already\)/)).toBeTruthy();
    const layers = await screen.findByRole("list", { name: "Availability per layer" });
    expect(within(layers).getByText("Cluster control plane")).toBeTruthy();
    expect(within(layers).getByText("identity: 1 replica on l480")).toBeTruthy();
    expect(within(layers).getByText("Not read")).toBeTruthy();
    expect(screen.queryByText(/Highly available/)).toBeNull();
  });

  it("approves a join as a worker by deciding the approval the server filed", async () => {
    goTo("/nodes");
    mockFetch(
      { "/v1/session": session, "/v1/nodes": [primary, asking], "/v1/approvals?phase=Pending&targetKind=Node&limit=100": [filedJoin] },
      () => owner,
      (url, init) => (init.method === "POST" && url === "/v1/approvals/a1/approve" ? json(200, { ...filedJoin, status: { ...filedJoin.status, phase: "Approved" } }) : undefined),
    );
    render(<App />);
    const requests = await screen.findByRole("list", { name: "Join requests" });
    // Wait for the filed approval, so the request decides it.
    await waitFor(() => expect(calls.some((c) => c.url.startsWith("/v1/approvals?phase=Pending&targetKind=Node"))).toBe(true));
    await waitFor(() => expect(calls.some((c) => c.url.startsWith("/v1/approvals?phase=Pending&targetKind=TopologyPlan"))).toBe(true));
    fireEvent.click(await enabled("Approve as worker", requests));
    const confirm = await screen.findByRole("dialog", { name: "Approve as worker" });
    expect(within(confirm).getByText(/join as worker on 192.168.1.30/)).toBeTruthy();
    const shown = within(confirm).getByText(/POST \/v1\/approvals\/a1\/approve/).textContent;
    fireEvent.click(within(confirm).getByRole("button", { name: "Approve as worker" }));
    await waitFor(() => expect(posts()).toHaveLength(1));
    expect(posts()[0]!.url).toBe("/v1/approvals/a1/approve");
    expect(shown).toBe(formatRequest({ method: "POST", path: "/v1/approvals/a1/approve" }));
    await waitFor(() => expect(window.location.pathname).toBe("/approvals/a1"));
  });

  it("asks for a worker join when the server filed none for that role", async () => {
    goTo("/nodes");
    mockFetch({ "/v1/session": session, "/v1/nodes": [primary, askingWithPlan] }, () => owner, (url, init) =>
      init.method === "POST" && url === "/v1/approvals" ? json(201, { ...filedJoin, metadata: meta("a2", "join", "Approval") }) : undefined,
    );
    render(<App />);
    const requests = await screen.findByRole("list", { name: "Join requests" });
    await waitFor(() => expect(calls.some((c) => c.url.startsWith("/v1/approvals?phase=Pending&targetKind=TopologyPlan"))).toBe(true));
    fireEvent.click(await enabled("Approve as worker", requests));
    const confirm = await screen.findByRole("dialog", { name: "Approve as worker" });
    fireEvent.click(within(confirm).getByRole("button", { name: "Approve as worker" }));
    await waitFor(() => expect(posts()).toHaveLength(1));
    expect(JSON.parse(posts()[0]!.init.body as string)).toEqual({ action: { verb: "join", target: { kind: "Node", id: "n4" }, role: "worker", address: "192.168.1.31" } });
  });

  it("approves the plan a join request recommends", async () => {
    goTo("/nodes");
    mockFetch({ "/v1/session": session, "/v1/nodes": [primary, askingWithPlan] }, () => owner, (url, init) =>
      init.method === "POST" && url === "/v1/approvals" ? json(201, { ...filedJoin, metadata: meta("a3", "apply", "Approval") }) : undefined,
    );
    render(<App />);
    const requests = await screen.findByRole("list", { name: "Join requests" });
    await waitFor(() => expect(calls.some((c) => c.url.startsWith("/v1/approvals?phase=Pending&targetKind=TopologyPlan"))).toBe(true));
    fireEvent.click(await enabled("Approve the plan", requests));
    const confirm = await screen.findByRole("dialog", { name: "Approve the plan" });
    fireEvent.click(within(confirm).getByRole("button", { name: "Approve the plan" }));
    await waitFor(() => expect(posts()).toHaveLength(1));
    expect(JSON.parse(posts()[0]!.init.body as string)).toEqual({ action: { verb: "apply", target: { kind: "TopologyPlan", id: "pl1" } } });
  });

  it("doesn't offer approving a machine a check blocks, and says why", async () => {
    goTo("/nodes");
    mockFetch({ "/v1/session": session, "/v1/nodes": [primary, blocked] });
    render(<App />);
    const requests = await screen.findByRole("list", { name: "Join requests" });
    expect(await within(requests).findByText(/It can't join: Kernel 4.15 is older than 5.10/)).toBeTruthy();
    expect(within(requests).getAllByRole("button", { name: "Approve as worker" }).every((b) => (b as HTMLButtonElement).disabled)).toBe(true);
    expect(await enabled("Reject", requests)).toBeTruthy();
  });

  it("shows a new invitation's command once, and never again", async () => {
    goTo("/nodes");
    const created = {
      invitation: { metadata: meta("i1", "invitation-1", "JoinInvitation"), spec: { expiresAt: "2026-12-11T11:00:00Z" }, status: { phase: "Active" } },
      code: "sjoin_secretcode",
      command: "curl -fsSL --insecure --pinnedpubkey 'sha256//AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=' https://192.168.1.22:8089/agent/install.sh | sudo sh -s -- sjoin_secretcode",
    };
    const writeText = vi.fn(async () => {});
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText } });
    mockFetch({ "/v1/session": session, "/v1/nodes": [primary], "/v1/joininvitations": [created.invitation] }, () => owner, (url, init) =>
      init.method === "POST" && url === "/v1/joininvitations" ? json(201, created) : undefined,
    );
    render(<App />);
    fireEvent.click(await enabled("Create invitation"));
    const form = await screen.findByRole("dialog", { name: "New invitation" });
    fireEvent.change(within(form).getByLabelText("Note"), { target: { value: "for the zenbook" } });
    fireEvent.click(within(form).getByRole("button", { name: "Create invitation" }));
    const shown = await screen.findByRole("group", { name: "The new invitation's command" });
    expect(JSON.parse(posts()[0]!.init.body as string)).toEqual({ metadata: {}, spec: { note: "for the zenbook" } });
    expect(within(shown).getByText(created.command)).toBeTruthy();
    expect(within(shown).getByText(/Shown only now/)).toBeTruthy();
    fireEvent.click(within(shown).getByRole("button", { name: "Copy command" }));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith(created.command));
    fireEvent.click(within(shown).getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("group", { name: "The new invitation's command" })).toBeNull());
    expect(screen.queryByText(/sjoin_secretcode/)).toBeNull();
    expect(screen.getByRole("table", { name: "Invitations" })).toBeTruthy();
  });

  it("refuses an invitation valid longer than a day before sending it", async () => {
    goTo("/nodes");
    mockFetch({ "/v1/session": session, "/v1/nodes": [primary] });
    render(<App />);
    fireEvent.click(await enabled("Create invitation"));
    const form = await screen.findByRole("dialog", { name: "New invitation" });
    fireEvent.change(within(form).getByLabelText("Valid for, hours"), { target: { value: "48" } });
    expect(within(form).getByText("Whole hours, 1 to 24.")).toBeTruthy();
    expect((within(form).getByRole("button", { name: "Create invitation" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("offers a reader no node actions", async () => {
    goTo("/nodes");
    mockFetch({ "/v1/session": session, "/v1/nodes": [primary, asking] }, () => reader);
    render(<App />);
    const requests = await screen.findByRole("list", { name: "Join requests" });
    await waitFor(() => expect(within(requests).getAllByText(/Your roles at the platform don't allow this|Only an Owner/).length).toBeGreaterThan(0));
    expect(within(requests).getAllByRole("button").every((b) => (b as HTMLButtonElement).disabled)).toBe(true);
  });
});

describe("the agent channel (spec 034)", () => {
  it("says which agents reach the channel over TLS and which still over plain HTTP", async () => {
    goTo("/nodes");
    const tls = { ...primary, status: { ...primary.status, agentTlsSince: at } };
    mockFetch({ "/v1/session": session, "/v1/nodes": [tls, worker] });
    render(<App />);
    const table = await screen.findByRole("table", { name: "Machines" });
    const row = (name: string) => within(table).getByText(name).closest("tr") as HTMLElement;
    await waitFor(() => expect(within(row("l480")).getByText("TLS")).toBeTruthy());
    expect(within(row("t470")).getByText("Plain HTTP")).toBeTruthy();
  });
});

describe("a node's page", () => {
  it("refuses removing the primary, and says why", async () => {
    goTo("/nodes/n1");
    mockFetch({ "/v1/session": session, "/v1/nodes/n1": primary });
    render(<App />);
    expect(await screen.findByText("It runs Serendip's control plane (the primary), so it can't be removed.")).toBeTruthy();
    expect(screen.getAllByRole("button", { name: "Remove" }).every((b) => (b as HTMLButtonElement).disabled)).toBe(true);
    expect(await enabled("Drain")).toBeTruthy();
  });

  it("asks for a worker's removal with its acknowledged volumes, and shows a refusal's reason", async () => {
    goTo("/nodes/n2");
    mockFetch({ "/v1/session": session, "/v1/nodes/n2": worker }, () => owner, (url, init) =>
      init.method === "POST" && url === "/v1/approvals"
        ? json(409, { title: "Conflict", status: 409, detail: "remove refused: t470 holds local volumes whose data would be lost (pv-b); name each in acknowledgeVolumes to remove it anyway" }, { "Content-Type": "application/problem+json" })
        : undefined,
    );
    render(<App />);
    fireEvent.click(await enabled("Remove"));
    const confirm = await screen.findByRole("dialog", { name: "Remove" });
    fireEvent.change(within(confirm).getByLabelText("Volumes whose data you accept losing"), { target: { value: "pv-a" } });
    fireEvent.click(within(confirm).getByRole("button", { name: "Request removal" }));
    expect(await within(confirm).findByText(/holds local volumes whose data would be lost \(pv-b\)/)).toBeTruthy();
    expect(JSON.parse(posts()[0]!.init.body as string)).toEqual({ action: { verb: "remove", target: { kind: "Node", id: "n2" }, acknowledgeVolumes: ["pv-a"] } });
  });

  it("offers a failed join's Node removal only", async () => {
    const failed = { ...worker, status: { ...worker.status, phase: "Failed" } };
    goTo("/nodes/n2");
    mockFetch({ "/v1/session": session, "/v1/nodes/n2": failed }, () => owner);
    render(<App />);
    expect(await enabled("Remove")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Drain" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Cordon" })).toBeNull();
  });

  it("cordons with the request it shows", async () => {
    goTo("/nodes/n2");
    mockFetch({ "/v1/session": session, "/v1/nodes/n2": worker }, () => owner, (_url, init) => (init.method === "POST" ? json(200, { ...worker, spec: { ...worker.spec, schedulable: false } }) : undefined));
    render(<App />);
    fireEvent.click(await enabled("Cordon"));
    const confirm = await screen.findByRole("dialog", { name: "Cordon" });
    fireEvent.click(within(confirm).getByRole("button", { name: "Cordon" }));
    await waitFor(() => expect(posts()).toHaveLength(1));
    expect(posts()[0]!.url).toBe("/v1/nodes/n2/cordon");
  });
});

describe("a plan's page", () => {
  it("shows the steps and approves a proposed plan", async () => {
    goTo("/nodes/plans/pl1");
    mockFetch({ "/v1/session": session, "/v1/topologyplans/pl1": plan, "/v1/nodes": [primary, askingWithPlan] }, () => owner, (url, init) =>
      init.method === "POST" && url === "/v1/approvals" ? json(201, { ...filedJoin, metadata: meta("a4", "apply", "Approval") }) : undefined,
    );
    render(<App />);
    const steps = await screen.findByRole("list", { name: "Plan steps" });
    expect(within(steps).getByText("2. Convert the datastore to the replicated one")).toBeTruthy();
    expect(await within(steps).findByText("3. Join as a control-plane member: desk")).toBeTruthy();
    expect(within(steps).getByText("The cluster's API stops for about a minute")).toBeTruthy();
    await waitFor(() => expect(calls.some((c) => c.url.startsWith("/v1/approvals?phase=Pending&targetKind=TopologyPlan&targetId=pl1"))).toBe(true));
    fireEvent.click(await enabled("Approve the plan"));
    const confirm = await screen.findByRole("dialog", { name: "Approve the plan" });
    fireEvent.click(within(confirm).getByRole("button", { name: "Approve the plan" }));
    await waitFor(() => expect(posts()).toHaveLength(1));
    expect(JSON.parse(posts()[0]!.init.body as string)).toEqual({ action: { verb: "apply", target: { kind: "TopologyPlan", id: "pl1" } } });
  });

  it("says where a failed plan stopped and how to restore", async () => {
    goTo("/nodes/plans/pl1");
    const failed = {
      ...plan,
      status: {
        phase: "Failed",
        current: 2,
        steps: [
          { n: 1, phase: "Succeeded", startedAt: at, finishedAt: at },
          { n: 2, phase: "Failed", startedAt: at, finishedAt: at, message: "the cluster's API didn't come back in 5 minutes" },
        ],
        clusterState: "one control-plane member, datastore conversion unfinished",
        backup: "/var/lib/serendip-agent/backups/datastore-1.db",
      },
    };
    mockFetch({ "/v1/session": session, "/v1/topologyplans/pl1": failed, "/v1/nodes": [primary] });
    render(<App />);
    expect(await screen.findByText(/The plan stopped at step 2/)).toBeTruthy();
    expect(screen.getByText(/one control-plane member, datastore conversion unfinished/)).toBeTruthy();
    expect(screen.getByText("/var/lib/serendip-agent/backups/datastore-1.db")).toBeTruthy();
    expect(screen.getByText(/Restore after a failed datastore conversion/)).toBeTruthy();
    const steps = screen.getByRole("list", { name: "Plan steps" });
    expect(within(steps).getByText("the cluster's API didn't come back in 5 minutes")).toBeTruthy();
    expect(within(steps).getByText("Not run")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Approve the plan" })).toBeNull();
  });
});

describe("node verbs on approvals", () => {
  it("names a join and shows its preview instead of a blast radius", async () => {
    goTo("/approvals/a1");
    const a = { ...filedJoin, status: { ...filedJoin.status, preview: { consequence: "No change to the control plane", controlPlaneMembers: 1, faultTolerance: 0 } } };
    mockFetch({ "/v1/session": session, "/v1/approvals/a1": a });
    render(<App />);
    expect(await screen.findByRole("heading", { name: "Join node zenbook as worker" })).toBeTruthy();
    expect(screen.getByText("No change to the control plane")).toBeTruthy();
    expect(screen.queryByText("What it removes")).toBeNull();
    // The decision is checked against the join action at the platform.
    await waitFor(() => expect(calls.some((c) => c.url === "/v1/authorization/permissions?scope=%2F")).toBe(true));
    expect(await enabled("Approve")).toBeTruthy();
  });
});

describe("platform health rules", () => {
  it("creates a platform rule with no owner and no Environment", async () => {
    goTo("/alerts/rules");
    mockFetch({ "/v1/session": session, "/v1/nodes": [primary, worker, asking] }, () => owner, (url, init) =>
      init.method === "POST" && url === "/v1/alertrules" ? json(201, {}) : undefined,
    );
    render(<App />);
    fireEvent.click(await enabled("New rule"));
    const form = await screen.findByRole("form", { name: "New alert rule" });
    expect(within(form).queryByLabelText("Environment")).toBeNull();
    // Platform conditions only, a node's health first.
    const cond = within(form).getByLabelText("Condition") as HTMLSelectElement;
    expect(cond.value).toBe("nodeHealth");
    expect([...cond.options].map((o) => o.value)).toEqual(["nodeHealth", "platformBackupHealth", "certificateHealth"]);
    const node = within(form).getByLabelText("Node");
    // A machine asking to join isn't watched.
    expect(within(node).queryByText("zenbook")).toBeNull();
    fireEvent.change(within(form).getByLabelText("Name"), { target: { value: "t470-down" } });
    fireEvent.change(within(form).getByLabelText("Summary"), { target: { value: "t470 is down" } });
    fireEvent.change(node, { target: { value: "n2" } });
    fireEvent.change(within(form).getByLabelText("Unhealthy for, minutes"), { target: { value: "3" } });
    fireEvent.click(within(form).getByRole("button", { name: "Create rule" }));
    await waitFor(() => expect(posts()).toHaveLength(1));
    const body = JSON.parse(posts()[0]!.init.body as string);
    expect(body.metadata).toEqual({ name: "t470-down" });
    expect(body.spec.environmentId).toBeUndefined();
    expect(body.spec.condition).toEqual({ type: "nodeHealth", nodeHealth: { nodeId: "n2", forMinutes: 3 } });
  });

  it("creates a certificate rule with no settings, no Node and no minutes (spec 034)", async () => {
    goTo("/alerts/rules");
    mockFetch({ "/v1/session": session, "/v1/nodes": [primary] }, () => owner, (url, init) => (init.method === "POST" && url === "/v1/alertrules" ? json(201, {}) : undefined));
    render(<App />);
    fireEvent.click(await enabled("New rule"));
    const form = await screen.findByRole("form", { name: "New alert rule" });
    fireEvent.change(within(form).getByLabelText("Condition"), { target: { value: "certificateHealth" } });
    expect(within(form).queryByLabelText("Node")).toBeNull();
    expect(within(form).queryByLabelText("Unhealthy for, minutes")).toBeNull();
    expect(within(form).getByText(/under 21 days left/)).toBeTruthy();
    fireEvent.change(within(form).getByLabelText("Name"), { target: { value: "certs" } });
    fireEvent.change(within(form).getByLabelText("Summary"), { target: { value: "A certificate needs attention" } });
    fireEvent.click(within(form).getByRole("button", { name: "Create rule" }));
    await waitFor(() => expect(posts()).toHaveLength(1));
    const body = JSON.parse(posts()[0]!.init.body as string);
    expect(body.metadata).toEqual({ name: "certs" });
    expect(body.spec.environmentId).toBeUndefined();
    expect(body.spec.condition).toEqual({ type: "certificateHealth", certificateHealth: {} });
  });

  it("lists certificate and platform backup rules among the platform's", async () => {
    goTo("/alerts/rules");
    const rule = (id: string, type: string, summary: string) => ({ metadata: meta(id, id, "AlertRule"), spec: { condition: { type, [type]: {} }, severity: "warning", summary }, status: { active: true } });
    mockFetch({ "/v1/session": session, "/v1/nodes": [primary], "/v1/alertrules": [rule("c1", "certificateHealth", "Certs"), rule("b1", "platformBackupHealth", "Backup")] });
    render(<App />);
    expect(await screen.findByText("A certificate the platform serves can't be renewed, is near its end, or has ended")).toBeTruthy();
    expect(screen.getByText("Serendip's own backup failed, is overdue, or needs a person")).toBeTruthy();
    expect(screen.getAllByText("None: it watches the platform")).toHaveLength(2);
  });

  it("lists node rules with the Node's name", async () => {
    goTo("/alerts/rules");
    const rule = {
      metadata: meta("r1", "any-node", "AlertRule"),
      spec: { condition: { type: "nodeHealth", nodeHealth: { forMinutes: 5 } }, severity: "critical", summary: "A machine is down" },
      status: { active: true },
    };
    const named = { ...rule, metadata: meta("r2", "t470", "AlertRule"), spec: { ...rule.spec, condition: { type: "nodeHealth", nodeHealth: { nodeId: "n2", forMinutes: 3 } }, summary: "t470 down" } };
    mockFetch({ "/v1/session": session, "/v1/nodes": [primary, worker], "/v1/alertrules": [rule, named] });
    render(<App />);
    expect(await screen.findByText("Any joined node unhealthy for 5 minutes")).toBeTruthy();
    expect(await screen.findByText("Node t470 unhealthy for 3 minutes")).toBeTruthy();
  });
});
