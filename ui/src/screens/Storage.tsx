import { useState } from "react";
import { apiFetch, apiList } from "../api/client";
import type { Application, Approval, BackupConsistency, BackupPolicy, BackupPolicySpec, BackupVault, Component, Deployment, Environment, RecoveryPoint, Volume } from "../api/types";
import { ActionConfirm } from "../components/ActionConfirm";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { ConditionsTable, KeyValueList } from "../components/Data";
import { DeleteConfirm } from "../components/Delete";
import { SelectField, TextField } from "../components/Field";
import { Guarded } from "../components/Guarded";
import { Actions, More } from "../components/Menu";
import { RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { Expand } from "../components/Small";
import { EmptyState, LoadingState, Notice } from "../components/States";
import { StatusText } from "../components/Status";
import { Tabs } from "../components/Tabs";
import { usePermissions } from "../hooks/usePermissions";
import { useNow, usePoll } from "../hooks/usePoll";
import { projectPath } from "../lib/addresses";
import { accessPath, action, backupActions, permissionScope } from "../lib/permissions";
import { ownerOf } from "../lib/pipeline";
import { Link, navigate } from "../lib/router";
import { putSpec } from "../lib/specWrite";
import { formatAge } from "../lib/time";
import {
  sourceText,
  awaitingRestore,
  backupPath,
  backupWords,
  bytesText,
  capital,
  outageText,
  pointTime,
  pointWords,
  policyVolume,
  lossText,
  protectionText,
  restoreWords,
  scheduledCount,
  scheduleText,
  storageWords,
  timeZoneOK,
  vaultPath,
  vaultUsable,
  vaultWords,
  volumePath,
  weekdays,
} from "../lib/volumes";
import { VaultList } from "./BackupVaults";
import { scrollable } from "../lib/scrollable";

// Volumes, their backups and restores (spec 032). Loaded on demand. A
// volume's protection from losing a node and its backups are separate facts
// everywhere here (constitution 6).

const enc = encodeURIComponent;
const toApproval = (id: string | undefined, otherwise: string) => navigate(id ? `/approvals/${enc(id)}` : otherwise);

const When = ({ at, now }: { at: string; now: Date }) => (
  <time dateTime={at} title={at}>
    {formatAge(at, now)}
  </time>
);

/** The names of Components and Environments, for volumes and backups that hold IDs. One that's gone, or can't be read, shows its ID. */
export function useNames() {
  const comps = usePoll((s) => apiList<Component>("/v1/components", s), 60_000, "storage-comps");
  const envs = usePoll((s) => apiList<Environment>("/v1/environments", s), 60_000, "storage-envs");
  const comp = (id?: string) => comps.data?.find((c) => c.metadata.id === id);
  const env = (id?: string) => envs.data?.find((e) => e.metadata.id === id);
  return {
    comps: comps.data,
    envs: envs.data,
    env,
    compName: (id?: string) => comp(id)?.metadata.name ?? id ?? "",
    envName: (id?: string) => env(id)?.metadata.name ?? id ?? "",
    compLink: (id?: string) => {
      const c = comp(id);
      const app = c && ownerOf(c.metadata, "Application");
      return app ? <Link to={`/applications/${enc(app)}/components/${enc(c.metadata.id)}`}>{c.metadata.name}</Link> : <>{c?.metadata.name ?? id ?? ""}</>;
    },
  };
}
type Names = ReturnType<typeof useNames>;

/** Every volume, with the backups and the vaults, or those of one Project, in one environment or all of them. */
export function VolumesPage({ project, env, tab }: { project?: string; env?: string | undefined; tab: string }) {
  const current = tab === "backups" || (tab === "vaults" && !project) ? tab : "volumes";
  return (
    <>
      <PageHeader title="Volumes" />
      <Tabs
        label="Volume sections"
        base={project ? projectPath(project, "volumes") : "/volumes"}
        current={current}
        tabs={[{ id: "volumes", label: "Volumes" }, { id: "backups", label: "Backups" }, ...(project ? [] : [{ id: "vaults", label: "Backup vaults" }])]}
      />
      {current === "volumes" ? <VolumeList project={project} env={env} /> : current === "backups" ? <AllBackups project={project} env={env} /> : <VaultList />}
    </>
  );
}

function VolumeList({ project, env }: { project: string | undefined; env: string | undefined }) {
  const now = useNow();
  const names = useNames();
  const volumes = usePoll((s) => apiList<Volume>("/v1/volumes", s), 10_000, "volumes");
  if (volumes.error) return <RequestError error={volumes.error} what="volumes" />;
  if (!volumes.data || (project && !names.envs)) return <LoadingState what="volumes" />;
  const envOf = (v: Volume) => v.spec.environment ?? ownerOf(v.metadata, "Environment");
  const here = volumes.data.filter((v) => (env ? envOf(v) === env : !project || ownerOf(names.env(envOf(v))?.metadata ?? {}, "Project") === project));
  const apps = here.filter((v) => v.spec.component);
  const used = apps.filter((v) => v.status.attachedTo);
  const unattached = apps.filter((v) => !v.status.attachedTo);
  const other = here.filter((v) => !v.spec.component);
  // What's at stake, before the list: files that exist only once.
  const bare = apps.filter((v) => !v.status.lastBackup && !awaitingRestore(v));
  return (
    <>
      {here.length === 0 ? (
        <EmptyState title={env ? `No volumes in ${names.envName(env)}` : "No volumes yet"}>An app that keeps files declares one in its configuration, under Advanced.</EmptyState>
      ) : (
        bare.length > 0 && (
          <Notice>
            <p>{bare.length === 1 ? `${nameOf(bare[0]!)} has never been backed up.` : `${bare.length} volumes have never been backed up.`} If their files are lost, they can't be brought back.</p>
          </Notice>
        )
      )}
      {used.length > 0 && (
        <section className="section" aria-label="In use">
          <VolumeTable volumes={used} names={names} now={now} caption="Volumes in use" project={project} />
        </section>
      )}
      {unattached.length > 0 && (
        <section className="section" aria-labelledby="vols-unattached">
          <h2 id="vols-unattached" className="section-title">
            Not in use
          </h2>
          <p className="state-body">Their files are kept until someone deletes them. Deploying the app again uses them.</p>
          <VolumeTable volumes={unattached} names={names} now={now} caption="Volumes not in use" project={project} />
        </section>
      )}
      {other.length > 0 && (
        <section className="section" aria-labelledby="vols-other">
          <h2 id="vols-other" className="section-title">
            Made through the API
          </h2>
          <p className="state-body">No app can use these, and they can't be backed up.</p>
          <ul className="plain-list">
            {other.map((v) => (
              <li key={v.metadata.id}>
                <Link to={volumePath(v.metadata.id, project)}>{v.metadata.name}</Link>, {bytesText(v.spec.sizeBytes)}
              </li>
            ))}
          </ul>
        </section>
      )}
      <ApiEquivalent request={{ method: "GET", path: "/v1/volumes" }} />
    </>
  );
}

const nameOf = (v: Volume) => v.spec.name ?? v.metadata.name;
/** "20 MiB of 1 GiB", or only the size while nothing has measured it. */
const spaceText = (v: Volume) => (v.status.usage ? `${bytesText(v.status.usage.bytes)} of ${bytesText(v.spec.sizeBytes)}` : bytesText(v.spec.sizeBytes));

function VolumeTable({ volumes, names, now, caption, project }: { volumes: Volume[]; names: Names; now: Date; caption: string; project: string | undefined }) {
  return (
    <div className="table-wrap" ref={scrollable}>
      <table className="table">
        <caption className="visually-hidden">{caption}</caption>
        <thead>
          <tr>
            <th scope="col">Volume</th>
            <th scope="col">Space</th>
            <th scope="col">Backup</th>
            <th scope="col">If its machine is lost</th>
          </tr>
        </thead>
        <tbody>
          {volumes.map((v) => {
            const s = restoreBusy(v) ?? storageWords(v);
            const b = backupWords(v, now);
            return (
              <tr key={v.metadata.id}>
                <td>
                  <Link to={volumePath(v.metadata.id, project)}>{nameOf(v)}</Link>
                  <span className="cell-detail">
                    {names.compName(v.spec.component)} in {names.envName(v.spec.environment)}
                  </span>
                  {/* Working storage isn't news; anything else is. */}
                  {s.kind !== "ok" && <StatusText kind={s.kind}>{s.word}</StatusText>}
                </td>
                <td>{spaceText(v)}</td>
                <td>
                  <StatusText kind={b.kind}>{b.word}</StatusText>
                </td>
                <td>{lossText(v)}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

/** A restore that's running or failed says more than the storage does. */
function restoreBusy(v: Volume) {
  const r = restoreWords(v);
  return r && r.kind !== "ok" ? r : undefined;
}

function AllBackups({ project, env }: { project: string | undefined; env: string | undefined }) {
  const now = useNow();
  const names = useNames();
  const points = usePoll((s) => apiList<RecoveryPoint>("/v1/recoverypoints", s), 10_000, "backups");
  const volumes = usePoll((s) => apiList<Volume>("/v1/volumes", s), 30_000, "backups-volumes");
  const here = points.data?.filter((p) => (!project || ownerOf(p.metadata, "Project") === project) && (!env || p.spec.environment === env));
  return (
    <>
      {points.error ? (
        <RequestError error={points.error} what="backups" />
      ) : !here ? (
        <LoadingState what="backups" />
      ) : here.length === 0 ? (
        <EmptyState title="No backups yet">Open a volume to make one now, or on a schedule.</EmptyState>
      ) : (
        <>
          <p className="state-body">A backup stays when its volume or environment is deleted.</p>
          <BackupTable points={here} now={now} names={names} volumes={volumes.data} project={project} />
        </>
      )}
      <ApiEquivalent request={{ method: "GET", path: "/v1/recoverypoints" }} />
    </>
  );
}

/** BackupTable lists backups; with names it also says what each is a copy of. */
function BackupTable({ points, now, names, volumes, project }: { points: RecoveryPoint[]; now: Date; names?: Names; volumes?: Volume[] | undefined; project: string | undefined }) {
  return (
    <div className="table-wrap" ref={scrollable}>
      <table className="table">
        <caption className="visually-hidden">Backups</caption>
        <thead>
          <tr>
            <th scope="col">Taken</th>
            {names && <th scope="col">Of</th>}
            <th scope="col">Result</th>
            <th scope="col">Size</th>
          </tr>
        </thead>
        <tbody>
          {points.map((p) => {
            const w = pointWords(p);
            return (
              <tr key={p.metadata.id}>
                <td>
                  <Link to={backupPath(p.metadata.id, project)}>{new Date(pointTime(p)).toLocaleString()}</Link>
                  <span className="cell-detail">
                    {formatAge(pointTime(p), now)}, {p.spec.policy ? "on schedule" : `by ${p.status.requestedBy?.actor.replace(/^person:/, "") ?? "a person"}`}
                  </span>
                </td>
                {names && (
                  <td>
                    {p.spec.volumeName}
                    <span className="cell-detail">
                      {names.compName(p.spec.component)} in {names.envName(p.spec.environment)}
                      {volumes && !volumes.some((v) => v.metadata.id === p.spec.volume) && ". The volume is gone, or you can't see it"}
                    </span>
                  </td>
                )}
                <td>
                  <StatusText kind={w.kind}>{w.word}</StatusText>
                  {outageText(p) && <span className="cell-detail">App stopped for {outageText(p)}</span>}
                </td>
                <td>{p.status.phase === "Succeeded" ? bytesText(p.status.sizeBytes ?? 0) : ""}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

// ---- One volume ----

type VolumeOpen = "backup" | "restore" | "delete" | "policy" | "deletePolicy";

export function VolumeDetail({ id, project }: { id: string; project?: string }) {
  const now = useNow();
  const names = useNames();
  const volume = usePoll((s) => apiFetch<Volume>("GET", `/v1/volumes/${enc(id)}`, undefined, s), 3_000, `volume-${id}`);
  const points = usePoll((s) => apiList<RecoveryPoint>(`/v1/recoverypoints?volume=${enc(id)}`, s), 5_000, `volume-points-${id}`);
  const policies = usePoll((s) => apiList<BackupPolicy>("/v1/backuppolicies", s), 15_000, "policies");
  const vaults = usePoll((s) => apiList<BackupVault>("/v1/backupvaults", s), 15_000, "volume-vaults");
  const scope = { kind: "Volume", id };
  const access = usePermissions(scope);
  const [open, setOpen] = useState<VolumeOpen>();
  const list = project ? projectPath(project, "volumes") : "/volumes";

  if (volume.error) return <RequestError error={volume.error} what="volume" action={<Link to={list}>Back to volumes</Link>} />;
  if (!volume.data) return <LoadingState what="the volume" />;
  const v = volume.data;
  const forApp = Boolean(v.spec.component);
  const st = restoreBusy(v) ?? storageWords(v);
  const backup = backupWords(v, now);
  const restore = restoreWords(v);
  const policy = policies.data?.find((p) => policyVolume(p) === id);
  const close = () => setOpen(undefined);
  const no = (what: string) => `Your roles here don't allow ${what}.`;
  const may = (what: string, doing: string) => (access.can(what) ? undefined : access.can(what) === undefined ? "Checking your access…" : no(doing));

  return (
    <>
      <PageHeader
        crumbs={[{ label: "Volumes", to: list }]}
        title={v.metadata.name}
        status={
          <span role="status">
            <StatusText kind={st.kind}>{st.word}</StatusText>
          </span>
        }
        meta={
          forApp ? (
            <>
              {v.status.attachedTo ? "Files of " : awaitingRestore(v) ? "Being restored for " : "Not in use. Kept for "}
              {names.compLink(v.spec.component)} in {names.envName(v.spec.environment)}
            </>
          ) : (
            "Made through the API: no app can use it, and it can't be backed up."
          )
        }
        actions={
          <Actions
            main={
              forApp && (
                <Guarded allowed={access.can(action("RecoveryPoint", "write"))} label="Back up now" reason={no("backing this volume up")}>
                  <button type="button" className="button button--primary" onClick={() => setOpen("backup")}>
                    Back up now
                  </button>
                </Guarded>
              )
            }
            more={[
              ...(forApp ? [{ label: "Restore a backup", onSelect: () => setOpen("restore"), reason: may(backupActions.restoreOver, "replacing this volume's data") }] : []),
              { label: "Access control", to: accessPath(scope) },
              {
                label: "Delete volume",
                danger: true,
                onSelect: () => setOpen("delete"),
                reason: v.status.attachedTo ? "An app uses it. Remove the app from this environment, or the volume from its configuration, first." : may(action("Volume", "delete"), "deleting this volume"),
              },
            ]}
          />
        }
      />

      {open === "delete" && (
        <DeleteConfirm target={{ kind: "Volume", id, name: v.metadata.name }} cascade={policy !== undefined} note={policy ? "Its backup policy goes with it." : undefined} onDeleted={(a) => toApproval(a, list)} onCancel={close} />
      )}
      {open === "backup" && (
        <BackUpNow
          v={v}
          vaults={vaults.data}
          onDone={() => {
            close();
            points.refresh();
          }}
          onCancel={close}
        />
      )}
      {open === "restore" && <RestoreOver v={v} names={names} onCancel={close} />}

      <KeyValueList
        items={[
          ["Space", v.status.usage ? `${spaceText(v)}, measured ${formatAge(v.status.usage.measuredAt, now)}` : `${spaceText(v)}. How much is used isn't measured until a backup`],
          ...(forApp
            ? ([
                ["Backup", <StatusText kind={backup.kind}>{backup.word}</StatusText>],
                ["If its machine is lost", protectionText(v)],
              ] as Array<[string, React.ReactNode]>)
            : []),
          ...(restore && v.status.restore
            ? ([
                [
                  "Last restore",
                  <>
                    <StatusText kind={restore.kind}>{restore.word}</StatusText> From <Link to={backupPath(v.status.restore.recoveryPoint, project)}>this backup</Link>, <When at={v.status.restore.requestedAt} now={now} />
                    {v.status.restore.approval && (
                      <>
                        . <Link to={`/approvals/${enc(v.status.restore.approval)}`}>Its approval</Link>
                      </>
                    )}
                  </>,
                ],
              ] as Array<[string, React.ReactNode]>)
            : []),
        ]}
      />
      {v.status.sizeEnforced === false && <p className="field-hint">The size isn't a limit: files can grow past it and fill the machine's disk.</p>}

      {forApp && (
        <section className="section" aria-labelledby="vol-backups">
          <div className="card-head">
            <h2 id="vol-backups" className="section-title">
              Backups
            </h2>
            {!policies.error && policies.data && (
              <>
                <Guarded allowed={access.can(action("BackupPolicy", "write"))} label={policy ? "Change schedule" : "Back up on a schedule"} reason={no("changing its backup schedule")}>
                  <button type="button" className="button" onClick={() => setOpen("policy")}>
                    {policy ? "Change schedule" : "Back up on a schedule"}
                  </button>
                </Guarded>
                {policy && <More of="the schedule" items={[{ label: "Delete schedule", danger: true, onSelect: () => setOpen("deletePolicy"), reason: may(action("BackupPolicy", "delete"), "deleting its backup schedule") }]} />}
              </>
            )}
          </div>
          {policies.error ? <RequestError error={policies.error} what="the backup schedule" /> : policies.data && (policy ? <Schedule p={policy} vaults={vaults.data} now={now} /> : <p className="state-body">Not on a schedule: it's backed up only when someone asks.</p>)}
          {open === "policy" && (
            <PolicyForm
              v={v}
              policy={policy}
              vaults={vaults.data}
              scheduled={scheduledCount(points.data ?? [], id)}
              onDone={() => {
                close();
                policies.refresh();
              }}
              onCancel={close}
            />
          )}
          {open === "deletePolicy" && policy && (
            <DeleteConfirm
              target={{ kind: "BackupPolicy", id: policy.metadata.id, name: policy.metadata.name }}
              cascade={false}
              noun="backup schedule"
              note="Scheduled backups stop. The ones it made stay, and none expires any more."
              onDeleted={(a) => toApproval(a, volumePath(id, project))}
              onCancel={close}
            />
          )}
          {points.error ? (
            <RequestError error={points.error} what="backups" />
          ) : !points.data ? (
            <LoadingState what="backups" />
          ) : points.data.length === 0 ? (
            <Notice>None yet. If the machine's disk dies, these files are lost.</Notice>
          ) : (
            <BackupTable points={points.data} now={now} project={project} />
          )}
          <p className="field-hint">
            To hear when one fails or is late, add a rule under <Link to={project ? projectPath(project, "alerts") : "/alerts"}>Alerts</Link>.
          </p>
        </section>
      )}
      <div>
        <Expand title="Technical details">
          <KeyValueList
            items={[
              ...(forApp
                ? ([
                    ["Storage", v.spec.storage === "replicated" ? "Replicated: copies on different machines" : "Local: on one machine"],
                    [(v.status.nodes ?? []).length > 1 ? "Machines" : "Machine", (v.status.nodes ?? []).join(", ") || "Not placed yet"],
                  ] as Array<[string, React.ReactNode]>)
                : []),
              ["ID", <span className="mono">{id}</span>],
            ]}
          />
          <ConditionsTable conditions={v.status.conditions} now={now} />
        </Expand>
        <ApiEquivalent request={{ method: "GET", path: `/v1/volumes/${id}` }} />
      </div>
    </>
  );
}

/** The vaults a backup can go to. One that isn't ready is named with why, and can't be picked. */
export function VaultSelect({ id, vaults, value, onChange }: { id: string; vaults: BackupVault[] | undefined; value: string; onChange: (v: string) => void }) {
  if (!vaults) return <p className="field-hint">Loading backup vaults…</p>;
  const usable = vaults.filter((v) => vaultUsable(v) || v.metadata.id === value);
  const rest = vaults.filter((v) => !usable.includes(v));
  return (
    <>
      <SelectField
        id={id}
        label="Backup vault"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        options={[
          { value: "", label: "Choose a backup vault" },
          ...usable.map((v) => ({ value: v.metadata.id, label: v.metadata.name })),
          ...(value && !vaults.some((v) => v.metadata.id === value) ? [{ value, label: `Backup vault ${value}` }] : []),
        ]}
      />
      {rest.map((v) => (
        <p className="field-hint" key={v.metadata.id}>
          <Link to={vaultPath(v.metadata.id)}>{v.metadata.name}</Link> can't be used: {vaultWords(v).word}.
        </p>
      ))}
      {vaults.length === 0 && (
        <p className="field-hint">
          There's no backup vault yet. An Owner of the platform adds one under <Link to="/volumes?tab=vaults">Backup vaults</Link>.
        </p>
      )}
    </>
  );
}

/** What happens to the app during a copy. Nothing is picked for the person. */
function ConsistencyChoice({ name, value, onChange }: { name: string; value: BackupConsistency | ""; onChange: (c: BackupConsistency) => void }) {
  return (
    <fieldset>
      <legend>While the files are copied</legend>
      <label className="checkbox">
        <input type="radio" name={name} checked={value === "stop"} onChange={() => onChange("stop")} />
        Stop the app: a clean copy. The app is down until it ends, 30 minutes at most
      </label>
      <label className="checkbox">
        <input type="radio" name={name} checked={value === "live"} onChange={() => onChange("live")} />
        Keep the app running: no outage, but files may be caught half-written
      </label>
    </fieldset>
  );
}

const onlyUsable = (vaults: BackupVault[] | undefined) => {
  const u = (vaults ?? []).filter(vaultUsable);
  return u.length === 1 ? u[0]!.metadata.id : "";
};

function BackUpNow({ v, vaults, onDone, onCancel }: { v: Volume; vaults: BackupVault[] | undefined; onDone: () => void; onCancel: () => void }) {
  const [picked, setVault] = useState<string>();
  const vault = picked ?? onlyUsable(vaults);
  const [consistency, setConsistency] = useState<BackupConsistency | "">("");
  return (
    <ActionConfirm<RecoveryPoint>
      label="Back up now"
      request={{ method: "POST", path: `/v1/volumes/${v.metadata.id}/backups`, body: { vault, consistency } }}
      confirm="Back up now"
      busyLabel="Asking…"
      refusals
      disabled={!vault || !consistency}
      onDone={onDone}
      onCancel={onCancel}
    >
      <p>It stays until someone deletes it.</p>
      <VaultSelect id="backup-vault" vaults={vaults} value={vault} onChange={setVault} />
      <ConsistencyChoice name="backup-consistency" value={consistency} onChange={setConsistency} />
    </ActionConfirm>
  );
}

/** RestoreOver asks for an Approval that replaces the volume's data with a backup's. */
function RestoreOver({ v, names, onCancel }: { v: Volume; names: Names; onCancel: () => void }) {
  const all = usePoll((s) => apiList<RecoveryPoint>("/v1/recoverypoints", s), 15_000, "restore-points");
  const [point, setPoint] = useState("");
  const [reason, setReason] = useState("");
  const good = (all.data ?? []).filter((p) => p.status.phase === "Succeeded");
  const own = good.filter((p) => p.spec.volume === v.metadata.id);
  const others = good.filter((p) => p.spec.volume !== v.metadata.id);
  const label = (p: RecoveryPoint) => `${new Date(pointTime(p)).toLocaleString()}, ${bytesText(p.status.sizeBytes ?? 0)}${p.status.consistent ? "" : ", may be inconsistent"}`;
  const chosen = good.find((p) => p.metadata.id === point);
  return (
    <ActionConfirm<Approval>
      label="Restore a backup"
      request={{ method: "POST", path: "/v1/approvals", body: { action: { verb: "restore", target: { kind: "Volume", id: v.metadata.id }, recoveryPoint: point }, ...(reason.trim() ? { reason: reason.trim() } : {}) } }}
      confirm="Restore over this volume"
      busyLabel="Asking…"
      refusals
      disabled={!point}
      onDone={(a) => toApproval(a.metadata.id, volumePath(v.metadata.id))}
      onCancel={onCancel}
    >
      <p>
        All of {v.metadata.name}'s files are replaced with the backup's.{v.status.attachedTo ? " The app runs until the copy is whole, then restarts." : ""}
      </p>
      {all.error ? (
        <Notice tone="danger">The backups couldn't be read: {all.error.message}</Notice>
      ) : !all.data ? (
        <p className="field-hint">Loading backups…</p>
      ) : good.length === 0 ? (
        <p>There's no good backup you can see to restore.</p>
      ) : (
        <SelectField
          id="restore-point"
          label="Backup"
          value={point}
          onChange={(e) => setPoint(e.target.value)}
          options={[
            { value: "", label: "Choose a backup" },
            ...own.map((p) => ({ value: p.metadata.id, label: label(p) })),
            ...others.map((p) => ({ value: p.metadata.id, label: `Another volume's: ${p.spec.volumeName} of ${names.compName(p.spec.component)} in ${names.envName(p.spec.environment)}, ${label(p)}` })),
          ]}
        />
      )}
      {chosen && (
        <Notice>
          <p>
            Anything written after {new Date(pointTime(chosen)).toLocaleString()} is lost. {v.status.lastBackup ? `What's there now was last backed up ${new Date(v.status.lastBackup).toLocaleString()}.` : "What's there now was never backed up."}
          </p>
        </Notice>
      )}
      <TextField id="restore-reason" label="Reason" hint="Optional. Recorded with the approval." value={reason} maxLength={1024} onChange={(e) => setReason(e.target.value)} />
    </ActionConfirm>
  );
}

/** The schedule in a sentence, what's wrong with it, and the rest on request. */
function Schedule({ p, vaults, now }: { p: BackupPolicy; vaults: BackupVault[] | undefined; now: Date }) {
  const on = p.spec.enabled !== false;
  const ready = p.status.conditions?.find((c) => c.type === "Ready");
  return (
    <div>
      <p>{on ? scheduleText(p.spec.schedule) : <StatusText kind="warn">{`Off. It was: ${scheduleText(p.spec.schedule)}`}</StatusText>}</p>
      {on && ready && ready.status !== "True" && <StatusText kind={ready.status === "False" ? "error" : "progress"}>{ready.message || ready.reason || "Not ready"}</StatusText>}
      {p.status.missedAt && (
        <p>
          The backup due <When at={p.status.missedAt} now={now} /> was left out: Serendip wasn't running then.
        </p>
      )}
      <Expand title="About this schedule">
        <KeyValueList
          items={[
            [
              "Next",
              on && p.status.nextRun ? (
                <>
                  <time dateTime={p.status.nextRun}>{new Date(p.status.nextRun).toLocaleString()}</time> ({formatAge(p.status.nextRun, now)})
                </>
              ) : on ? (
                "Not worked out yet"
              ) : (
                "None while it's off"
              ),
            ],
            ["Keeps", `The newest ${p.spec.keep}. Ones asked for by hand stay`],
            ["During the copy", p.spec.consistency === "stop" ? "The app is stopped" : "The app keeps running, so files may be caught half-written"],
            ["Goes to", <Link to={vaultPath(p.spec.vault)}>{vaults?.find((v) => v.metadata.id === p.spec.vault)?.metadata.name ?? p.spec.vault}</Link>],
          ]}
        />
      </Expand>
    </div>
  );
}

/** The schedule the console recommends. It applies only once a person saves it. */
const recommended = { frequency: "daily" as const, at: "02:30", keep: "7" };

function PolicyForm({ v, policy, vaults, scheduled, onDone, onCancel }: { v: Volume; policy: BackupPolicy | undefined; vaults: BackupVault[] | undefined; scheduled: number; onDone: () => void; onCancel: () => void }) {
  // What the form opened: a scheduled run meanwhile changes only the status.
  const [opened] = useState(policy);
  const was = opened?.spec;
  const [pickedVault, setVault] = useState(was?.vault);
  const vault = pickedVault ?? onlyUsable(vaults);
  const [frequency, setFrequency] = useState(was?.schedule.frequency ?? recommended.frequency);
  const [weekday, setWeekday] = useState(was?.schedule.weekday ?? "sunday");
  const [at, setAt] = useState(was?.schedule.at ?? recommended.at);
  const [zone, setZone] = useState(was?.schedule.timeZone ?? Intl.DateTimeFormat().resolvedOptions().timeZone);
  const [keep, setKeep] = useState(was ? String(was.keep) : recommended.keep);
  const [consistency, setConsistency] = useState<BackupConsistency | "">(was?.consistency ?? "");
  const [enabled, setEnabled] = useState(was?.enabled !== false);

  const k = Number(keep);
  const keepError = keep.trim() === "" || !Number.isInteger(k) || k < 1 || k > 365 ? "A whole number, 1 to 365." : undefined;
  const zoneError = timeZoneOK(zone.trim()) ? undefined : "A time zone's name, such as Europe/Amsterdam or UTC.";
  const atError = /^([01]\d|2[0-3]):[0-5]\d$/.test(at) ? undefined : "A time of day, such as 02:30.";
  const spec = {
    vault,
    schedule: { frequency, ...(frequency === "weekly" ? { weekday } : {}), at, timeZone: zone.trim() },
    keep: k,
    consistency,
    ...(enabled ? {} : { enabled: false }),
  } as BackupPolicySpec;
  const path = opened ? `/v1/backuppolicies/${opened.metadata.id}` : "/v1/backuppolicies";
  const body = opened ? { ...opened, spec } : { metadata: { ownerRefs: [{ kind: "Volume", id: v.metadata.id }] }, spec };
  const expires = enabled && !keepError ? Math.max(0, scheduled - k) : 0;

  return (
    <ActionConfirm<BackupPolicy>
      label={opened ? "Change the backup schedule" : "Back up on a schedule"}
      request={{ method: opened ? "PUT" : "POST", path, body }}
      confirm="Save schedule"
      busyLabel="Saving…"
      refusals
      disabled={!vault || !consistency || Boolean(keepError || zoneError || atError)}
      {...(opened ? { send: () => putSpec<BackupPolicySpec, BackupPolicy>(path, opened, spec) } : {})}
      onDone={onDone}
      onCancel={onCancel}
    >
      {!opened && <p>Every day at {recommended.at}, keeping {recommended.keep}, is recommended. Nothing is scheduled until you save.</p>}
      <VaultSelect id="policy-vault" vaults={vaults} value={vault} onChange={setVault} />
      <div className="row">
        <SelectField
          id="policy-frequency"
          label="How often"
          value={frequency}
          onChange={(e) => setFrequency(e.target.value as "daily" | "weekly")}
          options={[
            { value: "daily", label: "Every day" },
            { value: "weekly", label: "Every week" },
          ]}
        />
        {frequency === "weekly" && <SelectField id="policy-weekday" label="Day" value={weekday} onChange={(e) => setWeekday(e.target.value)} options={weekdays.map((d) => ({ value: d, label: capital(d) }))} />}
        <TextField id="policy-at" label="Time" type="time" value={at} onChange={(e) => setAt(e.target.value)} {...(atError ? { error: atError } : {})} />
        <TextField id="policy-zone" label="Time zone" value={zone} onChange={(e) => setZone(e.target.value)} {...(zoneError ? { error: zoneError } : {})} />
      </div>
      <TextField
        id="policy-keep"
        label="Backups to keep"
        hint="Older scheduled ones are deleted. Ones asked for by hand don't count."
        inputMode="numeric"
        value={keep}
        onChange={(e) => setKeep(e.target.value)}
        {...(keepError ? { error: keepError } : {})}
      />
      {expires > 0 && (
        <Notice>
          <p>
            This volume has {scheduled} scheduled backups. Keeping {k} deletes the oldest {expires === 1 ? "one" : expires} soon after you save, and that can't be undone.
          </p>
        </Notice>
      )}
      <ConsistencyChoice name="policy-consistency" value={consistency} onChange={setConsistency} />
      <label className="checkbox">
        <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
        On. While it's off, no backup is made or deleted
      </label>
    </ActionConfirm>
  );
}

// ---- One backup ----

export function BackupDetail({ id, project }: { id: string; project?: string }) {
  const now = useNow();
  const names = useNames();
  const point = usePoll((s) => apiFetch<RecoveryPoint>("GET", `/v1/recoverypoints/${enc(id)}`, undefined, s), 5_000, `backup-${id}`);
  const volumes = usePoll((s) => apiList<Volume>("/v1/volumes", s), 15_000, "backup-volumes");
  const vaults = usePoll((s) => apiList<BackupVault>("/v1/backupvaults", s), 60_000, "backup-vaults");
  const access = usePermissions(permissionScope({ kind: "RecoveryPoint", id }, point.data?.metadata.ownerRefs));
  const [open, setOpen] = useState<"restore" | "delete">();
  const base = project ? projectPath(project, "volumes") : "/volumes";
  if (point.error) return <RequestError error={point.error} what="backup" action={<Link to={`${base}?tab=backups`}>Back to backups</Link>} />;
  if (!point.data) return <LoadingState what="the backup" />;
  const p = point.data;
  const w = pointWords(p);
  const good = p.status.phase === "Succeeded";
  const done = good || p.status.phase === "Failed";
  const canDelete = access.can(action("RecoveryPoint", "delete"));
  const source = volumes.data?.find((v) => v.metadata.id === p.spec.volume);
  return (
    <>
      <PageHeader
        crumbs={[
          { label: "Volumes", to: base },
          { label: "Backups", to: `${base}?tab=backups` },
        ]}
        title={p.metadata.name}
        status={
          <span role="status">
            <StatusText kind={w.kind}>{w.word}</StatusText>
          </span>
        }
        meta={
          <>
            Taken <When at={pointTime(p)} now={now} />, {p.spec.policy ? "on schedule" : `by ${p.status.requestedBy?.actor.replace(/^person:/, "") ?? "a person"}`}
          </>
        }
        actions={
          <Actions
            main={
              <Guarded allowed={good ? access.can(backupActions.restore) : false} label="Restore to a new volume" reason={good ? "Your roles here don't allow restoring this backup." : "Only a good backup can be restored."}>
                <button type="button" className="button button--primary" onClick={() => setOpen("restore")}>
                  Restore to a new volume
                </button>
              </Guarded>
            }
            more={[
              ...(source && good ? [{ label: "Restore over its volume", to: volumePath(source.metadata.id, project) }] : []),
              { label: "Delete backup", danger: true, onSelect: () => setOpen("delete"), reason: !done ? "It's still being made." : canDelete ? undefined : canDelete === undefined ? "Checking your access…" : "Your roles here don't allow deleting this backup." },
            ]}
          />
        }
      />
      {open === "delete" && (
        <DeleteConfirm
          target={{ kind: "RecoveryPoint", id, name: p.metadata.name }}
          cascade={false}
          noun="backup"
          note="It's deleted from its backup vault too, shortly after."
          onDeleted={(a) => toApproval(a, `${base}?tab=backups`)}
          onCancel={() => setOpen(undefined)}
        />
      )}
      {open === "restore" && <RestoreNew p={p} names={names} volumes={volumes.data} project={project} onCancel={() => setOpen(undefined)} />}

      <KeyValueList
        items={[
          ["Volume", source ? <Link to={volumePath(source.metadata.id, project)}>{source.metadata.name}</Link> : `${p.spec.volumeName ?? p.spec.volume}${volumes.data ? ". It's gone, or you can't see it" : ""}`],
          p.status.foundAt
            ? ["Came from", sourceText(p.status.source)]
            : [
                "App",
                <>
                  {names.compLink(p.spec.component)} in {names.envName(p.spec.environment)}
                </>,
              ],
          ...(good
            ? ([
                ["Size", `${bytesText(p.status.sizeBytes ?? 0)} in ${(p.status.files ?? 0).toLocaleString()} file${p.status.files === 1 ? "" : "s"}`],
                ["Files", p.status.consistent ? "Nothing could write during the copy" : p.status.consistent === undefined ? "It isn't known whether the app was stopped" : "The app ran during the copy, so some may be caught half-written"],
              ] as Array<[string, React.ReactNode]>)
            : []),
          ["App stopped for", p.status.foundAt ? "Not recorded in the vault" : (outageText(p) ?? "Not stopped")],
          ["Kept in", <Link to={vaultPath(p.spec.vault)}>{vaults.data?.find((v) => v.metadata.id === p.spec.vault)?.metadata.name ?? p.spec.vault}</Link>],
        ]}
      />
      <div>
        <Expand title="Technical details">
          <KeyValueList
            items={[
              ["Copy began", p.status.startedAt ? <time dateTime={p.status.startedAt}>{new Date(p.status.startedAt).toLocaleString()}</time> : "Not yet"],
              ...(good && !p.status.foundAt ? ([["The vault grew by", bytesText(p.status.addedBytes ?? 0)]] as Array<[string, React.ReactNode]>) : []),
              ["ID", <span className="mono">{id}</span>],
            ]}
          />
          <ConditionsTable conditions={p.status.conditions} now={now} />
        </Expand>
        <ApiEquivalent request={{ method: "GET", path: `/v1/recoverypoints/${id}` }} />
      </div>
    </>
  );
}

/** RestoreNew puts a backup's files into a volume that an app declares and doesn't have yet in an Environment. */
function RestoreNew({ p, names, volumes, project: here, onCancel }: { p: RecoveryPoint; names: Names; volumes: Volume[] | undefined; project: string | undefined; onCancel: () => void }) {
  const project = ownerOf(p.metadata, "Project");
  const apps = usePoll((s) => apiList<Application>("/v1/applications", s), 60_000, "restore-apps");
  const deployments = usePoll((s) => apiList<Deployment>("/v1/deployments", s), 15_000, "restore-deployments");
  const inProject = new Set((apps.data ?? []).filter((a) => ownerOf(a.metadata, "Project") === project).map((a) => a.metadata.id));
  const comps = (names.comps ?? []).filter((c) => inProject.has(ownerOf(c.metadata, "Application") ?? "") && (c.spec.volumes?.length ?? 0) > 0);
  const envs = (names.envs ?? []).filter((e) => ownerOf(e.metadata, "Project") === project);
  const [compId, setComp] = useState(p.spec.component ?? "");
  const [envId, setEnv] = useState(p.spec.environment ?? "");
  const [name, setName] = useState(p.spec.volumeName ?? "");

  // The backup's own Component or Environment may be gone: then nothing is picked.
  const comp = comps.find((c) => c.metadata.id === compId);
  const env = envs.find((e) => e.metadata.id === envId);
  const declared = comp?.spec.volumes?.some((v) => v.name === name) ? name : "";
  const taken = volumes?.find((v) => v.spec.component === compId && v.spec.environment === envId && v.spec.name === declared);
  const deployed = deployments.data?.some((d) => d.spec.component === compId && ownerOf(d.metadata, "Environment") === envId);
  const ready = apps.data && names.comps && names.envs;
  return (
    <ActionConfirm<Volume>
      label="Restore to a new volume"
      request={{ method: "POST", path: `/v1/recoverypoints/${p.metadata.id}/restore`, body: { component: comp?.metadata.id ?? "", environment: env?.metadata.id ?? "", name: declared } }}
      confirm="Restore to a new volume"
      busyLabel="Asking…"
      refusals
      disabled={!comp || !env || !declared || taken !== undefined}
      onDone={(v) => navigate(volumePath(v.metadata.id, here))}
      onCancel={onCancel}
    >
      <p>Its files go to an app in this project, in an environment where it has no such volume yet.</p>
      {!ready ? (
        <p className="field-hint">Loading where it can go…</p>
      ) : (
        <>
          <SelectField id="restore-comp" label="App" value={comp ? compId : ""} onChange={(e) => setComp(e.target.value)} options={[{ value: "", label: "Choose an app with a volume" }, ...comps.map((c) => ({ value: c.metadata.id, label: c.metadata.name }))]} />
          <SelectField id="restore-env" label="Environment" value={env ? envId : ""} onChange={(e) => setEnv(e.target.value)} options={[{ value: "", label: "Choose an environment" }, ...envs.map((e) => ({ value: e.metadata.id, label: e.metadata.name }))]} />
          <SelectField id="restore-name" label="Volume" value={declared} onChange={(e) => setName(e.target.value)} options={[{ value: "", label: "Choose a volume" }, ...(comp?.spec.volumes ?? []).map((v) => ({ value: v.name, label: `${v.name}, at ${v.mountPath}` }))]} />
          {comps.length === 0 && <p className="field-hint">No app you can see in this project declares a volume. Add one to its configuration first.</p>}
        </>
      )}
      {taken && (
        <Notice>
          <p>
            {names.compName(compId)} has this volume in {names.envName(envId)} already. To replace its files, restore over it from <Link to={volumePath(taken.metadata.id, here)}>its page</Link>.
          </p>
        </Notice>
      )}
      {comp && env && declared && !taken && deployed === false && (
        <Notice>
          <p>
            {names.compName(compId)} isn't deployed to {names.envName(envId)}, so the restore waits until it is.
          </p>
        </Notice>
      )}
    </ActionConfirm>
  );
}
