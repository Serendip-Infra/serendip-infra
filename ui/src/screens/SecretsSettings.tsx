import { useState } from "react";
import { apiFetch } from "../api/client";
import type { SecretsSettings, SecretsStatus } from "../api/types";
import { ActionConfirm } from "../components/ActionConfirm";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { KeyValueList } from "../components/Data";
import { Guarded } from "../components/Guarded";
import { RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { LoadingState } from "../components/States";
import { findCondition, StatusText, type StatusKind } from "../components/Status";
import { usePermissions } from "../hooks/usePermissions";
import { useNow, usePoll } from "../hooks/usePoll";
import { Link } from "../lib/router";
import { formatAge } from "../lib/time";
import { SettingsTabs } from "./SettingsTabs";
import { UpdatedLine } from "./common";
import { EncryptionBanner } from "./Secrets";

// The Secrets capability's settings (spec 036 plan decision 15): a
// singleton at "/", read by anyone who may read there and written only by
// an Owner of the whole platform. The workload audit is off by default, as
// Key Vault's diagnostic logs are.

const writeSettings = "serendip/secretssettings/write";

/** WorkloadAuditApplied in words: whether the store does what the setting says. */
function appliedWords(s: SecretsSettings): { kind: StatusKind; word: string } {
  const c = findCondition(s.status.conditions, "WorkloadAuditApplied");
  const on = s.spec.workloadAudit;
  if (!c) return { kind: "unknown", word: on ? "On, not applied yet" : "Off" };
  if (c.status === "True") return { kind: on ? "ok" : "unknown", word: on ? "On" : "Off" };
  if (c.reason === "Pending" || c.status === "Unknown") return { kind: "progress", word: on ? "Turning on" : "Turning off" };
  return { kind: "error", word: on ? "On, not applied" : "Off, not applied" };
}

export function SecretsSettingsPage() {
  const now = useNow();
  const settings = usePoll((s) => apiFetch<SecretsSettings>("GET", "/v1/secrets/settings", undefined, s), 10_000, "secrets-settings");
  const status = usePoll((s) => apiFetch<SecretsStatus>("GET", "/v1/secrets/status", undefined, s), 60_000, "secrets-status");
  const canWrite = usePermissions({}).can(writeSettings);
  const [confirming, setConfirming] = useState(false);
  const s = settings.data;
  const applied = s ? findCondition(s.status.conditions, "WorkloadAuditApplied") : undefined;
  const words = s ? appliedWords(s) : undefined;
  const body = s ? { metadata: { resourceVersion: s.metadata.resourceVersion ?? 0 }, spec: { workloadAudit: !s.spec.workloadAudit } } : undefined;

  return (
    <>
      <PageHeader crumbs={[{ label: "Settings", to: "/settings/notifications" }]} title="Secrets" meta={<UpdatedLine at={settings.updatedAt} now={now} />} />
      <SettingsTabs current="secrets" />

      <section className="section" aria-labelledby="ss-audit">
        <h2 id="ss-audit" className="section-title">
          Workload audit
        </h2>
        <p>
          The secrets store's own audit log of reads and writes of Secrets' values, by workloads with their own identity (Azure: Key Vault's diagnostic logs). Each
          entry names the deployment and the Secret, never a value. Every caller is recorded, Serendip's own checks too, which are most of the lines.
        </p>
        <p className="field-hint">
          The entries reach the logs package when it's installed and are kept for as long as it keeps logs. Log Readers see a Secret's entries on its page.
        </p>
        {settings.error ? (
          <RequestError error={settings.error} what="the Secrets settings" />
        ) : !s || !words ? (
          <LoadingState what="the Secrets settings" />
        ) : (
          <>
            <KeyValueList
              items={[
                ["Audit", <StatusText kind={words.kind}>{words.word}</StatusText>],
                ...(applied?.message ? [["Status", applied.message] as [string, string]] : []),
                ...(applied?.status === "True" && s.spec.workloadAudit
                  ? [
                      [
                        "Recording since",
                        <time dateTime={applied.lastTransitionTime} title={applied.lastTransitionTime}>
                          {formatAge(applied.lastTransitionTime, now)}
                        </time>,
                      ] as [string, React.ReactNode],
                    ]
                  : []),
              ]}
            />
            {confirming && body ? (
              <ActionConfirm<SecretsSettings>
                label={s.spec.workloadAudit ? "Turn the workload audit off" : "Turn the workload audit on"}
                request={{ method: "PUT", path: "/v1/secrets/settings", body }}
                confirm={s.spec.workloadAudit ? "Turn it off" : "Turn it on"}
                busyLabel="Saving…"
                onDone={() => {
                  setConfirming(false);
                  settings.refresh();
                }}
                onCancel={() => setConfirming(false)}
              >
                {s.spec.workloadAudit ? (
                  <p>Turn the workload audit off? The secrets store stops recording accesses. Entries already recorded stay for as long as logs are kept.</p>
                ) : (
                  <p>
                    Turn the workload audit on for the whole platform? The secrets store records every read and write of a value from then on, which adds log lines
                    for every Secret it holds. It takes about a minute to apply, with no restart.
                  </p>
                )}
              </ActionConfirm>
            ) : (
              <div className="form-actions">
                <Guarded allowed={canWrite} label={s.spec.workloadAudit ? "Turn it off" : "Turn it on"} reason="Only an Owner of the whole platform can change this.">
                  <button type="button" className={s.spec.workloadAudit ? "button" : "button button--primary"} onClick={() => setConfirming(true)}>
                    {s.spec.workloadAudit ? "Turn it off" : "Turn it on"}
                  </button>
                </Guarded>
              </div>
            )}
          </>
        )}
        <ApiEquivalent request={{ method: "GET", path: "/v1/secrets/settings" }} />
      </section>

      <section className="section" aria-labelledby="ss-store">
        <h2 id="ss-store" className="section-title">
          Secrets store
        </h2>
        <EncryptionBanner />
        {status.data && (
          <KeyValueList
            items={[
              ["Ready", status.data.ready ? <StatusText kind="ok">Ready</StatusText> : <StatusText kind="warn">Not ready</StatusText>],
              [
                "Pods without an identity",
                status.data.podAccessRestricted ? (
                  <StatusText kind="ok">Can't connect</StatusText>
                ) : (
                  <>
                    <StatusText kind="unknown">Can connect</StatusText> They're still refused every Secret without a role; on Cilium a network policy keeps them out too.
                  </>
                ),
              ],
            ]}
          />
        )}
        <p className="field-hint">
          A Secret's own page shows where its value is kept and who last wrote it. Deployments get an identity in their <Link to="/applications">components'</Link>{" "}
          environment settings.
        </p>
        <ApiEquivalent request={{ method: "GET", path: "/v1/secrets/status" }} />
      </section>
    </>
  );
}
