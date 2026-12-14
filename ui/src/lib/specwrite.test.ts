import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../api/client";
import { putSpec } from "./specWrite";

// Spec 036 T013: a form's PUT retries once past a status-only change, and
// never past someone else's change to the spec.

const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
const conflict = () => json(409, { title: "conflict", status: 409, detail: "resourceVersion is stale" });

let calls: Array<{ method: string; body: unknown }>;
function mock(answers: Array<() => Response>) {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (_url: string, init: RequestInit) => {
      calls.push({ method: init.method ?? "GET", body: init.body ? JSON.parse(init.body as string) : undefined });
      return answers.shift()!();
    }),
  );
}
afterEach(() => vi.unstubAllGlobals());

type Spec = { component: string; release?: string; identity?: { type: string } };
const opened: { metadata: { id: string; resourceVersion: number }; spec: Spec; status: { conditions: unknown[] } } = {
  metadata: { id: "d1", resourceVersion: 4 },
  spec: { component: "c1" },
  status: { conditions: [] },
};
const wanted: Spec = { component: "c1", identity: { type: "SystemAssigned" } };

describe("putSpec", () => {
  it("sends the spec on the version it opened", async () => {
    mock([() => json(200, { ...opened, spec: wanted })]);
    await putSpec("/v1/deployments/d1", opened, wanted);
    expect(calls).toEqual([{ method: "PUT", body: { ...opened, spec: wanted } }]);
  });

  it("retries once on the fresh version when only the status moved", async () => {
    const fresh = { ...opened, metadata: { id: "d1", resourceVersion: 7 }, status: { conditions: [{ type: "Ready" }] } };
    mock([conflict, () => json(200, fresh), () => json(200, { ...fresh, spec: wanted })]);
    const got = await putSpec("/v1/deployments/d1", opened, wanted);
    expect(got.spec).toEqual(wanted);
    expect(calls.map((c) => c.method)).toEqual(["PUT", "GET", "PUT"]);
    expect((calls[2]!.body as typeof fresh).metadata.resourceVersion).toBe(7);
    expect((calls[2]!.body as typeof fresh).spec).toEqual(wanted);
  });

  it("keeps the 409 when someone changed the spec", async () => {
    const changed = { ...opened, metadata: { id: "d1", resourceVersion: 7 }, spec: { component: "c1", release: "web-2" } };
    mock([conflict, () => json(200, changed)]);
    await expect(putSpec("/v1/deployments/d1", opened, wanted)).rejects.toMatchObject({ status: 409 });
    expect(calls.map((c) => c.method)).toEqual(["PUT", "GET"]);
  });

  it("passes other refusals through untouched", async () => {
    mock([() => json(400, { title: "validation failed", status: 400 })]);
    await expect(putSpec("/v1/deployments/d1", opened, wanted)).rejects.toBeInstanceOf(ApiError);
    expect(calls.length).toBe(1);
  });
});
