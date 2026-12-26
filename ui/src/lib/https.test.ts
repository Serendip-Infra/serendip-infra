import { describe, expect, it } from "vitest";
import type { CertificateStatus, HTTPSFormOptions } from "../api/https";
import type { ConditionStatus } from "../api/types";
import { certificateTrouble, troubleSentence } from "./certificateBanner";
import { addressOf, bodyOf, certificateState, credentialsChanged, draftErrors, draftFrom, httpsConditionKind, loginCommand, keptCredentials, pemToDer, setupBodyOf, shownBody, specSummary, withDomainSource } from "./https";

// Spec 034 T016: the "Domain and certificates" form's rules and the
// certificate banner's.

const at = "2026-12-25T06:30:08Z";
const options: HTTPSFormOptions = {
  combinations: { localhost: [""], addressName: ["internalCA"], ownDomain: ["internalCA", "acme", "imported"] },
  dnsProviders: [
    { name: "cloudflare", title: "Cloudflare", tested: true, fields: [{ name: "apiToken", secret: true, required: true, description: "An API token" }] },
    {
      name: "rfc2136",
      title: "RFC 2136",
      tested: true,
      fields: [
        { name: "nameserver", required: true },
        { name: "tsigKeyName" },
        { name: "tsigSecret", secret: true, with: "tsigKeyName" },
      ],
    },
  ],
  acmeDirectories: [
    { name: "Let's Encrypt", url: "https://acme-v02.api.letsencrypt.org/directory" },
    { name: "Let's Encrypt (staging)", url: "https://acme-staging-v02.api.letsencrypt.org/directory", staging: true },
  ],
  addresses: ["192.168.1.22", "100.80.135.53"],
  addressesFrom: "primaryNode",
  addressNames: ["192-168-1-22.sslip.io", "100-80-135-53.sslip.io"],
};

const cond = (type: string, status: ConditionStatus, reason = "", message = "") => ({ type, status, reason, message, lastTransitionTime: at });
const cert = (name: string, ...conds: ReturnType<typeof cond>[]): CertificateStatus => ({ name, dnsNames: [name], source: "internalCA", conditions: conds });

describe("the HTTPS form's rules", () => {
  it("starts from the recommended choice, with the first address name and the default directory", () => {
    const d = draftFrom({ domainSource: "addressName", domain: "192-168-1-22.sslip.io", certificateSource: "internalCA" }, options);
    expect(d).toMatchObject({ domainSource: "addressName", addressName: "192-168-1-22.sslip.io", certificateSource: "internalCA", directory: options.acmeDirectories[0]!.url });
    expect(bodyOf(d, options)).toEqual({ domainSource: "addressName", domain: "192-168-1-22.sslip.io", certificateSource: "internalCA" });
  });

  it("keeps a certificate source the domain source takes, and picks the first when it doesn't", () => {
    const own = withDomainSource({ ...draftFrom(undefined, options), certificateSource: "acme" }, "ownDomain", options);
    expect(own.certificateSource).toBe("acme");
    expect(withDomainSource(own, "addressName", options).certificateSource).toBe("internalCA");
    expect(withDomainSource(own, "localhost", options).certificateSource).toBe("");
  });

  it("sends a typed credential, keeps a stored one as <set>, and drops it when the provider changes", () => {
    const stored = { domainSource: "ownDomain" as const, domain: "lab.example.com", certificateSource: "acme" as const, acme: { directory: options.acmeDirectories[1]!.url, dns: { provider: "cloudflare", credentials: { apiToken: "<set>" } } } };
    const d = draftFrom(stored, options);
    expect(bodyOf(d, options, stored).acme?.dns.credentials).toEqual({ apiToken: "<set>" });
    expect(bodyOf({ ...d, credentials: { apiToken: "new-token" } }, options, stored).acme?.dns.credentials).toEqual({ apiToken: "new-token" });
    const other = bodyOf({ ...d, provider: "rfc2136", settings: { nameserver: " 10.0.0.53:53 " } }, options, stored);
    expect(other.acme).toEqual({ directory: options.acmeDirectories[1]!.url, dns: { provider: "rfc2136", settings: { nameserver: "10.0.0.53:53" } } });
  });

  it("asks for the credentials again once the provider's settings change (T022's review)", () => {
    const stored = {
      domainSource: "ownDomain" as const,
      domain: "lab.example.com",
      certificateSource: "acme" as const,
      acme: { directory: options.acmeDirectories[1]!.url, dns: { provider: "rfc2136", settings: { nameserver: "10.0.0.53:53", tsigKeyName: "t034" }, credentials: { tsigSecret: "<set>" } } },
    };
    const d = draftFrom(stored, options);
    expect(keptCredentials(d, options, stored)).toEqual({ tsigSecret: "<set>" });
    expect(credentialsChanged(d, options, stored)).toBe(false);
    expect(bodyOf({ ...d, settings: { ...d.settings, nameserver: " 10.0.0.53:53 " } }, options, stored).acme?.dns.credentials).toEqual({ tsigSecret: "<set>" });
    const moved = { ...d, settings: { ...d.settings, nameserver: "203.0.113.53:53" } };
    expect(keptCredentials(moved, options, stored)).toEqual({});
    expect(credentialsChanged(moved, options, stored)).toBe(true);
    expect(bodyOf(moved, options, stored).acme?.dns.credentials).toBeUndefined();
    expect(draftErrors(moved, options, { stored })["field.tsigSecret"]).toBeTruthy();
  });

  it("lower-cases an own domain and leaves localhost bare", () => {
    expect(bodyOf({ ...draftFrom(undefined, options), domainSource: "ownDomain", domain: " Lab.Example.COM ", certificateSource: "internalCA" }, options)).toEqual({
      domainSource: "ownDomain",
      domain: "lab.example.com",
      certificateSource: "internalCA",
    });
    expect(bodyOf({ ...draftFrom(undefined, options), domain: "ignored" }, options)).toEqual({ domainSource: "localhost" });
    expect(setupBodyOf(draftFrom(undefined, options), options)).toBeUndefined();
  });

  it("says early what the server would refuse", () => {
    const base = { ...draftFrom(undefined, options), domainSource: "ownDomain" as const, certificateSource: "acme" as const };
    expect(draftErrors({ ...base, domain: "" }, options).domain).toMatch(/Enter the domain/);
    expect(draftErrors({ ...base, domain: "lab" }, options).domain).toMatch(/two labels/);
    expect(draftErrors({ ...base, domain: "10.0.0.1" }, options).domain).toMatch(/two labels/);
    const e = draftErrors({ ...base, domain: "lab.example.com", provider: "rfc2136", settings: { tsigKeyName: "k" } }, options);
    // The nameserver is required, and the TSIG secret goes with the key's name.
    expect(e["field.nameserver"]).toBe("Required.");
    expect(e["field.tsigSecret"]).toBe("Required.");
    expect(draftErrors({ ...base, domain: "lab.example.com", provider: "rfc2136", settings: { nameserver: "10.0.0.53:53" } }, options)).toEqual({});
    // A stored token counts as given.
    const stored = { domainSource: "ownDomain" as const, domain: "lab.example.com", certificateSource: "acme" as const, acme: { directory: base.directory, dns: { provider: "cloudflare", credentials: { apiToken: "<set>" } } } };
    expect(draftErrors({ ...base, domain: "lab.example.com", provider: "cloudflare" }, options)["field.apiToken"]).toBe("Required.");
    expect(draftErrors({ ...base, domain: "lab.example.com", provider: "cloudflare" }, options, { stored })).toEqual({});
    // The wizard's upload needs both PEMs; the settings page needs one uploaded first.
    const imp = { ...base, domain: "lab.example.com", certificateSource: "imported" as const };
    expect(Object.keys(draftErrors(imp, options, { upload: true })).sort()).toEqual(["certificate", "key"]);
    expect(draftErrors(imp, options).certificateSource).toMatch(/Upload the certificate below first/);
    expect(draftErrors(imp, options, { imported: true })).toEqual({});
    // An address name takes the internal CA only.
    expect(draftErrors({ ...base, domainSource: "addressName", addressName: "192-168-1-22.sslip.io" }, options).certificateSource).toBeTruthy();
  });

  it("hides credentials and the key in the request shown, and keeps <set> as it is", () => {
    const shown = shownBody(
      {
        domainSource: "ownDomain",
        domain: "lab.example.com",
        certificateSource: "acme",
        acme: { directory: "https://x/dir", dns: { provider: "route53", credentials: { accessKeyID: "AKIA123", secretAccessKey: "<set>" } } },
        certificate: { certificate: "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----", key: "-----BEGIN PRIVATE KEY-----\nMIIE\n-----END PRIVATE KEY-----" },
      },
      "(hidden)",
    );
    expect(shown.acme?.dns.credentials).toEqual({ accessKeyID: "(hidden)", secretAccessKey: "<set>" });
    expect(shown.certificate).toEqual({ certificate: "(the certificate's PEM)", key: "(hidden)" });
    expect(JSON.stringify(shown)).not.toMatch(/AKIA123|MIIE/);
  });

  it("says a spec in words", () => {
    expect(specSummary({ domainSource: "localhost" })).toMatch(/^Not yet/);
    expect(specSummary({ domainSource: "ownDomain", domain: "lab.example.com", certificateSource: "acme" })).toBe("https://lab.example.com/, a public CA, by ACME");
    expect(addressOf({ domainSource: "addressName", domain: "192-168-1-22.sslip.io" })).toBe("https://192-168-1-22.sslip.io/");
    expect(loginCommand("t034.test", "ab12")).toBe("serendip login --server https://t034.test --ca-sha256 ab12");
  });
});

describe("conditions and certificates", () => {
  it("colours the conditions where True is bad news the other way round", () => {
    expect(httpsConditionKind(cond("Expiring", "False", "InDate"))).toBe("ok");
    expect(httpsConditionKind(cond("Expiring", "True", "Expiring"))).toBe("warn");
    expect(httpsConditionKind(cond("Expired", "True", "Expired"))).toBe("error");
    expect(httpsConditionKind(cond("Renewing", "True", "Issuing"))).toBe("progress");
    expect(httpsConditionKind(cond("SingleNodeEndpoints", "False", "OneNode"))).toBe("ok");
    expect(httpsConditionKind(cond("PublicDNSName", "True", "AddressName"))).toBe("warn");
    expect(httpsConditionKind(cond("GatewayReady", "True", "Applied"))).toBe("ok");
    expect(httpsConditionKind(cond("IdentityReady", "False", "Switching"))).toBe("progress");
    expect(httpsConditionKind(cond("ConsoleListening", "False", "ListenFailed"))).toBe("error");
    expect(httpsConditionKind(cond("GatewayReady", "False", "HTTPSOff"))).toBe("unknown");
  });

  it("puts a certificate's worst condition first", () => {
    expect(certificateState(cert("a", cond("Ready", "True", "Served"), cond("Expiring", "False")))).toEqual({ kind: "ok", word: "Served" });
    expect(certificateState(cert("a", cond("Ready", "True", "Served"), cond("Expiring", "True", "Expiring", "12 days left"))).word).toBe("Expiring");
    expect(certificateState(cert("a", cond("Ready", "False", "NotReady"), cond("Expired", "True", "Expired"), cond("RenewalFailed", "True"))).word).toBe("Expired");
    expect(certificateState(cert("a", cond("Ready", "False", "Issuing"))).word).toBe("Issuing");
    expect(certificateState(cert("a")).word).toBe("Not observed yet");
  });

  it("raises the banner for Expiring, RenewalFailed or Expired only, worst first", () => {
    const fine = cert("serendip-console", cond("Ready", "True"), cond("Expiring", "False"), cond("Renewing", "True"));
    expect(certificateTrouble({ certificates: [fine], generation: 1, observedGeneration: 1 })).toBeUndefined();
    expect(certificateTrouble(null)).toBeUndefined();
    const expiring = cert("serendip-wildcard", cond("Expiring", "True"));
    const failed = cert("serendip-console", cond("RenewalFailed", "True"));
    const t = certificateTrouble({ certificates: [expiring, failed, fine], generation: 1, observedGeneration: 1 });
    expect(t).toEqual({ worst: "renewalFailed", groups: [{ state: "renewalFailed", names: ["serendip-console"] }, { state: "expiring", names: ["serendip-wildcard"] }] });
    // Each certificate under its own state: the Expiring one never reads as failed.
    expect(troubleSentence(t!)).toBe("The certificate serendip-console can't be renewed: it stops working at its end unless the cause is fixed. The certificate serendip-wildcard is near its end and not renewing.");
    // Expired and RenewalFailed at once: named once, as expired.
    const ended = cert("serendip-console", cond("Expired", "True"), cond("RenewalFailed", "True"), cond("Expiring", "True"));
    const both = certificateTrouble({ certificates: [ended, cert("serendip-wildcard", cond("Expiring", "True")), cert("serendip-imported", cond("Expiring", "True"))], generation: 1, observedGeneration: 1 });
    expect(both).toEqual({ worst: "expired", groups: [{ state: "expired", names: ["serendip-console"] }, { state: "expiring", names: ["serendip-wildcard", "serendip-imported"] }] });
    expect(troubleSentence(both!)).toBe("The certificate serendip-console expired: browsers and agents may refuse the platform's addresses. 2 certificates (serendip-wildcard, serendip-imported) are near their end and not renewing.");
  });

  it("decodes a PEM certificate to its DER bytes", () => {
    const der = pemToDer("junk\n-----BEGIN CERTIFICATE-----\nAAEC\nAw==\n-----END CERTIFICATE-----\n");
    expect([...der]).toEqual([0, 1, 2, 3]);
    expect(() => pemToDer("nothing")).toThrow();
  });
});
