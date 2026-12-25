// App's certificate banner (spec 034 plan decision 14), apart from the
// HTTPS page's rules in https.ts, so the first load carries only this.
import type { CertificateStatus, CertificatesView } from "../api/https";

export type TroubleState = "expired" | "renewalFailed" | "expiring";

export interface CertificateTrouble {
  /** The worst state among the served certificates: the banner's tone. */
  worst: TroubleState;
  /** The certificates in trouble, each once under its own worst state, worst first. */
  groups: Array<{ state: TroubleState; names: string[] }>;
}

const isTrue = (c: CertificateStatus, type: string) => c.conditions?.some((x) => x.type === type && x.status === "True") === true;

const order: Array<[TroubleState, string]> = [
  ["expired", "Expired"],
  ["renewalFailed", "RenewalFailed"],
  ["expiring", "Expiring"],
];

/**
 * certificateTrouble is what the banner says: any served certificate
 * Expired, RenewalFailed or Expiring, as the server set the conditions.
 * Nothing when the caller can't read them (null) or all are fine.
 */
export function certificateTrouble(v: CertificatesView | null | undefined): CertificateTrouble | undefined {
  const certs = Array.isArray(v?.certificates) ? v.certificates : [];
  const seen = new Set<string>();
  const groups: CertificateTrouble["groups"] = [];
  for (const [state, type] of order) {
    const names = certs.filter((c) => isTrue(c, type) && !seen.has(c.name)).map((c) => c.name);
    names.forEach((n) => seen.add(n));
    if (names.length > 0) groups.push({ state, names });
  }
  const first = groups[0];
  return first ? { worst: first.state, groups } : undefined;
}

/** The banner's sentence: one clause per state, so a working certificate never reads as ended. */
export function troubleSentence(t: CertificateTrouble): string {
  return t.groups
    .map(({ state, names }) => {
      const one = names.length === 1;
      const which = one ? `The certificate ${names[0]}` : `${names.length} certificates (${names.join(", ")})`;
      switch (state) {
        case "expired":
          return `${which} expired: browsers and agents may refuse the platform's addresses.`;
        case "renewalFailed":
          return `${which} can't be renewed: ${one ? "it stops" : "they stop"} working at ${one ? "its" : "their"} end unless the cause is fixed.`;
        default:
          return `${which} ${one ? "is" : "are"} near ${one ? "its" : "their"} end and not renewing.`;
      }
    })
    .join(" ");
}
