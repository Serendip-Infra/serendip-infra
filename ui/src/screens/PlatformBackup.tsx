import { useState, type ReactNode } from "react";
import { ApiError, apiFetch, apiList } from "../api/client";
import type {
  AvailabilityAnswer,
  BackupVault,
  PlatformBackupPolicy,
  PlatformBackupPolicySpec,
  PlatformRecoveryPoint,
  RecoveryKitCreated,
  RestoreReview,
  ReviewRef,
  VolumeChoice,
} from "../api/types";
import { ActionConfirm } from "../components/ActionConfirm";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { ConditionsTable, KeyValueList } from "../components/Data";
import { DeleteConfirm } from "../components/Delete";
import { SelectField, TextField } from "../components/Field";
import { Guarded } from "../components/Guarded";
import { RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { EmptyState, LoadingState, Notice } from "../components/States";
import { StatusText } from "../components/Status";
import { usePermissions, type Access } from "../hooks/usePermissions";
import { useNow, usePoll } from "../hooks/usePoll";
import { platformBackupActions as pba } from "../lib/permissions";
import {
  actorName,
  choiceWords,
  healthWords,
  imageWords,
  initialChoice,
  kitState,
  kitWords,
  lastStop,
  maxStopText,
  platformBackupPath,
  platformPointPath,
  platformPointWords,
  pointBytes,
  pointDone,
  pointTime,
  recommendedPlatform,
  resumedEvent,
  scheduledGood,
  secondsText,
  stopText,
} from "../lib/platformbackup";
import { Link, navigate } from "../lib/router";
import { putSpec } from "../lib/specWrite";
import { formatAge } from "../lib/time";
import { bytesText, capital, scheduleText, timeZoneOK, vaultPath, volumePath, weekdays } from "../lib/volumes";
import { UpdatedLine } from "./common";
import { useNames, VaultSelect } from "./Storage";

// Serendip's own backup (spec 038; Azure: Backup of the platform's own
// state has no direct analogue, so it follows a Recovery Services vault's
// policy and items). The policy is one per install, at "/". The recovery
// kit is in one answer only, and lives only in KitSection's state until the
// person is done with it. Restoring is `serendipd restore` on the new
// machine (ADR 0032); the console shows the review and the resume after it.

const enc = encodeURIComponent;
const policyPath = "/v1/platformbackup/policy";
const backupsPath = "/v1/platformbackup/backups";
const ownerOnly = "Only an Owner of the whole platform may do this.";
const crumbs = [{ label: "Platform", to: "/platform" }];

const when = (iso: string, now: Date) => (
  <>
    <time dateTime={iso}>{new Date(iso).toLocaleString()}</time> ({formatAge(iso, now)})
  </>
);

/** The policy, or null when there's none (404). */
function readPolicy(s: AbortSignal) {
  return apiFetch<PlatformBackupPolicy>("GET", policyPath, undefined, s).catch((err: unknown) => {
    if (err instanceof ApiError && err.status === 404) return null;
    throw err;
  });
}

/** PlatformBackupPage: Platform › Serendip's own backup. */
export function PlatformBackupPage() {
  const now = useNow();
  const policy = usePoll(readPolicy, 10_000, "pb-policy");
  const points = usePoll((s) => apiList<PlatformRecoveryPoint>(backupsPath, s), 5_000, "pb-points");
  const avail = usePoll((s) => apiFetch<AvailabilityAnswer>("GET", "/v1/availability", undefined, s), 30_000, "pb-health");
  const vaults = usePoll((s) => apiList<BackupVault>("/v1/backupvaults", s), 60_000, "pb-vaults");
  const root = usePermissions({});
  const [open, setOpen] = useState<"edit" | "delete">();
  const health = avail.data?.platformBackup;
  const h = healthWords(health);
  const p = policy.data ?? undefined;
  const list = points.data ?? [];
  const refresh = () => {
    policy.refresh();
    points.refresh();
    avail.refresh();
  };
  return (
    <>
      <PageHeader
        crumbs={crumbs}
        title="Serendip's own backup"
        status={
          <span role="status">
            <StatusText kind={h.kind}>{h.word}</StatusText>
          </span>
        }
        meta={<UpdatedLine at={policy.updatedAt} now={now} />}
      />
      <p className="state-body">
        Everything Serendip needs to come back on a new machine: its store, the Secrets' values, the people who sign in and their roles. Apps' volumes have their own backups, under{" "}
        <Link to="/volumes?tab=backups">Volumes</Link>.
      </p>
      <Notice>
        <p>Whoever holds the vault's files and the recovery kit can read every Secret. Keep the kit where only the platform's Owners can reach it.</p>
      </Notice>
      {health && (
        <p>
          {health.lastGood ? <>Last good backup: {when(health.lastGood, now)}.</> : "Never backed up."}
          {health.nextRun && <> Next: {when(health.nextRun, now)}.</>}
        </p>
      )}

      <section className="section" aria-labelledby="pb-policy">
        <h2 id="pb-policy" className="section-title">
          Schedule
        </h2>
        {policy.error ? (
          <RequestError error={policy.error} what="the platform backup policy" />
        ) : policy.data === undefined ? (
          <LoadingState what="the platform backup policy" />
        ) : !p ? (
          <p className="state-body">Not set up: nothing backs Serendip up. If this machine is lost, its people, roles and Secrets are lost with it.</p>
        ) : (
          <PolicyFacts p={p} vaults={vaults.data} now={now} />
        )}
        {policy.data !== undefined && !open && (
          <div className="form-actions">
            <Guarded allowed={root.can(pba.policyWrite)} label={p ? "Change schedule" : "Set up platform backups"} reason={ownerOnly}>
              <button type="button" className={p ? "button" : "button button--primary"} onClick={() => setOpen("edit")}>
                {p ? "Change schedule" : "Set up platform backups"}
              </button>
            </Guarded>
            {p && (
              <Guarded allowed={root.can(pba.policyDelete)} label="Delete policy" reason={ownerOnly}>
                <button type="button" className="button" onClick={() => setOpen("delete")}>
                  Delete policy
                </button>
              </Guarded>
            )}
          </div>
        )}
        {open === "edit" && (
          <PolicyForm
            policy={p}
            vaults={vaults.data}
            points={list}
            onDone={() => {
              setOpen(undefined);
              refresh();
            }}
            onCancel={() => setOpen(undefined)}
          />
        )}
        {open === "delete" && p && (
          <DeleteConfirm
            target={{ kind: "PlatformBackupPolicy", id: p.metadata.id, name: p.metadata.name }}
            cascade={false}
            noun="platform backup policy"
            path={policyPath}
            note="No more platform backups are made, by schedule or by hand. Those already made stay, in the vault and in the list below."
            onDeleted={(a) => (a ? navigate(`/approvals/${enc(a)}`) : (setOpen(undefined), refresh()))}
            onCancel={() => setOpen(undefined)}
          />
        )}
      </section>

      {p && <KitSection policy={p} state={kitState(p, health)} access={root} now={now} onChanged={refresh} />}

      <section className="section" aria-labelledby="pb-backups">
        <div className="pipeline-head">
          <h2 id="pb-backups" className="section-title">
            Backups
          </h2>
        </div>
        {p && <BackUpNow policy={p} points={list} access={root} onDone={refresh} />}
        {points.error ? (
          <RequestError error={points.error} what="platform backups" />
        ) : !points.data ? (
          <LoadingState what="platform backups" />
        ) : list.length === 0 ? (
          <EmptyState title="No platform backups">Once the recovery kit is saved, one can be made now or on the schedule.</EmptyState>
        ) : (
          <BackupTable points={list} now={now} />
        )}
      </section>
      <ApiEquivalent request={{ method: "GET", path: policyPath }} />
    </>
  );
}

function PolicyFacts({ p, vaults, now }: { p: PlatformBackupPolicy; vaults: BackupVault[] | undefined; now: Date }) {
  const on = p.spec.enabled !== false;
  const vault = vaults?.find((v) => v.metadata.id === p.spec.vault);
  return (
    <>
      <KeyValueList
        items={[
          ["Schedule", on ? scheduleText(p.spec.schedule) : `Off. It was: ${scheduleText(p.spec.schedule)}`],
          ["Next run", on && p.status.nextRun ? when(p.status.nextRun, now) : on ? (p.status.kit ? "Not worked out yet" : "None until the recovery kit is saved") : "None while it's off"],
          ...(p.status.missedAt ? [["Left out", <>The backup due {when(p.status.missedAt, now)}: Serendip wasn't running then</>] as [string, ReactNode]] : []),
          ["Keeps", `The newest ${p.spec.keep} scheduled backup${p.spec.keep === 1 ? "" : "s"}. Ones made by hand stay`],
          ["Backup vault", <Link to={vaultPath(p.spec.vault)}>{vault?.metadata.name ?? p.spec.vault}</Link>],
          ...(p.status.savedBy ? [["Saved by", actorName(p.status.savedBy.actor)] as [string, ReactNode]] : []),
        ]}
      />
      <ConditionsTable conditions={p.status.conditions} now={now} />
    </>
  );
}

/** OutageNote: what each backup costs, measured here when it has been, before anyone turns a schedule on. */
function OutageNote({ points }: { points: PlatformRecoveryPoint[] }) {
  const last = lastStop(points);
  return (
    <p>
      During each backup, sign-in and Secrets stop while their files are copied. Apps that are already running keep serving.{" "}
      {last ? (
        <>
          The last backup here stopped them for {secondsText(last.seconds)} (<Link to={platformPointPath(last.point.metadata.id)}>{last.point.metadata.name}</Link>).
        </>
      ) : (
        "It hasn't been measured on this machine yet: a backup made by hand measures it. On a test machine it took about 12 s."
      )}{" "}
      Past {maxStopText} the backup fails and both start again.
    </p>
  );
}

export function PolicyForm({ policy, vaults, points, onDone, onCancel }: { policy: PlatformBackupPolicy | undefined; vaults: BackupVault[] | undefined; points: PlatformRecoveryPoint[]; onDone: () => void; onCancel: () => void }) {
  // What the form opened: a scheduled run meanwhile changes only the status.
  const [opened] = useState(policy);
  const was = opened?.spec;
  const [vault, setVault] = useState(was?.vault ?? "");
  const [frequency, setFrequency] = useState(was?.schedule.frequency ?? recommendedPlatform.frequency);
  const [weekday, setWeekday] = useState(was?.schedule.weekday ?? "sunday");
  const [at, setAt] = useState(was?.schedule.at ?? recommendedPlatform.at);
  const [zone, setZone] = useState(was?.schedule.timeZone ?? Intl.DateTimeFormat().resolvedOptions().timeZone);
  const [keep, setKeep] = useState(was ? String(was.keep) : recommendedPlatform.keep);
  const [enabled, setEnabled] = useState(was?.enabled !== false);

  const k = Number(keep);
  const keepError = keep.trim() === "" || !Number.isInteger(k) || k < 1 || k > 365 ? "A whole number, 1 to 365." : undefined;
  const zoneError = timeZoneOK(zone.trim()) ? undefined : "A time zone's name, such as Europe/Amsterdam or UTC.";
  const atError = /^([01]\d|2[0-3]):[0-5]\d$/.test(at) ? undefined : "A time of day, such as 03:00.";
  const spec: PlatformBackupPolicySpec = {
    vault,
    schedule: { frequency, ...(frequency === "weekly" ? { weekday } : {}), at, timeZone: zone.trim() },
    keep: k,
    ...(enabled ? {} : { enabled: false }),
  };
  const body = opened ? { ...opened, spec } : { spec };
  const scheduled = scheduledGood(points);
  const expires = enabled && !keepError ? Math.max(0, scheduled - k) : 0;
  const vaultChanges = opened !== undefined && opened.spec.vault !== vault;
  return (
    <ActionConfirm<PlatformBackupPolicy>
      label={opened ? "Change the platform backup schedule" : "Set up platform backups"}
      request={{ method: "PUT", path: policyPath, body }}
      confirm="Save schedule"
      busyLabel="Saving…"
      refusals
      disabled={!vault || Boolean(keepError || zoneError || atError)}
      {...(opened ? { send: () => putSpec<PlatformBackupPolicySpec, PlatformBackupPolicy>(policyPath, opened, spec) } : {})}
      onDone={onDone}
      onCancel={onCancel}
    >
      {!opened && (
        <p>
          Recommended: every day at {recommendedPlatform.at}, keeping {recommendedPlatform.keep}. It's filled in below; nothing is scheduled until you save, and nothing runs until the
          recovery kit is saved.
        </p>
      )}
      <VaultSelect id="pb-vault" vaults={vaults} value={vault} onChange={setVault} />
      {vaultChanges && (
        <Notice>
          <p>A recovery kit names its vault. After a change of vault, no backup runs until a new kit is made and confirmed.</p>
        </Notice>
      )}
      <div className="row">
        <SelectField
          id="pb-frequency"
          label="How often"
          value={frequency}
          onChange={(e) => setFrequency(e.target.value as "daily" | "weekly")}
          options={[
            { value: "daily", label: "Every day (recommended)" },
            { value: "weekly", label: "Every week" },
          ]}
        />
        {frequency === "weekly" && <SelectField id="pb-weekday" label="Day" value={weekday} onChange={(e) => setWeekday(e.target.value)} options={weekdays.map((d) => ({ value: d, label: capital(d) }))} />}
        <TextField id="pb-at" label="Time" type="time" value={at} onChange={(e) => setAt(e.target.value)} {...(atError ? { error: atError } : {})} />
        <TextField id="pb-zone" label="Time zone" value={zone} onChange={(e) => setZone(e.target.value)} {...(zoneError ? { error: zoneError } : {})} />
      </div>
      <TextField
        id="pb-keep"
        label="Backups to keep"
        hint="Once a new backup is good, older scheduled ones beyond this number are deleted. Ones made by hand don't count."
        inputMode="numeric"
        value={keep}
        onChange={(e) => setKeep(e.target.value)}
        {...(keepError ? { error: keepError } : {})}
      />
      {expires > 0 && (
        <Notice>
          <p>
            There are {scheduled} scheduled platform backups. Keeping {k} deletes the oldest {expires === 1 ? "one" : expires} soon after you save, and that can't be undone.
          </p>
        </Notice>
      )}
      <OutageNote points={points} />
      <label className="checkbox">
        <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
        The schedule is on. While it's off, no backup is made or deleted by it
      </label>
    </ActionConfirm>
  );
}

/** KitSection makes the recovery kit, shows it once, and takes the person's word that they saved it. */
export function KitSection({ policy, state, access, now, onChanged }: { policy: PlatformBackupPolicy; state: ReturnType<typeof kitState>; access: Access; now: Date; onChanged: () => void }) {
  const [making, setMaking] = useState(false);
  const [kit, setKit] = useState<string>();
  const [copied, setCopied] = useState<boolean>();
  const [last, setLast] = useState("");
  const w = kitWords[state];
  const confirmPath = `${policyPath}/confirmkit`;
  const k = policy.status.kit;

  async function copy() {
    try {
      await navigator.clipboard.writeText(kit ?? "");
      setCopied(true);
    } catch {
      setCopied(false);
    }
  }

  const needsKit = state !== "saved";
  return (
    <section className="section" aria-labelledby="pb-kit">
      <div className="pipeline-head">
        <h2 id="pb-kit" className="section-title">
          Recovery kit
        </h2>
        <StatusText kind={w.kind}>{w.word}</StatusText>
      </div>
      <p className="state-body">
        A short text with all a restore needs: where the vault is, its credentials and its encryption key. On a new machine, <span className="mono">serendipd restore --kit</span> reads it, and
        nothing else. It's shown once, so no platform backup runs until you confirm you saved it.
      </p>
      {k && (
        <p>
          {actorName(k.confirmedBy)} confirmed on {new Date(k.confirmedAt).toLocaleString()} that the kit is saved outside this cluster.
          {state === "outOfDate" && " Since then the vault or one of its keys changed, so that kit can't restore new backups. Backups go on; make a new kit and save it."}
        </p>
      )}
      {!k && policy.status.kitShownAt && !kit && (
        <p>
          It was shown to {actorName(policy.status.kitShownTo ?? "someone")} {formatAge(policy.status.kitShownAt, now)}, and nobody has confirmed saving it. Confirm below with the copy you saved, or
          make it again.
        </p>
      )}
      {!making && !kit && (
        <div className="form-actions">
          <Guarded allowed={access.can(pba.createKit)} label={state === "none" ? "Make recovery kit" : "Make it again"} reason={ownerOnly}>
            <button type="button" className={needsKit && state === "none" ? "button button--primary" : "button"} onClick={() => setMaking(true)}>
              {state === "none" ? "Make recovery kit" : "Make it again"}
            </button>
          </Guarded>
        </div>
      )}
      {making && (
        <ActionConfirm<RecoveryKitCreated>
          label="Make recovery kit"
          request={{ method: "POST", path: `${policyPath}/kit` }}
          confirm="Show the kit"
          busyLabel="Making…"
          refusals
          onDone={(r) => {
            setMaking(false);
            setCopied(undefined);
            setLast("");
            setKit(r.kit);
            onChanged();
          }}
          onCancel={() => setMaking(false)}
        >
          <p>Make the kit? It's shown once. Have your password manager, or a file kept off this machine, ready. Making it needs permission to read the vault's three Secrets.</p>
        </ActionConfirm>
      )}
      {kit && (
        <div className="panel rows" role="group" aria-label="The recovery kit">
          <Notice>
            <p>Shown only now. Save all of it, exactly as it is, outside this cluster before you leave this page. Anyone with it and the vault can read every Secret.</p>
          </Notice>
          <pre className="text-block mono" translate="no">
            {kit}
          </pre>
          {copied === false && <p className="field-error">The browser didn't allow copying. Select the text and copy it.</p>}
          <div className="form-actions">
            <button type="button" className="button" onClick={copy}>
              {copied ? "Copied" : "Copy kit"}
            </button>
          </div>
        </div>
      )}
      {(kit !== undefined || (!k && policy.status.kitShownAt)) && !making && (
        <Guarded allowed={access.can(pba.confirmKit)} label="Confirm it's saved" reason={ownerOnly}>
          <ActionConfirm<PlatformBackupPolicy>
            label="Confirm the kit is saved"
            request={{ method: "POST", path: confirmPath, body: { lastCharacters: "(what you typed)" } }}
            send={() => apiFetch<PlatformBackupPolicy>("POST", confirmPath, { lastCharacters: last.trim() })}
            confirm="Confirm it's saved"
            busyLabel="Checking…"
            refusals
            disabled={last.trim().length < 8}
            onDone={() => {
              setKit(undefined);
              setLast("");
              onChanged();
            }}
            onCancel={() => setLast("")}
          >
            <TextField id="pb-kit-last" label="The kit's last characters" hint="Its check code, at least the last 8 characters, hyphen included, read from the copy you saved." mono value={last} onChange={(e) => setLast(e.target.value)} />
          </ActionConfirm>
        </Guarded>
      )}
    </section>
  );
}

function BackUpNow({ policy, points, access, onDone }: { policy: PlatformBackupPolicy; points: PlatformRecoveryPoint[]; access: Access; onDone: () => void }) {
  const [asking, setAsking] = useState(false);
  const running = points.find((p) => !pointDone(p));
  const allowed = access.can(pba.backUp);
  const reason = !policy.status.kit ? "Confirm the recovery kit is saved first: without it, a backup can't be restored." : running ? `A backup is already under way (${running.metadata.name}).` : ownerOnly;
  if (asking) {
    return (
      <ActionConfirm<PlatformRecoveryPoint>
        label="Back up Serendip now"
        request={{ method: "POST", path: backupsPath }}
        confirm="Back up now"
        busyLabel="Asking…"
        refusals
        onDone={(p) => {
          setAsking(false);
          onDone();
          navigate(platformPointPath(p.metadata.id));
        }}
        onCancel={() => setAsking(false)}
      >
        <OutageNote points={points} />
        <p>The stop is recorded as an approval, decided by your roles.</p>
      </ActionConfirm>
    );
  }
  return (
    <div className="form-actions">
      <Guarded allowed={policy.status.kit && !running ? allowed : false} label="Back up now" reason={reason}>
        <button type="button" className="button" onClick={() => setAsking(true)}>
          Back up now
        </button>
      </Guarded>
    </div>
  );
}

function BackupTable({ points, now }: { points: PlatformRecoveryPoint[]; now: Date }) {
  return (
    <div className="table-wrap">
      <table className="table">
        <thead>
          <tr>
            <th scope="col">Backup</th>
            <th scope="col">Status</th>
            <th scope="col">Taken</th>
            <th scope="col">Size</th>
            <th scope="col">Sign-in and Secrets stopped</th>
            <th scope="col">Made by</th>
          </tr>
        </thead>
        <tbody>
          {points.map((p) => {
            const w = platformPointWords(p);
            const size = pointBytes(p);
            return (
              <tr key={p.metadata.id}>
                <td>
                  <Link to={platformPointPath(p.metadata.id)}>{p.metadata.name}</Link>
                </td>
                <td>
                  <StatusText kind={w.kind}>{w.word}</StatusText>
                </td>
                <td>
                  <time dateTime={pointTime(p)}>{formatAge(pointTime(p), now)}</time>
                </td>
                <td>{size === undefined ? "Not known yet" : bytesText(size)}</td>
                <td>{stopText(p)}</td>
                <td>{p.spec.scheduled ? "The schedule" : p.status.requestedBy ? actorName(p.status.requestedBy.actor) : "A person"}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

/** PlatformBackupDetail: one platform backup, its parts, the stop and its versions. */
export function PlatformBackupDetail({ id }: { id: string }) {
  const now = useNow();
  const point = usePoll((s) => apiFetch<PlatformRecoveryPoint>("GET", `${backupsPath}/${enc(id)}`, undefined, s), 5_000, `pb-point-${id}`);
  const root = usePermissions({});
  const [deleting, setDeleting] = useState(false);
  const back = <Link to={platformBackupPath}>Back to Serendip's own backup</Link>;
  if (point.error) return <RequestError error={point.error} what="platform backup" action={back} />;
  if (!point.data) return <LoadingState what="the platform backup" />;
  const p = point.data;
  const w = platformPointWords(p);
  const done = pointDone(p);
  const v = p.status.versions;
  const stop = p.status.stop;
  return (
    <>
      <PageHeader
        crumbs={[...crumbs, { label: "Serendip's own backup", to: platformBackupPath }]}
        title={p.metadata.name}
        status={
          <span role="status">
            <StatusText kind={w.kind}>{w.word}</StatusText>
          </span>
        }
        actions={
          <Guarded allowed={done ? root.can(pba.deleteBackup) : false} label="Delete backup" reason={done ? ownerOnly : "It's still being made."}>
            <button type="button" className="button" onClick={() => setDeleting(true)} disabled={deleting}>
              Delete backup
            </button>
          </Guarded>
        }
        meta={<UpdatedLine at={point.updatedAt} now={now} />}
      />
      {deleting && (
        <DeleteConfirm
          target={{ kind: "PlatformRecoveryPoint", id, name: p.metadata.name }}
          cascade={false}
          noun="platform backup"
          path={`${backupsPath}/${enc(id)}`}
          note="Its files are deleted from the vault too. A restore can't use it afterwards."
          onDeleted={(a) => navigate(a ? `/approvals/${enc(a)}` : platformBackupPath)}
          onCancel={() => setDeleting(false)}
        />
      )}
      <div className="section-row">
        <section className="section" aria-labelledby="pbp-facts">
          <h2 id="pbp-facts" className="section-title">
            Backup
          </h2>
          <KeyValueList
            items={[
              ["Taken", when(pointTime(p), now)],
              ["Finished", p.status.finishedAt ? when(p.status.finishedAt, now) : "Not yet"],
              ["Made by", p.spec.scheduled ? "The schedule" : p.status.requestedBy ? actorName(p.status.requestedBy.actor) : "A person"],
              ["Backup vault", <Link to={vaultPath(p.spec.vault)}>{p.spec.vault}</Link>],
              ["Sign-in and Secrets stopped", stopText(p)],
              ...(stop ? [["The stop's approval", <Link to={`/approvals/${enc(stop.approval)}`}>{stop.approval}</Link>] as [string, ReactNode]] : []),
              ["Added to the vault", p.status.addedBytes ? bytesText(p.status.addedBytes) : "Not known yet"],
              ...(v
                ? ([
                    ["Backup format", String(v.format)],
                    ["Store schema", String(v.storeSchema)],
                    ["Secrets store version", v.secrets || "Not recorded"],
                    ["Identity version", v.identity || "Not recorded"],
                  ] as Array<[string, ReactNode]>)
                : []),
              ...(p.status.install || p.spec.install ? [["Install", <span className="mono">{p.status.install ?? p.spec.install}</span>] as [string, ReactNode]] : []),
            ]}
          />
        </section>
        <section className="section" aria-labelledby="pbp-conditions">
          <h2 id="pbp-conditions" className="section-title">
            Conditions
          </h2>
          <ConditionsTable conditions={p.status.conditions} now={now} />
        </section>
      </div>
      <section className="section" aria-labelledby="pbp-parts">
        <h2 id="pbp-parts" className="section-title">
          Parts
        </h2>
        <p className="state-body">A backup is whole or failed: it holds every part, and the host part, written last, checks the others.</p>
        {(p.status.parts ?? []).length === 0 ? (
          <p>No part has been written yet.</p>
        ) : (
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th scope="col">Part</th>
                  <th scope="col">Result</th>
                  <th scope="col">Size</th>
                  <th scope="col">Files</th>
                </tr>
              </thead>
              <tbody>
                {(p.status.parts ?? []).map((x) => (
                  <tr key={x.part}>
                    <td>{partWords[x.part] ?? x.part}</td>
                    <td>{x.error ? <StatusText kind="error">{x.error}</StatusText> : x.snapshot ? <StatusText kind="ok">Written</StatusText> : <StatusText kind="progress">Not written yet</StatusText>}</td>
                    <td>{x.sizeBytes ? bytesText(x.sizeBytes) : ""}</td>
                    <td>{x.files ?? ""}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
      <ApiEquivalent request={{ method: "GET", path: `${backupsPath}/${id}` }} />
    </>
  );
}

const partWords: Record<string, string> = {
  secrets: "Secrets: the secrets store's files",
  identity: "Identity: people, passwords and sign-in settings",
  host: "Host: Serendip's store, keys and settings",
};

// ---- The review after a restore ----

/** PlatformRestorePage: what a person reviews before Serendip resumes after a restore. */
export function PlatformRestorePage() {
  const now = useNow();
  const review = usePoll((s) => apiFetch<RestoreReview>("GET", "/v1/platform/restore", undefined, s), 10_000, "pr-review");
  const root = usePermissions({});
  if (review.error) return <RequestError error={review.error} what="restore" action={<Link to="/platform">Back to Platform</Link>} />;
  if (!review.data) return <LoadingState what="the restore's review" />;
  const r = review.data;
  const rs = r.restore;
  return (
    <>
      <PageHeader
        crumbs={crumbs}
        title="Restore review"
        status={<span role="status">{r.paused ? <StatusText kind="warn">Paused</StatusText> : <StatusText kind="ok">Resumed</StatusText>}</span>}
        meta={<UpdatedLine at={review.updatedAt} now={now} />}
      />
      <KeyValueList
        items={[
          ["Backup taken", when(rs.backupAt, now)],
          ["Restored", when(rs.restoredAt, now)],
          ["From install", <span className="mono">{rs.fromInstall}</span>],
          ...(rs.resumedAt ? [["Resumed", <>{when(rs.resumedAt, now)} by {actorName(rs.resumedBy ?? "someone")}</>] as [string, ReactNode]] : []),
        ]}
      />
      {r.paused ? (
        <Notice>
          <p>
            Serendip answers reads and changes nothing until an Owner of the platform resumes it here. Nothing below runs before then. {r.cannotKnow}
          </p>
        </Notice>
      ) : (
        <p>{r.cannotKnow}</p>
      )}

      <ReviewApprovals review={r} access={root} now={now} onChanged={review.refresh} />
      <RefList id="pr-nodes" title="Machines of the old cluster" empty="None." refs={r.lostNodes ?? []} intro="They're marked removed, and their credentials and invitations are revoked. Join this machine's neighbours again from Nodes." />
      <RefList id="pr-ended" title="Ended by the restore" empty="Nothing was under way." refs={r.endedByRestore ?? []} intro="Backups and restores under way when the backup was taken. Run them again if they're still needed." />
      <RebuildList review={r} now={now} />
      {r.paused ? <ResumeForm review={r} access={root} onDone={review.refresh} /> : <ChosenVolumes review={r} />}
      <ApiEquivalent request={{ method: "GET", path: "/v1/platform/restore" }} />
    </>
  );
}

function ReviewApprovals({ review, access, now, onChanged }: { review: RestoreReview; access: Access; now: Date; onChanged: () => void }) {
  const [cancelling, setCancelling] = useState<string>();
  const list = review.approvals ?? [];
  return (
    <section className="section" aria-labelledby="pr-approvals">
      <h2 id="pr-approvals" className="section-title">
        Approvals not settled at the backup
      </h2>
      {list.length === 0 ? (
        <p>None.</p>
      ) : (
        <>
          <p className="state-body">An approved one that hasn't run would run after the resume. Cancel any that shouldn't.</p>
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th scope="col">Approval</th>
                  <th scope="col">What</th>
                  <th scope="col">State</th>
                  <th scope="col">Asked</th>
                  <th scope="col">
                    <span className="visually-hidden">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {list.map((a) => (
                  <tr key={a.id}>
                    <td>
                      <Link to={`/approvals/${enc(a.id)}`}>{a.id}</Link>
                    </td>
                    <td>
                      {capital(a.verb)} {a.target.kind} {a.targetName ?? a.target.id}
                    </td>
                    <td>{a.phase}</td>
                    <td>
                      {actorName(a.requestedBy)}, {formatAge(a.requestedAt, now)}
                    </td>
                    <td>
                      {a.cancellable && review.paused && (
                        <Guarded allowed={access.can(pba.cancelApproval)} label={`Cancel approval ${a.id}`} reason={ownerOnly}>
                          <button type="button" className="button" onClick={() => setCancelling(a.id)} disabled={cancelling !== undefined}>
                            Cancel
                          </button>
                        </Guarded>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}
      {cancelling && (
        <ActionConfirm<RestoreReview>
          label="Cancel the approval"
          request={{ method: "POST", path: `/v1/platform/restore/approvals/${cancelling}/cancel` }}
          confirm="Cancel the approval"
          busyLabel="Cancelling…"
          refusals
          onDone={() => {
            setCancelling(undefined);
            onChanged();
          }}
          onCancel={() => setCancelling(undefined)}
        >
          <p>Cancel approval {cancelling}? It's settled as failed, cancelled in the review, and never runs.</p>
        </ActionConfirm>
      )}
    </section>
  );
}

function RefList({ id, title, intro, empty, refs }: { id: string; title: string; intro: string; empty: string; refs: ReviewRef[] }) {
  return (
    <section className="section" aria-labelledby={id}>
      <h2 id={id} className="section-title">
        {title}
      </h2>
      {refs.length === 0 ? (
        <p>{empty}</p>
      ) : (
        <>
          <p className="state-body">{intro}</p>
          <ul className="plain-list">
            {refs.map((x) => (
              <li key={`${x.kind}/${x.id}`}>
                {x.kind} {x.name ?? x.id}
                {x.message && `: ${x.message}`}
              </li>
            ))}
          </ul>
        </>
      )}
    </section>
  );
}

/** RebuildList: images built from source, before the resume what will be looked for, after it where each is. */
function RebuildList({ review, now }: { review: RestoreReview; now: Date }) {
  const rebuild = review.rebuild ?? [];
  const missing = review.missingReleases ?? [];
  const images = review.restore.images ?? [];
  const names = useNames();
  return (
    <section className="section" aria-labelledby="pr-images">
      <h2 id="pr-images" className="section-title">
        Apps built from source
      </h2>
      {review.paused ? (
        rebuild.length === 0 ? (
          <p>None.</p>
        ) : (
          <>
            <p className="state-body">
              Their images may not have come back with the cluster. After the resume each is looked for, and built again at the same commit when it's gone, before its app starts. A rebuilt
              image isn't byte for byte the old one: its base image may have moved.
            </p>
            <ul className="plain-list">
              {rebuild.map((d) => (
                <li key={d.deployment}>
                  {names.compName(d.component)}, deployment {d.name}
                  {d.release && (
                    <>
                      , release <span className="mono">{d.release}</span>
                    </>
                  )}
                </li>
              ))}
            </ul>
          </>
        )
      ) : images.length === 0 ? (
        <p>None.</p>
      ) : (
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th scope="col">Image</th>
                <th scope="col">Commit</th>
                <th scope="col">State</th>
              </tr>
            </thead>
            <tbody>
              {images.map((i) => {
                const w = imageWords[i.state] ?? { kind: "warn" as const, word: i.state };
                return (
                  <tr key={`${i.component}/${i.image}`}>
                    <td>
                      {names.compName(i.component)}: <span className="mono" translate="no">{i.image}</span>
                    </td>
                    <td className="mono">{i.commit ?? "Not known"}</td>
                    <td>
                      <StatusText kind={w.kind}>{i.message ? `${w.word}: ${i.message}` : w.word}</StatusText>
                      {i.build && (
                        <>
                          {" "}
                          (Build <span className="mono">{i.build}</span>, since {formatAge(i.since, now)})
                        </>
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      {missing.length > 0 && (
        <Notice>
          <p>These Deployments are pinned to a release the backup doesn't hold. Each waits, naming it, until it's pinned to another release or to none:</p>
          <ul className="plain-list">
            {missing.map((d) => (
              <li key={d.deployment}>
                {names.compName(d.component)}, deployment {d.name}, release <span className="mono">{d.release}</span>
              </li>
            ))}
          </ul>
        </Notice>
      )}
    </section>
  );
}

function ResumeForm({ review, access, onDone }: { review: RestoreReview; access: Access; onDone: () => void }) {
  const vols = review.volumes ?? [];
  const names = useNames();
  const [choices, setChoices] = useState<Record<string, VolumeChoice | "">>(() => Object.fromEntries(vols.map((v) => [v.id, initialChoice(v)])));
  const pick = (id: string) => choices[id] ?? initialChoice(vols.find((v) => v.id === id)!);
  const undecided = vols.filter((v) => !pick(v.id));
  const body = {
    version: review.version,
    volumes: Object.fromEntries(vols.map((v) => [v.id, { choice: pick(v.id) }])),
  };
  const [asking, setAsking] = useState(false);
  return (
    <section className="section" aria-labelledby="pr-volumes">
      <h2 id="pr-volumes" className="section-title">
        Volumes and the resume
      </h2>
      {vols.length === 0 ? (
        <p>No app has a volume.</p>
      ) : (
        <>
          <p className="state-body">The volumes' files weren't in the platform backup. Choose for each what happens at the resume.</p>
          {vols.map((v) => (
            <SelectField
              key={v.id}
              id={`pr-vol-${v.id}`}
              label={`${v.name}${v.component ? ` of ${names.compName(v.component)}` : ""}${v.environment ? ` in ${names.envName(v.environment)}` : ""}`}
              hint={v.lastBackup ? `Last good backup: ${new Date(v.lastBackup.finishedAt).toLocaleString()}. Anything written after it is lost.` : "It has no backup."}
              value={pick(v.id)}
              onChange={(e) => setChoices({ ...choices, [v.id]: e.target.value as VolumeChoice | "" })}
              options={[
                ...(v.lastBackup ? [] : [{ value: "", label: "Choose" }]),
                ...(v.lastBackup ? [{ value: "restore", label: choiceWords.restore }] : []),
                { value: "empty", label: choiceWords.empty },
                { value: "later", label: choiceWords.later },
              ]}
            />
          ))}
          <p>
            <Link to="/volumes">See the volumes</Link>
          </p>
        </>
      )}
      {!asking ? (
        <div className="form-actions">
          <Guarded allowed={undecided.length === 0 ? access.can(pba.resume) : false} label="Resume Serendip" reason={undecided.length > 0 ? `Choose for ${undecided.map((v) => v.name).join(", ")} first.` : ownerOnly}>
            <button type="button" className="button button--primary" onClick={() => setAsking(true)}>
              Resume Serendip
            </button>
          </Guarded>
        </div>
      ) : (
        <ActionConfirm<RestoreReview>
          label="Resume Serendip"
          request={{ method: "POST", path: "/v1/platform/restore/resume", body }}
          confirm="Resume"
          busyLabel="Resuming…"
          refusals
          onDone={() => {
            setAsking(false);
            window.dispatchEvent(new Event(resumedEvent));
            onDone();
          }}
          onCancel={() => setAsking(false)}
        >
          <p>
            Resume? Everything starts: approved operations run, missed schedules catch up, and the volumes are restored, emptied or left as chosen. It's recorded in the audit log, and can't
            be undone. If the review changed since you read it, the resume is refused: read it again.
          </p>
        </ActionConfirm>
      )}
    </section>
  );
}

function ChosenVolumes({ review }: { review: RestoreReview }) {
  const chosen = review.restore.volumes ?? [];
  if (chosen.length === 0) return null;
  return (
    <section className="section" aria-labelledby="pr-chosen">
      <h2 id="pr-chosen" className="section-title">
        Volumes, as chosen at the resume
      </h2>
      <ul className="plain-list">
        {chosen.map((c) => (
          <li key={c.volume}>
            <Link to={volumePath(c.volume)}>{c.volume}</Link>: {choiceWords[c.choice] ?? c.choice}
          </li>
        ))}
      </ul>
    </section>
  );
}
