import { useEffect, useRef, useState } from "react";
import { apiFetch, ApiError, isShown, type NetworkError } from "../api/client";
import type { CAView, DNSRecord, HTTPSCheckReport, HTTPSFormOptions, HTTPSSpecBody, ImportedCertificate } from "../api/https";
import { secretSet } from "../api/https";
import { KeyValueList } from "../components/Data";
import { SelectField, TextAreaField, TextField } from "../components/Field";
import { FormFailure } from "../components/RequestError";
import { LoadingState, Notice } from "../components/States";
import { StatusText } from "../components/Status";
import { checkKind, credentialsChanged, domainOf, fieldNeeded, keptCredentials, loginCommand, pemToDer, providerFields, sourcesFor, withDomainSource, type HTTPSDraft } from "../lib/https";

// The "Domain and certificates" form (spec 034 plan decision 14), shared by
// the setup wizard's page and Settings › Domain and certificates, with the
// check's report, the DNS records to make, the upload's fields and the
// internal CA's download. It only draws: the server checks every change,
// and the reconciler applies it.

type Failure = ApiError | NetworkError;

/** Where the form is: the wizard (before the install) or the settings page (a stored setting). */
export type FormMode = "setup" | "settings";

const otherDirectory = "other";

/**
 * switchWords says what saving the form restarts (RP-317). A new domain, or
 * HTTPS turned on, changes the apps' DataPlane and the gateway's ports, so
 * every app and the gateway's proxy restart once, and sign-in moves to the
 * new issuer. Certificates alone change only the Secret the gateway and
 * the console serve: nothing restarts and sign-in stays where it is. At
 * setup nothing runs yet.
 */
export function switchWords(mode: FormMode, draft: HTTPSDraft, stored: HTTPSSpecBody | undefined): string {
  const domain = domainOf(draft) || "<domain>";
  if (mode === "setup") {
    return `Sign-in will be at identity.${domain}. Changing the domain later, under Settings › Domain and certificates, restarts every app and the gateway's proxy once, and everyone signs in again.`;
  }
  const storedDomain = stored && stored.domainSource !== "localhost" ? (stored.domain ?? "").toLowerCase() : "";
  if (storedDomain !== "" && storedDomain === domainOf(draft)) {
    return `Changing only the certificates restarts no app, and sign-in stays at identity.${domain}: the gateway and the console serve the new certificates once they're issued.`;
  }
  return `Turning HTTPS on, or changing the domain, restarts every app and the gateway's proxy once, and moves sign-in to identity.${domain}: everyone signs in again, and tokens from before stop working.`;
}

/**
 * HTTPSChoiceForm is the domain, the certificates' source and the ACME
 * settings. stored is the setting as GET answered it (settings only): its
 * stored DNS credentials show as stored and are kept unless replaced.
 */
export function HTTPSChoiceForm({
  idPrefix,
  o,
  draft,
  setDraft,
  mode,
  stored,
  imported,
  recommendedWithDomain,
  errors,
}: {
  idPrefix: string;
  o: HTTPSFormOptions | undefined;
  draft: HTTPSDraft;
  setDraft: (d: HTTPSDraft) => void;
  mode: FormMode;
  stored?: HTTPSSpecBody | undefined;
  /** The uploaded certificate, on the settings page. */
  imported?: ImportedCertificate | undefined;
  /** The wizard's choice for a person with a domain (labelled recommended). */
  recommendedWithDomain?: HTTPSSpecBody | undefined;
  errors: Record<string, string>;
}) {
  const id = (k: string) => `${idPrefix}-${k}`;
  const err = (k: string) => (errors[k] ? { error: errors[k] } : {});
  const set = (p: Partial<HTTPSDraft>) => setDraft({ ...draft, ...p });
  const names = o?.addressNames ?? [];
  const from = o?.addressesFrom === "primaryNode" ? "the primary Node" : "this machine";
  const sources = sourcesFor(o, draft.domainSource);
  const knownDirectory = (o?.acmeDirectories ?? []).some((x) => x.url === draft.directory);
  const [otherDir, setOtherDir] = useState(!knownDirectory && draft.directory !== "");
  const provider = o?.dnsProviders.find((p) => p.name === draft.provider);
  const fields = providerFields(provider);
  const kept = keptCredentials(draft, o, stored);
  const askAgain = credentialsChanged(draft, o, stored);
  const withDomainRec = recommendedWithDomain?.certificateSource;

  return (
    <div className="panel form">
      <fieldset className="rows">
        <legend className="section-title">The domain</legend>
        <div>
          <label className="checkbox">
            <input type="radio" name={id("ds")} checked={draft.domainSource === "addressName"} disabled={names.length === 0} onChange={() => setDraft(withDomainSource(draft, "addressName", o))} />
            <span>An address name for this machine{mode === "setup" && names.length > 0 ? " (recommended)" : ""}</span>
          </label>
          <p className="field-hint">
            {names.length === 0
              ? `Not offered: no IPv4 address of ${from} is known.`
              : "A name under sslip.io that resolves to one of the machine's addresses, so nothing needs registering. With Serendip's internal CA only. It depends on sslip.io's public DNS and on the address staying the same."}
          </p>
        </div>
        <div>
          <label className="checkbox">
            <input type="radio" name={id("ds")} checked={draft.domainSource === "ownDomain"} onChange={() => setDraft(withDomainSource(draft, "ownDomain", o))} />
            <span>Your own domain{mode === "setup" && withDomainRec ? " (recommended if you have one)" : ""}</span>
          </label>
          <p className="field-hint">A name you control, such as lab.example.com. You make two DNS records for it, pointing at this machine.</p>
        </div>
        <div>
          <label className="checkbox">
            <input type="radio" name={id("ds")} checked={draft.domainSource === "localhost"} onChange={() => setDraft(withDomainSource(draft, "localhost", o))} />
            <span>{mode === "setup" ? "Decide later: plain HTTP on this machine" : "Off: plain HTTP on this machine"}</span>
          </label>
          <p className="field-hint">
            {mode === "setup"
              ? "As before: the console on this machine's port, sign-in and apps on the gateway's port 30080. HTTPS can be set at any time under Settings › Domain and certificates."
              : "The console on this machine's port, sign-in and apps on the gateway's port 30080. The certificates and the listeners for the domain are removed."}
          </p>
        </div>
      </fieldset>

      {draft.domainSource === "addressName" && names.length > 0 && (
        <SelectField
          id={id("address-name")}
          label="Address name"
          hint={`From ${from}'s addresses. Choose the one the people and machines that use Serendip can reach (a LAN or Tailscale address).`}
          value={draft.addressName}
          onChange={(e) => set({ addressName: e.target.value })}
          options={names.map((n) => ({ value: n, label: n }))}
          {...err("addressName")}
        />
      )}
      {draft.domainSource === "ownDomain" && (
        <TextField
          id={id("domain")}
          label="Domain"
          mono
          hint="The console at it, sign-in at identity.<domain>, apps at names under it."
          value={draft.domain}
          onChange={(e) => set({ domain: e.target.value })}
          {...err("domain")}
        />
      )}

      {draft.domainSource !== "localhost" && (
        <fieldset className="rows">
          <legend className="section-title">The certificates</legend>
          {sources.includes("internalCA") && (
            <div>
              <label className="checkbox">
                <input type="radio" name={id("cs")} checked={draft.certificateSource === "internalCA"} onChange={() => set({ certificateSource: "internalCA" })} />
                <span>Serendip's internal CA{mode === "setup" && draft.domainSource === "addressName" ? " (recommended)" : ""}</span>
              </label>
              <p className="field-hint">
                Works now, with no account anywhere. Each browser and device trusts the CA once, compared by its fingerprint: the download and the steps are{" "}
                {mode === "setup" ? "on the last page of setup" : "below"}.
              </p>
            </div>
          )}
          {sources.includes("acme") && (
            <div>
              <label className="checkbox">
                <input type="radio" name={id("cs")} checked={draft.certificateSource === "acme"} onChange={() => set({ certificateSource: "acme", directory: draft.directory || (o?.acmeDirectories[0]?.url ?? "") })} />
                <span>A public CA by ACME, such as Let's Encrypt{mode === "setup" && withDomainRec === "acme" ? " (recommended)" : ""}</span>
              </label>
              <p className="field-hint">Trusted by every browser. The CA checks that you control the domain through DNS records, written by your DNS provider's API with a token you give.</p>
            </div>
          )}
          {sources.includes("imported") && (
            <div>
              <label className="checkbox">
                <input type="radio" name={id("cs")} checked={draft.certificateSource === "imported"} disabled={mode === "settings" && !imported} onChange={() => set({ certificateSource: "imported" })} />
                <span>A certificate you upload</span>
              </label>
              <p className="field-hint">
                One certificate naming both the domain and *.domain, with its key, valid for at least 7 more days. Serendip doesn't renew it.
                {mode === "settings" && !imported ? " Upload it under “Uploaded certificate” first." : ""}
              </p>
            </div>
          )}
          {errors.certificateSource && <p className="field-error">{errors.certificateSource}</p>}
        </fieldset>
      )}

      {draft.domainSource !== "localhost" && draft.certificateSource === "acme" && (
        <fieldset className="rows">
          <legend className="section-title">The ACME CA</legend>
          <p className="field-hint">
            Whoever controls the domain's DNS can get certificates for it, so guard that account: two-factor sign-in on it, a token that edits DNS in this one zone only, and a CAA record that lets only this CA issue (for Let's Encrypt, <code>0 issue "letsencrypt.org"</code>). The check warns when there's no CAA record.
          </p>
          <SelectField
            id={id("directory")}
            label="Directory"
            hint="Try the staging directory first: its certificates aren't trusted by browsers, and its limits are wider. Let's Encrypt's production allows 5 certificates for the same names a week, so switch once staging works (the switch issues both certificates again)."
            value={otherDir ? otherDirectory : draft.directory}
            onChange={(e) => {
              if (e.target.value === otherDirectory) {
                setOtherDir(true);
                set({ directory: "" });
              } else {
                setOtherDir(false);
                set({ directory: e.target.value });
              }
            }}
            options={[...(o?.acmeDirectories ?? []).map((d) => ({ value: d.url, label: d.staging ? `${d.name}: test certificates` : d.name })), { value: otherDirectory, label: "Another ACME directory" }]}
            {...(otherDir ? {} : err("directory"))}
          />
          {otherDir && <TextField id={id("directory-url")} label="Directory URL" mono hint="The CA's ACME directory, https." value={draft.directory} onChange={(e) => set({ directory: e.target.value })} {...err("directory")} />}
          <TextField id={id("email")} label="Account email" hint="Optional. The CA may write about the account to it." value={draft.email} onChange={(e) => set({ email: e.target.value })} {...err("email")} />
          <SelectField
            id={id("provider")}
            label="DNS provider"
            hint="Where the domain's zone is. The CA asks for a TXT record under it; Serendip writes it through the provider's API."
            value={draft.provider}
            onChange={(e) => set({ provider: e.target.value })}
            options={[{ value: "", label: "Choose…" }, ...(o?.dnsProviders ?? []).map((p) => ({ value: p.name, label: `${p.title}${p.tested ? "" : " (supported, not tested here)"}` }))]}
            {...err("provider")}
          />
          {fields.settings.map((f) => (
            <TextField
              key={f.name}
              id={id(`setting-${f.name}`)}
              label={`${f.name}${fieldNeeded(f, draft.settings) ? "" : " (optional)"}`}
              mono
              {...(f.description ? { hint: f.description } : {})}
              value={draft.settings[f.name] ?? ""}
              onChange={(e) => set({ settings: { ...draft.settings, [f.name]: e.target.value } })}
              {...err(`field.${f.name}`)}
            />
          ))}
          {fields.credentials.map((f) => (
            <TextField
              key={f.name}
              id={id(`credential-${f.name}`)}
              label={`${f.name}${fieldNeeded(f, draft.settings) ? "" : " (optional)"}`}
              type="password"
              autoComplete="off"
              hint={`${f.description ?? ""}${kept[f.name] === secretSet ? " Stored: leave it empty to keep it." : askAgain ? " The settings changed, so the stored credentials aren't kept: give them again." : ""} Kept in a Kubernetes Secret, never in Serendip's store, and never shown again.`.trim()}
              value={draft.credentials[f.name] ?? ""}
              onChange={(e) => set({ credentials: { ...draft.credentials, [f.name]: e.target.value } })}
              {...err(`field.${f.name}`)}
            />
          ))}
        </fieldset>
      )}

      {mode === "setup" && draft.domainSource !== "localhost" && draft.certificateSource === "imported" && (
        <UploadFields idPrefix={id("upload")} certificate={draft.certificate} keyPem={draft.key} onChange={(certificate, key) => set({ certificate, key })} errors={errors} />
      )}

      {draft.domainSource !== "localhost" && (
        <Notice>
          <p>{switchWords(mode, draft, stored)}</p>
        </Notice>
      )}
    </div>
  );
}

const maxPEM = 64 * 1024;

/** UploadFields: a certificate and its key, PEM, pasted or read from files. The key stays in the caller's state only. */
export function UploadFields({
  idPrefix,
  certificate,
  keyPem,
  onChange,
  errors,
}: {
  idPrefix: string;
  certificate: string;
  keyPem: string;
  onChange: (certificate: string, key: string) => void;
  errors: Record<string, string>;
}) {
  const [fileError, setFileError] = useState<string>();
  function read(f: File | undefined, which: "certificate" | "key") {
    setFileError(undefined);
    if (!f) return;
    if (f.size > maxPEM) {
      setFileError("That file is too big to be a PEM certificate or key.");
      return;
    }
    f.text().then(
      (t) => (which === "certificate" ? onChange(t, keyPem) : onChange(certificate, t)),
      () => setFileError("The file couldn't be read."),
    );
  }
  return (
    <fieldset className="rows">
      <legend className="section-title">The certificate and its key</legend>
      <TextAreaField
        id={`${idPrefix}-cert`}
        label="Certificate, PEM"
        rows={6}
        hint="The server's certificate first, then its intermediates. It must name the domain and *.domain."
        value={certificate}
        onChange={(e) => onChange(e.target.value, keyPem)}
        {...(errors.certificate ? { error: errors.certificate } : {})}
      />
      <div className="field">
        <label htmlFor={`${idPrefix}-cert-file`}>Or the certificate's file</label>
        <input id={`${idPrefix}-cert-file`} type="file" accept=".pem,.crt,.cer,text/plain" onChange={(e) => read(e.target.files?.[0], "certificate")} />
      </div>
      <TextAreaField
        id={`${idPrefix}-key`}
        label="Private key, PEM"
        rows={4}
        hint="Sent to serendipd once, kept in a Kubernetes Secret, and never shown or answered again."
        value={keyPem}
        onChange={(e) => onChange(certificate, e.target.value)}
        {...(errors.key ? { error: errors.key } : {})}
      />
      <div className="field">
        <label htmlFor={`${idPrefix}-key-file`}>Or the key's file</label>
        <input id={`${idPrefix}-key-file`} type="file" accept=".pem,.key,text/plain" onChange={(e) => read(e.target.files?.[0], "key")} />
        {fileError && <span className="field-error">{fileError}</span>}
      </div>
    </fieldset>
  );
}

const checkTitles: Record<string, string> = {
  name: "Name resolves here",
  caa: "CAA records allow the CA",
  acmeDirectory: "ACME directory answers",
  dnsCredentials: "DNS provider's credentials",
  importedCertificate: "Uploaded certificate",
};

/** CheckReport: what the check found, with the records to make. */
export function CheckReport({ report }: { report: HTTPSCheckReport }) {
  return (
    <section className="rows" aria-label="Check results">
      <p role="status">
        {!report.ok ? (
          <StatusText kind="warn">Some checks need attention</StatusText>
        ) : report.checks.some((c) => c.result === "Warning") ? (
          <StatusText kind="warn">No check failed; see the warnings</StatusText>
        ) : (
          <StatusText kind="ok">Every check passed</StatusText>
        )}
      </p>
      <p className="field-hint">
        Compared with {report.addressesFrom === "primaryNode" ? "the primary Node's" : "this machine's"} addresses: {report.nodeAddresses.length > 0 ? report.nodeAddresses.join(", ") : "none known"}.
      </p>
      {report.records && report.records.length > 0 && <RecordsTable records={report.records} publicAddresses={report.publicAddresses} />}
      <div className="table-wrap">
        <table className="table" aria-label="Checks">
          <thead>
            <tr>
              <th scope="col">Check</th>
              <th scope="col">For</th>
              <th scope="col">Result</th>
              <th scope="col">Detail</th>
            </tr>
          </thead>
          <tbody>
            {report.checks.map((c, i) => (
              <tr key={`${c.name}-${c.target ?? ""}-${i}`}>
                <td>{checkTitles[c.name] ?? c.name}</td>
                <td className="mono">{c.target ?? ""}</td>
                <td>
                  <StatusText kind={checkKind(c.result)}>{c.result}</StatusText>
                </td>
                <td>
                  {c.message}
                  {c.addresses && c.addresses.length > 0 ? <span className="field-hint"> Answers: {c.addresses.join(", ")}.</span> : null}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </section>
  );
}

/**
 * RecordsTable: the DNS records the operator makes at their DNS provider. publicAddresses are the
 * machine's internet addresses: the records leave them out while it has another, and say so.
 */
export function RecordsTable({ records, publicAddresses = [] }: { records: DNSRecord[]; publicAddresses?: string[] | undefined }) {
  const onlyPublic = publicAddresses.length > 0 && records.every((r) => r.type === "CAA" || r.values.every((v) => publicAddresses.includes(v)));
  return (
    <div className="rows">
      <p>Make these records at your DNS provider (any one of the addresses will do; for a machine reached over Tailscale, its Tailscale address):</p>
      {publicAddresses.length > 0 && (
        <p role="note">
          <StatusText kind="warn">{onlyPublic ? "Only public addresses" : "Public address left out"}</StatusText>{" "}
          {onlyPublic
            ? `This machine's addresses are public (${publicAddresses.join(", ")}): wherever the network lets connections in, the platform is reachable from the internet. Serendip expects nothing inbound; a VPN address keeps it so.`
            : `This machine also has a public address (${publicAddresses.join(", ")}). The records leave it out: a record naming it makes the platform reachable from the internet wherever the network lets connections in.`}
        </p>
      )}
      <div className="table-wrap">
        <table className="table" aria-label="DNS records to make">
          <thead>
            <tr>
              <th scope="col">Name</th>
              <th scope="col">Type</th>
              <th scope="col">Value</th>
            </tr>
          </thead>
          <tbody>
            {records.map((r) => (
              <tr key={`${r.name}-${r.type}`}>
                <td className="mono">{r.name}</td>
                <td className="mono">{r.type}</td>
                <td className="mono">{r.values.join(", ")}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}

/** useCheck runs a check (the API's or setup's) and keeps its report until the form changes. */
export function useCheck(run: (signal?: AbortSignal) => Promise<HTTPSCheckReport>, key: string) {
  const [report, setReport] = useState<HTTPSCheckReport>();
  const [failure, setFailure] = useState<Failure>();
  const [busy, setBusy] = useState(false);
  // The check in flight: a report is about the form as it was checked, so a
  // change to the form, a new check or leaving the page drops its answer.
  const inFlight = useRef<AbortController | undefined>(undefined);
  useEffect(() => {
    inFlight.current?.abort();
    inFlight.current = undefined;
    setReport(undefined);
    setFailure(undefined);
    setBusy(false);
  }, [key]);
  useEffect(() => () => inFlight.current?.abort(), []);
  async function check() {
    inFlight.current?.abort();
    const mine = new AbortController();
    inFlight.current = mine;
    setBusy(true);
    setFailure(undefined);
    try {
      const r = await run(mine.signal);
      if (inFlight.current === mine) setReport(r);
    } catch (err) {
      if (inFlight.current === mine && isShown(err)) setFailure(err);
    }
    if (inFlight.current === mine) {
      inFlight.current = undefined;
      setBusy(false);
    }
  }
  return { report, failure, busy, check };
}

// ---- The internal CA, for browsers, devices and the CLI ----

const derName = "serendip-internal-ca.cer";
const pemName = "serendip-internal-ca.crt";

function download(name: string, data: BlobPart, type: string) {
  const url = URL.createObjectURL(new Blob([data], { type }));
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 10_000);
}

/** useCA reads the internal CA's certificate and fingerprint (no sign-in needed). */
export function useCA() {
  const [ca, setCA] = useState<CAView>();
  const [failure, setFailure] = useState<Failure>();
  useEffect(() => {
    const ctrl = new AbortController();
    apiFetch<CAView>("GET", "/v1/platform/https/ca", undefined, ctrl.signal)
      .then(setCA)
      .catch((err: unknown) => {
        if (!ctrl.signal.aborted && isShown(err)) setFailure(err);
      });
    return () => ctrl.abort();
  }, []);
  return { ca, failure };
}

/**
 * CATrust offers the internal CA's certificate, its fingerprint to compare,
 * the CLI's sign-in that pins it, and each system's steps. domain is D,
 * for the CLI's line; empty leaves it out.
 */
export function CATrust({ domain, idPrefix }: { domain: string; idPrefix: string }) {
  const { ca, failure } = useCA();
  const [copied, setCopied] = useState<"login" | "sha" | "failed">();
  if (failure) {
    if (failure instanceof ApiError && failure.status === 503) return <p>The internal CA isn't available yet: it's made with the platform's certificates. Come back here in a minute.</p>;
    return <FormFailure error={failure} />;
  }
  if (!ca) return <LoadingState what="the internal CA" />;
  const login = domain ? loginCommand(domain, ca.sha256) : "";
  async function copy(text: string, what: "login" | "sha") {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(what);
    } catch {
      setCopied("failed");
    }
  }
  let der: Uint8Array | undefined;
  try {
    der = pemToDer(ca.certificate);
  } catch {
    der = undefined;
  }
  return (
    <div className="rows">
      <p>
        Browsers, phones and the CLI trust the platform's addresses once they trust this CA. Before you trust it, compare its SHA-256 fingerprint with the one your system shows for the
        file: it's the same on every page that offers it, and in <span className="mono">serendip https ca</span> on the node.
      </p>
      <KeyValueList items={[["SHA-256 fingerprint", <span key="sha" className="mono" translate="no">{ca.sha256}</span>]]} />
      <div className="form-actions">
        {der && (
          <button type="button" className="button button--primary" onClick={() => download(derName, der as BlobPart, "application/pkix-cert")}>
            Download the CA (.cer)
          </button>
        )}
        <button type="button" className="button" onClick={() => download(pemName, ca.certificate, "application/x-pem-file")}>
          Download as PEM (.crt, for Linux)
        </button>
        <button type="button" className="button" onClick={() => copy(ca.sha256, "sha")}>
          {copied === "sha" ? "Copied" : "Copy fingerprint"}
        </button>
      </div>
      <p className="field-hint">The .cer file is the certificate itself (DER), so its file hash is the fingerprint above.</p>
      {login && (
        <>
          <p>The CLI, on any machine, trusts it by the fingerprint at sign-in:</p>
          <pre className="text-block mono" translate="no">
            {login}
          </pre>
          <div className="form-actions">
            <button type="button" className="button" onClick={() => copy(login, "login")}>
              {copied === "login" ? "Copied" : "Copy command"}
            </button>
          </div>
        </>
      )}
      {copied === "failed" && <p className="field-error">The browser didn't allow copying. Select the text and copy it.</p>}
      <TrustSteps idPrefix={idPrefix} />
    </div>
  );
}

/** Each system's steps to trust the CA, behind a disclosure each. */
function TrustSteps({ idPrefix }: { idPrefix: string }) {
  return (
    <div className="rows" aria-label="Steps to trust the CA" id={`${idPrefix}-steps`}>
      <details>
        <summary>Windows (Edge, Chrome)</summary>
        <ol>
          <li>Download the CA (.cer).</li>
          <li>
            Compare: in PowerShell, <span className="mono">certutil -hashfile $HOME\Downloads\{derName} SHA256</span> prints the fingerprint (older Windows puts spaces in it).
          </li>
          <li>Double-click the file, then Install Certificate… › Current User › Place all certificates in the following store › Browse › Trusted Root Certification Authorities › Next › Finish, and Yes to the warning.</li>
          <li>Restart the browser.</li>
        </ol>
        <p className="field-hint">
          Windows' own curl also needs <span className="mono">--ssl-no-revoke</span> with these certificates, because this CA publishes no revocation list. The serendip CLI doesn't use
          Windows' store: it trusts the CA by its fingerprint at sign-in.
        </p>
      </details>
      <details>
        <summary>macOS (Safari, Chrome)</summary>
        <ol>
          <li>Download the CA (.cer).</li>
          <li>
            Compare: <span className="mono">shasum -a 256 ~/Downloads/{derName}</span>
          </li>
          <li>Double-click the file: Keychain Access adds it to the login keychain. Double-click the certificate there, open Trust, set “When using this certificate” to Always Trust, and close it with your password.</li>
        </ol>
      </details>
      <details>
        <summary>Linux (the system and Chrome)</summary>
        <ol>
          <li>Download it as PEM (.crt).</li>
          <li>
            Compare: <span className="mono">openssl x509 -in {pemName} -noout -fingerprint -sha256</span> (the same digits, in capitals with colons).
          </li>
          <li>
            Debian and Ubuntu: <span className="mono">sudo cp {pemName} /usr/local/share/ca-certificates/ && sudo update-ca-certificates</span>. Fedora and RHEL:{" "}
            <span className="mono">sudo trust anchor {pemName}</span>.
          </li>
          <li>Chrome and Chromium: Settings › Privacy and security › Security › Manage certificates, then import it as a trusted authority for websites.</li>
        </ol>
      </details>
      <details>
        <summary>Firefox (every system)</summary>
        <ol>
          <li>Firefox keeps its own list. Settings › Privacy & Security › Certificates › View Certificates… › Authorities › Import…, choose the file (.cer or .crt).</li>
          <li>Tick “Trust this CA to identify websites”, compare the SHA-256 fingerprint it shows under View, then OK.</li>
        </ol>
      </details>
      <details>
        <summary>Android</summary>
        <ol>
          <li>Download the CA (.cer) on the phone.</li>
          <li>Settings › Security › More security settings › Encryption & credentials › Install a certificate › CA certificate, then Install anyway and choose the file. The path differs a little between makers.</li>
          <li>Compare the fingerprint under Trusted credentials › User, where the certificate's details show its SHA-256.</li>
        </ol>
        <p className="field-hint">Chrome trusts it after this. Other apps trust certificates added by the user only if they choose to.</p>
      </details>
      <details>
        <summary>iPhone and iPad</summary>
        <ol>
          <li>Open this page in Safari on the device and download the CA (.cer), then Allow.</li>
          <li>Settings › General › VPN & Device Management › the downloaded profile › Install. Its More Details shows the SHA-256 fingerprint to compare.</li>
          <li>Settings › General › About › Certificate Trust Settings: turn on full trust for it.</li>
        </ol>
      </details>
    </div>
  );
}
