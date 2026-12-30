# Upstream: ThunderID

What we needed from ThunderID and didn't find, or found broken, while building Serendip, and what we did
about it. Add to it whenever a spec hits something; check their issues first.

**Never write a suspected vulnerability here or in a public issue.** Report it privately, as their
`SECURITY.md` says, and add it here only once they've published it.

## How they take contributions (read 2026-12-29)

1. Find or open the issue, comment with a short approach, and post the link in `#thunderid-dev` on their Discord.
2. **Wait until a maintainer assigns it to you.** Then write code.
3. A new feature needs its specification and threat model merged first.
4. One commit per pull request, with tests and docs. Their commits carry a `Signed-off-by` line, which makes a real name and email public.

## List

| What | Theirs | Why we need it | Where it stands |
|---|---|---|---|
| Remove a linked Google or GitHub account, and clean up when a connection is deleted | [#6177](https://github.com/thunder-id/thunderid/issues/6177) | "Disconnect" on the Account page (spec 040) | Open, assigned to a maintainer, no pull request seen. **[Offered to help](https://github.com/thunder-id/thunderid/issues/6177#issuecomment-8173243045)**, 2026-12-29. Waiting for their answer; no code before it's assigned to us |
| `prompt=login` is accepted and not enforced | [#4993](https://github.com/thunder-id/thunderid/issues/4993) | A fresh password before showing a secret (spec 035 decision 35). We use a flow of our own | Open. 2.0.0-m3 has code for it: not tested |
| "Database is locked" when two writes meet on SQLite | [#7524](https://github.com/thunder-id/thunderid/issues/7524) | Serendip runs it on SQLite. Seen on 2.0.0-m3, 2026-12-29 | Open |
| A signed-in person can add, see and remove passkeys | [PR #6324](https://github.com/thunder-id/thunderid/pull/6324) | Passkeys (spec 040) | Open pull request |
| GitHub sign-in doesn't say whether the email is verified | [#7050](https://github.com/thunder-id/thunderid/issues/7050) | Any rule that goes by email | Open. We never match by email |
| Linking leaves no audit record | [#7240](https://github.com/thunder-id/thunderid/issues/7240) | Activity | Open. Serendip records it itself |
| Several sign-ins of one person in the same second can fail | Not reported | RP-364 | Needs a small reproduction first, on the newest version |
| The Helm chart can't set `oauth.token_exchange.token_family` | Not reported | Ending an assistant's tokens with their person's sign-in (spec 040). We found another way | **A good first pull request:** small, and only the chart. Check their main branch first |
| An invite step with no page before it: a link opened once can't be reopened, and the first try after a restart fails | Not reported | Our link flow (spec 040). Adding the page avoids it | Check their main branch first; perhaps only a note in their docs |
| The chart's console asks for `<publicUrl>/mcp`, but the resource server is registered as `https://localhost:8090/mcp`: signing in to the console ends in `invalid_target` | Not reported | The private console (spec 040). Our proxy corrects it | Seen on chart 1.0.4 with Serendip's values, 2026-12-29. Try it with the chart's own values, and their main branch, first |
| Refuse a new password that was used before | [#5749](https://github.com/thunder-id/thunderid/issues/5749) | A reset can choose the same password again (RP-383) | Open, planned for their February 2027 milestone. Nothing in 1.0.4 or 1.1.2 |
| Texts of the sign-in page are for the whole install, not one application | Not reported | RP-363 | Check 2.0 first |
| One field for a username or an email | [#2105](https://github.com/thunder-id/thunderid/issues/2105), closed as not planned | Two forms with a link between them (spec 040 T019) | A second identifier in the credentials step |
| A password typed before a switch to another prompt is kept, and the next page has no field for one | Not reported | A step between the two that names the password, so it's dropped | Check 2.0 first |
| An apostrophe in our own text for an error shows as `&#39;` | Not reported | Our texts have none | Check 2.0 first |
| Sign-in answers with other codes for an unknown person and a wrong password | Not reported | RP-385 | Ask for one answer |

**Looked at and not a bug:** one outside account can be linked to several people. That's meant for someone with
an account in several organisations (their PR #5847). Our flows must stop it within one organisation.
