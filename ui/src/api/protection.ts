// The protection setting and the report of direct changes, as the console
// reads them (api/protection_handler.go, core/resource/protection.go).
import type { Condition } from "./types";

export type ProtectionMode = "enforce" | "report";

export interface ProtectionView {
  mode: ProtectionMode;
  generation: number;
  updatedBy?: string;
  updatedAt?: string;
  status: {
    observedGeneration?: number;
    /** What the cluster holds, whatever the setting says; absent until it was looked at. */
    inCluster?: ProtectionMode | "missing" | "changed" | "notAvailable";
    conditions?: Condition[];
  };
}

/** What one tool changed in one object, around Serendip, as the cluster recorded it. */
export interface DirectChange {
  object: { kind: string; namespace?: string; name: string };
  /** Serendip's resource it's for. exists is false once that was deleted. */
  resource?: { kind: string; id: string; name?: string; exists: boolean };
  tool: string;
  at: string;
  fields: string[];
  moreFields?: number;
}
