// Component form state and validation. The rules mirror what the server
// enforces (core/reconcile/application.go validateComponentSpec, and
// core/resource ValidateComponentSource for a source), so the
// form never sends something it knows will be refused, and never refuses
// something the server would accept, apart from requiring a DNS-label name.
import type { ComponentSource, ComponentSpec } from "../api/types";
import { fromRows, listErrors, toRows, type SecretEnvRow } from "./secretEnv";
import { fromFileRows, mountPathError, toFileRows, type SecretFileRow } from "./secretFiles";
import { fromVolumeRows, secretsDirectory, toVolumeRows, volumeErrors, type VolumeRow } from "./volumes";
import { dnsLabel, dnsLabelError } from "../screens/common";

export interface PortRow {
  key: number;
  name: string;
  port: string;
  expose: boolean;
}

export interface EnvRow {
  key: number;
  name: string;
  value: string;
}

/** Where the image comes from: ready-made, or built from Git (spec 022), with a Dockerfile or as a plain website (spec 035). */
export type ImageFrom = "image" | "source" | "website";

export interface SourceFields {
  repository: string;
  branch: string;
  path: string;
  dockerfile: string;
  /** A plain website's; empty is index.html. */
  homePage: string;
  credentialSecret: string;
  autoBuild: boolean;
}

export const emptySource: SourceFields = { repository: "", branch: "", path: "", dockerfile: "", homePage: "", credentialSecret: "", autoBuild: false };

export interface ComponentFormState {
  name: string;
  from: ImageFrom;
  image: string;
  source: SourceFields;
  ports: PortRow[];
  env: EnvRow[];
  /** Secret variables (spec 026): names only. */
  secretEnv: SecretEnvRow[];
  /** Secret files (spec 036) and their directory ("" for the default): names only. */
  secretFiles: SecretFileRow[];
  secretFilesPath: string;
  volumes: VolumeRow[];
}

export type FormErrors = Partial<Record<string, string>>;

// What a browser's address bar shows for a folder or a file, which isn't an
// address Git can fetch: GitHub, GitLab (anywhere), Bitbucket, and Gitea or
// Forgejo (Codeberg).
const folderLinks = [
  /^(https:\/\/github\.com\/[^/]+\/[^/]+)\/(tree|blob)\/([^/]+)(?:\/(.*))?$/,
  /^(https:\/\/[^/]+\/.+?)\/-\/(tree|blob)\/([^/]+)(?:\/(.*))?$/,
  /^(https:\/\/bitbucket\.org\/[^/]+\/[^/]+)\/(src)\/([^/]+)(?:\/(.*))?$/,
  /^(https:\/\/[^/]+\/[^/]+\/[^/]+)\/(src)\/branch\/([^/]+)(?:\/(.*))?$/,
];

/**
 * A link to a folder, or to a Dockerfile, split into the repository, the
 * branch and the folder; anything else comes back as it was. A branch with
 * a slash in its name can't be told from a folder, so the form shows what
 * it understood.
 */
export function splitLink(f: SourceFields): SourceFields {
  const link = f.repository.trim().replace(/[?#].*$/, "").replace(/\/+$/, "");
  const m = folderLinks.map((r) => r.exec(link)).find(Boolean);
  if (!m) return f;
  const [, repository, kind, branch, rest = ""] = m;
  let path: string;
  try {
    path = decodeURIComponent(rest);
  } catch {
    path = rest;
  }
  let dockerfile = "";
  const file = path.split("/").at(-1)!;
  if (kind === "blob" || (kind === "src" && /^Dockerfile/.test(file))) {
    path = path.split("/").slice(0, -1).join("/");
    if (/dockerfile/i.test(file) && file !== "Dockerfile") dockerfile = file;
  }
  return { ...f, repository: repository!, branch: branch!, path, dockerfile };
}

const sameRepository = (a: string, b: string) => {
  const plain = (r: string) => r.trim().replace(/\/+$/, "").replace(/\.git$/, "");
  return plain(a) === plain(b);
};

/**
 * The source once its repository is changed to what was typed or pasted.
 * The branch, folder, Dockerfile and home page were the other repository's, so they go,
 * unless the new link names its own. dropped is what went, to put back: by a
 * press, or by itself when the old address returns.
 */
export function changeRepository(f: SourceFields, repository: string, dropped: SourceFields | undefined): { source: SourceFields; dropped: SourceFields | undefined } {
  const typed = { ...f, repository };
  // A pasted link is split at once; one that's typed, on leaving the field.
  const split = repository.length > f.repository.length + 1 ? splitLink(typed) : typed;
  if (split !== typed) return { source: split, dropped: undefined };
  const at = f.branch.trim() || f.path.trim() || f.dockerfile.trim() || f.homePage.trim();
  if (sameRepository(repository, f.repository)) return { source: typed, dropped };
  if (at) return { source: { ...typed, branch: "", path: "", dockerfile: "", homePage: "" }, dropped: f };
  if (dropped && sameRepository(repository, dropped.repository)) return { source: { ...typed, branch: dropped.branch, path: dropped.path, dockerfile: dropped.dockerfile, homePage: dropped.homePage }, dropped: undefined };
  return { source: typed, dropped };
}

/** A source as sent: empty fields are left out, so the server's defaults apply. */
export function toSource(fields: SourceFields, website = false): ComponentSource {
  const f = splitLink(fields);
  const src: ComponentSource = { repository: f.repository.trim() };
  const branch = f.branch.trim();
  const path = f.path.trim();
  const dockerfile = f.dockerfile.trim();
  if (branch) src.branch = branch;
  if (path) src.path = path;
  if (website) src.homePage = f.homePage.trim() || "index.html";
  else if (dockerfile) src.dockerfile = dockerfile;
  if (f.credentialSecret) src.credentialSecret = f.credentialSecret;
  if (f.autoBuild) src.autoBuild = true;
  return src;
}

export function toSpec(s: ComponentFormState): ComponentSpec {
  // Exactly one of image and source: a source Component sends image "".
  const spec: ComponentSpec = s.from === "image" ? { image: s.image.trim() } : { image: "", source: toSource(s.source, s.from === "website") };
  if (s.ports.length > 0) {
    spec.ports = s.ports.map((p) => ({ name: p.name.trim(), port: Number(p.port.trim()), ...(p.expose ? { expose: true } : {}) }));
  }
  const env = s.env.filter((e) => e.name.trim() !== "");
  if (env.length > 0) spec.env = Object.fromEntries(env.map((e) => [e.name.trim(), e.value]));
  if (s.secretEnv.length > 0) spec.secretEnv = fromRows(s.secretEnv);
  const files = fromFileRows(s.secretFiles, s.secretFilesPath);
  if (files) spec.secretFiles = files;
  if (s.volumes.length > 0) spec.volumes = fromVolumeRows(s.volumes);
  return spec;
}

export function fromSpec(name: string, spec: ComponentSpec): ComponentFormState {
  let key = 0;
  return {
    name,
    from: spec.source?.homePage ? "website" : spec.source ? "source" : "image",
    image: spec.image,
    // A link stored before links were split opens split, and saving keeps that.
    source: spec.source
      ? splitLink({
          repository: spec.source.repository,
          branch: spec.source.branch ?? "",
          path: spec.source.path ?? "",
          dockerfile: spec.source.dockerfile ?? "",
          homePage: spec.source.homePage ?? "",
          credentialSecret: spec.source.credentialSecret ?? "",
          autoBuild: Boolean(spec.source.autoBuild),
        })
      : emptySource,
    ports: (spec.ports ?? []).map((p) => ({ key: key++, name: p.name, port: p.port === 0 ? "" : String(p.port), expose: Boolean(p.expose) })),
    env: Object.entries(spec.env ?? {}).map(([n, v]) => ({ key: key++, name: n, value: v })),
    secretEnv: toRows(spec.secretEnv),
    secretFiles: toFileRows(spec.secretFiles),
    secretFilesPath: spec.secretFiles?.mountPath ?? "",
    volumes: toVolumeRows(spec.volumes),
  };
}

const envName = /^[A-Za-z_][A-Za-z0-9_]*$/;

// core/resource/build.go's grammar: no credentials, query or fragment in
// the URL, and nothing a shell would act on.
const httpsRepo = /^https:\/\/[A-Za-z0-9.-]+(:[0-9]{1,5})?(\/[A-Za-z0-9._~%+-]+)+\/?$/;
const sshRepo = /^ssh:\/\/([A-Za-z0-9._-]+@)?[A-Za-z0-9.-]+(:[0-9]{1,5})?(\/[A-Za-z0-9._~%+-]+)+\/?$/;
const scpLike = /^[A-Za-z0-9_][A-Za-z0-9._-]*@[A-Za-z0-9.-]+:[A-Za-z0-9._~%+-]+(\/[A-Za-z0-9._~%+-]+)*\/?$/;

/** An HTTPS or SSH repository URL the server accepts. */
export function repositoryOK(r: string): boolean {
  return r.length <= 2048 && (httpsRepo.test(r) || sshRepo.test(r) || scpLike.test(r));
}

/** Watching for new commits works over HTTPS only (auto-build reads the head over smart HTTP). */
export const isSSH = (r: string) => r !== "" && !r.trim().startsWith("https://");

export function branchOK(b: string): boolean {
  if (!/^[A-Za-z0-9._/-]{1,255}$/.test(b) || b.startsWith("-") || b.endsWith(".") || b.includes("..")) return false;
  return b.split("/").every((part) => part !== "" && !part.startsWith(".") && !part.endsWith(".lock"));
}

/** A relative path inside the repository: "." only for a directory, never leaving it. */
export function repoPathOK(p: string, dir: boolean): boolean {
  if (p === ".") return dir;
  if (p.length > 1024 || !/^[A-Za-z0-9._/-]+$/.test(p) || p.startsWith("/") || p.startsWith("-")) return false;
  const q = dir && p.endsWith("/") ? p.slice(0, -1) : p;
  return q.split("/").every((part) => part !== "" && part !== "." && part !== "..");
}

/**
 * The variables a Component's secret variable may not share a name with
 * (core/resource ValidateComponentSecretEnv): its plain variables and its
 * dependencies' address variables.
 */
export function takenBySpec(s: ComponentFormState, dependencyEnvs: string[]): Map<string, string> {
  const taken = new Map<string, string>();
  for (const e of s.env) if (e.name.trim() !== "") taken.set(e.name.trim(), "a plain environment variable");
  for (const d of dependencyEnvs) taken.set(d, "a dependency's address variable");
  return taken;
}

export function validate(s: ComponentFormState, { creating, dependencyEnvs = [] }: { creating: boolean; dependencyEnvs?: string[] }): FormErrors {
  const errors: FormErrors = {};
  if (creating) {
    const e = dnsLabelError(s.name.trim(), "name");
    if (e) errors.name = e;
  }
  if (s.from === "image") {
    if (s.image.trim() === "") errors.image = "Enter the image to run, for example nginx:1.27.";
  } else {
    const src = splitLink(s.source);
    const r = src.repository.trim();
    if (r === "") errors.repository = "Enter the Git repository's URL, for example https://github.com/org/app.git.";
    else if (!repositoryOK(r)) errors.repository = "Use a plain https:// or SSH URL, with no user name or password in it. A Secret holds those.";
    const b = src.branch.trim();
    if (b !== "" && !branchOK(b)) errors.branch = "That isn't a branch name Git allows.";
    const p = src.path.trim();
    if (p !== "" && !repoPathOK(p, true)) errors.path = "Use a relative path inside the repository, for example services/web.";
    const d = src.dockerfile.trim();
    const home = src.homePage.trim();
    if (s.from === "website") {
      if (home !== "" && (!repoPathOK(home, false) || /(^|\/)\./.test(home))) errors.homePage = "Use a relative path to a page, for example home.html.";
    } else if (d !== "" && !repoPathOK(d, false)) errors.dockerfile = "Use a relative path to a file, for example Dockerfile.";
  }
  const seen = new Set<string>();
  s.ports.forEach((p, i) => {
    const name = p.name.trim();
    if (!dnsLabel.test(name)) errors[`port-${i}-name`] = "Use a lowercase name like http or metrics.";
    else if (seen.has(name)) errors[`port-${i}-name`] = "Each port needs a different name.";
    seen.add(name);
    // Empty, on one port of an app built from source: the port its image says.
    if (s.from !== "image" && p.port.trim() === "" && !s.ports.some((x, j) => j < i && x.port.trim() === "")) return;
    const n = Number(p.port);
    if (!Number.isInteger(n) || n < 1 || n > 65535) errors[`port-${i}-port`] = "Enter a port from 1 to 65535.";
  });
  const seenEnv = new Set<string>();
  s.env.forEach((e, i) => {
    const name = e.name.trim();
    if (name === "" && e.value === "") return;
    if (!envName.test(name)) errors[`env-${i}-name`] = "Use letters, digits and underscores, not starting with a digit.";
    else if (seenEnv.has(name)) errors[`env-${i}-name`] = "This variable is already set above.";
    seenEnv.add(name);
  });
  for (const [env, msg] of Object.entries(listErrors(s.secretEnv, takenBySpec(s, dependencyEnvs)))) errors[`secretEnv-${env}`] = msg;
  const pathError = mountPathError(s.secretFilesPath.trim());
  if (pathError) errors["secretFiles-path"] = pathError;
  for (const [k, msg] of Object.entries(volumeErrors(s.volumes, secretsDirectory(s.secretFiles.length, s.secretFilesPath)))) errors[`volume-${k}`] = msg;
  if (s.volumes.length > 0 && s.ports.length === 0) errors["volume-ports"] = "An app with a volume needs at least one port.";
  return errors;
}
