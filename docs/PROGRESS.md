# Progress / session state

**Read this file first in every new session**, before touching code or
docs. It's the single source of truth for what's done, what's in
flight and what's next. It's overwritten each session, not appended to.
Keep it short: per-task notes go in the open spec's `tasks.md` ("Done
as") and `verification.md`. When a spec closes, its notes here shrink to
one line. Git history has the detail if you need archaeology.

Companion docs: `docs/PRD.md` (why/what/roadmap, changes rarely),
`docs/constitution.md` (non-negotiable rules, changes almost never),
`docs/risk-register.md` (known risks, performance costs and trade-offs,
with when to revisit each), `docs/build-vs-adopt.md` (what Serendip
builds, adopts or rejected, and why), `docs/roadmap-after-ga.md` (the
ordered plan after v1 GA).

Last updated: 2026-12-26 (spec 034: T001–T021 done, every criterion PASS; next T022, the close)

## Current phase

**Spec 034, HTTPS: spec, plan and tasks approved 2026-12-24** (epic #75,
branch `spec-034`, 22 tasks). **Done, the four spikes:** T001
(`e76d574`: a TLS passthrough for `D` and an HTTPS `*.D` share 443 on
kgateway 2.4.6; curl's `--pinnedpubkey` refuses before sending), T002
(`bfd70c9`: OpenChoreo reports `externalURLs.https`, but its route has no
`sectionName`, so only port 80's `from: Same` keeps apps off plain HTTP;
the provider must read `https`), T003 (`15adcb4`: ACME through RFC2136 on
Pebble + BIND; a wrong DNS token leaves a renewal Issuing, never Failed)
and T004 (`b44475a`: `publicUrl` alone moves ThunderID to https; old
tokens die everywhere, RP-306 in the register; **the `CONSOLE` client
keeps its install-time redirect, so the management sign-in breaks after a
switch**: plan decision 10 has T012 add the new URI first), and T005
(`3b23532`: ADR 0034, `docs/decisions/0034-https-naming-and-certificates.md`,
and spec 034's build-vs-adopt rows), and T006 (core: `resource/https.go`,
`reconcile/certificates.go`, `GatewayTLS`/`EnsureHTTPS` (kgateway answers
`NotSupported` until T010), `store.HTTPSStore`, migration
`0019_https.sql`; the plan's interface changes are in decision 6 "As
built in T006"), and T007 (`6f872ea`: `providers/certificates/certmanager`,
registered in `serendipd`; fixtures are real objects from the bed; a live
test, `SERENDIP_CERTS_LIVE=1`, passed there; RP-301, RP-302, RP-311; notes
for T008, T009 and T018 in its "Done as"), and T008 (the API, RBAC and the
check: `api/https_handler.go`, `certificates_handler.go`, `setup_https.go`,
`core/httpscheck`, `core/reconcile/https_settings.go`,
`cmd/serendipd/https.go`; the removal records an Approval and is a person's
only; the wizard's secrets are staged in memory; RP-294 fixed, RP-312 to
RP-315 logged; plan decision 13 "As built in T008"), and T009 (`c18a629`:
`core/reconcile/https.go` on the engine; applies on a new generation, an
unfinished pass and every re-ensure, only reads the certificates between
(RP-316); console listener, apps and identity are core interfaces, nil
until T010–T012 (`NotSupported`); events logged once per change plus a new
alert condition `certificateHealth`, since `core/event` carries only store
events; plan decision 5 "As built in T009"), and T010 (`6be4194`: kgateway's `EnsureHTTPS`, the DataPlane's https;
RP-317 to RP-319; plan decisions 7 and 8 "As built in T010"), and T011
(`ffe75a8`: `serendipd`'s console over TLS, `cmd/serendipd/consoletls.go`: one handler
on both listeners, told apart by the connection; `__Host-` cookies and an
Origin per listener; the key pair re-read every 30 s; HSTS; served from the
stored setting at startup; a change that turns HTTPS on is refused while
`SERENDIP_ADDR` isn't loopback, and startup refuses too; notification links
follow the console; RP-307, RP-320 to RP-322; hardening H1 decided as
RP-321, H2 and H3 done; plan decision 11 "As built in T011"), and T012
(`e81724a`: identity over HTTPS, `providers/identity/thunderid/https.go`: a
background switch registers both clients' redirect URIs through the
management API first, then the chart's `publicUrl`, then the route and
`serendipd` (verifier, both console logins, directory); the previous
domain's URIs are removed after; setup keeps an https issuer already
installed; the console over TLS signs in through its own relying party
(`Console.TLSLogin`); `serendipd` registers the plain console's URIs
itself (identity.md's manual step is gone); RP-323, RP-324; plan decision
10 "As built in T012"), and T013 (`a970d07`: the agent channel over TLS,
`cmd/serendipd/agenttls.go`: `serendip-agent-channel` from the internal CA
naming `SERENDIP_AGENT_ADDR`'s host, which must now be one (startup refuses
`0.0.0.0`/`::`/`:port`); one port, the first byte picks TLS or plain; plain
HTTP serves only `/v1/agent/nodes/…` with a `snode_` token (`api.plainServed`);
the command pins the key (`curl --insecure --pinnedpubkey`, RP-304); the
script carries the CA, `join --ca-file --ca-sha256`, the agent keeps
`ca.pem` and trusts it alone; readiness entry `agentChannel`; plan decision
9 "As built in T013"), and T014 (`01f1c89`: joined agents move to TLS:
`GET /v1/agent/nodes/{id}/ca`, a node route; each Node's first TLS use is
`status.agentTlsSince`; plain HTTP closes for good once every Node with a
live credential has it (`agent_channel`, migration 0020, audited); the
agent's move is `cmd/serendip-agent/move.go` (`run` by trust on first use,
RP-305; `join` re-run with the script's CA); `serendip node list` shows
`tls`/`plain`; plan decision 9 "As built in T014"), and T015 (`da33620`: `cmd/serendip/trust.go`:
`serendip login` to `https://D` with the internal CA shows the root's
SHA-256 once and keeps it in `trusted-roots.json` for `D` and the names
under it; `--ca-sha256`, `--reset-trust`; a different root later is
refused by every command, naming both; no `InsecureSkipVerify` anywhere;
`serendip https ca`; `serendip mcp`'s `certificate_import` takes two
absolute paths and sends only the parsed pair; RFC 9728's document names
`https://D` over TLS; RP-326, RP-327; plan decisions 12 and 13 "As built in
T015"), and T016 (`bd2a2d2`: the console. The wizard's "Domain and
certificates" page (`Setup.tsx`'s `DomainPage`) and Settings › Domain and
certificates (`HTTPSSettings.tsx`) share `HTTPSForm.tsx`; certificates
table, uploaded certificate, the CA as DER/PEM with per-system steps and a
copyable `serendip login --ca-sha256`, the banner (`lib/certificateBanner.ts`,
first load 171.4 of 176 KiB gz), `certificateHealth` and
`platformBackupHealth` rules, the Nodes screen's channel; `install.sh`
warns on 80/443/8443 in use; the form saves against the generation it
opened on; 490 UI tests; live walk `testdata/t016-walk.mjs`, 15 pages in
both themes with the machine's addresses masked (the repo is public);
the wizard ran on a throwaway kind cluster, deleted after; RP-317 and
RP-326 notes; plan decision 14 "As built in T016"), and T017 (`421089c`:
the certificates' Secrets in the platform backup. `https-secrets.json` in
the host part, format 3, from `certmanager.Provider.SaveSecrets`;
`serendipd restore` writes them back in its Secrets step, so cert-manager
takes the restored CA as issued, same certificate byte for byte; an empty
install's CA, its Certificate and what it signed are removed first. Found
live and fixed: a restored HTTPS setting said Ready about the old cluster,
so the restore's store preparation now makes its conditions Unknown
(`RestoredFrom`). Live on kind twice (`testdata/t017-live.*`): the same CA
`b548fdb4…` through two restores, both names verified with only the
source's CA; RP-328, RP-329; plan decision 15 "As built in T017").
T018 (2026-12-26): the live check on kind. Criteria 2 (on Pebble), 3, 4, 6,
7, 8, 11, 12, 13, 15 and 16 are PASS in `verification.md` (evidence
`testdata/t018-*`; scripts `t018-live.py` by stage, `t018-walk.mjs`,
`t018-upgrade.py` for 11 on its own cluster, `t018-foreign.py`). Six
findings fixed: the 409 for a Secret Serendip didn't store
(`ErrForeignMaterial`, naming it), a certificate's issuer, the change's
`clientUpdates`, the CLI's `\u003c` escapes, the console audited as
`console`, a UI test that raced. RP-330, RP-331.
T019 (`85f6675`, 2026-12-26, #639 closed): the L480. Criteria 1, 2 (Let's
Encrypt staging, then production), 5, 10, 17's address-name half and 18
PASS (evidence `testdata/t019-*`, `t019-live.py` by stage; "Done as" in
`tasks.md`). Three findings fixed and verified live: `4c4a1ff` (RP-332:
`externalIPs`, replace before Kubernetes 1.40), `0dabcd3` (RP-333),
`2e8fff9` (RP-334); footprint RP-335. Criterion 1 reinstalled the L480
from scratch (the user's choice; see "L480 state" below).
T020 (2026-12-26, #640): Google Cloud. Criteria 9 and 17's
more-than-one-Node half PASS, so **every criterion is PASS** in
`verification.md` (evidence `testdata/t020-*`; `t020-live.py` by stage,
`t020-impostor.py`, `t020-walk.mjs`, `t020-vms.sh`, `t020-tunnel.sh`). A
primary installed by `install.sh` from `preview-20261226-e8c6c42` (built in
`D:\t033\wt`, now at `e8c6c42`; assets in its `dist/`), set up through the
CLI on the address name with the internal CA; n2 joined with the printed
command; an impostor with a look-alike certificate was refused by curl's pin,
the script's CA and the agent's CA with no request sent and the invitation
unspent (rerun clean on a fourth VM after harness bugs), then n3 joined with
the same command; `SingleNodeEndpoints` through API, CLI and console. Fixed:
the console's one-machine notice repeated its message. Logged: RP-336 (not
Ready for a minute after a restart). All four VMs deleted (no instance, disk
or address left).
T021 (`d0efec2`, #641 closed): the docs. `gateway.md`'s HTTPS section,
`identity.md`, a new "HTTPS" section in `operations.md` (domain and
certificates, DNS records, rebinding protection, the CA per system,
recovery over loopback with an API key), `secrets.md`,
`deployment-profiles.md`, `capability-model.md`, small-3's ports,
`GETTING-STARTED.md`; RP-303 and RP-308–310 written, RP-170/179 closed,
RP-175/208 updated (all 45 RPs spec 034 names have a row and an entry).
**Found and fixed on the way (`4da2406`):** sign-in at `identity.D` sent
no HSTS (plan decision 7; T012 had left it out). The route adds it over
https; applied to `serendip-t034` through the provider's live test and
checked with curl (`testdata/t021-hsts.txt`). The bed's `serendipd` still
runs T018's build, which puts the old route back at its next re-ensure
(24 h from its 03:17 start): T022's build carries the fix. Restarting the
bed's `serendipd` wasn't done in T021: a new session didn't start it, so
ask first.
**Next: T022** (`go-reviewer`, `contract-guardian`, `/security-review`
over the branch; fix or record; `verification.md`; PROGRESS; epic #75's
body; then ask before merging the PR).
**Open from T019:** the L480's admin password reached the chat through the
editor selection (the old install's too, now gone). It was the T019
Cloudflare token, which the user rolled at Cloudflare (2026-12-26), so it
only works as the L480's password now (LAN-only sign-in, nothing on the
install). Changing it needs ThunderID *and* the Secret
`serendip-identity/serendip-identity-admin` together, and nothing does
both: hardening backlog S12 (spec 039). Change the L480's password after
spec 034 closes. The new Cloudflare token is in the user's desktop file;
nothing in Serendip holds one now.
**Never point a fresh-store `serendipd` at the bed's cluster**: it records
the install as set up before spec 033 and starts installing (T016's
"Done as"; `testdata/t016-bed.sh`'s wizard mode refuses any cluster but
its own). T015's for T018: the desktop's hosts file maps `t034.test` and
`identity.t034.test` to 127.0.0.1 (added by the user, 2026-12-25; remove
it once `serendip-t034` is deleted). Windows' curl needs `--ssl-no-revoke`
with the internal CA (T015's "Done as", for T016 and T021).
- **Before running a T009+ `serendipd` on `serendip-t034`:** with the
  setting at `localhost`, its first pass removes the ACME Issuer
  `serendip-acme` and T003's `serendip-wildcard` and `serendip-console`
  (Certificates and Secrets) from `serendip-system`, and tries
  `serendip-acme-dns` (refused and logged if it lacks the material label).
  That's by design. Store the HTTPS setting first, or restore the Issuer
  from `D:\t034\t007\acme-issuer-restore.json` if a test needs T003's.
  T001's spike objects are in `kgateway-system`, untouched.
- **Task issues** #621–#642 are linked to #75; #621–#641 (T001–T021) are
  closed and ticked. Close each next task with `D:\t034\gh\close_task.sh
  <issue> "Done in <sha> on spec-034."` (closes, then ticks epic #75;
  paced), one at a time.
- **A policy engine race, found in T014, fixed outside spec 034:** PR #644
  merged 2026-12-25 by `serendipinfra` (`c0478da`, merge commit; local
  `main` and the fork synced, branch deleted). `core/policy`'s refresh
  cleared its stale mark as a reload began, so a decision during that
  reload read the index from before a change (a revoked grant could
  allow); now it counts changes and a decision waits for the reload
  (RP-325, on spec-034). spec-034 doesn't touch `engine.go`, so its PR
  merges without a conflict there.
- **Spec 039, the pre-GA tightening** (epic #643, "v1 GA"): planned after
  035; its list is `docs/hardening-backlog.md`.
- **`serendip-t034`** (kind, throwaway, host 80/443 → node 30080/30443;
  kubeconfig `D:\t034\state\kubeconfig`): cert-manager 1.21.2 (T003's
  test-only args are gone: the platform's Helm upgrade reset them, so
  T018 makes `t034.test` resolve through CoreDNS instead), BIND in
  `t034-dns` (zone `t034.test`, TSIG in `D:\t034\t003\tsig.secret`),
  Pebble in `cert-manager` (its CA in `D:\t034\t007\pebble-ca.pem`, for
  `SERENDIP_ACME_CA_FILE`), the Issuer `serendip-acme` in
  `serendip-system` (T003's, re-applied after T007's live test from
  `D:\t034\t007\acme-issuer-restore.json`). The full
  platform is installed (setup state `installed`, 2026-12-24) through a `serendipd` built from this branch
  (`D:\t034\serendipd.exe`, store `D:\t034\state\serendip.db`, listening
  127.0.0.1:8098; admin password in `D:\t034\state\admin-password.txt`;
  setup confirmed with default providers, no packages). Since T017 the
  bed runs T018's final build, `D:\t034\serendipd-t018f.exe` (started
  2026-12-26 03:17, with `SERENDIP_API_KEYS="$(cat
  D:/t034/t018/reader.key):t018-reader"` for T018's Reader), as a
  background task, logging to
  `D:\t034\state\serendipd.log`. If it isn't running after a `/clear`,
  start it again with `bash specs/034-https/testdata/t016-bed.sh
  'D:\t034\serendipd-t0NN.exe'` (the bed's environment, from
  `D:\t034\state`), or by hand (from `D:\t034\state`) with
  `SERENDIP_KUBECONFIG`, `SERENDIP_DB_PATH` (as above),
  `SERENDIP_ADDR=127.0.0.1:8098`, `SERENDIP_OPENBAO_CREDENTIALS_PATH=
  D:\t034\state\openbao.json`, `SERENDIP_GATEWAY_NODE_PORT=30080`,
  `SERENDIP_REENSURE_INTERVAL=24h`, `SERENDIP_GATEWAY_SERVICE=NodePort`,
  `SERENDIP_CONSOLE_BACKEND_ADDR=192.168.65.254` and
  `SERENDIP_ACME_CA_FILE=D:\t034\t007\pebble-ca.pem` and
  `SERENDIP_TLS_ADDR=127.0.0.1:8443` (Docker Desktop delivers the gateway's
  192.168.65.254:8443 there; no firewall prompt, nothing on the LAN).
  `testdata/t011-live.py` holds the same list (`bed_env`). Build the next
  task's binary next to it rather than over it.
  - **The HTTPS setting is on** (`t034.test`, own domain, internal CA)
    and every step is ready. Sign-in is at `https://identity.t034.test`
    (ThunderID's chart has that `publicUrl`; helm revision 20), so tokens
    from `http://identity.localhost:30080` are refused. The gateway serves
    443 (`https://t034.test` is the console through passthrough), and
    port 80 redirects.
  - `serendip-console` was renewed once by hand (T011's renew stage).
  - T018 changed the bed: Pebble runs with `PEBBLE_AUTHZREUSE=0` (so every
    renewal does DNS-01; its restart made a new root, so the Pebble CA in
    `D:\t034\t007\pebble-ca.pem` may be stale: `t018-live.py` fetches it
    live), cert-manager's ACME account re-registered, T003's hand-made
    `serendip-acme-dns` removed (the change to ACME writes its own),
    CoreDNS forwards `t034.test` to BIND (zone serial 2, an `ns` record).
    In the store: Project `t018` (dev, web, hello, the Deployment
    `hello-dev`), the role assignment `t018-reader` (Reader at `/`, an API
    key), the channel `t018-hook` and rule `t018-certificates`. The setting
    is back on `t034.test` with the internal CA, Ready, no upload.
    T018's work files are in `D:\t034\t018` (`facts.json`, the CLI's
    config under `cli\`); the webhook receiver and the relay are stopped.
  - From T017, the bed's store keeps the backup vault `t017-eacbcc` and
    its two Secrets: the vault lists the platform backup made into it, so
    it can't be removed, and its S3 store (Garage) is gone. The platform
    backup policy is removed, so nothing runs. The bed's internal CA is
    `b548fdb4…14656387` (SHA-256 of the root).
  - Scripted sign-in (no browser): `testdata/t012-live.py` signs in
    through `https://identity.t034.test` (its `tokens` and `console`
    stages: a token, and the console as a browser), built on the helpers
    in `t002-spike.py`, `t004-spike.py` and `t010-live.py`. With the
    setting at `localhost`, port 80 sign-in works again.
  - The spikes' field ownership (`t034-spike` on the Gateway and its
    parameters, `kubectl-patch` on the DataPlane's http block) was
    released in T010 (RP-319).
  - T010's first pass at `localhost` removed T003's ACME Issuer and
    certificates, as designed; restore them from
    `D:\t034\t007\acme-issuer-restore.json` if a test needs them.
  - cert-manager's controller restarts about hourly here (11 in 10 h):
    its clockHealth liveness check fails when the Docker Desktop VM's
    wall clock drifts more than 5 min from its monotonic clock. It's a
    test-bed artifact; the L480's cert-manager has no such restarts.
- **`serendip-t034` stays until T022** (the user, 2026-12-26), in case the
  close's reviews need a live check on kind; delete it after T022, then
  start `serendip-t018` again and have the user remove the hosts line
  `127.0.0.1 t034.test identity.t034.test`.
- **`serendip-t018` is stopped** while `serendip-t034`'s platform runs (the
  user, 2026-12-24: it was stopped for t034's memory, so it stays stopped
  until t034 is deleted after T022; it was
  briefly started after T004 by mistake). The dev `serendipd` (PID 44060)
  logs errors meanwhile. Afterwards: `docker start
  serendip-t018-control-plane`; kubectl's default context should stay
  `kind-serendip-t018`. Its three crash-looping app pods in
  `dp-openchoreo-co-app-f833c685a-…` fail from before (about 2,640 restarts
  over 20 days).
- **Spec 034's H1–H4** in `docs/hardening-backlog.md` are checked during
  its tasks (H1: the passthrough puts every browser in one sign-in
  rate-limit bucket; H4: the user's no-mail DNS records at T019).
- The user bought
`serendipinfra.com` (Cloudflare); the L480's records will be `lab` and
`*.lab` to its Tailscale address `100.80.135.53` (plan "Network safety":
nothing inbound, 2FA, a zone-scoped token, a CAA record). The user makes the
records and the token at T019, never pasted into a chat. **The records are
made** (2026-12-26, checked on Cloudflare's and Google's public resolvers):
`lab` and `*.lab` A to the L480's Tailscale address (DNS only), CAA `0 issue
"letsencrypt.org"` on the apex, and H4's no-mail records (`v=spf1 -all`,
`_dmarc` `v=DMARC1; p=reject`, null MX). The token (Zone:DNS:Edit and
Zone:Zone:Read on `serendipinfra.com` only) is saved in a file on the
user's desktop (the user enters it through the console at T019; never read
it into a chat), and two-factor sign-in is on for the Cloudflare account
(both confirmed by the user, 2026-12-26). The console moves
to the bare domain (`https://lab.serendipinfra.com/`), passed through to
`serendipd`; sign-in and apps sit under the wildcard.

**Spec 036 merged** (PR #550, `8aa3ef4`, 2026-12-14, by `serendipinfra`
with a merge commit; epic #382 and all 16 task issues closed). Specs 031
small-3 (PR #531) and 037 (PR #532) merged on 2026-12-12. F7 (promoting
a joined worker) is left to the **Node pools** spec, a proposed spec in
the PRD, its place in the order undecided.

**Spec 038 merged** (PR #598, `76124f4`, 2026-12-22, by `serendipinfra` with
a merge commit; epic #576 and all 21 task issues closed).

**Spec 033 merged** (PR #620, `c2c2bed`, 2026-12-24, by `serendipinfra` with a merge commit; epic #74,
tasks #599–#619, branch `spec-033`). `specs/033-setup-wizard/verification.md`
has every criterion PASS; epic #74 and all 21 task issues closed. What it built: a new store
waits for setup behind a one-time code (`<store>.setup-code`), the wizard in
the console, `serendip setup …` and the API (`/v1/setup*`), the catalogue in
the provider registry, the first administrator's name and password chosen at
setup, a restore through the wizard (`serendipd` exits 75 once the store is in
place, systemd starts it paused), and Part 0: `install.sh` and unversioned
preview releases (`preview-YYYYMMDD-<sha7>`, the first published:
`preview-20261223-61bb0ff`). ADR 0033 (with Amendment 1: the confirm's
password write is a bounded exception to constitution 3), RP-288 to RP-300.
On Windows the wizard's restore can't move the store into place (RP-292;
`serendipd` is Linux only): the T021 kind run was finished by `serendipd
restore`, and a Google Cloud VM did the whole restore by the CLI. A backup
can be restored once: the restore takes the vault's mark. Tools kept: the
clean worktree for releases is `D:/t033/wt` (the script refuses a dirty
tree); `GOCACHE=D:\t033\gocache`, `GOTMPDIR=D:\t033\gotmp`; GCP is
`D:\t032\env.sh` and `t017-tunnel.sh` (IAP), no VM is running; Garage
(`D:\t038\garage`) is removed; GitHub task closes go through
`D:\t033\gh\close_task.sh <issue> "<msg>"`.

**Flaky console tests:** under a full `vitest run` here one jsdom test fails
per run, a different one each time (`platformbackup`, `costs`); each passes
alone. Not yet an issue.

Bug #572 is merged (PR #575). Bug #573 stays open.

The dev build and the L480 don't have T019's fix to cost insights (RP-152),
which has unit tests only. The cloud bed's scripts are in `D:\t017`
(`deploy.sh`, `tunnels` from `D:\t015\vm`, `bed.sh`, `join-all.sh`,
`live.sh`; gcloud needs `D:\t032\env.sh`: IPv4 only).

- The dev `serendipd` (spec 038's T010 build) is **stopped**: stopped
  2026-12-26 with the user's OK so the L480's wizard could use the
  desktop's port 8088 (it was PID 44060, logging errors while
  `serendip-t018` is stopped). Start it with `scripts/dev-up.ps1` once
  `serendip-t018` runs again (after T022). Its store
  is at migration 0016 (a copy from before is in
  `~\.serendip-t018\before-0016`). If `scripts/dev-up.ps1` fails right after the kind container
  started, run it again: it stops if the API server doesn't answer yet.
  Its startup sweep removed
  the leftover assignment `01a26fe3…` (Approval `01a28c0e…`). The live
  check (Project t549, cascade) is in `D:\t549`. The CLI in
  `~\.serendip-t018\bin` is old; T012's, signed in, is
  `D:\t012\serendip3.exe`.
- `serendip-t018` is its spec-029 state, plus spec 036's OpenBao
  (Kubernetes auth, TLS) and the `secretfiles` package (refresh 2m).
  The workload audit is off. No spec 036 bed is left. The newest CLI is
  `D:\t036\t009\serendip-new.exe` (spec 036's).
- **Epic bodies** are edited through a checked file on D:, never a pipe
  into `gh issue edit` (epic #382 was blanked for 2 minutes on
  2026-12-13 and restored from GraphQL `userContentEdits`).

**After GA** (the user, 2026-12-13, after a review of floci-az):
`docs/roadmap-after-ga.md` and the PRD's "After v1 GA" section give the
order:
1. Terraform/OpenTofu provider
2. on-demand packages
3. PostgreSQL
4. object storage (S3)
5. cache and messaging
6. Azure Policy, ported from floci-az
7. optional floci-az dev/test package

Apps use standard drivers, not the Azure SDKs. There's no ARM
compatibility.

Test-bed notes (T028): a webhook receiver (`python -I
D:/t028/hook/recv.py D:/t028/evidence/webhook.log`, port 8765) for the
`t028-node-health` rule and the `t028-webhook` channel; `D:\t028\mcp_call.py`
calls MCP tools; `D:\t028\update*.sh` are the sudo scripts used. The two
VirtualBox VMs (`serendip-vm1-amd` `.12`, `serendip-vm2-intel` `.31`,
DHCP reservations) froze twice (Hyper-V underneath).

`gh`'s active account is serendipinfra: switch to Yasindu007 only to
open a PR (`gh auth switch -u Yasindu007`), then back.

- **Test beds:** Google Cloud trial, project `serendip-test-517008`
  (account `serendipinfra@gmail.com`, $10 budget alert excluding
  credits; never upgrade; delete VMs after each use; nothing is running
  now). Call gcloud by its full path
  (`/c/Users/malit/AppData/Local/Google/Cloud SDK/google-cloud-sdk/bin/gcloud`).
  Outbound port 22 may be blocked where the user is: reach VMs through
  `gcloud compute start-iap-tunnel <vm> 22 --local-host-port=localhost:222N`
  and plain `ssh -p 222N`; never `gcloud compute ssh` (it offered to
  overwrite `~/.ssh/id_ed25519`). The user will buy 2+ real nodes for the
  final run with the L480 (T028); desktop/Zenbook VMs are the fallback.
  Oracle: no Arm capacity, abandoned.
- **L480 state (2026-12-26, reinstalled from scratch for spec 034's
  criterion 1):** a fresh install by `install.sh` of
  `preview-20261226-7cb8224` (built from spec-034 at `7cb8224` with
  `--base-url http://127.0.0.1:18099`; the assets in `~/t034/dist`), set up
  through the wizard: default providers, the packages
  `openchoreo-observability-plane`, `openchoreo-tracing`,
  `openchoreo-workflow-plane`, `secretfiles`; HTTPS on
  `192-168-1-22.sslip.io` (the LAN address) with the internal CA (root
  SHA-256 `80746411…3772e9ff`, trusted in the desktop's user store);
  administrator `admin` (password in the Secret
  `serendip-identity/serendip-identity-admin` and in
  `D:\t034\t019\work-install\admin-password.txt`); currency set, no backup,
  no Projects, no agent channel. The old install (adopted, spec 033's
  release then spec 034's builds, the demo apps, t029, the service keys,
  `lab.serendipinfra.com` on Let's Encrypt) is gone: its `~/.serendip`
  (store, OpenBao's keys, binaries) and units are in
  `~/old-serendip-2026-12-26-t034-reinstall`, its agent's state in
  `/root/t034-agent-backup-reinstall`; older backups stay in
  `~/old-serendip-*`. The `lab` and `*.lab` records still name the
  Tailscale address. `~/.kube/config` is a copy of serendipd's
  (`/var/lib/serendip/kubeconfig`); K3s's `kubectl` needs `KUBECONFIG` set.
- **Kind state:** the currency is EUR, with no expenses or budgets.
- **Drive D: is 93% full** (3.7 GB free on 2026-12-25; a full `go test`
  filled it and failed). `D:\t033\gocache` holds 8.2 GB of build cache.
  Run tests with Go's default cache on C: (unset `GOCACHE`/`GOTMPDIR`; C:
  had 64 GB free).
- **Drive D: went RAW on 2026-12-05** (fsync and in-page I/O errors),
  and came back after a restart. If it happens again, stop writing to D:
  at once and copy work to C:. Consider checking the drive's health.

**Bug #549:** merged 2026-12-19 (PR #551, `5bf90d7`); RP-235, RP-236.
The L480 has the startup sweep since T018.

**Planned order** (the user, 2026-11-24/28): 031 small-3
(#72), 036 Workload identity (#382), 032 Storage (#73), 038 Serendip's own
backup (#576), **033 Setup wizard (#74)**, 034 HTTPS (#75), 035 Hardening and console gaps (#76),
then **039 Pre-GA tightening (#643)** (the user, 2026-12-24: a separate spec
after 035; its list is `docs/hardening-backlog.md`).
Spec 036 runs after 031 but keeps the next free number, so the other
epics keep theirs.

**Fixes outside a spec, merged 2026-12-06:** PR #481 (Serendip's logo on
ThunderID's sign-in page; the L480 gets it once it runs a build from
`main`) and PR #482 (stale status text, the CodeRabbit hook's path; the
CodeRabbit CLI is signed out: the user can run `wsl` then `coderabbit
auth login`).

## Done specs (one line each; detail in `specs/NNN-*/verification.md`)

- **038 Serendip's own backup** (#576): PR #598 merged 2026-12-22 by
  `serendipinfra` (`76124f4`, merge commit). Criteria 1–18 PASS (kind, K3s on
  Google Cloud, the L480; 14 by API tests). ADR 0032 (the restore on the
  machine until 033); RP-271 to RP-287. On the L480: a 51 s backup, a 9.9 s
  stop of sign-in and Secrets, +1.5 MiB idle.
- **032 Storage for apps** (#73): PR #574 merged 2026-12-20 by `serendipinfra`
  (`868a210`, merge commit). Criteria 1–21 PASS (kind, the L480, Google Cloud). ADR 0031 (restic in our own Jobs); RP-237
  to RP-270. Longhorn missed its idle marks and stays as an optional package,
  off by default (the user's decision, RP-241).
- **036 Workload identity** (#382): PR #550 merged 2026-12-14 by
  `serendipinfra` (`8aa3ef4`, merge commit). Criteria 1–16 PASS (kind,
  the L480 for 4 and 12–16, K3s + Cilium in a container for T012).
  ADR 0030; RP-199 to RP-234. Beyond the plan: an access log per Secret,
  every OpenBao caller audited when on, the file refresh bound is the
  interval plus ~90 s (T016). The L480 runs its build.
- **037 Disable the bundled Traefik** (#516): PR #532 merged
  2026-12-12 by `serendipinfra` (`6905506`, merge commit). Criteria 1–13 PASS (Google Cloud in both orders and on three
  members; the L480 migrated in 40 s). Amendment 1 (re-propose after a
  failure; the preview names servers and counts). RP-193, RP-194.
- **031 small-3, more nodes joining** (#72): PR #531 merged 2026-12-12
  by `serendipinfra` (`3e72b6f`, merge commit). Criteria 1–29 PASS (live
  on Google Cloud and the L480 with two VMs; 12, 13, 24 by unit tests).
  ADR 0029; RP-170 to RP-192, RP-196 to RP-198. Decisions beyond the
  plan: env vars for the agent channel; heartbeats in memory, written on
  change or every 5 min; an AI agent may hold Node Onboarding.
- **030 Cost and delivery insights** (#71): PR #483 merged 2026-12-07 by
  `serendipinfra` (`db3ec40`, merge commit). Criteria 1–36 PASS (13 by
  unit tests only: no Component can declare a volume in v1). ADR 0028;
  RP-149 to RP-169. **Optimise later:** RP-165 (sample CPU 73 ms on the
  L480) and RP-166 (idle +4.9 MiB). CI caught a console crash on
  malformed answers, fixed with `apiDocument` (`ui/src/api/client.ts`).
- **029 AI diagnosis** (#70): PR #452 merged 2026-12-05 by
  `serendipinfra` (`6c7d8ea`, merge commit). Criteria 1–20 PASS.
  RP-147 and RP-148 accepted (RP-148: +1.4 MiB idle). ADR 0027.
  Open for later (not v1): mapping the autonomy matrix's SEV1–SEV4 to
  the built severities ("Autonomy beyond Review").
- **028 Incidents** (#69): PR #425, `a7e6462`, 2026-11-29.
- **027 Templates and a scaffolder** (#68), **026 Secrets into
  Components** (#67, PR #381), **025 Networking** (#66, PR #368), **024
  Alert rules and notification channels** (#65): merged.
- **001–023:** merged; every epic is DONE with its checklist and
  `verification.md`.

## The L480 (the first real node, since 2026-11-28)

- **Hardware:** ThinkPad L480, i5-8250U (4c/8t), 7.5 GiB usable (two
  SO-DIMM slots, so 16 GB is one stick away), 128 GB NVMe. Ethernet runs
  at 100 Mb/s only (the cable or the port). Battery charge limit 75–80%.
- **OS:** Ubuntu Server 24.04.5 at **192.168.1.22** (a DHCP reservation).
- **Reach it as `serendip-l480`** (Tailscale, 100.80.135.53; since
  2026-12-06), from home or the office. No router port is forwarded.
  SSH is key only (`/etc/ssh/sshd_config.d/10-no-passwords.conf`).
  `192.168.1.22` works only at home.
  User `serendip`, key login from the desktop's `~/.ssh/id_ed25519`. Lid
  and sleep disabled, 4 GB swap. `sudo` needs the user's password, so
  **the user runs every root step**.
- **K3s** v1.36.4+k3s1 with Cilium 1.20.5, installed by `install.sh`
  (`serendip-agent bootstrap --cni cilium`) on 2026-12-26. Kubeconfig:
  `KUBECONFIG=~/.kube/config` (a copy of serendipd's).
- **`serendipd`:** install.sh's layout since 2026-12-26: the service
  `serendipd.service` as `serendip`, the binaries in `/usr/local/bin`, the
  store and OpenBao's keys in `/var/lib/serendip`, settings in
  `/etc/serendip/serendipd.env`. The plain console on 127.0.0.1:8088, the
  TLS one on `:8443` behind the gateway's passthrough. Logs: `journalctl
  -u serendipd`. See "L480 state" above.
- **On it:** nothing but the platform and the four packages (no Projects
  or apps; the AI connection isn't set up).
- **From the desktop:** **https://192-168-1-22.sslip.io/** at home (the
  desktop trusts its CA), sign in as `admin`. Elsewhere, over Tailscale:
  `ssh -N -L 8088:127.0.0.1:8088 serendip@serendip-l480`, then
  http://localhost:8088 (the desktop's dev `serendipd` holds 8088 when it
  runs).
- **Measured costs:** RP-089 and the footprint doc
  (`profiles/edge-1/bench/results/2026-11-29-l480-packages/`).
- **Anytime (the user):** a better Ethernet cable, optionally a second
  8 GB stick, and a check that the battery limit survives a reboot.

## Test beds (desktop)

- **`serendip-t018`** (kind, kindnet): the main dev cluster, kubectl
  default context `kind-serendip-t018` (the repo's kube-context guard
  reads it). The spec 029 state is left on it: seed Project t029, INC-7
  resolved, extra role assignments on t029. CPU requests are near full,
  so a rolling update's surge pod can stay Pending. Start it with `docker
  start serendip-t018-control-plane`.
- `serendip-t025` and `t025` are stopped (`docker start
  <name>-control-plane`).
- `kind load` fails here: use docker save + ctr import into the node.
- **Orphan platform objects** (a Component or Project gone from the store
  but still running): on kind, test debris, deleted. 2026-12-05: spec 014's
  projects `app-2c9fee5557` and `app-b591c724ce` (4 Components, 5 pods),
  found by the cost sampler as unattributed. If it happens on the L480 or
  right after a delete through Serendip, treat it as a possible clean-up
  bug instead.
- The CLI needs `serendip login` again after Thunder restarts.
- **The user does these** (the permission classifier refuses them):
  starting Docker Desktop, editing `.claude/settings*.json`, and
  `dev-up.ps1 -Restart` (the user types `!` first, with no space).
- **Disk:** D: is nearly full now (see above); C: has room. Use Go's
  default cache on C:.

## GitHub

- Org repo `Serendip-Infra/serendip-infra` (remote `upstream`); fork
  `Yasindu007/serendip-infra` (remote `origin`). The fork's `main` is
  stale and not used. Branch from `upstream/main`.
- `gh` has two accounts. **`serendipinfra` is active**: it merges PRs,
  writes issues and epics. Open a spec PR as Yasindu007 (`gh auth switch -u
  Yasindu007`, then switch back), with `--no-maintainer-edit` (the fork's
  collaborator grant is refused).
- The token lacks the `project` and `workflow` scopes. Add them with `gh
  auth refresh -h github.com -s project,workflow` only when they're
  needed. If pasting a PAT fails, use the browser device flow.
- **Deferred cleanup (the user, 2026-11-16, "later but keep in mind"):**
  #283 duplicates #284 and should be closed. About 245 backfilled task
  issues lack an assignee and a milestone, and 59 have overlong titles.
  The fix is one paced PATCH per task, about 13 h, as a background run.

## Open, not scheduled

- **On hold since 2026-10-20:** RP-014 (a Secret write can answer 409
  after writing), RP-015 (show an agent's sponsor by name), RP-017 (an
  opaque paging cursor); approval retention (RP-003); approval policies
  for people (RP-007); other destructive verbs once the API has them; a
  real T470 run (RP-008).
- **Hardware tiers:** how low/medium/high/custom installs fit with the
  topology profiles (`deployment-profiles.md`, open questions).
- **Serendip's own logging** (the user, 2026-12-07: "will look into
  logging separately"): `serendipd` runs on the host, so its logs reach
  journald only, never OpenObserve; heartbeats leave no log line
  (RP-178). Don't add per-heartbeat logging in spec 031.
- **No public domain yet**, for email with DKIM. Not decided.
- **After v1 GA:** the full test pass on real hardware; releases (tags,
  semver, changelog) and branch protection on `main`; Runbooks and a
  HolmesGPT POC (PRD "After v1 GA").

## Standing instructions

- Setup wizard: every required capability shows a recommended default
  (clearly labelled) plus alternatives. See `docs/PRD.md`, "Setup wizard
  philosophy".
- Run `contract-guardian` before every commit touching `core/` or
  `providers/`.
- Keep this file current at natural checkpoints, and short. Rewrite
  stale sections, don't append.
