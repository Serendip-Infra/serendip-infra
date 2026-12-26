import { useState, type FormEvent } from "react";
import { apiFetch, isShown, type ApiError, type NetworkError } from "../api/client";
import type { CertificateStatus, CertificatesView, ClientUpdate, HTTPSCheckReport, HTTPSPut, HTTPSView, ImportedCertificate } from "../api/https";
import type { Condition } from "../api/types";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { ConditionsTable, KeyValueList, SafeLink } from "../components/Data";
import { DeleteConfirm } from "../components/Delete";
import { Guarded } from "../components/Guarded";
import { FormFailure, RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { LoadingState, Notice } from "../components/States";
import { StatusText, type StatusKind } from "../components/Status";
import { usePermissions } from "../hooks/usePermissions";
import { useNow, usePoll } from "../hooks/usePoll";
import {
  addressOf,
  bodyOf,
  certificateSourceWords,
  certificateState,
  domainSourceWords,
  draftErrors,
  draftFrom,
  httpsConditionKind,
  infoConditions,
  reasonHelp,
  shownBody,
  stepConditions,
  type HTTPSDraft,
} from "../lib/https";
import { formatAge } from "../lib/time";
import { CATrust, CheckReport, HTTPSChoiceForm, RecordsTable, UploadFields, useCheck } from "./HTTPSForm";
import { SettingsTabs } from "./SettingsTabs";

// Settings › Domain and certificates (spec 034 plan decision 14): the
// platform's HTTPS setting, what the HTTPS reconciler reports for each step,
// the certificates it serves, the uploaded certificate and the internal CA's
// download. A change is stored and answered 202; the reconciler applies it.

const path = "/v1/platform/https";
const actions = {
  write: "serendip/platform/https/write",
  check: "serendip/platform/https/check/action",
  importWrite: "serendip/platform/certificates/write",
  importDelete: "serendip/platform/certificates/delete",
};
const hidden = "(hidden)";
type Failure = ApiError | NetworkError;

/** HTTPSSettingsPage: /settings/domain. */
export function HTTPSSettingsPage() {
  const now = useNow();
  const view = usePoll((s) => apiFetch<HTTPSView>("GET", path, undefined, s), 10_000, "https-settings");
  const access = usePermissions({});
  const [editing, setEditing] = useState(false);
  // What clients must update after the change just saved, from its answer;
  // shown until the person is done with it.
  const [updates, setUpdates] = useState<ClientUpdate[]>([]);
  const v = view.data;
  return (
    <>
      <PageHeader title="Settings" />
      <SettingsTabs current="domain" />
      {view.error ? (
        <RequestError error={view.error} what="the domain and certificates" />
      ) : !v ? (
        <LoadingState what="the domain and certificates" />
      ) : (
        <>
          <Summary v={v} now={now} />
          {updates.length > 0 && <ClientUpdates updates={updates} onDone={() => setUpdates([])} />}
          <section className="section" aria-labelledby="https-change">
            <div className="pipeline-head">
              <h2 id="https-change" className="section-title">
                Change
              </h2>
              {!editing && (
                <Guarded allowed={access.can(actions.write)} label="Change the domain or certificates" reason="Only an Owner at / changes the domain and certificates: the domain also says where sign-in sends its codes.">
                  <button type="button" className="button" onClick={() => setEditing(true)}>
                    Change the domain or certificates
                  </button>
                </Guarded>
              )}
            </div>
            {editing ? (
              <ChangeForm
                v={v}
                canCheck={access.can(actions.check)}
                onDone={(u) => {
                  setEditing(false);
                  setUpdates(u);
                  view.refresh();
                }}
                onCancel={() => setEditing(false)}
              />
            ) : (
              v.options.records && v.options.records.length > 0 && <RecordsTable records={v.options.records} publicAddresses={v.options.publicAddresses} />
            )}
          </section>
          <Certificates certs={v.status.certificates ?? []} now={now} />
          <Uploaded v={v} canImport={access.can(actions.importWrite)} canRemove={access.can(actions.importDelete)} now={now} onChanged={view.refresh} />
          {v.spec.certificateSource === "internalCA" && v.spec.domain && (
            <section className="section" aria-labelledby="https-trust">
              <h2 id="https-trust" className="section-title">
                Trust the internal CA
              </h2>
              <CATrust domain={v.spec.domain} idPrefix="https-trust" />
            </section>
          )}
          <ApiEquivalent request={{ method: "GET", path }} />
        </>
      )}
    </>
  );
}

/** A step's state in a word, from its condition. */
function stepWord(c: Condition | undefined, kind: StatusKind): string {
  if (!c) return "Not reported";
  if (c.reason === "HTTPSOff") return "Off";
  switch (kind) {
    case "ok":
      return "Ready";
    case "progress":
      return "In progress";
    case "error":
      return "Failed";
    case "warn":
      return "Not ready";
    default:
      return "Not reported";
  }
}

function Summary({ v, now }: { v: HTTPSView; now: Date }) {
  const conds = v.status.conditions ?? [];
  const find = (t: string) => conds.find((c) => c.type === t);
  const at = addressOf({ domainSource: v.spec.domainSource, domain: v.spec.domain });
  const ready = find("Ready");
  const applying = (v.status.observedGeneration ?? 0) < v.generation;
  const acme = v.spec.acme;
  const dir = acme ? (v.options.acmeDirectories.find((d) => d.url === acme.directory)?.name ?? acme.directory) : undefined;
  const dns = acme ? (v.options.dnsProviders.find((p) => p.name === acme.dns.provider)?.title ?? acme.dns.provider) : undefined;
  const overall: { kind: StatusKind; word: string } = !v.spec.domainSource || v.spec.domainSource === "localhost"
    ? { kind: "unknown", word: "HTTPS is off" }
    : applying
      ? { kind: "progress", word: `Applying the change (generation ${v.generation})` }
      : ready
        ? { kind: httpsConditionKind(ready), word: ready.status === "True" ? "Serving" : (stepWord(ready, httpsConditionKind(ready)) ?? "Not ready") }
        : { kind: "unknown", word: "Not applied yet" };
  return (
    <>
      <section className="section" aria-labelledby="https-now">
        <div className="pipeline-head">
          <h2 id="https-now" className="section-title">
            Domain and certificates
          </h2>
          <span role="status">
            <StatusText kind={overall.kind}>{overall.word}</StatusText>
          </span>
        </div>
        <KeyValueList
          items={[
            ["Console", at ? <SafeLink key="a" href={at} /> : "This machine's console port, over plain HTTP"],
            ["Sign-in and apps", v.spec.domain && at ? <span key="s" className="mono">{`https://identity.${v.spec.domain}/, https://<app>.${v.spec.domain}/`}</span> : "The gateway's port 30080, over plain HTTP"],
            ["Domain", domainSourceWords[v.spec.domainSource] ?? v.spec.domainSource],
            ...(v.spec.certificateSource ? ([["Certificates", certificateSourceWords[v.spec.certificateSource]]] as Array<[string, string]>) : []),
            ...(acme
              ? ([
                  ["ACME directory", dir ?? ""],
                  ["DNS provider", dns ?? ""],
                  ["Account email", acme.email || "none"],
                ] as Array<[string, string]>)
              : []),
            ["Changed", v.updatedAt ? `${formatAge(v.updatedAt, now)}${v.updatedBy ? ` by ${v.updatedBy}` : ""}` : "Never: every install starts here"],
          ]}
        />
        {ready && ready.status !== "True" && !applying && ready.message && (
          <Notice tone={httpsConditionKind(ready) === "error" ? "danger" : "warn"}>
            <p>{ready.message}</p>
          </Notice>
        )}
      </section>
      {v.spec.domainSource !== "localhost" && (
        <section className="section" aria-labelledby="https-steps">
          <h2 id="https-steps" className="section-title">
            Steps
          </h2>
          <div className="table-wrap">
            <table className="table" aria-label="Steps">
              <thead>
                <tr>
                  <th scope="col">Step</th>
                  <th scope="col">State</th>
                  <th scope="col">Detail</th>
                </tr>
              </thead>
              <tbody>
                {stepConditions.map(([type, title]) => {
                  const c = find(type);
                  const kind = c ? httpsConditionKind(c) : "unknown";
                  const help = c && c.status !== "True" && c.reason ? reasonHelp[c.reason] : undefined;
                  return (
                    <tr key={type}>
                      <td>{title}</td>
                      <td>
                        <StatusText kind={kind}>{stepWord(c, kind)}</StatusText>
                      </td>
                      <td>
                        {c?.message ?? ""}
                        {help ? <span className="field-hint"> {help}</span> : null}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
          {infoConditions.map((t) => {
            const c = find(t);
            if (c?.status !== "True") return null;
            return (
              <Notice key={t}>
                <p>
                  {c.message ? `${c.message}. ` : ""}
                  {t === "SingleNodeEndpoints"
                    ? "The console, sign-in and every app are reached through that machine alone, whatever the other machines run."
                    : "sslip.io's public DNS answers this name: if it's unreachable, or the machine's address changes, the names stop working. A domain of your own avoids both."}
                </p>
              </Notice>
            );
          })}
          <details>
            <summary>Every condition</summary>
            <ConditionsTable conditions={conds} now={now} kindOf={httpsConditionKind} />
          </details>
        </section>
      )}
    </>
  );
}

const clientWords: Record<string, string> = {
  signIn: "Sign-in",
  browsers: "Browsers and devices",
  cli: "The CLI",
  mcp: "Assistants (MCP)",
  apps: "Apps",
  agents: "Agents",
};

/** ClientUpdates: what clients must update after the change just saved (the PUT's answer). */
function ClientUpdates({ updates, onDone }: { updates: ClientUpdate[]; onDone: () => void }) {
  return (
    <section className="section" aria-labelledby="https-clients">
      <h2 id="https-clients" className="section-title">
        What clients must update
      </h2>
      <p className="field-hint">The change is saved and is being applied. Once it's ready:</p>
      <KeyValueList items={updates.map((u) => [clientWords[u.client] ?? u.client, u.action] as [string, string])} />
      <div className="form-actions">
        <button type="button" className="button" onClick={onDone}>
          Done
        </button>
      </div>
    </section>
  );
}

function ChangeForm({ v, canCheck, onDone, onCancel }: { v: HTTPSView; canCheck: boolean | undefined; onDone: (updates: ClientUpdate[]) => void; onCancel: () => void }) {
  // The draft is the setting as it was when the form opened, and so is the
  // generation it's saved against: the page polls on, and a change someone
  // else saves meanwhile makes the PUT a 409, never a silent overwrite.
  const [base] = useState(() => ({ spec: v.spec, generation: v.generation }));
  const [draft, setDraft] = useState<HTTPSDraft>(() => draftFrom(base.spec, v.options));
  const [submitted, setSubmitted] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<Failure>();
  const body: HTTPSPut = { ...bodyOf(draft, v.options, base.spec), generation: base.generation };
  const errors = draftErrors(draft, v.options, { stored: base.spec, imported: v.imported !== undefined });
  const shown = submitted ? errors : {};
  const checkBody: HTTPSPut = bodyOf(draft, v.options, base.spec);
  const checking = useCheck((signal) => apiFetch<HTTPSCheckReport>("POST", `${path}/check`, checkBody, signal, 60_000), JSON.stringify(checkBody));
  const turningOff = draft.domainSource === "localhost" && base.spec.domainSource !== "localhost";

  async function save(e: FormEvent) {
    e.preventDefault();
    setSubmitted(true);
    if (Object.keys(errors).length > 0) return;
    setBusy(true);
    setFailure(undefined);
    try {
      const answer = await apiFetch<HTTPSView>("PUT", path, body);
      onDone(answer.clientUpdates ?? []);
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }

  return (
    <form onSubmit={save} noValidate aria-label="Change the domain and certificates" className="rows">
      <HTTPSChoiceForm idPrefix="https-form" o={v.options} draft={draft} setDraft={setDraft} mode="settings" stored={base.spec} imported={v.imported} errors={shown} />
      {turningOff && (
        <Notice>
          <p>Turning HTTPS off removes the certificates and the listeners for {base.spec.domain}, and moves sign-in back to the gateway's port 30080: everyone signs in again.</p>
        </Notice>
      )}
      {draft.domainSource !== "localhost" && (
        <div className="rows">
          <p className="field-hint">Check looks the names up from this machine, asks the CA's directory and tries the DNS provider's credentials. It changes nothing.</p>
          <div className="form-actions">
            <Guarded allowed={canCheck} label="Check" reason="Only an Owner or a Contributor at / runs the check.">
              <button type="button" className="button" onClick={checking.check} disabled={checking.busy || Object.keys(errors).length > 0}>
                {checking.busy ? "Checking…" : "Check"}
              </button>
            </Guarded>
          </div>
          {checking.failure && <FormFailure error={checking.failure} />}
          {checking.report && <CheckReport report={checking.report} />}
        </div>
      )}
      {submitted && Object.keys(errors).length > 0 && <Notice tone="danger">Some fields need attention. Nothing was sent.</Notice>}
      {failure && <FormFailure error={failure} />}
      <div className="form-actions">
        <button className="button button--primary" type="submit" disabled={busy}>
          {busy ? "Saving…" : "Save"}
        </button>
        <button type="button" className="button" onClick={onCancel} disabled={busy}>
          Cancel
        </button>
      </div>
      <ApiEquivalent request={{ method: "PUT", path, body: shownBody(body, hidden) }} />
      {draft.domainSource !== "localhost" && <ApiEquivalent summary="The check through the API" request={{ method: "POST", path: `${path}/check`, body: shownBody(checkBody, hidden) }} />}
    </form>
  );
}

function dateText(iso: string | undefined, now: Date): string {
  if (!iso) return "unknown";
  const t = new Date(iso);
  const days = Math.round((t.getTime() - now.getTime()) / 86_400_000);
  const rel = days > 1 ? `in ${days} days` : days >= 0 ? "within a day" : `${-days} days ago`;
  return `${t.toLocaleDateString()} (${rel})`;
}

function Certificates({ certs, now }: { certs: CertificateStatus[]; now: Date }) {
  return (
    <section className="section" aria-labelledby="https-certs">
      <h2 id="https-certs" className="section-title">
        Certificates
      </h2>
      <p className="field-hint">What the platform serves, as last observed: renewed automatically, except an uploaded one.</p>
      {certs.length === 0 ? (
        <p className="state-body">None served yet.</p>
      ) : (
        <>
          <div className="table-wrap">
            <table className="table" aria-label="Certificates">
              <thead>
                <tr>
                  <th scope="col">Certificate</th>
                  <th scope="col">For</th>
                  <th scope="col">From</th>
                  <th scope="col">Valid until</th>
                  <th scope="col">Renews</th>
                  <th scope="col">State</th>
                </tr>
              </thead>
              <tbody>
                {certs.map((c) => {
                  const st = certificateState(c);
                  return (
                    <tr key={c.name}>
                      <td className="mono">{c.name}</td>
                      <td className="mono">{[...(c.dnsNames ?? []), ...(c.ipAddresses ?? [])].join(", ")}</td>
                      <td>
                        {c.source ? certificateSourceWords[c.source] : ""}
                        {c.issuer ? <span className="field-hint mono"> {c.issuer}</span> : null}
                      </td>
                      <td>{dateText(c.notAfter, now)}</td>
                      <td>{c.source === "imported" ? "Not renewed: upload a new one" : c.renewalTime ? dateText(c.renewalTime, now) : "unknown"}</td>
                      <td>
                        <StatusText kind={st.kind}>{st.word}</StatusText>
                        {st.message && st.kind !== "ok" ? <span className="field-hint"> {st.message}</span> : null}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
          {certs.map((c) => (
            <details key={c.name}>
              <summary>
                {c.name}: conditions and fingerprint
              </summary>
              <KeyValueList items={[["SHA-256", <span key="s" className="mono">{c.sha256 ?? "unknown"}</span>]]} />
              <ConditionsTable conditions={c.conditions} now={now} kindOf={httpsConditionKind} />
            </details>
          ))}
        </>
      )}
      <ApiEquivalent request={{ method: "GET", path: "/v1/platform/certificates" }} />
    </section>
  );
}

function Uploaded({ v, canImport, canRemove, now, onChanged }: { v: HTTPSView; canImport: boolean | undefined; canRemove: boolean | undefined; now: Date; onChanged: () => void }) {
  const [open, setOpen] = useState<"upload" | "remove">();
  const imp = v.imported;
  const inUse = v.spec.certificateSource === "imported";
  return (
    <section className="section" aria-labelledby="https-uploaded">
      <div className="pipeline-head">
        <h2 id="https-uploaded" className="section-title">
          Uploaded certificate
        </h2>
        {!open && (
          <div className="form-actions">
            <Guarded allowed={canImport} label={imp ? "Replace it" : "Upload a certificate"} reason="Only an Owner at / uploads a certificate.">
              <button type="button" className="button" onClick={() => setOpen("upload")}>
                {imp ? "Replace it" : "Upload a certificate"}
              </button>
            </Guarded>
            {imp && (
              <Guarded allowed={canRemove && !inUse} label="Remove it" reason={inUse ? "It's the certificates' source: choose another source first." : "Only an Owner at /, signed in as a person, removes it."}>
                <button type="button" className="button" onClick={() => setOpen("remove")}>
                  Remove it
                </button>
              </Guarded>
            )}
          </div>
        )}
      </div>
      {imp ? <ImportedFacts imp={imp} now={now} inUse={inUse} /> : <p className="state-body">None. Upload one to use your own certificate for the domain.</p>}
      {open === "upload" && (
        <UploadForm
          generation={v.generation}
          onDone={() => {
            setOpen(undefined);
            onChanged();
          }}
          onCancel={() => setOpen(undefined)}
        />
      )}
      {open === "remove" && imp && (
        <DeleteConfirm
          target={{ kind: "ImportedCertificate", id: imp.sha256, name: imp.names.join(", ") }}
          cascade={false}
          noun="uploaded certificate"
          path="/v1/platform/certificates/imported"
          note="Its key pair's Secret is removed too. It isn't served now, so nothing stops working."
          onDeleted={() => {
            setOpen(undefined);
            onChanged();
          }}
          onCancel={() => setOpen(undefined)}
        />
      )}
    </section>
  );
}

function ImportedFacts({ imp, now, inUse }: { imp: ImportedCertificate; now: Date; inUse: boolean }) {
  return (
    <KeyValueList
      items={[
        ["Names", <span key="n" className="mono">{imp.names.join(", ")}</span>],
        ["Issuer", imp.issuer ?? "unknown"],
        ["Valid until", dateText(imp.notAfter, now)],
        ["SHA-256", <span key="s" className="mono">{imp.sha256}</span>],
        ["Uploaded", `${formatAge(imp.importedAt, now)}${imp.importedBy ? ` by ${imp.importedBy}` : ""}`],
        ["In use", inUse ? "Yes: it serves the domain" : "No"],
      ]}
    />
  );
}

/** UploadForm sends a certificate and key; the key lives only in this form's state. */
function UploadForm({ generation: opened, onDone, onCancel }: { generation: number; onDone: () => void; onCancel: () => void }) {
  // Saved against the generation the form opened on, as the change form is.
  const [generation] = useState(opened);
  const [certificate, setCertificate] = useState("");
  const [key, setKey] = useState("");
  const [submitted, setSubmitted] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<Failure>();
  const errors: Record<string, string> = {};
  if (!certificate.includes("-----BEGIN")) errors.certificate = "The certificate, PEM: the server's first, then its intermediates.";
  if (!key.includes("-----BEGIN")) errors.key = "Its private key, PEM.";
  const importPath = "/v1/platform/certificates/imported";

  async function send(e: FormEvent) {
    e.preventDefault();
    setSubmitted(true);
    if (Object.keys(errors).length > 0) return;
    setBusy(true);
    setFailure(undefined);
    try {
      await apiFetch<CertificatesView>("PUT", importPath, { certificate, key, generation });
      setKey("");
      onDone();
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }

  return (
    <form className="panel form" onSubmit={send} noValidate aria-label="Upload a certificate">
      <p>
        It replaces the uploaded one, if any. It's checked first: it must load with its key, be for servers and not a CA's, and be valid for at least 7 more days; while it serves the domain, it
        must name the domain and *.domain.
      </p>
      <UploadFields
        idPrefix="https-upload"
        certificate={certificate}
        keyPem={key}
        onChange={(c, k) => {
          setCertificate(c);
          setKey(k);
        }}
        errors={submitted ? errors : {}}
      />
      {failure && <FormFailure error={failure} />}
      <div className="form-actions">
        <button className="button button--primary" type="submit" disabled={busy}>
          {busy ? "Uploading…" : "Upload"}
        </button>
        <button type="button" className="button" onClick={onCancel} disabled={busy}>
          Cancel
        </button>
      </div>
      <ApiEquivalent request={{ method: "PUT", path: importPath, body: { certificate: certificate ? "(the certificate's PEM)" : "", key: key ? hidden : "", generation } }} />
    </form>
  );
}
