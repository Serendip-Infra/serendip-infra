import { apiList } from "../api/client";
import type { BackupVault, Component, Deployment, Environment } from "../api/types";
import { ownerOf } from "../lib/pipeline";
import { vaultPath } from "../lib/volumes";
import { usePoll } from "./usePoll";

const enc = encodeURIComponent;

export interface SecretUse {
  key: string;
  name: string;
  to: string;
  /** Variables and files it's given as. */
  as: string;
  where: string;
}

/** What names a Secret: apps, everywhere or in one environment, and backup vaults. Only what the caller can read. */
export function useSecretUses(id: string): { list?: SecretUse[]; /** Each key apps ask for, and their names. */ asked?: Map<string, string[]>; error?: boolean } {
  const comps = usePoll((s) => apiList<Component>("/v1/components", s), 30_000, "secret-comps");
  const deps = usePoll((s) => apiList<Deployment>("/v1/deployments", s), 30_000, "secret-deps");
  const envs = usePoll((s) => apiList<Environment>("/v1/environments", s), 60_000, "secret-envs");
  const vaults = usePoll((s) => apiList<BackupVault>("/v1/backupvaults", s), 60_000, "secret-vaults");
  if (comps.error || deps.error || vaults.error) return { error: true };
  if (!comps.data || !deps.data || !vaults.data) return {};
  const given = (x: Pick<Component["spec"], "secretEnv" | "secretFiles"> | undefined) =>
    [...(x?.secretEnv ?? []).filter((e) => e.secret === id).map((e) => e.env), ...(x?.secretFiles?.files ?? []).filter((f) => f.secret === id).map((f) => `the file ${f.name}`)].join(", ");
  const asked = new Map<string, string[]>();
  const ask = (x: Pick<Component["spec"], "secretEnv" | "secretFiles"> | undefined, app: string) => {
    for (const e of [...(x?.secretEnv ?? []), ...(x?.secretFiles?.files ?? [])]) if (e.secret === id && !asked.get(e.key)?.includes(app)) asked.set(e.key, [...(asked.get(e.key) ?? []), app]);
  };
  const link = (c: Component) => `/applications/${enc(ownerOf(c.metadata, "Application") ?? "")}/components/${enc(c.metadata.id)}`;
  const list: SecretUse[] = [];
  for (const c of comps.data) {
    const as = given(c.spec);
    ask(c.spec, c.metadata.name);
    if (as) list.push({ key: c.metadata.id, name: c.metadata.name, to: link(c), as, where: "Every environment, unless one has its own" });
  }
  for (const d of deps.data) {
    const as = given(d.spec.overrides);
    const c = comps.data.find((x) => x.metadata.id === d.spec.component);
    ask(d.spec.overrides, c?.metadata.name ?? "An app");
    if (as && c) list.push({ key: d.metadata.id, name: c.metadata.name, to: link(c), as, where: `Only ${envs.data?.find((e) => e.metadata.id === ownerOf(d.metadata, "Environment"))?.metadata.name ?? "one environment"}` });
  }
  for (const v of vaults.data) {
    const as = [v.spec.accessKeySecretId === id && "the access key", v.spec.secretKeySecretId === id && "the secret key", v.spec.encryptionKeySecretId === id && "the encryption key"].filter(Boolean).join(", ");
    if (as) list.push({ key: v.metadata.id, name: `Backup vault ${v.metadata.name}`, to: vaultPath(v.metadata.id), as, where: "The platform" });
  }
  return { list, asked };
}
