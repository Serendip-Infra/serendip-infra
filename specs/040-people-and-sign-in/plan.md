# Plan: spec 040, People and sign-in (part 1)

Status: Approved, 2026-12-29.

Spec: `spec.md` (approved 2026-12-29). Read with `docs/constitution.md`, `identity.md`, `authorization.md`,
ADR 0013, 0014, 0015, 0033 and 0036.

## Approach in one paragraph

**ThunderID does the identity work through its own flows; Serendip fills four gaps.** ThunderID 1.0.4 keeps the people,
groups and passwords, makes the links people set a password with, ends browser sign-ins and removes people. Serendip signs
in to it with a credential of its own, sets up three small flows there and keeps them as they should be. Serendip itself adds only what
1.0.4 can't do: refusing a blocked person at once, refusing tokens from before a "sign out everywhere", saying who may
manage whom, and the pages.

## What the trials showed

On 2026-12-29, on a separate copy of 1.0.4 with test people. The copy is deleted; your cluster wasn't touched.

| Tried | Result | Effect on the plan |
|---|---|---|
| A credential for a program, not a person | **Works** for people, groups, apps, flows, pages and settings | Decision 1 |
| Make the person first, then a link to set a password | **Works.** Their ID is known at once, so roles and groups can be given before they first sign in | Decision 3 |
| Reset by the same link | **Works.** The old password works until the link is used | Decision 3 |
| Refuse an earlier link when a newer one is made | ThunderID can't cancel a link, but **its flow can check a stamp on the person**, which a new link changes | Decision 3 |
| End a person's browser sign-ins | **Works** with a flow of ThunderID's own steps. A refresh token they already hold still works | Decision 4 |
| Remove a person | **Works** with ThunderID's removal flow, which also takes them out of their groups | Decision 7 |
| Change your own password | **Works** with the person's own token | Decision 8 |
| Both pages in a real browser, with privacy and terms links under the form | **Work** | Decisions 3 and 10 |
| Group IDs in a token | **No**, names only | Decision 5 |

## Decisions

**1. Serendip's own credential.** An application in ThunderID, `serendipd`, with a role of its own and a secret in the Kubernetes Secret
`serendip-identity/serendip-identity-client`.
- **It holds ThunderID's full `system` permission.** Narrower ones exist for people and groups, but not for the apps, flows and pages
  `serendipd` already writes. That's no more than today, when it signs in as the administrator, but it isn't "the fewest
  rights" in the sense the spec hoped for: a risk-register entry.
- **Existing installs move by themselves:** `serendipd` signs in once with the administrator's password, makes the credential, checks it, and never
  uses the password again. The live directory, HTTPS changes, page design and confirm client all switch to it.
- **Already changed the password in ThunderID?** Then that one sign-in fails; Serendip says so and names the one command that takes the current password.

**2. One keeper for what Serendip sets up in ThunderID** (`providers/identity/thunderid/setup.go`), at start and hourly, as the
confirm client is today: the credential's role, the person's link stamp, the three flows and the link's lifetime. It puts back what
someone changed, with an entry in Activity. The organisation is ThunderID's default organisation unit; its name follows Serendip's Organization.

**3. Links to set a password.** One ThunderID flow for a new person and for a reset.
- **Adding:** Serendip makes the person without a password, gives the roles and groups chosen, and shows the link once.
- **A link works once, for 24 hours** (ThunderID's own default). Each new link writes a new random stamp on the person; the flow checks it when the link is
  opened and again when the password is saved, so an earlier link is refused.
- **It can be opened again until it's used,** and survives a restart: the flow shows a page after making the link (T001).
- The link is shown once and never stored by Serendip or written to a log.
- If giving a role fails after the person is made, the page says so and offers to try again; nothing is hidden.

**4. Blocking and signing out everywhere** are Serendip's own state: a resource `PersonAccess` per person (`blocked`, `signInStamp`).
- **Checked on every request** in `authMiddleware`, from memory, for the console, bearer tokens and assistants' tokens. If it can't be read at start, people aren't let in.
- **Signing out:** every person has a stamp in ThunderID, and tokens carry the one from their sign-in. Signing out everywhere changes it, and Serendip refuses a token with another stamp.
  A refreshed token keeps the old one, and so does an assistant's token made from it (T001). Core sees it as `Principal.SignInStamp`.
- **If ThunderID can't be reached** when the stamp changes, old tokens are refused at once and new sign-ins wait until it's written: the page says so.
- **Another identity provider** has no stamp: console sessions end, and the page says that other sign-ins last until their tokens expire.
- A reconciler then runs ThunderID's flow that ends the browser sign-ins, and its status says whether that's done. The refusal doesn't wait for it.
- **Open terminals close,** as they do today when a permission goes: within the terminal's own re-check, and at once when blocked.

**5. Groups by ID.** `policy.Principal.Groups` holds IDs. For ThunderID, Serendip reads a person's groups from the directory
instead of trusting names in the token.
- **Kept for 5 minutes,** and dropped at once when Serendip changes a membership. So a removal counts from the next request, and an addition too. A change made in ThunderID's own console counts within 5 minutes.
- **ThunderID not answering:** the last reading counts for up to an hour (a token's life today). After that, only roles given to the person directly count.
- **Existing assignments** are moved from name to ID once, each recorded. One whose group doesn't exist grants nothing and is listed for an Owner.
- **Another identity provider** keeps names from its token as the group's ID.

**6. Who may do what.** New actions `serendip/people/*` and `serendip/groups/*`, held by Owner at `/` and the two new roles; not by Contributor. They join `personOnly`,
so agents and assistants are refused (reading stays allowed). In `core/policy`:
- `CheckManagePerson`: someone who can manage access or people, directly or through a group, is managed only by an Owner at `/`. No one blocks or removes themselves.
- `CheckJoinGroup`: whoever adds a person must be able to give each of the group's roles, by `CheckAssign`.
- `CheckOwnersRemain`: at least one unblocked **person** is still Owner at `/`, counting group members. Today's guard counts assignments, so an Owner group with nobody in it would pass.
- **ThunderID's own `Administrators` group is shown and can't be changed here:** its members control ThunderID itself. The provider marks such a group `ProviderManaged`; core knows only the mark.

**7. Removing a person or a group** goes through an Approval as every delete does today: a person who may do it confirms by typing the name, and the
Approval is recorded and carried out at once. **It doesn't wait for a second person,** because an install with one administrator could then never remove anyone.
- **Order** (ADR 0016): one transaction records the Approval, deletes the role assignments and marks the person removed, so they're refused at once. The approval reconciler then runs ThunderID's removal flow and retries until they're gone.
- Agents the person sponsors are listed first, and removal is refused until each has another sponsor.
- Their name is kept with their ID, so Activity still shows it.

**8. The Account page.** Changing the password first asks for the old one through the existing `/auth/confirm`, then Serendip sets it with the person's own
token. ThunderID refuses older refresh tokens after a change, so **everyone signed in as that person signs in again**, and the page says so first.

**9. A terminal asks for the password.** The console uses the same 5-minute check as a secret's value. The CLI opens the browser on the `serendip-confirm` client and
sends the proof (an ID token) with the request; `serendipd` checks its signature, person and time. The CLI keeps it in memory only.

**10. Privacy and terms.** Two `https` addresses in a `SignInSettings` resource. Its reconciler writes them into Serendip's own copy of the sign-in flow, which the login clients then use.

**11. The administrator.** The first administrator becomes a person like the others. `serendipd break-glass reset-password --username <name>` makes a link on the server, recorded in Activity as break-glass.

**12. ThunderID's console, privately.** `serendipd identity console` serves it on `127.0.0.1` through a tunnel to the cluster, for someone with the cluster's kubeconfig. **T001 did it** with every request staying on the machine. The tunnel's address is added to ThunderID's `CONSOLE` client while the command runs, and taken off when it ends or at the keeper's next look.

**13. Backup.** The credential joins the platform backup's private files in place of the administrator's password (a new format; older backups still restore, then move over as in decision 1). Blocks and settings are in Serendip's store already.
After a restore, the page says people removed since the backup may be back.

**14. Writing straight to ThunderID** (constitution 3): people, groups and passwords are written at once from the request, read back and audited, as a Secret's value is. The attempt is recorded before the write and the outcome after. Removal goes through its Approval instead (decision 7). You approved this with the spec. **ADR 0037** records it, with
the four gaps and that ThunderID 2.0's own suspending should replace decision 4.

## Interfaces and types

| Where | What |
|---|---|
| `core/identity` | `PeopleManager` and `GroupManager` (optional interfaces), `Person`, `Group{ID, Name, ProviderManaged}`, `ErrNotSupported`; `Principal.SignInStamp` |
| `core/resource` | `PersonAccess`, `SignInSettings`, with status conditions |
| `core/policy` | The actions, two built-in roles, the three checks of decision 6 |
| `core/reconcile` | `PersonAccess` and `SignInSettings` reconcilers |
| `core/store/sqlite` | Migration `0028`: names kept for removed people, the group move's mark |

**API** (each with a CLI command; MCP gets the two lists and the two reads):

| Route | For |
|---|---|
| `GET/POST /v1/people`, `GET/DELETE /v1/people/{id}` | List, add, see, remove |
| `POST /v1/people/{id}/passwordLink`, `/block`, `/unblock`, `/signOut` | The person's actions |
| `GET/POST /v1/groups`, `GET/PUT/DELETE /v1/groups/{id}`, `PUT/DELETE /v1/groups/{id}/members/{person}` | Groups and members |
| `GET /v1/account`, `POST /v1/account/password`, `/v1/account/signOut` | Yourself |
| `GET/PUT /v1/signin/settings` | Privacy and terms |

## Files touched

- **New:** `providers/identity/thunderid/{credential,setup,people,groups,flows}.go`; `api/{people,groups,account,signin_settings}_handler.go`; `cmd/serendip/people.go`; `ui/src/screens/{People,Groups,Account}.tsx`; `docs/decisions/0037-people-live-in-the-identity-provider.md`.
- **Changed:** `api/{middleware,console,confirm,terminal_handler,authz,directory}.go`; `core/policy/{engine,agents,builtins}.go`; `providers/identity/oidc`; ThunderID's `directory`, `clients`, `https`, `confirm`, `design`, `values`; `cmd/serendipd/{breakglass,platformbackup,restore_wiring,lazy,wiring}.go`; `identity.md`, `authorization.md`, `operations.md`, `cli-and-mcp.md`.
- **No new dependency.**

## Risks

| Risk | What we do |
|---|---|
| Changing how groups count could take away or give access on existing installs | T006 compares every person's effective permissions before and after, on a copy of a real store |
| Moving to the credential fails halfway and locks `serendipd` out of ThunderID | The password is used until the credential is proved; the step can be repeated |
| The credential controls all of ThunderID | Same custody as the administrator's password today; never logged; risk register |
| ThunderID's management API must never be on the public address | The route lists exactly what is public; T012 tests that the rest answers nothing (RP-370) |
| ThunderID insists on steps in these flows that ours never use | They can be reached only by a caller who already holds its management permission; tested |
| ThunderID 2.0 changes these flows | They sit in one package; T001's trial scripts are kept, to run again on 2.0 |
| More load on ThunderID from reading groups | One read per active person per 5 minutes; measured in T017 |

## Not done here

- Everything in part 2: Google, GitHub, company domains, passkeys, connected accounts.
- Editing a person's name or email, renaming groups, groups inside groups, email.
- Limits on failed sign-ins and required second factors (spec 039 and part 2).
- Several organisations and open sign-up (the SaaS spec).

## How ThunderID gets updated

**Separately from OpenRiti.** It has its own chart and its own pinned version in Serendip (`providers/identity/thunderid/values.go`), so an OpenRiti update never
changes it. A new version comes with a Serendip release, after its trials are run again and a platform backup is made.
