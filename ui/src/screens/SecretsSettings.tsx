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
import { formatAge } from "../lib/time";
import { SettingsTabs } from "./SettingsTabs";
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
      <PageHeader crumbs={[{ label: "Settings", to: "/settings/notifications" }]} title="Secrets" />
      <SettingsTabs current="secrets" />

      <section className="section" aria-labelledby="ss-audit">
        <h2 id="ss-audit" className="section-title">
          Record every read of a secret
        </h2>
        <p className="state-body">
          Names the app and the secret each time one is read or written, never the value. The entries show under Reads on the secret's own page.
        </p>
        <p className="field-hint">They need the logs package, and are kept as long as it keeps logs.</p>
        {settings.error ? (
          <RequestError error={settings.error} what="the Secrets settings" />
        ) : !s || !words ? (
          <LoadingState what="the Secrets settings" />
        ) : (
          <>
            <KeyValueList
              items={[
                ["Recording", <StatusText kind={words.kind}>{words.word}</StatusText>],
                ...(applied?.message && applied.status !== "True" ? [["Status", applied.message] as [string, string]] : []),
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
            {confirming && body && (
              <ActionConfirm<SecretsSettings>
                label={s.spec.workloadAudit ? "Stop recording" : "Start recording"}
                request={{ method: "PUT", path: "/v1/secrets/settings", body }}
                confirm={s.spec.workloadAudit ? "Stop recording" : "Start recording"}
                busyLabel="Saving…"
                onDone={() => {
                  setConfirming(false);
                  settings.refresh();
                }}
                onCancel={() => setConfirming(false)}
              >
                {s.spec.workloadAudit ? (
                  <p>New reads aren't recorded any more. What's already recorded stays as long as logs are kept.</p>
                ) : (
                  <p>Every read and write is recorded from then on, for the whole platform. It adds log lines, and starts within a minute without a restart.</p>
                )}
              </ActionConfirm>
            )}
              <div className="form-actions">
                <Guarded allowed={canWrite} label={s.spec.workloadAudit ? "Stop recording" : "Start recording"} reason="Only an Owner of the whole platform can change this.">
                  <button type="button" className={s.spec.workloadAudit ? "button" : "button button--primary"} onClick={() => setConfirming(true)}>
                    {s.spec.workloadAudit ? "Stop recording" : "Start recording"}
                  </button>
                </Guarded>
              </div>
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
                "Apps without an identity",
                status.data.podAccessRestricted ? (
                  <StatusText kind="ok">Can't connect</StatusText>
                ) : (
                  <>
                    <StatusText kind="unknown">Can connect</StatusText>, but can't read any secret
                  </>
                ),
              ],
            ]}
          />
        )}
        <ApiEquivalent request={{ method: "GET", path: "/v1/secrets/status" }} />
      </section>
    </>
  );
}
