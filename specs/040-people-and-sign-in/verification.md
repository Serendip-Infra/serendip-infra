# Verification: Spec 040, People and sign-in

Status on 2026-12-30: **22 of 22 criteria PASS.** The user accepted People, Groups and Your account the same day.

Where it ran:
- **Staging:** `https://stage.serendipinfra.com`, seven machines in Google Cloud, a real domain and certificate, closed to the internet.
- **kind:** `serendip-t040`, and throwaway clusters for the restores and the cost.
- **Not on the L480** yet: its next update is the time for that.

Run again on the final code, 2026-12-30: all Go and console tests, the live identity tests on kind, and the walk of criteria 1 to 7 on staging. Each task's "Done as" in
`tasks.md` has the detail; the evidence is in `testdata/`.

## People

1. **PASS** on staging, in two real browsers (`t019/walk.txt`): added with a role, chose a password by the link, signed in with that role's access. Only the
   link is shown to whoever adds them.
2. **PASS** on staging: a used link and an earlier one are refused. An expired one: `TestPeople_Live`.
3. **PASS** on staging: with no role, reading and changing are refused; *Your account* still opens.
4. **PASS** on staging: the next request is refused in the console, the CLI and an assistant, and an open terminal closed in 0.2 s (`t018/live.py`). The API with an unexpired
   token: `TestPersonAccess_Live`. Unblocked, the same access.
5. **PASS** on staging for the console; console and CLI in `TestPersonAccess_Live`. Signing in again works.
6. **PASS** on staging: an Approval, then no role assignment left, and Activity names them.

## Groups and who may do what

7. **PASS** on staging: the role counts at once, and is gone at the next request after being taken out.
8. **PASS.** `TestGroupIDs_Live`; `TestGroupIDs_SamePermissions` compares everyone's permissions on a copy of a real store before and after.
9. **PASS.** `TestCheckManagePerson`, `TestCheckJoinGroup`, `TestPeople_WhatOneMayChange`, `TestPeople_NoWayToGainAccess`. By tests, not tried by hand.
10. **PASS.** `TestCheckOwnersRemain`, `TestPeople_AnOwnerRemains`, `TestAuthzAPI_ConcurrentRemovalsKeepAnOwner`. By tests.
11. **PASS.** `TestPeopleAndGroupsArePersonOnly`, `TestPeople_Routes`, which tries every route as six callers. By tests.

## Sign-in and the administrator

12. **PASS.** `TestTerminal_NeedsThePasswordAgain`; live with the CLI's binary, `TestPeopleAPI_Live`: no proof, another person's and a normal sign-in's token are refused.
    The CLI asks each time, not once in 5 minutes, which is stricter.
13. **PASS** on staging: after a new password the live directory answers, a platform backup succeeds, and the domain changed and came back. An install from before this
    spec moved over by itself on kind (T003, `t014/restore-live.py`).
14. **PASS** in a real browser on kind (T012), and as the docs write it (`t017/docs.txt`).
15. **PASS.** The command opens it (T012). In public, 42 paths by GET and POST answer nothing (`TestIdentityPublic_Live`); eight of them answered 404 on staging too.
16. **PASS.** `TestSignInLinks_Live` in Chrome, `TestSignInSettings`.

## Everywhere

17. **PASS.** `TestPeople_NothingSecretIsKept`, `TestPeopleAPI_Live` (store, log and Activity), and the walk on staging.
18. **PASS.** `TestCatalogueCoversEveryRoute`, `TestPeopleToolsAreReads`, `TestMCPReadsPeople`.
19. **PASS** on throwaway kind clusters (`t014/restore-live.py`), and with staging's own backup from Cloudflare R2, from a local copy of it.
20. **PASS** on kind: idle memory 34.8 and 37.8 MiB, against 35.7 and 34.6 before; idle CPU 0.06 to 0.07% of a core (`t017/idle.txt`). Constitution 4 allows 256 MB and 5%.
21. **PASS.** Criteria 1, 4, 7 and 13 as above. Staging is kept, closed to the internet, until 2027-03-05. It stops by itself without use, and
    every day at 19:00.
22. **PASS.** Accepted by the user, 2026-12-30.

## Known limits

- **`TestPersonAccess_Live` failed once in nine runs** on the last day, with `invalid_grant` for a sign-in; the eight after it passed. It signs one person in several times in
  a second, which ThunderID sometimes refuses (RP-364). That it was this wasn't proven.
- **Six console tests failed once** when run beside the Go tests, by not appearing in time. Alone, all 1,083 pass.
- **After Serendip updates, nobody can sign in for about 35 s.** Not fixed.
- **A new password may be the old one:** ThunderID's to add (RP-383).
- **Google, GitHub and passkeys** are this spec's part 2, which waits for a stable ThunderID 2.0. These 22 criteria are part 1's; part 2 is on the roadmap (`docs/PRD.md`).

Left for later, by the user's choice: a role for one environment name across projects, or for one app in one environment. It changes the role model, so it gets its own spec.

## Checks

`gofmt`, `go vet`, the import check, all Go tests, 1,083 console tests, the type check and `check-copy`. `contract-guardian` reviewed each change under `core/` and `providers/`.

## Security review

2026-12-30, the whole of #741, in three parts: the API and access rules, sign-in and the server's commands, the console with app addresses and staging. **No finding of high or medium severity,** and
no real secret in the repository.
- **Two questions the code couldn't settle** became a live test, `TestSomeoneElse_Live`: someone with a password link and a password of their own names another person in the fields they send. 54 tries by the link
  (nine disguises, at each step, against a victim who had a link and one who never did) changed only their own password. 54 sign-ins, on the sign-in page and where the password is asked again, never became someone else.
- **Written down:** RP-386, custom roles with a wildcard.
