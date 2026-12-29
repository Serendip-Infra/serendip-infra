// People, groups and one's own account (spec 040), as the API answers them.
import type { Scope } from "./types";

/** One page of the identity provider's people or groups. */
export interface Listed<T> {
  items: T[];
  total: number;
  /** There are more than could be searched. */
  truncated?: boolean;
}

export interface Person {
  id: string;
  username: string;
  name?: string;
  email?: string;
  providerManaged?: boolean;
  blocked: boolean;
  /** Their removal is recorded, and being carried out. */
  removing?: boolean;
  /** Their last request to Serendip; none before their first sign-in. */
  lastSeen?: string;
}

export interface Group {
  id: string;
  name: string;
  description?: string;
  /** Its people control the identity provider itself, so it isn't changed here. */
  providerManaged?: boolean;
  removing?: boolean;
}

export interface SignIns {
  ended: boolean;
  reason?: string;
  message?: string;
}

export interface PersonDetail extends Person {
  groups: Group[];
  groupsUnknown?: boolean;
  signIns?: SignIns;
  /** The AI agents they answer for, as alias/subject. */
  agents?: string[];
  /** The caller manages people, but only an Owner this one. */
  needsOwner?: boolean;
}

export interface Member {
  id: string;
  username: string;
  blocked: boolean;
  removing?: boolean;
}

export interface GroupDetail extends Group {
  members: Listed<Member>;
  /** The caller changes groups, but not this one: it brings roles they can't give. */
  needsRoles?: boolean;
}

export interface Account extends PersonDetail {
  /** False when another identity provider manages people. */
  managed: boolean;
  managedAt?: string;
  roles: Array<{ id: string; role: string; scope: Scope; group?: { id: string; name?: string } }>;
}

/** Shown once, to who made it. It lives in one component's state, nowhere else. */
export interface PasswordLink {
  url: string;
  expires: string;
}

export interface AddedPerson {
  person: Person;
  passwordLink?: PasswordLink;
  problems?: Array<{ step: "role" | "group" | "passwordLink"; id?: string; detail: string }>;
}

/** What giving a role or a group also did: unused password links stop working. */
export interface MoreAccess {
  passwordLinksCancelled?: number;
}

export interface AccessChange {
  id: string;
  blocked: boolean;
  signIns?: SignIns;
}

/** The API's name for "another identity provider manages people". */
export const managedElsewhere = "urn:serendip:problem:people-managed-elsewhere";
