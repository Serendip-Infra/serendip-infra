import { useState, type ReactNode } from "react";
import { apiFetch, apiList } from "../api/client";
import type { Application, BackupVault, Component, Condition, Deployment, Environment, OwnerRef, Project, Secret, SecretsStatus, ValueWriter } from "../api/types";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { ConditionsTable, KeyValueList } from "../components/Data";
import { DeleteConfirm } from "../components/Delete";
import { Guarded } from "../components/Guarded";
import { Icon } from "../components/Icon";
import { Actions } from "../components/Menu";
import { NeedsOfficer, NewSecret, RenameSecret, SetValue, useMaySecret, type SecretOwner } from "../components/NewSecret";
import { RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { Expand } from "../components/Small";
import { EmptyState, LoadingState, Notice } from "../components/States";
import { conditionKind, findCondition, StatusText } from "../components/Status";
import { usePermissions } from "../hooks/usePermissions";
import { usePoll, useNow } from "../hooks/usePoll";
import { applicationPath, projectPath, secretPath } from "../lib/addresses";
import { action } from "../lib/permissions";
import { writeValue } from "../lib/secretValue";
import { ownerOf } from "../lib/pipeline";
import { Link, navigate } from "../lib/router";
import { formatAge } from "../lib/time";
import { vaultPath } from "../lib/volumes";
import { SecretAccessLog } from "./SecretAccessLog";
import { scrollable } from "../lib/scrollable";

// Secrets (spec 019; a Project's and one Secret's own pages, spec 035 T015):
// what exists, where it belongs, whether its value is stored, what uses it.
// Values can be set, and are never read or shown (ui/CLAUDE.md).

const enc = encodeURIComponent;

/** Whether the Secrets capability holds a value for it ("Reachable"). */
export function ValueStatus({ conditions }: { conditions: Condition[] | undefined }) {
  const c = findCondition(conditions, "Reachable");
  const kind = conditionKind(c);
  const word = !c ? "Not checked yet" : kind === "ok" ? "Value stored" : kind === "progress" ? "Checking" : kind === "error" ? "Failed" : "No value";
  return <StatusText kind={c ? kind : "unknown"}>{word}</StatusText>;
}

/**
 * Who wrote the current value (spec 036). An app's write is noticed by its
 * new version; which app is known only with the audit on, and without it
 * "an app" is inferred, which the page says.
 */
function WrittenBy({ by }: { by: ValueWriter }) {
  if (by.type === "serendip") return <>through Serendip</>;
  if (by.principalId) {
    return (
      <>
        by an app,{" "}
        <span className="mono" translate="no">
          {by.principalId}
        </span>
      </>
    );
  }
  return <>by an app (inferred: it was written outside Serendip)</>;
}

/** What a Secret belongs to, linked. */
function Owner({ owner, apps, projects }: { owner: OwnerRef | undefined; apps: Application[] | undefined; projects: Project[] | undefined }) {
  if (!owner) return <>The platform</>;
  if (owner.kind === "Application") {
    const a = apps?.find((x) => x.metadata.id === owner.id);
    const project = a && ownerOf(a.metadata, "Project");
    return <Link to={project ? applicationPath(project, owner.id) : `/applications/${enc(owner.id)}`}>{a?.metadata.name ?? owner.id}</Link>;
  }
  if (owner.kind === "Project") {
    const name = projects?.find((p) => p.metadata.id === owner.id)?.metadata.name;
    return <Link to={projectPath(owner.id)}>{`Project ${name ?? owner.id}`}</Link>;
  }
  return <span className="mono">{`${owner.kind} ${owner.id}`}</span>;
}

/**
 * EncryptionBanner says whether the cluster encrypts at rest the copies of
 * values delivered to workloads (spec 026 plan decision 9). Unknown is
 * said as unknown, never as on or off (constitution 6). The status is read
 * at the root, so a caller who can't read it there sees nothing here.
 */
export function EncryptionBanner({ warnOnly = false }: { /** Good news stays off the page: a list says only what's wrong. */ warnOnly?: boolean }) {
  const status = usePoll((s) => apiFetch<SecretsStatus>("GET", "/v1/secrets/status", undefined, s), 60_000, "secrets-status");
  const st = status.data;
  if (!st) return null;
  const why = st.message ? ` ${st.message.charAt(0).toUpperCase()}${st.message.slice(1)}.` : "";
  if (st.encryptionAtRest === "on") {
    return warnOnly ? null : <p className="state-body">Values given to apps are encrypted at rest in the cluster, with a key on the same disk.</p>;
  }
  if (st.encryptionAtRest === "off") {
    return <Notice>Values given to apps sit unencrypted in the cluster's store. The operations guide says how to encrypt them.</Notice>;
  }
  return <Notice>It isn't known whether the cluster encrypts secrets at rest. Treat values given to apps as unencrypted there.{warnOnly ? "" : why}</Notice>;
}

/** The Secrets of an Application, of a Project and everything in it, or all of them. */
export function SecretList({ project, application }: { project?: string | undefined; application?: string | undefined }) {
  const now = useNow();
  const path = application ? `/v1/secrets?ownerId=${enc(application)}` : "/v1/secrets";
  const secrets = usePoll((s) => apiList<Secret>(path, s), 15_000, `secrets-${application ?? ""}`);
  const apps = usePoll((s) => apiList<Application>("/v1/applications", s), 60_000, "secrets-apps");
  const projects = usePoll((s) => apiList<Project>("/v1/projects", s), 60_000, "secrets-projects");
  // A Project's own, and those of its applications.
  const owners = project && !application ? new Set([project, ...(apps.data ?? []).filter((a) => ownerOf(a.metadata, "Project") === project).map((a) => a.metadata.id)]) : undefined;
  const list = owners && !apps.data && !apps.error ? undefined : secrets.data?.filter((s) => !owners || s.metadata.ownerRefs?.some((o) => owners.has(o.id)));
  const owner: SecretOwner = application ? { kind: "Application", id: application } : project ? { kind: "Project", id: project } : undefined;
  const may = useMaySecret(owner ?? {});
  const [creating, setCreating] = useState(false);
  const here = application ? "this group" : project ? "this project" : "Serendip";

  return (
    <>
      <PageHeader
        title="Secrets"
        meta="Values are never shown."
        actions={
          <>
            <Guarded allowed={may.create} label="New secret" reason="Your roles here don't allow creating a secret.">
              <button type="button" className="button button--primary" onClick={() => setCreating(true)}>
                <Icon name="plus" /> New secret
              </button>
            </Guarded>
            {!project && (
              <Link className="button" to="/settings/secrets">
                Secrets settings
              </Link>
            )}
          </>
        }
      />
      {creating && (
        <NewSecret
          owner={owner}
          withValue={may.setValue !== false}
          onDone={(s) => {
            setCreating(false);
            navigate(secretPath(s.metadata.id, project));
          }}
          onCancel={() => setCreating(false)}
        />
      )}
      <EncryptionBanner warnOnly />
      {secrets.error ? (
        <RequestError error={secrets.error} what="secrets" />
      ) : !list ? (
        <LoadingState what="secrets" />
      ) : list.length === 0 ? (
        <EmptyState title={`No secrets in ${here}`}>
          A password or key an app needs.
        </EmptyState>
      ) : (
        <div className="table-wrap" ref={scrollable}>
          <table className="table">
            <caption className="visually-hidden">Secrets</caption>
            <thead>
              <tr>
                <th scope="col">Name</th>
                {!application && <th scope="col">Belongs to</th>}
                <th scope="col">Value</th>
                <th scope="col">Value changed</th>
              </tr>
            </thead>
            <tbody>
              {list.map((s) => (
                <tr key={s.metadata.id}>
                  <td>
                    <Link to={secretPath(s.metadata.id, project)}>{s.metadata.name}</Link>
                    <span className="cell-detail mono" translate="no">
                      {s.spec.path}
                    </span>
                  </td>
                  {!application && (
                    <td>
                      <Owner owner={s.metadata.ownerRefs?.[0]} apps={apps.data} projects={projects.data} />
                    </td>
                  )}
                  <td>
                    <ValueStatus conditions={s.status.conditions} />
                  </td>
                  <td>{s.status.lastSyncedAt ? <When at={s.status.lastSyncedAt} now={now} /> : "Not known"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <ApiEquivalent request={{ method: "GET", path }} />
    </>
  );
}

const When = ({ at, now }: { at: string; now: Date }) => (
  <time dateTime={at} title={at}>
    {formatAge(at, now)}
  </time>
);

/** One Secret's pages: its overview, what uses it, and who read its value. */
export function SecretPage({ id, project, section }: { id: string; project: string | undefined; section: "" | "uses" | "reads" }) {
  const list = `${project ? projectPath(project) : ""}/secrets`;
  const secret = usePoll((s) => apiFetch<Secret>("GET", `/v1/secrets/${enc(id)}`, undefined, s), 10_000, `secret-${id}`);
  if (secret.error) return <RequestError error={secret.error} what="secret" action={<Link to={list}>Back to secrets</Link>} />;
  if (!secret.data) return <LoadingState what="the secret" />;
  const s = secret.data;
  const crumbs = [
    { label: "Secrets", to: list },
    { label: s.metadata.name, to: secretPath(id, project) },
  ];
  if (section === "uses") return <Uses id={id} crumbs={crumbs} />;
  if (section === "reads")
    return (
      <>
        <PageHeader crumbs={crumbs} title="Reads" meta="Who read or wrote the value in the secrets store. Never the value itself." />
        <SecretAccessLog id={id} />
      </>
    );
  return <SecretOverview s={s} list={list} project={project} onRenamed={secret.refresh} />;
}

function SecretOverview({ s, list, project, onRenamed }: { s: Secret; list: string; project: string | undefined; onRenamed: () => void }) {
  const now = useNow();
  const id = s.metadata.id;
  const apps = usePoll((sig) => apiList<Application>("/v1/applications", sig), 60_000, "secret-apps");
  const projects = usePoll((sig) => apiList<Project>("/v1/projects", sig), 60_000, "secret-projects");
  const uses = useUses(id);
  const { can } = usePermissions({ kind: "Secret", id });
  const canDelete = can(action("Secret", "delete"));
  const canRename = can(action("Secret", "write"));
  const canSet = can(writeValue, true);
  const [setting, setSetting] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [renaming, setRenaming] = useState(false);
  const reachable = findCondition(s.status.conditions, "Reachable");
  const stored = reachable?.status === "True";
  const set = stored ? "Replace value" : "Set value";
  const using = [...new Set(uses.list?.map((u) => u.name))];

  return (
    <>
      <PageHeader
        crumbs={[{ label: "Secrets", to: list }]}
        title={s.metadata.name}
        status={
          <span role="status">
            <ValueStatus conditions={s.status.conditions} />
          </span>
        }
        meta="The value is never shown."
        actions={<Actions main={<button type="button" className={stored ? "button" : "button button--primary"} disabled={!canSet || (!uses.list && !uses.error)} onClick={() => setSetting(true)}>{set}</button>} more={[{ label: "Rename secret", onSelect: () => setRenaming(true), reason: canRename ? undefined : canRename === undefined ? "Checking your access…" : "Your roles here don't allow renaming this secret." }, { label: "Delete secret", danger: true, onSelect: () => setDeleting(true), reason: canDelete ? undefined : canDelete === undefined ? "Checking your access…" : "Your roles here don't allow deleting this secret." }]} />}
      />
      {canSet === false && <NeedsOfficer scope={{ kind: "Secret", id }} />}
      {setting && <SetValue secret={s} stored={stored} asked={uses.asked ?? new Map()} onDone={() => setSetting(false)} onCancel={() => setSetting(false)} />}
      {renaming && (
        <RenameSecret
          secret={s}
          onDone={() => {
            setRenaming(false);
            onRenamed();
          }}
          onCancel={() => setRenaming(false)}
        />
      )}
      {deleting && (
        <DeleteConfirm
          target={{ kind: "Secret", id, name: s.metadata.name }}
          cascade={false}
          warning={using.length > 0 && <p>{`${using.slice(0, 5).join(", ")}${using.length > 5 ? " and more" : ""} ${using.length === 1 ? "uses" : "use"} it.`}</p>}
          onDeleted={(approval) => navigate(approval ? `/approvals/${enc(approval)}` : list)}
          onCancel={() => setDeleting(false)}
        />
      )}
      {reachable?.status === "False" && reachable.message && <Notice>{`${reachable.message.charAt(0).toUpperCase()}${reachable.message.slice(1)}.`}</Notice>}

      <KeyValueList
        items={[
          ["Belongs to", <Owner owner={s.metadata.ownerRefs?.[0]} apps={apps.data} projects={projects.data} />],
          [
            "Value changed",
            s.status.lastSyncedAt ? (
              <>
                <When at={s.status.lastSyncedAt} now={now} />
                {s.status.lastWrittenBy && (
                  <>
                    , <WrittenBy by={s.status.lastWrittenBy} />
                  </>
                )}
              </>
            ) : (
              "Not known"
            ),
          ],
          [
            "Used by",
            !uses.list ? (
              uses.error ? "Couldn't be read" : "Looking…"
            ) : uses.list.length === 0 ? (
              "Nothing you can see"
            ) : (
              <Link to={secretPath(id, project, "uses")}>{using.length <= 3 ? using.join(", ") : `${using.length} apps and vaults`}</Link>
            ),
          ],
        ]}
      />
      <div>
        <Expand title="Technical details">
          <KeyValueList
            items={[
              ["Name in apps", <Mono>{s.spec.path}</Mono>],
              ...(s.status.providerPath ? ([["Path in the secrets store", <Mono>{s.status.providerPath}</Mono>]] as Array<[string, ReactNode]>) : []),
              ["ID", <Mono>{id}</Mono>],
            ]}
          />
          {s.status.providerPath && <p className="field-hint">An app with its own identity and a Secrets role here can read the value at that path itself.</p>}
          <ConditionsTable conditions={s.status.conditions} now={now} />
        </Expand>
        <ApiEquivalent request={{ method: "GET", path: `/v1/secrets/${id}` }} />
      </div>
    </>
  );
}

const Mono = ({ children }: { children: ReactNode }) => (
  <span className="mono" translate="no">
    {children}
  </span>
);

interface Use {
  key: string;
  name: string;
  to: string;
  /** Variables and files it's given as. */
  as: string;
  where: string;
}

/** What names a Secret: apps, everywhere or in one environment, and backup vaults. Only what the caller can read. */
function useUses(id: string): { list?: Use[]; /** Each key apps ask for, and their names. */ asked?: Map<string, string[]>; error?: boolean } {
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
  const list: Use[] = [];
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

function Uses({ id, crumbs }: { id: string; crumbs: Array<{ label: string; to: string }> }) {
  const { list, error } = useUses(id);
  return (
    <>
      <PageHeader crumbs={crumbs} title="Used by" meta="Apps and backup vaults you can see. A platform setting, such as email, may use it too." />
      {error ? (
        <Notice tone="danger">What uses it couldn't be read. Reload the page to try again.</Notice>
      ) : !list ? (
        <LoadingState what="what uses it" />
      ) : list.length === 0 ? (
        <EmptyState title="Nothing you can see uses it">An app names it in its configuration, as a variable or a file.</EmptyState>
      ) : (
        <div className="table-wrap" ref={scrollable}>
          <table className="table">
            <caption className="visually-hidden">What uses it</caption>
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">Given as</th>
                <th scope="col">Where</th>
              </tr>
            </thead>
            <tbody>
              {list.map((u) => (
                <tr key={u.key}>
                  <td>
                    <Link to={u.to}>{u.name}</Link>
                  </td>
                  <td>{u.as}</td>
                  <td>{u.where}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  );
}
