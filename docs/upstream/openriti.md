# Upstream: OpenRiti (was OpenChoreo)

What we needed from OpenChoreo and didn't find, or found broken, and what we did about it. The project is being
renamed to OpenRiti in 1.4 (RP-345); Serendip is on 1.3.1. Add to it whenever a spec hits something.

**Never write a suspected vulnerability here or in a public issue.** Report it privately, as their `SECURITY.md` says.

| What | Ours | Why it matters | Where it stands |
|---|---|---|---|
| After a reboot, a running app can read as failed for up to 17 minutes: the retry wait keeps growing while the data-plane agent is away, and its return doesn't cut the wait short | Bug #573, RP-269 | Deploys wait as long, and alerts can fire | **Best first contribution.** Not reported by us. Reproduce it on their newest version first |
| A release silently ignores a setting its own type doesn't have | `providers/application/openchoreo/VERSIONS.md` | We check the type ourselves before deploying | Not reported. May be meant: ask first |
| A Secret's change doesn't restart the app that uses it | the same | We restart it ourselves (spec 026) | Not reported. May be meant: ask first |
| 1.4 renames the API group and template functions, with no way over for existing installs | RP-345 | Blocks our upgrade | Read 2026-12-27: their pull 5912, issue 5864. Look again when 1.4 is out |

## Before contributing

Read their `CONTRIBUTING.md` first, and write its rules here as `thunderid.md` does.
