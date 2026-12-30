# ADR 0037: People live in the identity provider, and Serendip fills only its gaps

Status: Accepted
Date: 2026-12-29 (spec 040, approved by the user with its reading of constitution 3)
Amends: ADR 0014 (groups come from the directory by ID, not from the token by name) and ADR 0015 (a credential of Serendip's own
instead of the administrator's login, and writes as well as reads)

## Context

Until spec 040, only the first administrator could sign in. Others were added in ThunderID's own console, which an
install with HTTPS can't open. Serendip needs people and groups it can manage, and the user's rule is to use ThunderID's own facilities
wherever possible, for less code and maintenance.

Constitution 3 says every change goes from desired state through the reconciler, and forbids "imperative side-channels
that mutate infrastructure directly from an API handler".

## Decision

**The identity provider holds the people,** their groups, their passwords and the ways to sign in. Serendip keeps no second copy:
only role assignments, by a person's or group's ID, and the name last seen, for Activity.

**The reading of constitution 3.** Adding a person or group, a group's description, adding or removing a membership, making a password link (which writes its
stamp on the person) and setting one's own password are written to the provider in the request, then read back and audited. ADR 0033's Amendment 1 says such an exception must make its own case. This is it:
- A desired copy in Serendip's store would compete with the provider's own console, and with a company's directory later. A
  reconciler couldn't tell a person removed there from one still to be made here.
- A password can't be desired state: it would sit in SQLite and in every platform backup.
- The bounds: only the optional `PeopleManager` and `GroupManager` interfaces do it, only from the people, groups and account
  handlers, from giving a role or changing one, only to cancel an earlier password link (T009), and `serendipd break-glass reset-password` on the server itself. Each write passes the policy checks (break-glass: access to the server) and is read back.
- **No record, no write:** the attempt is recorded before the write and its outcome after, so a crash in between still shows. A step that failed halfway is reported and can be repeated.

**Removing a person or a group follows ADR 0016,** not the exception above. One store transaction records the Approval, deletes the role assignments and, for a
person, marks their `PersonAccess` removed, which refuses them from then on. The approval reconciler then removes them at the provider as the Approval's clean-up, and retries
until it reads back that they're gone. Only then is the Approval `Verified`.

**Serendip's credential** in ThunderID replaces the administrator's login. It holds ThunderID's full `system` permission, as that login did, because 1.0.4 has no narrower one for
applications, flows and design (RP-368).

**What stays reconciled:** `PersonAccess` (blocking, and the sign-in stamp) and `SignInSettings` are Serendip's own resources with
conditions. So is what Serendip sets up in the provider: its credential's role, its flows and its client settings.

**The provider does the work through its own flows:** the link to set a password, ending browser sign-ins, and removing a person.
Serendip fills four gaps of ThunderID 1.0.4:

| Gap | What Serendip does | Until |
|---|---|---|
| No way to block a person | Refuses them on every request | ThunderID 2.0, which can suspend |
| Tokens work until they expire | Refuses tokens whose stamp isn't the person's current one | A provider that says when a sign-in has ended |
| Tokens name groups, without IDs | Reads a person's groups from the directory, by ID | Tokens with IDs, or change events |
| No rule about who may manage whom at Serendip | Its own checks in `core/policy` | Stays: these are Serendip's roles |

**Core names no product.** The stamp is `Principal.SignInStamp`, and the interfaces are optional: a provider without them shows
where its people are managed instead. A group that controls the provider itself is marked `ProviderManaged` by the provider, and core refuses changes to any such group.

## Rejected

- **A people table in Serendip,** synchronised with the provider: two truths, and passwords or invitations of our own.
- **Serendip's own invitation tokens.** ThunderID's flow does it, and a stamp on the person cancels an earlier link.
- **Roles on projects in ThunderID.** It has none per project; Azure keeps the two apart as well (Entra ID and Azure RBAC).
- **Matching accounts by email.** An email alone doesn't prove who someone is.
- **Moving to ThunderID 2.0 now.** It's a pre-release, and its split into two parts changes how Serendip installs and manages it.

## Consequences

- With ThunderID stopped, people can't be managed and nobody new can sign in. Those signed in go on. Roles they have through a group count as last read for up to an hour; after that, only their own roles do (RP-372).
- A blocked person can still sign in at ThunderID itself, which is no use at Serendip (RP-369).
- A change made in ThunderID's own console counts in Serendip, within minutes, and has no entry in Serendip's Activity.
- Serendip's flows are written for ThunderID 1.0.4 (RP-376). `specs/040-people-and-sign-in/testdata/trials/` are run again before a new version.

## Revisit

- When ThunderID 2.0 is stable: use its suspending, linking and lockout, and drop what they replace.
- When another identity provider is built.
