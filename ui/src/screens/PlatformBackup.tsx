import { useEffect, useRef, useState, type ReactNode } from "react";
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
import { Actions } from "../components/Menu";
import { Expand } from "../components/Small";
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
import { askPassword, backFor, needsPassword } from "../lib/passwordAgain";
import { Link, navigate } from "../lib/router";
import { putSpec } from "../lib/specWrite";
import { formatAge } from "../lib/time";
import { bytesText, capital, scheduleText, timeZoneOK, vaultPath, volumePath, weekdays } from "../lib/volumes";
import { useNames, VaultSelect } from "./Storage";
import { scrollable } from "../lib/scrollable";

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
const crumbs = [{ label: "Backup", to: platformBackupPath }];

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

/** PlatformBackupPage: whether Serendip itself can come back, and what's left to do before it can. */
export function PlatformBackupPage() {
  const now = useNow();
  const policy = usePoll(readPolicy, 10_000, "pb-policy");
  const points = usePoll((s) => apiList<PlatformRecoveryPoint>(backupsPath, s), 5_000, "pb-points");
  const avail = usePoll((s) => apiFetch<AvailabilityAnswer>("GET", "/v1/availability", undefined, s), 30_000, "pb-health");
  const vaults = usePoll((s) => apiList<BackupVault>("/v1/backupvaults", s), 60_000, "pb-vaults");
  const root = usePermissions({});
  const [open, setOpen] = useState<"edit" | "delete" | "now">();
  const health = avail.data?.platformBackup;
  const h = healthWords(health);
  const p = policy.data ?? undefined;
  const list = points.data ?? [];
  const running = list.find((x) => !pointDone(x));
  const close = () => setOpen(undefined);
  const refresh = () => {
    policy.refresh();
    points.refresh();
    avail.refresh();
  };
  const kit = p && kitState(p, health);
  const notNow = p && !p.status.kit ? "Save the recovery kit first: without it, a backup can't be restored." : running ? `A backup is already under way (${running.metadata.name}).` : undefined;
  return (
    <>
      <PageHeader
        title="Serendip's own backup"
        status={
          <span role="status">
            <StatusText kind={h.kind}>{h.word}</StatusText>
          </span>
        }
        meta="What Serendip needs to come back on a new machine: its settings, secrets, people and roles."
        actions={
          policy.data !== undefined && (
            <Actions
              main={
                p ? (
                  <Guarded allowed={notNow ? false : root.can(pba.backUp)} label="Back up now" reason={notNow ?? ownerOnly}>
                    <button type="button" className={kit === "saved" ? "button button--primary" : "button"} onClick={() => setOpen("now")}>
                      Back up now
                    </button>
                  </Guarded>
                ) : (
                  <Guarded allowed={root.can(pba.policyWrite)} label="Set up backups" reason={ownerOnly}>
                    <button type="button" className="button button--primary" onClick={() => setOpen("edit")}>
                      Set up backups
                    </button>
                  </Guarded>
                )
              }
              more={
                p
                  ? [
                      { label: "Change schedule", onSelect: () => setOpen("edit"), reason: root.can(pba.policyWrite) ? undefined : ownerOnly },
                      { label: "Delete schedule", danger: true, onSelect: () => setOpen("delete"), reason: root.can(pba.policyDelete) ? undefined : ownerOnly },
                    ]
                  : []
              }
            />
          )
        }
      />
      {open === "edit" && (
        <PolicyForm
          policy={p}
          vaults={vaults.data}
          points={list}
          onDone={() => {
            close();
            refresh();
          }}
          onCancel={close}
        />
      )}
      {open === "delete" && p && (
        <DeleteConfirm
          target={{ kind: "PlatformBackupPolicy", id: p.metadata.id, name: p.metadata.name }}
          cascade={false}
          noun="platform backup policy"
          path={policyPath}
          note="Serendip isn't backed up any more, by schedule or by hand. Backups already made stay."
          onDeleted={(a) => (a ? navigate(`/approvals/${enc(a)}`) : (close(), refresh()))}
          onCancel={close}
        />
      )}
      {open === "now" && <BackUpNow points={list} onDone={refresh} onClose={close} />}

      {policy.error ? (
        <RequestError error={policy.error} what="the backup schedule" />
      ) : policy.data === undefined ? (
        <LoadingState what="the backup schedule" />
      ) : !p ? (
        <Notice>
          <p>Nothing backs Serendip up. If this machine is lost, its people, roles and secrets are lost with it.</p>
        </Notice>
      ) : (
        <>
          {kit !== "saved" && <KitSection policy={p} state={kit!} access={root} now={now} onChanged={refresh} />}
          <PolicyFacts p={p} health={health} vaults={vaults.data} now={now} />
        </>
      )}

      {(p || list.length > 0 || points.error) && (
        <section className="section" aria-labelledby="pb-backups">
          <h2 id="pb-backups" className="section-title">
            Backups
          </h2>
          {points.error ? (
            <RequestError error={points.error} what="backups" />
          ) : !points.data ? (
            <LoadingState what="backups" />
          ) : list.length === 0 ? (
            <EmptyState title="No backups yet">{p?.status.kit ? "Back up now, or wait for the schedule." : "They start once the recovery kit is saved."}</EmptyState>
          ) : (
            <BackupTable points={list} now={now} />
          )}
        </section>
      )}
      {p && kit === "saved" && <KitSection policy={p} state={kit} access={root} now={now} onChanged={refresh} />}
      <p className="field-hint">
        Apps' files have their own backups, under <Link to="/volumes?tab=backups">Volumes</Link>.
      </p>
      <ApiEquivalent request={{ method: "GET", path: policyPath }} />
    </>
  );
}

function PolicyFacts({ p, health, vaults, now }: { p: PlatformBackupPolicy; health: AvailabilityAnswer["platformBackup"]; vaults: BackupVault[] | undefined; now: Date }) {
  const on = p.spec.enabled !== false;
  const vault = vaults?.find((v) => v.metadata.id === p.spec.vault);
  return (
    <>
      <KeyValueList
        items={[
          ["Last good backup", health?.lastGood ? when(health.lastGood, now) : "None yet"],
          ["Schedule", on ? scheduleText(p.spec.schedule) : `Off. It was: ${scheduleText(p.spec.schedule)}`],
          ["Next", on && p.status.nextRun ? when(p.status.nextRun, now) : on ? (p.status.kit ? "Not worked out yet" : "None until the recovery kit is saved") : "None while it's off"],
          ...(p.status.missedAt ? [["Missed", <>The one due {when(p.status.missedAt, now)}: Serendip wasn't running</>] as [string, ReactNode]] : []),
          ["Keeps", `The newest ${p.spec.keep}, and all made by hand`],
          ["Backup vault", <Link to={vaultPath(p.spec.vault)}>{vault?.metadata.name ?? p.spec.vault}</Link>],
        ]}
      />
      <Expand title="Technical details">
        {p.status.savedBy && <KeyValueList items={[["Saved by", actorName(p.status.savedBy.actor)]]} />}
        <ConditionsTable conditions={p.status.conditions} now={now} />
      </Expand>
    </>
  );
}

/** OutageNote: what each backup costs, measured here when it has been, before anyone turns a schedule on. */
function OutageNote({ points }: { points: PlatformRecoveryPoint[] }) {
  const last = lastStop(points);
  return (
    <Notice>
      <p>
        Sign-in and secrets stop during each backup. Apps keep running.{" "}
        {last ? (
          <>
            The last one took {secondsText(last.seconds)} (<Link to={platformPointPath(last.point.metadata.id)}>{last.point.metadata.name}</Link>).
          </>
        ) : (
          "Not measured here yet; about 12 s elsewhere."
        )}
      </p>
      <p>A backup that takes longer than {maxStopText} fails.</p>
    </Notice>
  );
}

export function PolicyForm({ policy, vaults, points, inline = false, onDone, onCancel }: { policy: PlatformBackupPolicy | undefined; vaults: BackupVault[] | undefined; points: PlatformRecoveryPoint[]; inline?: boolean; onDone: () => void; onCancel: () => void }) {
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
      label={opened ? "Change schedule" : "Set up backups"}
      request={{ method: "PUT", path: policyPath, body }}
      confirm="Save schedule"
      inline={inline}
      busyLabel="Saving…"
      refusals
      disabled={!vault || Boolean(keepError || zoneError || atError)}
      {...(opened ? { send: () => putSpec<PlatformBackupPolicySpec, PlatformBackupPolicy>(policyPath, opened, spec) } : {})}
      onDone={onDone}
      onCancel={onCancel}
    >
      {!opened && (
        <p>
          Every day at {recommendedPlatform.at}, keeping {recommendedPlatform.keep}, is recommended. Next you save a recovery kit; nothing runs before that.
        </p>
      )}
      <VaultSelect id="pb-vault" vaults={vaults} value={vault} onChange={setVault} />
      {vaultChanges && (
        <Notice>
          <p>A new vault needs a new recovery kit. No backup runs until you've saved it.</p>
        </Notice>
      )}
      <div className="row">
        <SelectField
          id="pb-frequency"
          label="How often"
          value={frequency}
          onChange={(e) => setFrequency(e.target.value as "daily" | "weekly")}
          options={[
            { value: "daily", label: "Every day" },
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
        hint="Older scheduled ones are deleted. Ones made by hand don't count."
        inputMode="numeric"
        value={keep}
        onChange={(e) => setKeep(e.target.value)}
        {...(keepError ? { error: keepError } : {})}
      />
      {expires > 0 && (
        <Notice>
          <p>
            The oldest {expires === 1 ? "backup" : `${expires} backups`} of {scheduled} will be deleted soon after you save, and can't be brought back.
          </p>
        </Notice>
      )}
      <OutageNote points={points} />
      <label className="checkbox">
        <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
        On. While it's off, no backup is made or deleted
      </label>
    </ActionConfirm>
  );
}

const kitPressed = "recovery-kit";

/** KitSection makes the recovery kit, shows it once, and takes the person's word that they saved it. */
export function KitSection({ policy, state, access, now, onChanged }: { policy: PlatformBackupPolicy; state: ReturnType<typeof kitState>; access: Access; now: Date; onChanged: () => void }) {
  const [making, setMaking] = useState(false);
  const [kit, setKit] = useState<string>();
  const [copied, setCopied] = useState<boolean>();
  const [last, setLast] = useState("");
  const w = kitWords[state];
  const confirmPath = `${policyPath}/confirmkit`;
  const k = policy.status.kit;
  const back = useRef(false);
  // Back from the password page, the dialog is open again: making the kit is
  // recorded, so the person presses it themselves.
  useEffect(() => {
    if (backFor(kitPressed)) setMaking((back.current = true));
  }, []);

  /** The kit holds the values of three secrets, so it takes the password again (spec 035 T054). */
  async function make(): Promise<RecoveryKitCreated> {
    try {
      return await apiFetch<RecoveryKitCreated>("POST", `${policyPath}/kit`);
    } catch (err) {
      // Just back from there: the answer says why it wasn't enough.
      const again = back.current;
      back.current = false;
      if (!needsPassword(err) || again) throw err;
      askPassword(kitPressed);
      throw new DOMException("on the way to the password page", "AbortError");
    }
  }

  async function copy() {
    try {
      await navigator.clipboard.writeText(kit ?? "");
      setCopied(true);
    } catch {
      setCopied(false);
    }
  }

  return (
    <section className="section" aria-labelledby="pb-kit">
      <div className="pipeline-head">
        <h2 id="pb-kit" className="section-title">
          Recovery kit
        </h2>
        <StatusText kind={w.kind}>{w.word}</StatusText>
      </div>
      <p className="state-body">
        The text that restores Serendip on a new machine. It's shown once, and backups wait for it.
      </p>
      <Notice>
        <p>Whoever has the kit and the backups can read every secret. Keep it with the platform's Owners.</p>
      </Notice>
      {k && (
        <p>
          {actorName(k.confirmedBy)} saved it on {new Date(k.confirmedAt).toLocaleString()}.
          {state === "outOfDate" && " The vault or its keys changed since. It can't restore newer backups: make a new one."}
        </p>
      )}
      {!k && policy.status.kitShownAt && !kit && (
        <p>
          {actorName(policy.status.kitShownTo ?? "someone")} saw it {formatAge(policy.status.kitShownAt, now)}, but nobody has confirmed saving it. Confirm it below, or make it again.
        </p>
      )}
      {!making && !kit && (
        <div className="form-actions">
          <Guarded allowed={access.can(pba.createKit)} label={state === "none" ? "Make recovery kit" : "Make it again"} reason={ownerOnly}>
            <button type="button" className={state === "none" || state === "outOfDate" ? "button button--primary" : "button"} onClick={() => setMaking(true)}>
              {state === "none" ? "Make recovery kit" : "Make it again"}
            </button>
          </Guarded>
        </div>
      )}
      {making && (
        <ActionConfirm<RecoveryKitCreated>
          label="Make recovery kit"
          request={{ method: "POST", path: `${policyPath}/kit` }}
          send={make}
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
          <p>It's shown once, after your password. Have your password manager ready, or a file on another machine.</p>
        </ActionConfirm>
      )}
      {kit && (
        <div className="panel rows" role="group" aria-label="The recovery kit">
          <Notice>
            <p>Shown only now. Save all of it, exactly as it is, somewhere that isn't this machine.</p>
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
            inline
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
            <TextField id="pb-kit-last" label="The kit's last characters" hint="At least 8, hyphen included, read from the copy you saved." mono value={last} onChange={(e) => setLast(e.target.value)} />
          </ActionConfirm>
        </Guarded>
      )}
    </section>
  );
}

function BackUpNow({ points, onDone, onClose }: { points: PlatformRecoveryPoint[]; onDone: () => void; onClose: () => void }) {
  return (
    <ActionConfirm<PlatformRecoveryPoint>
      label="Back up Serendip now"
      request={{ method: "POST", path: backupsPath }}
      confirm="Back up now"
      busyLabel="Asking…"
      refusals
      onDone={(p) => {
        onClose();
        onDone();
        navigate(platformPointPath(p.metadata.id));
      }}
      onCancel={onClose}
    >
      <OutageNote points={points} />
    </ActionConfirm>
  );
}

function BackupTable({ points, now }: { points: PlatformRecoveryPoint[]; now: Date }) {
  return (
    <div className="table-wrap" ref={scrollable}>
      <table className="table">
        <thead>
          <tr>
            <th scope="col">Taken</th>
            <th scope="col">Result</th>
            <th scope="col">Sign-in stopped for</th>
            <th scope="col">Size</th>
          </tr>
        </thead>
        <tbody>
          {points.map((p) => {
            const w = platformPointWords(p);
            const size = pointBytes(p);
            return (
              <tr key={p.metadata.id}>
                <td>
                  <Link to={platformPointPath(p.metadata.id)}>
                    <time dateTime={pointTime(p)}>{new Date(pointTime(p)).toLocaleString()}</time>
                  </Link>
                  <span className="cell-detail">
                    {formatAge(pointTime(p), now)}, {p.spec.scheduled ? "on schedule" : p.status.requestedBy ? `by ${actorName(p.status.requestedBy.actor)}` : "by hand"}
                  </span>
                </td>
                <td>
                  <StatusText kind={w.kind}>{w.word}</StatusText>
                </td>
                <td>{stopText(p)}</td>
                <td>{size === undefined ? "Not known yet" : bytesText(size)}</td>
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
        crumbs={crumbs}
        title={p.metadata.name}
        status={
          <span role="status">
            <StatusText kind={w.kind}>{w.word}</StatusText>
          </span>
        }
        actions={<Actions more={[{ label: "Delete backup", danger: true, onSelect: () => setDeleting(true), reason: !done ? "It's still being made." : root.can(pba.deleteBackup) ? undefined : ownerOnly }]} />}
      />
      {deleting && (
        <DeleteConfirm
          target={{ kind: "PlatformRecoveryPoint", id, name: p.metadata.name }}
          cascade={false}
          noun="platform backup"
          path={`${backupsPath}/${enc(id)}`}
          note="Its files are deleted from the vault too."
          onDeleted={(a) => navigate(a ? `/approvals/${enc(a)}` : platformBackupPath)}
          onCancel={() => setDeleting(false)}
        />
      )}
      <KeyValueList
        items={[
          ["Taken", when(pointTime(p), now)],
          ["Finished", p.status.finishedAt ? when(p.status.finishedAt, now) : "Not yet"],
          ["Made by", p.spec.scheduled ? "The schedule" : p.status.requestedBy ? actorName(p.status.requestedBy.actor) : "A person"],
          [
            "Sign-in stopped for",
            stop ? (
              <>
                {stopText(p)} (<Link to={`/approvals/${enc(stop.approval)}`}>its approval</Link>)
              </>
            ) : (
              stopText(p)
            ),
          ],
          ["Size", pointBytes(p) === undefined ? "Not known yet" : `${bytesText(pointBytes(p)!)}${p.status.addedBytes ? `, of which ${bytesText(p.status.addedBytes)} was new` : ""}`],
        ]}
      />
      <section className="section" aria-labelledby="pbp-parts">
        <h2 id="pbp-parts" className="section-title">
          What's in it
        </h2>
        <p className="state-body">It's good only when every part is.</p>
        {(p.status.parts ?? []).length === 0 ? (
          <p>No part has been written yet.</p>
        ) : (
          <div className="table-wrap" ref={scrollable}>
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
      <Expand title="Technical details">
        <KeyValueList
          items={[
            ["Name", <span className="mono">{p.metadata.name}</span>],
            ["Backup vault", <Link to={vaultPath(p.spec.vault)}>{p.spec.vault}</Link>],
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
        <ConditionsTable conditions={p.status.conditions} now={now} />
      </Expand>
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
  if (review.error)
    return (
      <>
        <PageHeader crumbs={crumbs} title="Restore review" />
        <RequestError error={review.error} what="restore" action={<Link to={platformBackupPath}>Back to Backup</Link>} />
      </>
    );
  if (!review.data) return <LoadingState what="the restore's review" />;
  const r = review.data;
  const rs = r.restore;
  return (
    <>
      <PageHeader
        crumbs={crumbs}
        title="Restore review"
        status={<span role="status">{r.paused ? <StatusText kind="warn">Paused</StatusText> : <StatusText kind="ok">Resumed</StatusText>}</span>}
      />
      <KeyValueList
        items={[
          ["Backup taken", when(rs.backupAt, now)],
          ["Restored", when(rs.restoredAt, now)],
          ...(rs.resumedAt ? [["Resumed", <>{when(rs.resumedAt, now)} by {actorName(rs.resumedBy ?? "someone")}</>] as [string, ReactNode]] : []),
        ]}
      />
      {r.paused ? (
        <Notice>
          <p>
            Serendip changes nothing until an Owner of the platform resumes it here. {r.cannotKnow}
          </p>
        </Notice>
      ) : (
        <p>{r.cannotKnow}</p>
      )}

      <ReviewApprovals review={r} access={root} now={now} onChanged={review.refresh} />
      <RefList id="pr-nodes" title="Machines of the old cluster" empty="None." refs={r.lostNodes ?? []} intro="They're removed, and can't sign in any more. Add each again from Nodes." />
      <RefList id="pr-ended" title="Ended by the restore" empty="Nothing was under way." refs={r.endedByRestore ?? []} intro="These were under way when the backup was made. Run them again if you still need them." />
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
        Approvals still open at the backup
      </h2>
      {list.length === 0 ? (
        <p>None.</p>
      ) : (
        <>
          <p className="state-body">Approved ones run after the resume. Cancel any that shouldn't.</p>
          <div className="table-wrap" ref={scrollable}>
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
          <p>It never runs, and is recorded as cancelled in this review.</p>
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
              After the resume, Serendip builds a missing image again from the same commit. The app starts then.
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
        <div className="table-wrap" ref={scrollable}>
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
          <p>These apps are set to a version the backup doesn't have. Each waits until you choose another:</p>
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
        Apps' files
      </h2>
      {vols.length === 0 ? (
        <p>No app has a volume.</p>
      ) : (
        <>
          <p className="state-body">Apps' files aren't in this backup. Choose what happens to each volume.</p>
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
      <div className="form-actions">
        <Guarded allowed={undecided.length === 0 ? access.can(pba.resume) : false} label="Resume Serendip" reason={undecided.length > 0 ? `Choose for ${undecided.map((v) => v.name).join(", ")} first.` : ownerOnly}>
          <button type="button" className="button button--primary" onClick={() => setAsking(true)}>
            Resume Serendip
          </button>
        </Guarded>
      </div>
      {asking && (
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
          <p>Everything starts, and it can't be undone:</p>
          <ul>
            <li>Approved work runs.</li>
            <li>Missed schedules catch up.</li>
            <li>Each volume is restored, emptied or left, as you chose.</li>
          </ul>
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
