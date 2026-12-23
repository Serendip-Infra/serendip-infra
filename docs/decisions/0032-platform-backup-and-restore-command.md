# ADR 0032: Platform backups stop two services, and the restore is a command

Status: Accepted
Date: 2026-12-20 (spec 038 T001)

## Context

Spec 038 backs up Serendip's own state: its store, the Secrets and Identity
services' data, and the keys that open them. Two choices need a record: how
the services' files are copied, and a restore that breaks two rules of the
constitution.

T001 deleted a kind cluster and started Serendip on a new one from the saved
files alone. The evidence is `specs/038-platform-backup/testdata/t001-*`.

## Decision

### Copies are made with both services stopped

- OpenBao and ThunderID are scaled to zero, their files are copied, and both
  start again. Nothing is uploaded during the stop.
- The stop is limited to 2 minutes. After that the backup fails and both
  services start again.

### The restore is `serendipd restore`, on the new machine

It's used when there is no store and no cluster to restore into, so it can't
go through either. The user approved two exceptions on 2026-12-20, for this
command only:

- **Constitution 3** (declarative and reconciled). The command fills volumes
  and installs the Identity service directly. It keeps a journal, every step
  can be repeated, and the store is moved into place last. From the first
  start, reconciliation is in charge again.
- **Constitution 7** (interface parity). The restore has no API, console or
  MCP form until spec 033 (built there in T012; see the amendment below). Everything after it, the review and the resume,
  is in all of them.

Access to the machine is the permission, as for `break-glass`.

## Measured (kind, 2026-12-20)

| Scaled to zero and back, 5 times each | Stopped after | Serving after |
|---|---|---|
| OpenBao | 6.5 to 7.1 s | 11.0 to 11.7 s |
| ThunderID | 1.1 to 1.3 s | 4.4 to 4.6 s |
| Both together | 6.6 to 7.8 s | 11.3 to 12.5 s |

The copy itself comes on top. The L480's figures come with the spec's live
check.

## Rejected

- **Sealing OpenBao instead of stopping it.** All 20 copies were good, and it
  would save a few seconds. But 20 copies taken from a running, unsealed
  OpenBao were good too, so the test can't tell a safe copy from a lucky one.
  A sealed OpenBao keeps its database files open, and upstream doesn't say
  that they're safe to copy. With the process gone, nothing can write.
- **Copying while it runs.** The same reason.
- **A restore from the console.** It needs a working install first. Spec 033
  can add it to the first-run setup.

## Consequences

- Nobody can sign in, and no Secret can be read, for about 12 seconds plus
  the copy at each platform backup. Running apps aren't stopped.
- `core/` gets an optional `StateKeeper` interface. A provider without it
  can't be backed up, and the backup says so.

## Revisit

- If OpenBao gains an online snapshot for this storage, or documents sealing
  as enough.
- When spec 033 is built, for the constitution 7 exception.

## Amendment (spec 033, 2026-12-22)

The setup wizard (ADR 0033) runs this restore inside `serendipd` on a store
that isn't set up yet, through the API, the console and the CLI. **The
constitution 7 exception ends** once spec 033's T012 to T014 are built.
`serendipd restore` stays for a machine without a browser, with the same
checks, refusals and journal. **The constitution 3 exception stays:** the
restore still fills volumes and installs the Identity service directly,
because there's still nothing to reconcile into.

When `serendipd` was installed by spec 033's `install.sh`, the restore merges
the backup's settings into `/etc/serendip/serendipd.env`, keeping this
machine's own lines, and `serendipd` restarts itself (RP-287).
