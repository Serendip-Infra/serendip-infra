import { describe, expect, it } from "vitest";
import type { NodeResource, TopologyPlan } from "../api/types";
import { bundledIngressNote, formatBytes, healthWords, planActionWord, planGoalWord, isMember, joinChoices, removeRefusal, stepWords, toleranceText } from "./nodes";
import { conditionText } from "./alerts";

const at = "2026-12-11T10:00:00Z";
const node = (status: NodeResource["status"], spec: NodeResource["spec"] = {}): NodeResource => ({
  metadata: { id: "n1", name: "n1", kind: "Node", createdAt: at, updatedAt: at, resourceVersion: 1 },
  spec,
  status,
});

describe("nodes", () => {
  it("counts only machines in the cluster", () => {
    expect(isMember(node({ phase: "Joined" }))).toBe(true);
    expect(isMember(node({}))).toBe(true);
    expect(isMember(node({ phase: "Requested" }))).toBe(false);
    expect(isMember(node({ phase: "Removed" }))).toBe(false);
    expect(isMember(node({ phase: "Failed", conditions: [{ type: "Joined", status: "False", reason: "JoinFailed", lastTransitionTime: at }] }))).toBe(false);
    expect(isMember(node({ phase: "Failed", conditions: [{ type: "Removed", status: "False", reason: "InProgress", lastTransitionTime: at }] }))).toBe(true);
  });

  it("never removes the primary", () => {
    expect(removeRefusal(node({ phase: "Joined", primary: true }))).toMatch(/primary/);
    expect(removeRefusal(node({ phase: "Joined" }))).toBeUndefined();
    expect(removeRefusal(node({ phase: "Requested" }))).toMatch(/Only a machine in the cluster/);
  });

  it("offers a new control-plane member only through its plan", () => {
    const viaPlan = joinChoices(node({ phase: "Requested", recommendation: { role: "controlPlane", planId: "p1", address: "10.0.0.3" } }));
    expect(viaPlan.map((c) => c.label)).toEqual(["Approve the plan", "Approve as worker"]);
    expect(viaPlan.some((c) => c.kind === "join" && c.role === "controlPlane")).toBe(false);
    const adopt = joinChoices(node({ phase: "Requested", recommendation: { role: "controlPlane", adopt: true, address: "10.0.0.1" } }));
    expect(adopt).toEqual([{ kind: "join", role: "controlPlane", address: "10.0.0.1", label: "Approve as control plane" }]);
    expect(joinChoices(node({ phase: "Requested" }))).toEqual([]);
  });

  it("says Unknown health as unknown, never healthy", () => {
    expect(healthWords(node({ conditions: [{ type: "Healthy", status: "Unknown", lastTransitionTime: at }] })).word).toBe("Unknown");
    expect(healthWords(node({})).word).toBe("Not reported");
  });

  it("formats sizes and tolerance", () => {
    expect(formatBytes(7.5 * 1024 ** 3)).toBe("7.5 GiB");
    expect(formatBytes(128 * 1024 ** 3)).toBe("128 GiB");
    expect(formatBytes(undefined)).toBe("Not reported");
    expect(toleranceText(0)).toMatch(/can stop it/);
    expect(toleranceText(1)).toBe("Survives losing 1 machine.");
  });

  it("says a step the plan never reached wasn't run", () => {
    const p: TopologyPlan = {
      metadata: { id: "p", name: "p", kind: "TopologyPlan", createdAt: at, updatedAt: at, resourceVersion: 1 },
      spec: { goal: "ha", inventoryVersion: "1", steps: [{ n: 1, action: "backupDatastore", why: "", check: "" }, { n: 2, action: "finalCheck", why: "", check: "" }] },
      status: { phase: "Failed", steps: [{ n: 1, phase: "Failed" }] },
    };
    expect(stepWords(p, p.spec.steps[0]!).word).toBe("Failed");
    expect(stepWords(p, p.spec.steps[1]!).word).toBe("Not run");
  });

  it("says the bundled ingress controller only on the primary, from the server's condition", () => {
    const present = [{ type: "BundledIngress", status: "True" as const, reason: "Present", lastTransitionTime: at }];
    expect(bundledIngressNote(node({ primary: true, conditions: present }))).toMatch(/ingress controller Serendip doesn't use/);
    expect(bundledIngressNote(node({ conditions: present }))).toBeUndefined();
    expect(bundledIngressNote(node({ primary: true, conditions: [{ ...present[0]!, status: "False" }] }))).toBeUndefined();
    expect(bundledIngressNote(node({ primary: true }))).toBeUndefined();
  });

  it("names spec 037's goal and steps", () => {
    expect(planGoalWord.removeBundledIngress).toMatch(/bundled ingress/);
    expect(planActionWord.claimDefinitions).toMatch(/gateway definitions/);
    expect(planActionWord.disableBundledIngress).toMatch(/off/);
    expect(planGoalWord.prepareReplicatedStorage).toMatch(/replicated storage/);
    expect(planActionWord.prepareReplicatedStorage).toMatch(/replicated storage/);
  });

  it("words a backupHealth condition", () => {
    expect(conditionText({ type: "backupHealth", backupHealth: {} })).toBe("A volume's backup failed or is overdue");
    expect(conditionText({ type: "backupHealth", backupHealth: { volume: "data" } })).toBe("The backup of volume data failed or is overdue");
  });
  it("words a nodeHealth condition", () => {
    expect(conditionText({ type: "nodeHealth", nodeHealth: { forMinutes: 1 } })).toBe("Any joined node unhealthy for 1 minute");
    expect(conditionText({ type: "nodeHealth", nodeHealth: { nodeId: "n2", forMinutes: 3 } }, new Map([["n2", "t470"]]))).toBe("Node t470 unhealthy for 3 minutes");
  });
});
