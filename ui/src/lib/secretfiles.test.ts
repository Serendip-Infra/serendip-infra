import { describe, expect, it } from "vitest";
import {
  fileNameOK,
  fileRefresh,
  fromFileRows,
  identityOn,
  identityWords,
  intervalShapeOK,
  mergeSecretFiles,
  mountPathError,
  secretFilesWords,
  toFileRows,
  validateFileDraft,
} from "./secretFiles";

// Spec 036: the shape rules mirror core/resource/secretfiles.go.

const at = "2026-12-13T10:00:00Z";

describe("secret file names", () => {
  it.each([
    ["config.json", true],
    ["db-password", true],
    ["_x", true],
    [".hidden", false],
    ["a/b", false],
    ["", false],
    ["x".repeat(253), true],
    ["x".repeat(254), false],
  ])("%s is %s", (name, ok) => expect(fileNameOK(name)).toBe(ok));
});

describe("mount directories", () => {
  it.each([
    ["", undefined],
    ["/etc/app/secrets", undefined],
    ["relative/dir", "absolute"],
    ["/", "clean"],
    ["/etc/app/", "clean"],
    ["/etc/../app", "clean"],
    ["/etc/./app", "clean"],
    ["/etc//app", "clean"],
    ["/c:/x", "absolute"],
    ["/var/run/secrets", "reserved"],
    ["/var/run/secrets/kubernetes.io", "reserved"],
    ["/proc/x", "reserved"],
    ["/devices", undefined],
    [`/${"a".repeat(256)}`, "absolute"],
  ])("%s", (p, want) => {
    const got = mountPathError(p);
    if (want === undefined) expect(got).toBeUndefined();
    else expect(got?.toLowerCase()).toContain(want);
  });
});

describe("the add form", () => {
  const rows = toFileRows({ files: [{ name: "a", secret: "s1", key: "k" }] });
  it("takes a complete draft", () => expect(validateFileDraft({ secret: "s1", key: "password", name: " b " }, rows)).toEqual({}));
  it("names each missing part", () => {
    const e = validateFileDraft({ secret: "", key: "", name: ".x" }, rows);
    expect(Object.keys(e).sort()).toEqual(["key", "name", "secret"]);
  });
  it("refuses a name already listed", () => expect(validateFileDraft({ secret: "s1", key: "k", name: "a" }, rows).name).toMatch(/already listed/));
  it("stops at 32", () => {
    const full = toFileRows({ files: Array.from({ length: 32 }, (_, i) => ({ name: `f${i}`, secret: "s", key: "k" })) });
    expect(validateFileDraft({ secret: "s", key: "k", name: "new" }, full).name).toMatch(/At most 32/);
  });
});

describe("the list as sent", () => {
  it("is undefined with nothing to say", () => expect(fromFileRows([], " ")).toBeUndefined());
  it("carries the directory alone", () => expect(fromFileRows([], "/etc/x")).toEqual({ mountPath: "/etc/x" }));
  it("drops the row keys", () =>
    expect(fromFileRows(toFileRows({ files: [{ name: "a", secret: "s1", key: "k" }] }), "")).toEqual({ files: [{ name: "a", secret: "s1", key: "k" }] }));
});

describe("what a deployment mounts", () => {
  it("replaces by name, adds the rest, sorts, and takes the nearest directory", () => {
    const got = mergeSecretFiles(
      { mountPath: "/etc/c", files: [{ name: "b", secret: "s1", key: "k" }, { name: "a", secret: "s1", key: "k" }] },
      { files: [{ name: "b", secret: "s2", key: "k2" }, { name: "c", secret: "s3", key: "k" }] },
    );
    expect(got.mountPath).toBe("/etc/c");
    expect(got.files.map((f) => `${f.name}:${f.secret}:${f.from}`)).toEqual(["a:s1:component", "b:s2:environment", "c:s3:environment"]);
  });
  it("uses the default directory", () => expect(mergeSecretFiles(undefined, undefined)).toEqual({ mountPath: "/etc/serendip/secrets", files: [] }));
  it("lets an override move it", () => expect(mergeSecretFiles({ mountPath: "/a" }, { mountPath: "/b" }).mountPath).toBe("/b"));
});

describe("conditions in words", () => {
  const cond = (status: "True" | "False" | "Unknown", reason: string, message = "") => ({ type: "X", status, reason, message, lastTransitionTime: at });
  it("is unknown before a check", () => expect(identityWords(undefined)).toEqual({ kind: "unknown", word: "not checked yet" }));
  it("is ok when True", () => expect(secretFilesWords(cond("True", "Delivered"))).toEqual({ kind: "ok", word: "delivered" }));
  it("waits for what clears on its own", () => {
    for (const r of ["Pending", "ProviderNotReady", "IdentityNotReady"]) expect(secretFilesWords(cond("False", r, "m")).kind).toBe("progress");
  });
  it("says what's wrong otherwise, never more than the message", () =>
    expect(secretFilesWords(cond("False", "NotAuthorized", "the identity has no role on Secret db"))).toEqual({
      kind: "error",
      word: "not delivered",
      why: "the identity has no role on Secret db",
    }));
  it("reads the spec's switch", () => {
    expect(identityOn({ identity: { type: "SystemAssigned" } })).toBe(true);
    expect(identityOn({ identity: { type: "None" } })).toBe(false);
    expect(identityOn({})).toBe(false);
  });
});

describe("the package's file refresh", () => {
  it("reads the stated settings", () => expect(fileRefresh({ rotation: { enabled: false, pollInterval: "5m" } })).toEqual({ enabled: false, pollInterval: "5m" }));
  it("is undefined for another shape", () => {
    expect(fileRefresh(undefined)).toBeUndefined();
    expect(fileRefresh({ other: 1 })).toBeUndefined();
    expect(fileRefresh({ rotation: { enabled: "yes", pollInterval: "2m" } })).toBeUndefined();
  });
  it.each([
    ["2m", true],
    ["90s", true],
    ["1h", true],
    [" 2m ", true],
    ["2", false],
    ["1.5m", false],
    ["0m", false],
    ["2d", false],
  ])("interval %s is %s", (v, ok) => expect(intervalShapeOK(v)).toBe(ok));
});
