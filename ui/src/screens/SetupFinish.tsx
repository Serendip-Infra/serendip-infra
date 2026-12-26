import { useState, type FormEvent } from "react";
import { ApiError, apiDocument, apiFetch, apiList, isShown, type NetworkError } from "../api/client";
import type { SetupStateView } from "../api/setup";
import type { HTTPSSpecRecord } from "../api/https";
import type { AvailabilityAnswer, BackupVault, InsightsSettings, InsightsSettingsSpec, PlatformBackupPolicy, PlatformRecoveryPoint } from "../api/types";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { KeyValueList } from "../components/Data";
import { TextField } from "../components/Field";
import { Guarded } from "../components/Guarded";
import { FormFailure, RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { LoadingState, Notice } from "../components/States";
import { StatusText } from "../components/Status";
import { usePermissions } from "../hooks/usePermissions";
import { useNow, usePoll } from "../hooks/usePoll";
import { kitState } from "../lib/platformbackup";
import { specSummary } from "../lib/https";
import { Link } from "../lib/router";
import { putSpec } from "../lib/specWrite";
import { KitSection, PolicyForm } from "./PlatformBackup";

// Finish setting up (spec 033 item 9, plan decision 9): after the install,
// signed in as the first administrator. The currency goes through the cost
// settings and the backup through spec 038's policy and kit, as they are.
// The backup is recommended and starts open; skipping it takes a second
// click that says what's lost. POST /v1/setup/finish ends setup.

const finishPath = "/v1/setup/finish";
const policyPath = "/v1/platformbackup/policy";
const ownerOnly = "Only an Owner of the whole platform finishes setup.";

function readPolicy(s: AbortSignal) {
  return apiFetch<PlatformBackupPolicy>("GET", policyPath, undefined, s).catch((err: unknown) => {
    if (err instanceof ApiError && err.status === 404) return null;
    throw err;
  });
}

/** SetupFinishPage: /setup/finish. */
export function SetupFinishPage() {
  const setup = usePoll((s) => apiFetch<SetupStateView>("GET", "/v1/setup", undefined, s), 30_000, "setup-finish");
  if (setup.error) return <RequestError error={setup.error} what="the setup" />;
  if (!setup.data) return <LoadingState what="the setup" />;
  if (setup.data.state === "done") {
    const r = setup.data.record;
    return (
      <>
        <PageHeader title="Setup is finished" />
        {r ? (
          <KeyValueList
            items={[
              ["Finished", r.finishedAt ? `${new Date(r.finishedAt).toLocaleString()}${r.finishedBy ? ` by ${r.finishedBy}` : ""}` : "unknown"],
              ["Profile", r.choices?.profile ?? "unknown"],
              ["Packages", r.choices?.packages?.join(", ") || "none"],
            ]}
          />
        ) : (
          <p>Nothing is left to do here.</p>
        )}
        <p>
          <Link to="/">Go to the overview</Link>
        </p>
      </>
    );
  }
  return <Finish https={setup.data.record?.choices?.https} />;
}

function Finish({ https }: { https: HTTPSSpecRecord | undefined }) {
  const now = useNow();
  const policy = usePoll(readPolicy, 10_000, "finish-policy");
  const vaults = usePoll((s) => apiList<BackupVault>("/v1/backupvaults", s), 30_000, "finish-vaults");
  const points = usePoll((s) => apiList<PlatformRecoveryPoint>("/v1/platformbackup/backups", s), 30_000, "finish-points");
  const avail = usePoll((s) => apiFetch<AvailabilityAnswer>("GET", "/v1/availability", undefined, s), 30_000, "finish-health");
  const root = usePermissions({});
  const canFinish = root.can("serendip/setup/finish/action");
  // The backup is recommended: its form starts open until it's saved.
  const [editing, setEditing] = useState(true);
  const [skipping, setSkipping] = useState<"no" | "asked" | "yes">("no");
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();

  const p = policy.data ?? undefined;
  const kit = p ? kitState(p, avail.data?.platformBackup) : "none";
  const backupDone = p !== undefined && kit === "saved";
  const ready = backupDone || skipping === "yes";
  const refresh = () => {
    policy.refresh();
    avail.refresh();
  };

  async function finish() {
    setBusy(true);
    setFailure(undefined);
    try {
      await apiFetch<SetupStateView>("POST", finishPath);
      // A full load: the console reads the setup state again.
      window.location.assign("/");
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }

  return (
    <>
      <PageHeader title="Finish setting up" />
      <p className="state-body">Serendip is installed. Two settings are left, kept in its store: the currency costs are shown in, and Serendip's own backup.</p>

      <section className="section" aria-labelledby="finish-currency">
        <h2 id="finish-currency" className="section-title">
          Currency
        </h2>
        <Currency />
      </section>

      <section className="section" aria-labelledby="finish-backup">
        <div className="pipeline-head">
          <h2 id="finish-backup" className="section-title">
            Serendip's own backup (recommended)
          </h2>
          {backupDone ? <StatusText kind="ok">Set up</StatusText> : skipping === "yes" ? <StatusText kind="warn">Skipped</StatusText> : <StatusText kind="unknown">Not set up</StatusText>}
        </div>
        <p className="state-body">
          Backs up what Serendip needs to come back on a new machine: its store, the Secrets' values, the people who sign in and their roles. It needs a backup vault, and a recovery
          kit you save outside this cluster.
        </p>
        {policy.error ? (
          <RequestError error={policy.error} what="the platform backup policy" />
        ) : policy.data === undefined ? (
          <LoadingState what="the platform backup policy" />
        ) : skipping === "yes" ? (
          <p>
            Skipped. It can be set up at any time under <Link to="/platform/backup">Platform › Serendip's own backup</Link>.{" "}
            <button type="button" className="link-button" onClick={() => setSkipping("no")}>
              Set it up now instead
            </button>
          </p>
        ) : (
          <>
            {vaults.data && vaults.data.length === 0 && (
              <Notice>
                <p>
                  There's no backup vault yet. Add one under <Link to="/volumes/vaults/new">Create backup vault</Link> (its credentials are Secrets, made first through the API or{" "}
                  <span className="mono">serendip secrets create</span>), then come back here: the banner on every page leads back.
                </p>
              </Notice>
            )}
            {!p && editing && (
              <PolicyForm
                policy={undefined}
                vaults={vaults.data}
                points={points.data ?? []}
                onDone={() => {
                  setEditing(false);
                  refresh();
                }}
                onCancel={() => setEditing(false)}
              />
            )}
            {!p && !editing && (
              <div className="form-actions">
                <button type="button" className="button button--primary" onClick={() => setEditing(true)}>
                  Set up platform backups
                </button>
              </div>
            )}
            {p && <KitSection policy={p} state={kit} access={root} now={now} onChanged={refresh} />}
            {!backupDone && skipping === "no" && (
              <div className="form-actions">
                <button type="button" className="button" onClick={() => setSkipping("asked")}>
                  Skip the backup
                </button>
              </div>
            )}
            {skipping === "asked" && (
              <Notice tone="danger">
                <p>
                  Without it, nothing backs Serendip up. If this machine is lost, its people, roles and Secrets are lost with it, and every app's settings must be made again. Apps'
                  volumes have their own backups, which don't bring these back.
                </p>
                <div className="form-actions">
                  <button type="button" className="button" onClick={() => setSkipping("yes")}>
                    Skip it anyway
                  </button>
                  <button type="button" className="button button--primary" onClick={() => setSkipping("no")}>
                    Keep the backup
                  </button>
                </div>
              </Notice>
            )}
          </>
        )}
      </section>

      <section className="section" aria-labelledby="finish-https">
        <h2 id="finish-https" className="section-title">
          Domain and certificates
        </h2>
        <p>
          {https ? `Chosen at setup: ${specSummary(https)}.` : "Plain HTTP on this machine for now."} Its steps, its certificates{https?.certificateSource === "internalCA" ? " and the internal CA to trust in browsers" : ""} are
          under <Link to="/settings/domain">Settings › Domain and certificates</Link>, where HTTPS can be changed at any time. Nothing here is needed to finish.
        </p>
      </section>

      <section className="section" aria-labelledby="finish-done">
        <h2 id="finish-done" className="section-title">
          Finish
        </h2>
        {!ready && <p>Set up the backup and save its recovery kit, or skip it, to finish.</p>}
        {failure && <FormFailure error={failure} />}
        <div className="form-actions">
          <Guarded allowed={canFinish} label="Finish setup" reason={ownerOnly}>
            <button type="button" className="button button--primary" onClick={finish} disabled={busy || !ready}>
              {busy ? "Finishing…" : "Finish setup"}
            </button>
          </Guarded>
        </div>
        <ApiEquivalent request={{ method: "POST", path: finishPath }} />
      </section>
    </>
  );
}

function Currency() {
  const path = "/v1/insights/settings";
  const s = usePoll((sig) => apiDocument<InsightsSettings>(path, "spec", sig), 60_000, "finish-insights");
  const canWrite = usePermissions({}).can("serendip/insightssettings/write");
  const [currency, setCurrency] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [saved, setSaved] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  if (s.error) return <RequestError error={s.error} what="the cost settings" />;
  if (!s.data) return <LoadingState what="the cost settings" />;
  const opened = s.data;
  const value = currency ?? opened.spec.currency ?? "";
  const code = value.trim().toUpperCase();
  const error = code === "" || /^[A-Z]{3}$/.test(code) ? undefined : "Three letters, an ISO 4217 code such as EUR or LKR.";
  const spec: InsightsSettingsSpec = { ...opened.spec, ...(code ? { currency: code } : {}) };

  async function save(e: FormEvent) {
    e.preventDefault();
    if (error || !code) return;
    setBusy(true);
    setFailure(undefined);
    setSaved(false);
    try {
      await putSpec<InsightsSettingsSpec, InsightsSettings>(path, opened, spec);
      setCurrency(code);
      setSaved(true);
      s.refresh();
    } catch (err) {
      if (isShown(err)) setFailure(err);
    }
    setBusy(false);
  }

  return (
    <form className="panel form" onSubmit={save} noValidate aria-label="The currency for costs">
      <TextField
        id="finish-currency-code"
        label="Currency"
        value={value}
        onChange={(e) => {
          setCurrency(e.target.value);
          setSaved(false);
        }}
        hint="Costs and budgets are shown in it, never converted. Optional; it's fixed once any expense or budget exists."
        {...(error ? { error } : {})}
      />
      {failure && <FormFailure error={failure} />}
      {saved && <p role="status">Currency saved.</p>}
      <div className="form-actions">
        <Guarded allowed={canWrite} label="Save currency" reason="Only an Owner at / changes the cost settings.">
          <button className="button" type="submit" disabled={busy || !code || Boolean(error)}>
            Save currency
          </button>
        </Guarded>
      </div>
      <ApiEquivalent request={{ method: "PUT", path, body: { ...opened, spec } }} />
    </form>
  );
}
