# Spec 040: People and sign-in

Status: Approved, 2026-12-29, after trials of ThunderID. The user: use ThunderID's own facilities wherever possible.

Epic: opened when this spec is approved. Order: after spec 035, before spec 039 (pre-GA
tightening, #643). The number is the next free one; 039 is already taken by that epic.

Azure analogue: **Microsoft Entra ID**: its Users and Groups pages, *Block sign-in* and *Revoke
sessions*, the User Administrator and Groups Administrator roles, the *Security info* page where
people manage their own sign-in methods, and company branding's privacy and terms links.

## Problem

1. **Serendip can't add a person.** Only the first administrator, made at setup, can sign in. The docs
   send you to ThunderID's own console for more people, and on an HTTPS install that console can't
   be opened at all (hardening S12).
2. **Removing someone is slow.** ThunderID has no "disabled" state, and a token already given out
   works until it expires, up to an hour.
3. **Groups are used but can't be managed.** Roles can be given to a group, but not made or filled in
   Serendip. A group is known by its name: delete one, make another with that name, and the new
   one gets the old one's roles.
4. **A password is the only way in.** No Google, GitHub or passkey (part 2).
5. **The first administrator's password can't be changed safely** (S12). `serendipd` signs in to ThunderID with
   it, so changing it in ThunderID alone breaks the live directory, HTTPS changes and platform backups.
6. **A terminal opens with no fresh proof that a person is there** (RP-362, RP-367).
7. **The sign-in page has no place for privacy and terms links,** which a public install needs.

## How it's built, and when

**ThunderID does what it does well; Serendip adds only what's missing** (the user, 2026-12-29). ThunderID holds
organisations, people, groups, passwords and every way to sign in. Serendip decides who may do what on projects and apps, as today.

| Part | Holds | Needs |
|---|---|---|
| **1** | Organisation, people, groups, roles, the Account page, the administrator, privacy and terms | ThunderID 1.0.4, which runs now |
| **2** | Google, GitHub, several accounts per person, company domains, passkeys | **ThunderID 2.0, once it's stable.** No date is known |

Part 1 is this spec's work and closes it. Part 2 is agreed here so part 1 fits it, and gets a spec of its own when 2.0 is out, after an
upgrade is tried on a copy of real data. Spec 039 doesn't wait for part 2.

## Scope

### In: part 1

**The organisation**

0. **One organisation per install, for now.** It's a ThunderID organisation unit matched to Serendip's Organization, and people and
   groups belong to it. Groups are known by their ID, not only their name, so a second organisation can have a group
   of the same name later. Projects and apps aren't organisations: roles on them stay in Serendip, because a ThunderID person lives
   in one unit and can work on many projects. Azure splits it the same way (Entra ID and Azure RBAC).

**A. People**

1. **A People page,** for those who may manage people: name, username, email, groups, roles, how each person can
   sign in, last sign-in, and whether they're blocked. With search and paging.
2. **Adding a person gives a link to send them.** It works once and expires. Through it they choose their own password, so
   nobody else ever knows it. It needs no email server: whoever adds them copies the link. A new person has no
   access until given a role or a group, and the form offers both.
3. **Resetting a password** is a link of the same kind. The old password works until the link is used; blocking
   is the way to stop someone at once.
4. **Blocking and unblocking a person.** Blocking works from the next request, in the console, API, CLI and
   through their assistants, whatever tokens they hold. Open terminals close. Roles and groups stay.
5. **Signing a person out everywhere,** without blocking them.
6. **Removing a person** takes an Approval, ends their access as blocking does, and removes their role assignments. Activity
   keeps their name. It first shows what depends on them, such as agents they sponsor.

**B. Groups**

7. **A Groups page:** make, describe and delete groups, add and remove people, see each group's roles.
8. **A group's name never carries access over.** Deleting a group takes an Approval and removes its role
   assignments first. Groups aren't renamed in this spec.
9. **When a change counts:** adding someone to a group or removing them works from their next request. With another identity
   provider it may wait for their next sign-in, and the page says so.

**C. Who may do this**

10. **Two new roles,** User Administrator and Groups Administrator, given at `/`. An Owner at `/` has both.
11. **Managing people is no way to gain access.**
    - Only an Owner may reset, block, remove or sign out someone who can manage access or people, directly or through a group.
    - Adding someone to a group needs the right to give that group's roles.
    - Nobody blocks or removes themselves, and the last Owner at `/` can't be blocked or removed, or lose that role by leaving a group.
12. **A person only.** AI agents and assistants can't change people, groups or sign-in settings.
13. **Everything is in Activity:** who did what to whom, and never a password, link or key.

**D. A person's own account**

14. **An Account page,** under the person's name: their details, groups and roles, password, and
    *Sign out everywhere*. Changing the password asks for the old one.
15. **A terminal asks for the password,** unless given in the last 5 minutes, in the console and the CLI, as seeing a secret's value
    does (spec 035 item 63). The CLI opens the browser for it. This narrows RP-362; it doesn't close it, since a
    tool can still act within those 5 minutes.

**E. The administrator, and ThunderID's console**

16. **Serendip has a credential of its own** in ThunderID, with ThunderID's full permission, as 1.0.4 has no narrower one for all that Serendip sets up (RP-368). No person's password is used any
    more. Existing installs move to it on their own, and it's in the platform backup.
17. **The first administrator is then a person like the others:** they change their password on their Account page.
18. **A forgotten administrator password** is reset by a command on the server itself, beside the existing break-glass
    command, and recorded in Activity.
19. **A private way into ThunderID's console,** for what Serendip has no page for: a documented command for someone with
    administrator access to the cluster, reachable from their own machine only. It's never on the public address, and the docs name what Serendip will put back if changed there.

**F. Privacy and terms**

20. **An Owner can set two links,** privacy and terms. They show on the sign-in page and in the console, and nothing shows when they're empty. Serendip
    writes neither text.

**G. Everywhere**

21. **API, CLI and console alike** (constitution 7). MCP can read people and groups and change nothing (item 12).
22. **With another identity provider,** the pages show what it allows and say where people are managed instead.
23. **A trial on a private staging cluster** in Google Cloud, under a real domain, with test people only.

### Agreed for part 2 (not built here)

- **Google and GitHub, both on one account,** with ThunderID's own linking. Each is off until an Owner turns it on.
- **Connected on purpose, never matched by email.** The person names their Google or GitHub account on the Account page, then proves both
  accounts are theirs. Afterwards only the provider's permanent ID counts.
- **One outside account, one person** in an organisation. What the provider sends never overwrites a person's name or email.
- **Who may join:** *Invited only* (the default), or also *a company domain*: anyone whose company uses **Google Workspace** for a listed
  domain, going by what Google says about the account and not by how the address ends. They start with no access. Companies without
  Workspace invite people one by one.
- **Disconnecting,** once ThunderID can remove a link (`docs/upstream/thunderid.md`). The last way in can't be removed.
- **Passkeys** that a person can add, see and remove, accepted wherever the password is asked again.
- **ThunderID's own suspending and lockout** in place of what part 1 adds, where they do the job.

### Out

- **Anyone signing up by themselves,** each into a new organisation. ThunderID can make the organisation (tried on 1.0.4 and 2.0.0-m3), so
  the SaaS spec can build on it. It needs customers' apps kept apart, limits and billing first.
- **Several organisations** in one install, and one person in several.
- **Limits on failed sign-ins** (S1) and the threat model (S11): spec 039, before anything is public.
- **Requiring a passkey or a second factor,** for everyone or for administrators. ThunderID 1.0.4 has no such rule per person
  or group. The roadmap wants it for administrators before Serendip is opened to the internet: it goes on spec 039's list as a
  condition for that, met with part 2.
- **Authenticator-app codes:** ThunderID 1.0.4 has none; 2.0 does.
- **Sending invitations and resets by email;** a "forgot password" link for people themselves, which needs email.
- **Other providers** (Microsoft, a company's own directory), SCIM, groups inside groups, renaming groups.
- **Managing AI agents' identities.** Sign-ins as Activity entries.
- **Opening Serendip to the public.**

## What was tried, and what's left to prove

Tried on 2026-12-29 in separate copies with fake Google and GitHub providers:
- **2.0.0-m3** links several accounts to one person after proof, keeps one user ID, and refused every attack tried. It can't remove a link.
- **1.0.4** keeps one outside account per person. Matching by email stays off: an email alone doesn't prove who someone is.

The plan starts with trials of these on 1.0.4:

| Needed for | What was found | If it can't be done |
|---|---|---|
| Invitation and reset links (2, 3) | An invitation link can be copied without email. A reset link by itself wasn't found | A reset uses the same kind of link, or a one-time password that must be changed |
| Serendip's own credential (16) | Supported on paper, not tried | It comes back to you: S12 depends on it |
| ThunderID's console in private (19) | On an HTTPS install it calls the public address, where its API is closed | Dropped, with the reason, if it would mean opening that API |
| Links on the sign-in page (20) | Stored per app, but the standard page doesn't show them | The console only |

## A constitution question to settle

**Rule 3** says changes go through reconciliation, never straight from an API handler. People, groups and passwords live in the identity
provider, and Serendip shouldn't keep a second copy. My reading: these are writes to that directory, like a Secret's value (ADR 0033,
Amendment 1), made at once, checked by reading back and audited. Blocking, the sign-in settings and the two links are
Serendip's own state and are reconciled as usual. **Approving this spec approves that reading**, and an ADR will record it.

## Affected resources and capabilities

- **Identity:** the organisation, managing people and groups, as an optional part of the capability; Serendip's own credential.
- **Authorization:** two roles, blocking, item 11's rules, groups by ID, role assignments removed with their person or group.
- **Approvals and Audit:** removing people and groups; every change recorded.
- **Application Platform:** a fresh password before a terminal.
- **Platform backup and restore:** carry all of this. A restore can bring back someone removed since (RP-285), and says so.
- **Console, CLI, MCP, docs:** People, Groups and Account pages; `identity.md` and `authorization.md`.

## Acceptance criteria

1. An Owner adds a person with a role; the person opens the link, chooses a password and signs in with that role's access. No one else saw the password.
2. A used or expired link is refused, and so is an earlier link once a newer one is made.
3. A person with no role signs in and can read and change nothing.
4. Blocking refuses the person's next request in the console, CLI, API and through an assistant, with tokens still unexpired, and closes their open terminal. Unblocking restores the same access.
5. *Sign out everywhere* ends every console and CLI sign-in; signing in again works.
6. Removing a person waits for its Approval, then leaves no role assignment, and Activity still names them.
7. A group made in Serendip gives its members its roles. Taking someone out counts from their next request.
8. A deleted group's name, used again, brings no access. An install from before this spec keeps every group's roles.
9. A User Administrator can't reset, block, remove or sign out an Owner, including one who is Owner through a group; a Groups Administrator can't add anyone, themselves included, to a group whose roles they couldn't give.
10. The last Owner at `/` can't be blocked, removed, or taken out of the group that makes them Owner.
11. An agent and an assistant are refused every change in this spec, whatever their roles.
12. A terminal asks for the password unless given in the last 5 minutes, in the console and the CLI.
13. The first administrator changes their password, and afterwards the live directory, a domain change and a platform backup all work. An install from before this spec moves over without anyone acting.
14. The command on the server resets a forgotten administrator password.
15. ThunderID's console opens by the documented command, and its pages and management API answer nothing on the public address.
16. Privacy and terms links show when set and are gone when cleared; only web addresses are accepted.
17. Every change here has an Activity entry; no password, link or token is in Activity, logs or an API answer, apart from a new link shown once to whoever made it.
18. Each action in the console has an API route and a CLI command; MCP lists people and groups.
19. A platform backup restored elsewhere brings back people, groups and blocks.
20. Idle memory and CPU are measured before and after, and `serendipd` stays within constitution 4.
21. Criteria 1, 4, 7 and 13 pass on the staging cluster with the real domain. It's kept afterwards, closed to the internet, and deleted by 2027-03-05, before the Google Cloud trial ends (changed by the user, 2026-12-30; it was to be deleted right after).
22. The user has walked through the People, Groups and Account pages and accepts them.
