// Spec 034's HTTPS setting and certificates, as the console reads them
// (api/https_handler.go, certificates_handler.go, setup_https.go). Secrets
// (a DNS provider's credentials) come back as "<set>", never their value;
// an uploaded key is never answered at all.
import type { Condition } from "./types";

export type DomainSource = "localhost" | "addressName" | "ownDomain";
export type CertificateSource = "" | "internalCA" | "acme" | "imported";

/** A secret's value in an answer: it says one is stored. Sent back, it keeps the stored one. */
export const secretSet = "<set>";

export interface ACMEDNSBody {
  provider: string;
  settings?: Record<string, string>;
  credentials?: Record<string, string>;
}
export interface ACMEBody {
  directory: string;
  email?: string;
  dns: ACMEDNSBody;
}
/** The setting's spec as the API takes and answers it. */
export interface HTTPSSpecBody {
  domainSource: DomainSource;
  domain?: string;
  certificateSource?: CertificateSource;
  acme?: ACMEBody;
}
/** PUT /v1/platform/https and the check's body. */
export interface HTTPSPut extends HTTPSSpecBody {
  generation?: number;
}

export interface ACMEDirectoryOption {
  name: string;
  url: string;
  staging?: boolean;
}
export interface DNSFieldView {
  name: string;
  secret?: boolean;
  required?: boolean;
  /** A setting that makes this field needed when it's set (a TSIG secret with its key's name). */
  with?: string;
  description?: string;
}
export interface DNSProviderView {
  name: string;
  title: string;
  /** Tested live by Serendip; the others are supported by cert-manager, not tested here. */
  tested: boolean;
  fields: DNSFieldView[];
}
export interface DNSRecord {
  name: string;
  type: string;
  values: string[];
}
export interface HTTPSFormOptions {
  combinations: Partial<Record<DomainSource, CertificateSource[]>>;
  dnsProviders: DNSProviderView[];
  acmeDirectories: ACMEDirectoryOption[];
  /** The primary Node's addresses, or ("thisMachine") serendipd's machine's. */
  addresses: string[];
  addressesFrom: "primaryNode" | "thisMachine" | string;
  addressNames: string[];
  /** The records to make for the stored own domain. */
  records?: DNSRecord[];
  /** The Node's internet addresses, which the records leave out while it has another. */
  publicAddresses?: string[];
}

export interface CertificateStatus {
  name: string;
  dnsNames?: string[];
  ipAddresses?: string[];
  source?: CertificateSource;
  sha256?: string;
  /** The served leaf's issuer, a distinguished name: which CA signed it. */
  issuer?: string;
  notBefore?: string;
  notAfter?: string;
  renewalTime?: string;
  conditions?: Condition[];
}
export interface ImportedCertificate {
  secretName: string;
  sha256: string;
  names: string[];
  issuer?: string;
  notBefore: string;
  notAfter: string;
  importedBy?: string;
  importedAt: string;
}
export interface HTTPSStatus {
  conditions?: Condition[];
  observedGeneration?: number;
  certificates?: CertificateStatus[];
  issuer?: string;
}
/** GET /v1/platform/https. */
export interface HTTPSView {
  spec: HTTPSSpecBody;
  generation: number;
  updatedBy?: string;
  updatedAt?: string;
  imported?: ImportedCertificate;
  status: HTTPSStatus;
  options: HTTPSFormOptions;
  /** What people and machines must do after the change just made: PUT's answer only. */
  clientUpdates?: ClientUpdate[];
}
/** One thing a client must do after a change: who (signIn, browsers, cli, mcp, apps, agents) and what. */
export interface ClientUpdate {
  client: string;
  action: string;
}
/** GET /v1/platform/certificates. */
export interface CertificatesView {
  certificates: CertificateStatus[];
  imported?: ImportedCertificate;
  generation: number;
  observedGeneration: number;
}
/** PUT /v1/platform/certificates/imported's body: PEM, the key never answered. */
export interface CertificateUpload {
  certificate: string;
  key: string;
}

export type CheckResult = "Passed" | "Failed" | "Warning" | "Unknown";
export interface HTTPSCheck {
  name: string;
  target?: string;
  result: CheckResult;
  message: string;
  addresses?: string[];
}
/** POST /v1/platform/https/check and /v1/setup/https/check: nothing is changed. */
export interface HTTPSCheckReport {
  domain?: string;
  ok: boolean;
  nodeAddresses: string[];
  records?: DNSRecord[];
  /** The Node's internet addresses, which the records leave out while it has another. */
  publicAddresses?: string[];
  checks: HTTPSCheck[];
  addressesFrom: string;
}

/** GET /v1/platform/https/ca, without sign-in: the internal CA, to trust. */
export interface CAView {
  certificate: string;
  /** Lower-case hex of the certificate's DER. */
  sha256: string;
}

/** The wizard's choice (api.SetupHTTPS): with the imported source, the upload too. */
export interface SetupHTTPS extends HTTPSSpecBody {
  certificate?: CertificateUpload;
}
/** GET /v1/setup/options' https: the page's choices. */
export interface SetupHTTPSOptions extends HTTPSFormOptions {
  /** Starts selected: an address name on the internal CA, or localhost when there's none. */
  recommended: HTTPSSpecBody;
  /** For a person with a domain of their own: ACME on the default directory. */
  recommendedWithDomain: HTTPSSpecBody;
}
/** The setting as setup records it (resource.HTTPSSpec): no credentials, the Secret's name. */
export interface HTTPSSpecRecord {
  domainSource: DomainSource;
  domain?: string;
  certificateSource?: CertificateSource;
  acme?: { directory: string; email?: string; dns: { provider: string; credentialsSecret?: string; settings?: Record<string, string> } };
}
