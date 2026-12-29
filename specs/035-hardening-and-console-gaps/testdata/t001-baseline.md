# T001: the console before the rebuild (2026-12-26)

Build: `main` at `ca62bc3` (spec 034 merged). Dev `serendipd` on Windows with
`serendip-t018`; headless Chrome at 1366×768, signed in as an Owner.

| What | Value |
|---|---|
| First load | 171.4 KiB gz of 176 (all JavaScript 245.7) |
| Pages measured | 59 (6 more need a resource this store lacks) |
| Words shown on all of them | 14,902 |
| Passages of 20 words or more on screen | 153 |
| Passages of 20 words or more in the source | 163 (5,640 words; the spec's 70 and the plan's 128 came from looser counts) |
| Requests, all pages | 274, of which 25 repeat one already made |
| Pages taller than two screens (1,536 px) | 22 |
| Page errors | 0 |
| `serendipd` idle on the L480 (spec 034 T019's build, up 6.7 h) | 46.1 MiB RSS (16 MiB anonymous); 0.31 s CPU in 60 s (0.5% of one core) |

The wordiest pages:

| Page | Words | Passages | Height | Requests (repeated) | Data ms |
|---|---|---|---|---|---|
| `/packages` | 1,386 | 20 | 4079 | 4 (0) | 12 |
| `/access?scope=Project/{project}&principalType=workload&principal={deployment}` | 613 | 10 | 2328 | 3 (0) | 3 |
| `/access?scope=Application/{app}` | 578 | 9 | 2252 | 4 (0) | 267 |
| `/access?scope=Component/{comp}` | 578 | 9 | 2252 | 4 (0) | 267 |
| `/access?scope=Environment/{env}` | 578 | 9 | 2228 | 3 (0) | 282 |
| `/access?scope=Secret/{secret}` | 578 | 9 | 2252 | 4 (0) | 268 |
| `/access?scope=Project/{project}` | 575 | 9 | 2252 | 4 (0) | 268 |
| `/alerts?state=resolved&severity=critical` | 562 | 2 | 2552 | 1 (0) | 8 |
| `/applications/{app}` | 544 | 5 | 2695 | 17 (4) | 775 |
| `/access?scope=/` | 534 | 9 | 2047 | 6 (1) | 284 |
| `/incidents` | 532 | 0 | 2205 | 3 (0) | 7 |
| `/approvals` | 517 | 1 | 3551 | 2 (0) | 7 |
| `/nodes` | 507 | 2 | 2453 | 5 (0) | 55 |
| `/costs` | 501 | 3 | 2387 | 1 (0) | 19 |
| `/applications/{app}/components/{comp}/edit` | 475 | 7 | 1990 | 11 (5) | 17 |
| `/platform` | 392 | 10 | 2178 | 5 (0) | 53 |

- "Requests" and "Data ms" cover what a page asked for until 400 ms passed with
  nothing outstanding. A page opened right after one that shares its data can
  read 0.
- Every page: `t001-pages.json`. What each file offers (headings, actions, fields,
  links, requests, passages): `t001-inventory.json`, with 156 distinct
  requests whose method the script could read; `api` lists every address besides.
- Not measured here: `/volumes/{volume}`, `/volumes/vaults/{vault}`, `/volumes/backups/{backup}`, `/platform/backup/{platformBackup}`, `/nodes/{node}`, `/nodes/plans/{plan}`. Their component
  tests cover them, and T018 seeds them.
- Time to data on the L480 needs its admin's sign-in, so it's measured in T038,
  before and after the upgrade.

## Again

```
node specs/035-hardening-and-console-gaps/testdata/t001-inventory.mjs > after.json
node specs/035-hardening-and-console-gaps/testdata/pages.mjs <out> http://localhost:8088 --shots [--width=390] [--dark]
```
