# Verification: Spec 035, Hardening and console gaps

Status on 2026-12-29: **39 of 39 criteria PASS.** The user walked the ten journeys on the dev server and accepted them
("fine for now").

Where it ran:
- **kind:** `serendip-t018` (the dev cluster, with the user's own project) and throwaway
  clusters `serendip-t035` and `serendip-t035r` (deleted).
- **The L480** (ThinkPad L480, i5-8250U, 7.5 GiB, K3s v1.36.4 with Cilium): T021 and T038.
- **Systemd containers with K3s** for installs, upgrades and restores (T026).

Each task's "Done as" in `tasks.md` has the detail; the evidence is in `testdata/`. What
wasn't tried live is said under its criterion.

## Activity

1. **PASS.** Who, sponsor, interface, decision and changed fields; Serendip's own only with the
   switch. `api/activity_test.go`; API, CLI and MCP give the same entries (T020).
2. **PASS.** Refusals and requests for approval, with the reason (`api/activity_test.go`,
   `activity.test.tsx`).
3. **PASS.** Nothing of another Project: no entry, name or count. A deleted Component's entries stay
   readable at its Project (`api/activity_test.go`).
4. **PASS.** Each filter alone and with every other, at three page sizes, with entries arriving
   (`core/store/sqlite/activity_test.go`).
5. **PASS.** 21 planted secrets are in no answer. A copy of the dev store, 33,430 entries, was read whole: none of
   its 71 known sensitive values. Reading a Secret's value leaves an entry without it (T022).
6. **PASS** on the L480 with 1,000,000 entries: p95 under 300 ms for 48 cases; writes 6.0% slower
   at p95 (`t021-l480.txt`; RP-351, RP-352). Not measured again after T021.

## Only Serendip writes

7. **PASS.** 11 kinds of direct change refused to the administrator, on kind and on the L480;
   reading works (`t027-refused.txt`, `t038-refused.txt`).
8. **PASS,** with one part that can't be tried: Serendip has no *restart* yet, so a
   configuration change stood in for it. The rest ran while enforcing, on kind (T024, T027) and on the L480 (T038),
   there with a wiped machine restored from its backup.
9. **PASS** on kind and the L480: refused with Serendip stopped, the apps answered; 74 s after a
   restart of the machine they answered again.
10. **PASS.** An upgraded install starts by warning. Changing it is an Owner's at `/`, audited, and never an agent's
    or an assistant's; an Owner's API key may (`authorization.md`).
11. **PASS.** Both ways followed word for word on kind (`t029-log.txt`), way (b) and back on the L480. The status can't
    show the gap while Serendip is stopped, and the first pass closes it; Activity has the gap and its end.
12. **PASS.** Exactly the ten objects of 2026-12-26 (`t028-t018.txt`; RP-357).
13. **PASS.** A fresh install, an upgrade and both ways to restore end under Serendip's own name; the certificate
    renews without a restart or a refused request (T025, T026; RP-355).

## Terminal

14. **PASS.** From the console and the CLI on kind, over HTTP and HTTPS (`t032-log.txt`, `t033-log.txt`), and from the
    CLI over HTTPS on the L480. The terminal's page wasn't opened in a browser on the L480.
15. **PASS.** Each refusal with its reason; no MCP tool (`core/terminal`, `core/policy` and `api` tests).
16. **PASS.** A planted secret, typed and shown, is in no log or store (`TestNothingTypedIsKept`, and live).
17. **PASS.** Each way to end, by a fake clock; the limits hold, since T039 also over a machine's sleep.
    RP-358 and RP-359 say what can stay.
18. **PASS.** A foreign origin or a missing header is refused (`api` tests; both security reviews).

## Console

19. **PASS.** Each piece of work done as someone who may, and unavailable with its reason to someone who
    may not (T034, T035: `t034-log.txt`, `t035-log.txt`).
20. **PASS**, as changed on 2026-12-28 (T054). 462 requests recorded: only the eye reads a value, refused first and
    given after the password; a typed one is only in the three that store it. A recovery kit is refused the same way (`api/confirm_test.go`).
21. **PASS.** `api/console_coverage_test.go`: four planted operations each fail it, and the finished spec passes.

## Console overhaul

22. **PASS.** Menu order and addresses (`frame.test.tsx`, `routes.test.tsx`).
23. **PASS.** Four of the places in two or three clicks by the menus. Who has access to an app is two clicks by *Go to*
    (Ctrl+K, "web access"), but four by the menus since T046 put Access control under Settings, as the user asked
    (`t039-journeys.txt`).
24. **PASS.** Nothing made in a Project asks for it; the environment stays (`frame.test.tsx`, `newapp.test.tsx`).
25. **PASS.** All 65 old addresses open the matching page (`routes.test.tsx`).
26. **PASS.** `check-copy.mjs`: none of 20 words or more, no exception needed. A template's own description may
    be longer.
27. **PASS.** The inventory before and after: every request and field is there (T018).
28. **PASS.** On the L480, 131 page loads at p95 888 ms to the data, a click reacts in 9 ms. Contrast, 390 px, light and
    dark, keyboard: "Accessibility" below.
29. **PASS.** Each of the five has its test (T003, T010, T011); 5,000 log lines while following: 23 rows in the
    page, the longest frame 34 ms.
30. **PASS.** `costs.test.tsx` and real data; no chart library was added (T013).
31. **PASS.** Each QA line of the Must journeys has a test or a recorded check
    (`testdata/t001-checks.md`), and a script walked all ten by clicks (`t039-journeys.txt`; J3 in `t018-journeys.txt`). The user walked
    them on 2026-12-28, marked all ten *Works*, and accepted them on 2026-12-29, after T053 to T055 changed J5.

## An address, a port and names

34. **PASS** on kind, and over HTTPS on the L480: the React sample opens, two apps called `web` have two addresses, an
    app from before answers at both, a deleted one's address is gone.
35. **PASS** on kind and the L480: an empty port is found, a wrong one is said after 49 s and cleared 8 s after it's
    put right.
36. **PASS** on kind: names a person can read, logs and costs found, nothing left after the delete, and 69 objects from
    before unchanged (T042).

## Sign-in and theme

37. **PASS** on the dev cluster: the keys, a token and a session from before went on working (`t050-signin.py`). The L480
    gets ThunderID 1.0.4 with its next build.
38. **PASS.** Each choice after a reload, with no light frame first (`t052-signin.mjs`).
39. **PASS.** `t052-signin.mjs`, 14 of 14, on the dev cluster.

## Overall

32. **PASS.** On the L480, idle 46.6 MiB against 46.1, and 0.65% of one core against 0.5% (`t038-idle.txt` says what
    is uncertain about the 46.1). First load 111.3 of 176 KiB.
33. **PASS.** See 7, 8, 9 and 14.

## T039's reviews

Over the whole branch against `main` (146 Go files without tests, 12,000 lines; 174 of the console's):
`go-reviewer` in three parts (core; providers; api and cmd), `contract-guardian`, and
`/security-review` in two (api, cmd and core; providers, installer and console).
**No blocker. The security review found nothing to report.**

Fixed, with a test unless said:
- **Someone with a role on one app only** got a refusal for its Project's overview, though the app and its alerts are
  theirs to read.
- **A terminal's limits stood still while the machine slept:** a laptop closed overnight kept an idle one open. They
  go by the clock now, looked at every 30 s and at each key typed.
- **After a crash,** one terminal whose end couldn't be recorded kept the others' processes running until the next start.
- **The CLI's terminal:** a screen that doesn't know its size couldn't open one, and `--cols` alone froze the rows too.
- **A plain website's redirects** left the path that the platform's own address puts in front. They're relative now, checked
  against a real nginx. (The review also said that folders weren't redirected. They were.)
- **An operator's copy of the sign-in page's design** kept Serendip's mark, so after an upgrade its texts would have been
  written over at each start.
- **Stopping `serendipd`** with a client that had stopped reading ended in an error, and lost the exit code that
  restarts it after a restore. No test.
- **Naming an app** held up every reader of names while it was stored; three store errors didn't say what failed. No test.
- **Giving the sign-in page its look** left no Activity entry; it does now (`SignInPage`).
- **From `contract-guardian`:** the form of the platform's own host names and a sentence about its API moved from `core/`
  to the provider. The docs said only a person changes the protection; an Owner's API key can.

Not changed, with the reason: RP-354 (an app's Namespace without its label), RP-363 (the sign-in page's words
are for every application there), RP-365 (the protection isn't chosen through the registry).

T054 and T055 came after these reviews and had two of their own (`go-reviewer` on security, `contract-guardian`): what they
found is under T054 in `tasks.md`.

## Accessibility

`testdata/t039-a11y.txt`. axe-core 4.11.1 on 76 pages and their *More* menus, in light and dark, at 1366 or 390 px (most at
both), one dialog too; and each page by keyboard alone. **No finding is left.** Fixed: tables that scroll on a phone
couldn't be reached by keyboard; the page's name was outside any landmark; two skipped heading levels; two pages
without a main heading.
Not covered: seven kinds of page that the dev store has nothing for (a machine, an alert, an incident, a volume, two of
backup, a machine's activity): the tasks that built them checked them without axe. And nobody listened to the console with a
screen reader.

## Checks

`gofmt`, `go vet`, the import check and all Go tests; 1,040 console tests, the type check, the build, `check-copy`,
`check-contrast` and `pnpm audit` (none known). Seen on the way: RP-364.
