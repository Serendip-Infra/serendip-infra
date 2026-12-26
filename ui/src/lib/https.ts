// The "Domain and certificates" form's rules that aren't drawing (spec 034
// plan decision 14). The server checks every change again (validation, the
// valid combinations, the DNS provider's fields): these only say early what
// it will say, and never decide for it.
import type { StatusKind } from "../components/Status";
import type { Condition } from "../api/types";
import {
  secretSet,
  type CertificateSource,
  type CertificateStatus,
  type CheckResult,
  type DNSFieldView,
  type DNSProviderView,
  type DomainSource,
  type HTTPSFormOptions,
  type HTTPSSpecBody,
  type HTTPSSpecRecord,
  type SetupHTTPS,
} from "../api/https";

/**
 * HTTPSDraft is the form as a person fills it in. Secret fields hold only
 * what was typed: a stored one shows as stored, and is sent back as "<set>"
 * to keep it.
 */
export interface HTTPSDraft {
  domainSource: DomainSource;
  /** An own domain, as typed. */
  domain: string;
  /** The address name chosen from the options. */
  addressName: string;
  certificateSource: CertificateSource;
  directory: string;
  email: string;
  provider: string;
  settings: Record<string, string>;
  credentials: Record<string, string>;
  /** The wizard's upload, PEM, with the imported source. */
  certificate: string;
  key: string;
}

const lower = (s: string) => s.trim().toLowerCase();

/** The form filled in from a spec: the recommended one, or the stored one. */
export function draftFrom(spec: HTTPSSpecBody | undefined, o: HTTPSFormOptions | undefined): HTTPSDraft {
  const s = spec ?? { domainSource: "localhost" };
  const names = o?.addressNames ?? [];
  return {
    domainSource: s.domainSource,
    domain: s.domainSource === "ownDomain" ? (s.domain ?? "") : "",
    addressName: s.domainSource === "addressName" && s.domain ? s.domain : (names[0] ?? ""),
    certificateSource: s.certificateSource ?? "",
    directory: s.acme?.directory ?? o?.acmeDirectories[0]?.url ?? "",
    email: s.acme?.email ?? "",
    provider: s.acme?.dns.provider ?? "",
    settings: { ...(s.acme?.dns.settings ?? {}) },
    credentials: {},
    certificate: "",
    key: "",
  };
}

/** The certificate sources the domain source takes, from the options' combinations. */
export function sourcesFor(o: HTTPSFormOptions | undefined, d: DomainSource): CertificateSource[] {
  return (o?.combinations[d] ?? []).filter((c) => c !== "");
}

/** The draft with a new domain source: a certificate source it takes, the first if the old one isn't. */
export function withDomainSource(d: HTTPSDraft, ds: DomainSource, o: HTTPSFormOptions | undefined): HTTPSDraft {
  const allowed = sourcesFor(o, ds);
  const cs: CertificateSource = ds === "localhost" ? "" : allowed.includes(d.certificateSource) ? d.certificateSource : (allowed[0] ?? "");
  return { ...d, domainSource: ds, certificateSource: cs };
}

/** The draft's domain D, or "" for localhost. */
export function domainOf(d: HTTPSDraft): string {
  if (d.domainSource === "ownDomain") return lower(d.domain);
  if (d.domainSource === "addressName") return d.addressName;
  return "";
}

/** A DNS field must be given: it's required, or the setting it goes with is set. */
export function fieldNeeded(f: DNSFieldView, settings: Record<string, string>): boolean {
  return f.required === true || (f.with !== undefined && f.with !== "" && (settings[f.with] ?? "").trim() !== "");
}

/** The draft's DNS settings as the API takes them: the provider's settings that aren't secret, trimmed, the empty ones left out. */
function settingsOf(d: HTTPSDraft, o: HTTPSFormOptions | undefined): Record<string, string> {
  const p = o?.dnsProviders.find((x) => x.name === d.provider);
  const settings: Record<string, string> = {};
  for (const f of p?.fields ?? []) {
    if (f.secret) continue;
    const v = (d.settings[f.name] ?? "").trim();
    if (v !== "") settings[f.name] = v;
  }
  return settings;
}

/**
 * keptCredentials are the stored DNS credentials a change keeps ("<set>"
 * for each): only while the DNS provider and its settings stay as stored.
 * The server asks for every credential again otherwise, so stored ones
 * never go to a server a setting newly names.
 */
export function keptCredentials(d: HTTPSDraft, o: HTTPSFormOptions | undefined, stored?: HTTPSSpecBody): Record<string, string> {
  const s = stored?.acme?.dns;
  if (!s || s.provider !== d.provider) return {};
  const now = settingsOf(d, o);
  const was = s.settings ?? {};
  const same = Object.keys(now).length === Object.keys(was).length && Object.entries(now).every(([k, v]) => was[k] === v);
  return same ? (s.credentials ?? {}) : {};
}

/**
 * credentialsChanged says the provider's settings moved off the stored ones
 * while stored credentials were there: the form asks for them again.
 */
export function credentialsChanged(d: HTTPSDraft, o: HTTPSFormOptions | undefined, stored?: HTTPSSpecBody): boolean {
  const s = stored?.acme?.dns;
  return !!s && s.provider === d.provider && Object.keys(s.credentials ?? {}).length > 0 && Object.keys(keptCredentials(d, o, stored)).length === 0;
}

/**
 * bodyOf is the draft as the API takes it. stored is the setting's spec as
 * GET answered it: a secret field left empty keeps the stored value
 * ("<set>") while the DNS provider and its settings stay the same.
 */
export function bodyOf(d: HTTPSDraft, o: HTTPSFormOptions | undefined, stored?: HTTPSSpecBody): HTTPSSpecBody {
  if (d.domainSource === "localhost") return { domainSource: "localhost" };
  const body: HTTPSSpecBody = { domainSource: d.domainSource, domain: domainOf(d), certificateSource: d.certificateSource };
  if (d.certificateSource !== "acme") return body;
  const p = o?.dnsProviders.find((x) => x.name === d.provider);
  const settings = settingsOf(d, o);
  const credentials: Record<string, string> = {};
  const kept = keptCredentials(d, o, stored);
  for (const f of p?.fields ?? []) {
    if (!f.secret) continue;
    const typed = d.credentials[f.name] ?? "";
    if (typed !== "") credentials[f.name] = typed;
    else if (kept[f.name] === secretSet) credentials[f.name] = secretSet;
  }
  body.acme = {
    directory: d.directory.trim(),
    ...(d.email.trim() ? { email: d.email.trim() } : {}),
    dns: { provider: d.provider, ...(Object.keys(settings).length ? { settings } : {}), ...(Object.keys(credentials).length ? { credentials } : {}) },
  };
  return body;
}

/** The wizard's choice: the body, with the upload for the imported source; undefined keeps localhost. */
export function setupBodyOf(d: HTTPSDraft, o: HTTPSFormOptions | undefined): SetupHTTPS | undefined {
  const body = bodyOf(d, o);
  if (body.domainSource === "localhost") return undefined;
  if (d.certificateSource === "imported") return { ...body, certificate: { certificate: d.certificate, key: d.key } };
  return body;
}

/** A body as "Same request through the API" shows it: credentials and the key hidden, the certificate abbreviated. */
export function shownBody<T extends HTTPSSpecBody & { certificate?: { certificate: string; key: string } }>(b: T, hidden: string): T {
  const out: T = { ...b };
  if (b.acme?.dns.credentials) {
    const creds = Object.fromEntries(Object.entries(b.acme.dns.credentials).map(([k, v]) => [k, v === secretSet ? v : hidden]));
    out.acme = { ...b.acme, dns: { ...b.acme.dns, credentials: creds } };
  }
  if (b.certificate) out.certificate = { certificate: b.certificate.certificate ? "(the certificate's PEM)" : "", key: b.certificate.key ? hidden : "" };
  return out;
}

const domainRE = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$/;

/**
 * draftErrors are what the server would refuse that's plain from the form:
 * a missing or malformed domain, the ACME source's needed fields, the
 * wizard's upload. stored is as in bodyOf. Keys are field names.
 */
export function draftErrors(d: HTTPSDraft, o: HTTPSFormOptions | undefined, opts: { stored?: HTTPSSpecBody | undefined; upload?: boolean; imported?: boolean } = {}): Record<string, string> {
  const e: Record<string, string> = {};
  if (d.domainSource === "localhost") return e;
  if (d.domainSource === "addressName" && !d.addressName) e.addressName = "Choose an address.";
  if (d.domainSource === "ownDomain") {
    const dom = lower(d.domain);
    if (dom === "") e.domain = "Enter the domain, such as lab.example.com.";
    else if (!domainRE.test(dom) || /^[0-9]+$/.test(dom.split(".").at(-1) ?? "")) e.domain = "A domain name of at least two labels: letters, digits and hyphens, such as lab.example.com.";
  }
  if (!sourcesFor(o, d.domainSource).includes(d.certificateSource)) e.certificateSource = "Choose where the certificates come from.";
  if (d.certificateSource === "acme") {
    const dir = d.directory.trim();
    if (!/^https:\/\/[^/\s]+/.test(dir)) e.directory = "The CA's ACME directory, an https URL.";
    if (d.email.trim() !== "" && !/^[^\s@]+@[^\s@]+$/.test(d.email.trim())) e.email = "An email address, or empty.";
    const p = o?.dnsProviders.find((x) => x.name === d.provider);
    if (!p) e.provider = "Choose the DNS provider that holds the domain's zone.";
    const kept = keptCredentials(d, o, opts.stored);
    for (const f of p?.fields ?? []) {
      if (!fieldNeeded(f, d.settings)) continue;
      const given = f.secret ? (d.credentials[f.name] ?? "") !== "" || kept[f.name] === secretSet : (d.settings[f.name] ?? "").trim() !== "";
      if (!given) e[`field.${f.name}`] = "Required.";
    }
  }
  if (d.certificateSource === "imported") {
    if (opts.upload) {
      if (!d.certificate.includes("-----BEGIN")) e.certificate = "The certificate, PEM: the server's first, then its intermediates.";
      if (!d.key.includes("-----BEGIN")) e.key = "Its private key, PEM.";
    } else if (!opts.imported) e.certificateSource = "Upload the certificate below first.";
  }
  return e;
}

export const domainSourceWords: Record<DomainSource, string> = {
  localhost: "Not yet: plain HTTP on this machine",
  addressName: "An address name",
  ownDomain: "Your own domain",
};
export const certificateSourceWords: Record<Exclude<CertificateSource, "">, string> = {
  internalCA: "Serendip's internal CA",
  acme: "A public CA, by ACME",
  imported: "A certificate you upload",
};

/** The console's address for a spec, or undefined for localhost. */
export function addressOf(spec: { domainSource: DomainSource; domain?: string | undefined } | undefined): string | undefined {
  return spec && spec.domainSource !== "localhost" && spec.domain ? `https://${spec.domain}/` : undefined;
}

/** A spec in one line: "https://lab.example.com/, a public CA, by ACME". */
export function specSummary(spec: HTTPSSpecBody | HTTPSSpecRecord | undefined): string {
  const at = addressOf(spec);
  if (!spec || !at) return "Not yet: plain HTTP on this machine (decide later)";
  const cs = spec.certificateSource ? certificateSourceWords[spec.certificateSource] : "no certificates";
  return `${at}, ${cs.charAt(0).toLowerCase()}${cs.slice(1)}`;
}

/** The steps the HTTPS reconciler reports, in its order, each a condition on the setting. */
export const stepConditions: Array<[type: string, title: string]> = [
  ["CertificatesReady", "Certificates"],
  ["ConsoleListening", "The console over TLS"],
  ["GatewayReady", "The gateway"],
  ["AppsReady", "Apps"],
  ["IdentityReady", "Sign-in"],
];
/** The setting's informational conditions: True is something to know, not a failure. */
export const infoConditions = ["SingleNodeEndpoints", "PublicDNSName"];
/** A certificate's conditions where True is bad news. */
const badWhenTrue = new Set(["Renewing", "RenewalFailed", "Expiring", "Expired", ...infoConditions]);

const progressReasons = new Set(["Waiting", "Issuing", "IssuerNotReady", "CertificateNotReady", "Switching", "Pending", "StagedNotWritten"]);
const errorReasons = new Set(["Failed", "NotSupported", "InvalidSetting", "CredentialsMissing", "KeyPairMissing", "KeyPairNotOnRecord", "ConsoleBackendUnknown", "SwitchFailed", "PlainListenerNotLoopback", "KeyPairInvalid", "ListenFailed", "ApplyFailed", "Unreadable"]);

/** A condition's status kind, with the polarity of the HTTPS conditions. */
export function httpsConditionKind(c: Condition): StatusKind {
  if (badWhenTrue.has(c.type)) {
    if (c.status === "False") return "ok";
    if (c.status !== "True") return "unknown";
    if (c.type === "Renewing") return "progress";
    if (c.type === "Expired" || c.type === "RenewalFailed") return "error";
    return "warn";
  }
  if (c.status === "True") return "ok";
  if (c.reason === "HTTPSOff") return "unknown";
  if (c.reason && progressReasons.has(c.reason)) return "progress";
  if (c.reason && errorReasons.has(c.reason)) return "error";
  return c.status === "False" ? "warn" : "unknown";
}

/** What a person can do about a step's reason, beyond the server's message. */
export const reasonHelp: Record<string, string> = {
  PlainListenerNotLoopback: "Set SERENDIP_ADDR to a loopback address, such as 127.0.0.1:8088, and restart serendipd: the console over TLS doesn't open while the plain one reaches other machines.",
  KeyPairInvalid: "The console's key pair couldn't be loaded. The certificates below show which one and why.",
  ListenFailed: "Something else may hold the TLS listener's port (SERENDIP_TLS_ADDR, 8443 by default).",
  Switching: "Sign-in is moving to the new address. Everyone signs in again once it's done.",
  SwitchFailed: "Sign-in stayed where it was, and the switch is tried again.",
  CredentialsMissing: "Enter the DNS provider's credentials again below and save.",
  KeyPairMissing: "Upload the certificate and its key again below.",
  KeyPairNotOnRecord: "The served key pair isn't the one on record: upload the certificate again below.",
  NotSupported: "A provider in use can't serve HTTPS yet.",
};

/** One certificate's state, worst first, from its conditions. */
export function certificateState(c: CertificateStatus): { kind: StatusKind; word: string; message?: string | undefined } {
  const cond = (t: string) => c.conditions?.find((x) => x.type === t);
  const on = (t: string) => cond(t)?.status === "True";
  if (on("Expired")) return { kind: "error", word: "Expired", message: cond("Expired")?.message };
  if (on("RenewalFailed")) return { kind: "error", word: "Renewal failing", message: cond("RenewalFailed")?.message };
  if (on("Expiring")) return { kind: "warn", word: "Expiring", message: cond("Expiring")?.message };
  if (on("Renewing")) return { kind: "progress", word: "Renewing", message: cond("Renewing")?.message };
  const ready = cond("Ready");
  if (!ready) return { kind: "unknown", word: "Not observed yet" };
  if (ready.status === "True") return { kind: "ok", word: "Served" };
  return { kind: httpsConditionKind(ready), word: ready.reason === "Issuing" || ready.reason === "Pending" ? "Issuing" : "Not ready", message: ready.message };
}

/** A check's result, on the five states. */
export function checkKind(r: CheckResult): StatusKind {
  switch (r) {
    case "Passed":
      return "ok";
    case "Failed":
      return "error";
    case "Warning":
      return "warn";
    default:
      return "unknown";
  }
}

/** The CLI's sign-in that trusts the internal CA by its fingerprint, without asking. */
export function loginCommand(domain: string, sha256: string): string {
  return `serendip login --server https://${domain} --ca-sha256 ${sha256}`;
}

/** The DER bytes of a PEM certificate: its SHA-256 is the fingerprint the API shows. */
export function pemToDer(pem: string): Uint8Array {
  const m = /-----BEGIN CERTIFICATE-----([\s\S]*?)-----END CERTIFICATE-----/.exec(pem);
  if (!m) throw new Error("not a PEM certificate");
  const bin = atob(m[1]!.replace(/\s+/g, ""));
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

/** The DNS provider's fields, settings first, each once. */
export function providerFields(p: DNSProviderView | undefined): { settings: DNSFieldView[]; credentials: DNSFieldView[] } {
  const fields = p?.fields ?? [];
  return { settings: fields.filter((f) => !f.secret), credentials: fields.filter((f) => f.secret) };
}
