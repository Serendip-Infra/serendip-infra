# Verification: Spec 034, HTTPS

Status after T020's run on Google Cloud: **every criterion is PASS**.
Criteria 3, 4, 6, 7, 8, 11, 12, 13, 15 and 16 on kind (T018), 14 in T017, 1
(a new install through the wizard, on the L480 reinstalled from scratch), 2
(on Let's Encrypt staging and production), 5, 10, 17's address-name half and
18 on the L480 (T019), and 9 and 17's more-than-one-Node half on Google Cloud
VMs (T020). Six findings were fixed in T018 (under criteria 2, 8, 12, 15 and
16), three in T019 (under criteria 2 and 17, and "T019's findings") and one
in T020 (the console's wording, under criterion 17). T022's reviews over
the whole branch found three defects that broke things, six more that
should be fixed, and two security issues; all were fixed with tests, and
what wasn't fixed is recorded ("T022's reviews", at the end).

The live runs so far were on:

- **kind:** `serendip-t034`, one node, Kubernetes 1.34, cert-manager 1.21.2,
  kgateway 2.4.6, OpenChoreo 1.3.1 and ThunderID, the full platform installed
  through the setup wizard from this branch (2026-12-24), its `serendipd` on
  the desktop (`127.0.0.1:8098`, the TLS listener at `127.0.0.1:8443`, which
  Docker Desktop delivers the gateway's passthrough to). The host's ports 80
  and 443 are the gateway's 30080 and 30443, on loopback only. The desktop's
  hosts file maps `t034.test` and `identity.t034.test` to 127.0.0.1 (other
  names under it are mapped by the scripts). A test ACME CA, Pebble, and a DNS
  server, BIND with the zone `t034.test` and a TSIG key for RFC2136 updates,
  run in the cluster; CoreDNS forwards `t034.test` to BIND (T018's
  `prep-dns`, `testdata/t018-dns.txt`).
- T017's restore ran on a second kind cluster, `serendip-t034r`, deleted
  after; T018's upgrade (criterion 11) on a third, `serendip-t034u`, also
  deleted after.
- For T018 the bed changed in four ways, each the test CA's or the test's:
  Pebble's `PEBBLE_AUTHZREUSE=0` (it reuses a valid authorization for half
  its orders by default, so a renewal could skip DNS-01), which restarted it
  with a new root; cert-manager's ACME account Secret removed once, after
  that restart dropped the account; T003's hand-made `serendip-acme-dns`
  removed (finding under criterion 2); and, for criterion 12, a relay
  (`t018-forward.py`) from `192.168.56.1:80/443` to the gateway, since the
  address name resolves to that address and the gateway listens on
  loopback.

- **The L480** (T019): the ThinkPad L480 (i5-8250U, 7.7 GiB, Ubuntu
  24.04.5), K3s v1.36.4+k3s1 with Cilium 1.20.5 (no kube-proxy
  replacement), one node, adopted in spec 033 with OpenChoreo, ThunderID,
  the observability package and demo apps. `serendipd` runs as a systemd
  service on it (`127.0.0.1:8088`, the agent channel on the LAN address,
  the TLS listener on `:8443`); the desktop reaches it over Tailscale
  (`lab.serendipinfra.com` and `*.lab` are A records, made at Cloudflare in
  T019's preparation, naming the L480's Tailscale address, with a CAA
  record for `letsencrypt.org`), and the scripts reach `serendipd` through
  an SSH tunnel to loopback. Part A (`~/t034/root.sh`, run by the person
  as a systemd unit) measured the idle footprint and upgraded the L480 from
  spec 033's preview release to spec 034's build; T019's fixes went on as
  three more builds, each swapped in by the person (`swap.sh`, root). Last,
  for criterion 1, the L480 was reinstalled from scratch and set up through
  the wizard (`t019-reinstall.sh`, `t019-install.txt`, `t019-wizard.txt`).

- **Google Cloud** (T020): four VMs in the trial project (zone
  asia-southeast1-b, the default network, Ubuntu 24.04.5, curl 8.5.0,
  OpenSSL 3.0.13), reached over IAP (`t020-vms.sh`, `t020-tunnel.sh`):
  `t034-p` (e2-standard-2, 7.7 GiB) the primary, installed by `install.sh`
  from `preview-20261226-e8c6c42` (built from this branch, code as T019's
  `7cb8224`; served on its own loopback at the base URL baked in) and set up
  through the CLI; `t034-n2` and `t034-n3` (e2-medium) joined as workers;
  `t034-n4` (e2-small) only met the impostor. K3s v1.36.4+k3s1 with Cilium
  1.20.5, as `install.sh` installs it. All four were deleted after
  (`t020-vms-gone.txt`: no instance, disk or address left).

The evidence files are in `testdata/`: `t018-live.py` and `t018-walk.mjs`
wrote the `t018-*` files (`t018-live.txt` is the run's log; `t018-NN-*.png`
are the console in both themes, `t018-text/` their text). Secrets (the
admin's password, the TSIG key, tokens, keys) never reach them: the scripts
replace any that would with `<secret>`, and the machine's LAN and Tailscale
addresses are written as documentation addresses (192.0.2.x, 2001:db8::x).
`192.168.56.1` is VirtualBox's default host-only address, the same on every
machine with it. T019's files are `t019-*`, written by `t019-live.py` (the
same rules; the ACME account's email is written `<email>` too), with the
footprint in `profiles/edge-1/bench/results/2026-12-26-spec034-l480/`.
T020's are `t020-*`, written by `t020-live.py` by stage (`t020-live.txt` is
the log) and `t020-walk.mjs` (`t020-NN-*.png`, `t020-text/`, `t020-walk.log`);
the impostor is `t020-impostor.py`. The same rules, and the VMs' public
addresses are written as documentation ones (198.51.100.x); their private
`10.148.0.0/20` addresses, gone with the VMs, are left as they are. Each
task's "Done as" in `tasks.md` has the detail.

## Criteria

1. **Setup with an address name and Serendip's CA: PASS** on the L480
   (T019, `t019-install.txt`, `t019-wizard.txt`). The L480 was reinstalled
   from scratch for it (the person's choice, 2026-12-26), after the rest of
   T019 had run on it:
   - **The machine:** `testdata/t019-reinstall.sh`, run as root by the
     person, stopped the old install, moved its store, OpenBao's keys and
     the agent's state aside, ran K3s's own uninstaller, checked that none
     of the paths `install.sh` refuses to run over was left, and rebooted.
     Then it served a preview built from this branch
     (`scripts/release-preview.sh --base-url http://127.0.0.1:18099`,
     `preview-20261226-7cb8224`) on the L480's loopback and ran its
     `install.sh` (checked against `SHA256SUMS`; it checked each download's
     SHA-256 itself). Every check passed (Ubuntu 24.04.5, 7707 MiB, the
     ports free) and it ended 2 minutes later with K3s and Cilium up and
     `serendipd` waiting for setup on `127.0.0.1:8088` alone; from the
     desktop, nothing answered on the LAN address (80, 443, 8088, 8443).
   - **The wizard,** in the desktop's browser through the SSH tunnel
     `install.sh` prints: the recommended providers and the four optional
     packages the wizard ticked as fitting (3.8 GiB left for apps), "An
     address name for this machine (recommended)" with the LAN address's
     name `192-168-1-22.sslip.io` (written `192-0-2-22`), "Serendip's
     internal CA (recommended)", the check passing for the console, sign-in
     and an app's name, administrator `admin` with a chosen password.
     Confirmed 05:49:54; every required capability ready at 05:52:45;
     sign-in moved to `https://identity.<name>` at 05:53:36 and the setting
     Ready by 05:54. The last page showed the CA's SHA-256
     `80746411…3772e9ff`, the same as the API's and the downloaded `.cer`'s
     file hash (`Get-FileHash`); the person installed it in the desktop's
     user store, then finished setup in the console (currency; backup
     skipped) at 06:03 as `person:admin` (interface `console`).
   - **With the tunnel closed** (nothing on the desktop's port 8088), from
     the desktop straight to the LAN address: the setting Ready with the
     wizard's choices; `PublicDNSName` says the name depends on public DNS
     and the address; the gateway takes connections on the LAN address;
     the console and sign-in verified with the downloaded CA alone, with
     the desktop's trust store, and with Windows' own TLS (Schannel, which
     Edge and Chrome use: `curl.exe`, verify result 0); the console's page
     loads with HSTS; `http://` redirects to `https://`; sign-in's issuer is
     `https://identity.<name>`; the console's sign-in as a browser ends with
     the `__Host-serendip_session` cookie, Secure and host-only.
   - **The person's browser** (the desktop's, the tunnel closed:
     `http://localhost:8088` was refused): `https://192-168-1-22.sslip.io/`
     and its sign-in page loaded with no warning, and the person signed in.
     The certificate it showed (copied from the browser's viewer: issued by
     `Serendip internal CA`, 05:51:27 UTC, 90 days) has the SHA-256
     `ea65b584…19923ed8`, the console's leaf the script verified.

   Seen on the way, not a finding: the wizard's last page signs the person
   in through the address they used (`http://localhost:8088`, through the
   tunnel), and ThunderID adds `showInsecureWarning=true` to its sign-in
   page for that plain-HTTP redirect URI; the HTTPS console's sign-in gets
   no such flag. This ThunderID's sign-in page renders nothing for it (no
   text for it in its bundles).

2. **Setup with your own domain and ACME:** on the test CA **PASS**
   (`t018-acme.txt`; Let's Encrypt staging and production are T019's).
   `serendip https set --spec @acme.json`, signed in over
   `https://t034.test`, moved the install from the internal CA to ACME:
   Pebble's directory, DNS-01 through RFC2136 to BIND with a TSIG key, the
   key sent once and shown back as `<set>`. The setting was Ready 139 s
   later. Both certificates came from Pebble (`issuer: CN=Pebble Intermediate
   CA …` in their status), and the console (`t034.test`), sign-in
   (`identity.t034.test`) and the app's name each verified with Pebble's root
   alone (a client holding no other CA) and loaded (200). The console's leaf
   was issued for 6 days and the wildcard's for 90 (Pebble's choice of
   profile); `Expiring` stayed False on the 6-day one, as plan decision 11
   wants (under 21 days *and* the renewal due), which is what Let's
   Encrypt's 6-day certificates need too. Found and fixed in T018: the change through the CLI was first answered
   500 "internal error … retry later". The DNS credentials' Secret
   (`serendip-acme-dns`) was already in the cluster, made by hand in T003
   without Serendip's label, and the provider rightly leaves such a Secret
   alone, but the refusal reached the API as an unknown error. Retrying can't
   help, and nothing said why. Now the provider wraps
   `reconcile.ErrForeignMaterial` (as a `ForeignMaterialError` naming the
   Secret), core words the refusal itself (which Secret, and what to do),
   and the API answers 409: "https: write the DNS credentials: the cluster
   already has a Secret serendip-system/serendip-acme-dns: Serendip didn't
   store it, so it's left as it is: remove it, then send the change again"
   (`t018-acme.txt`'s last block, with a Secret made by hand again for it,
   `testdata/t018-foreign.py`; nothing changed, and the Secret was removed
   after). The same holds for an uploaded key pair's Secret.

   Also found and fixed: the CLI showed the masked key as `\u003cset\u003e`
   (and the change's `clientUpdates` placeholders likewise), since Go's JSON
   encoder escapes `<`, `>` and `&` for HTML. The CLI now shows them as the
   characters in its output, `--json` included (`indentJSON`), and the
   placeholders are written `{environment}`, `{port}`.

3. **Bring your own certificate: PASS** (`t018-imported.txt`, the console's
   switch `t018-21-client-updates`, `t018-22-settings-imported`). Leaves from
   a test CA of the run's own (`CN=T018 test CA`, made with openssl):
   - the good pair (`t034.test` and `*.t034.test`, 10 days) was uploaded
     through MCP (`certificate_import`, as the person signed in to the CLI),
     and the console switched the source to it ("A certificate you upload",
     Save). Every name (the console, sign-in, the app) then served it, and
     each verified with the test CA alone;
   - refused with the reason, nothing changed (the generation, the record,
     the certificates): a key that isn't the certificate's ("don't load as a
     pair: tls: private key does not match public key"), an expired one
     ("ends 2025-12-01T00:00:00Z; it must be valid for at least 7 more
     days"), and, while the upload is served, one for `other.test` ("it
     doesn't name t034.test or *.t034.test; it must name both …") and one for
     `*.t034.test` alone ("it doesn't name t034.test");
   - an upload that nothing serves yet is kept without the domain check (so
     a domain and its certificate can be changed together), and switching
     to one that doesn't cover the domain is refused with the same reason.
     (The test first expected a refusal at upload while the internal CA
     served; that was the test's error, as `HTTPSSettings.Import` documents.)

4. **The wizard checks before it applies: PASS.** Through the API
   (`t018-check.txt`) and on the page (`t018-01-check-norecord`,
   `t018-02-check-token`, `t018-03-check-directory`; Settings › Domain and
   certificates shares the wizard's form, `HTTPSForm.tsx`):
   - a name that doesn't resolve (`t018-norecord.test`): each of the three
     names (the console, sign-in, a sample app name) "doesn't resolve. Make
     the record (below); …DNS-rebinding protection…";
   - a name that resolves elsewhere (`t034.test` is 127.0.0.1 on the
     desktop): "resolves to 127.0.0.1, which isn't an address of the primary
     Node (…): change the record to one of them";
   - a wrong DNS token: a made-up token of a Cloudflare token's shape, which
     Cloudflare's own API refuses: "Cloudflare refused the token while
     looking for the zone t034.test (…): Cloudflare answered HTTP 403: 9109
     Invalid access token". RFC2136's credentials can't be checked before
     issuing, and the check says so (Unknown: "a wrong one shows as a
     challenge that stays pending"), as plan decision 2 expects;
   - an ACME directory that can't be reached (`https://acme.t018.invalid/…`):
     "the directory didn't answer in time".

   The setting's generation (21), spec and certificates were the same after
   every check, and the walk's Cancel saved nothing. Two answers are the test
   bed's, not faults: Let's Encrypt staging's directory "isn't trusted here",
   because the bed's `SERENDIP_ACME_CA_FILE` (test only) makes the check trust
   Pebble's CA alone, as cert-manager's CA bundle on the Issuer does then;
   and CAA "can't be looked up on this machine" because `serendipd` runs on
   Windows here, which has no `/etc/resolv.conf` (it ships for Linux only).

   **On Let's Encrypt, the L480 (T019): PASS** (`t019-staging.txt`,
   `t019-production.txt`). The person changed the setting in the console
   (Settings › Domain and certificates): own domain `lab.serendipinfra.com`,
   ACME on Let's Encrypt staging, Cloudflare with their token, after a check
   that passed (the names resolve to the L480's Tailscale address, the
   directory answers, CAA allows `letsencrypt.org`, Cloudflare accepted the
   token). Ready 287 s after the Save: both leaves from `(STAGING)` CAs,
   each name verified with staging's roots alone and refused by the
   desktop's trust store. Then production through the API, the stored token
   kept (no credentials sent): both leaves from Let's Encrypt (`CN=YE2`), and
   the console, sign-in and an app's name
   (`https://env-…lab.serendipinfra.com/cmp-…-http`) verified with the
   desktop's own trust store and loaded (200), and with the L480's (Ubuntu's
   CA bundle, `curl` result 0). That run's desktop still trusted the
   internal CA (installed for criterion 17), so it ran again (10:54) after
   the person removed it from the user store (`certutil -user -store Root
   "Serendip internal CA"`: not found): the same result, no CA installed.

   Found and fixed in T019 (`0dabcd3`): the first change to production was
   Ready in 5 s and kept serving staging's certificates. cert-manager
   re-registered the account at production but issues a Certificate again
   only when its `issuerRef` changes, and the ACME Issuer had one name. It's
   now named after its directory (`serendip-acme-` and 10 hex digits of its
   SHA-256), and the others Serendip made are removed. Live, after the swap
   to the fix: the Certificates moved to `serendip-acme-5e76d31517`, the old
   Issuer went, the setting was not Ready while a staging leaf was served,
   and both production leaves came about 2.5 minutes later (RP-333 watches
   an issue in flight when the old Issuer goes).

5. **Sign-in over HTTPS: PASS** on the L480 (`t019-signin.txt`); on kind,
   T012 (`t012-*`). Sign-in's discovery names
   `https://identity.lab.serendipinfra.com` as issuer. The console's sign-in
   as a browser, through ThunderID at that issuer, ended with the session
   cookie `__Host-serendip_session`, `Secure`, host-only, with HSTS. `serendip
   login --server https://lab.serendipinfra.com` signed in with no CA given
   and no question to trust one (the one question is spec 021's first-sign-in
   confirmation of the identity provider), pinned nothing, and `serendip https
   show` worked; `serendip mcp` answered `certificates_list` as that person.
   ThunderID's `CONSOLE` and `serendip` clients list
   `https://lab.serendipinfra.com/auth/callback`, registered by Serendip with
   no manual step.

6. **Apps over HTTPS: PASS** (`t018-apps.txt`). The Component `hello`
   (nginx, port 80 exposed, deployed by `prep-app`): its reported URL is
   `https://env-ce28d6d462-openchoreo-control-plane.t034.test/cmp-5b6e3ffb07-http`,
   which answered 200 on 443 with the wildcard from Pebble (verified with
   Pebble's root alone); `http://` on port 80 answered 301 to that URL.

7. **Renewal:** on the internal CA **PASS** (`t018-renew.txt`, T018
   `shortlife`): both certificates were given a one-hour life (`duration: 1h`,
   `renewBefore: 58m`, under a field manager of the test's own, which the
   provider's apply leaves alone) and one issuance was forced, so cert-manager
   renewed each every two minutes on its own. Three renewals of each, the
   seconds until each name served the new leaf:

   | Renewal | `identity.t034.test` | the app's name | `t034.test` (the console) |
   |---|---|---|---|
   | 1 | 0.8 | 1.0 | 20.6 |
   | 2 | 0.6 | 0.8 | 19.1 |
   | 3 | 0.6 | 0.8 | 19.2 |

   The gateway takes a renewed Secret at once; `serendipd` re-reads the
   console's every 30 s (plan decision 11 says within a minute). A console
   session over TLS (the `__Host-` cookie) and a bearer token worked after
   every renewal; `serendipd`'s PID, the gateway's proxy and sign-in's pods
   (start times, restart counts) were the same after. Then the test's fields
   were removed and one more issuance forced: 90-day leaves again. Note: a
   change of `duration` alone doesn't re-issue (cert-manager only moves the
   renewal time), hence the forced issuance. On ACME **PASS** too: a forced
   renewal of each (`Issuing` set as `cmctl renew` does) was issued by
   Pebble through DNS-01 and served in 17.1 s (the console), 0.5 s (sign-in)
   and 0.8 s (the app), with no restart. (A first run counted no wildcard
   renewal: Pebble issued it before the test took its baseline. The test
   now takes the baseline before forcing and requires a renewal of each.)

8. **Status and alerts: PASS.**
   - **Every interface shows names, issuer, dates and conditions**
     (`t018-status.txt`): `GET /v1/platform/certificates`, `serendip
     certificates list`, MCP's `certificates_list` (through `serendip mcp`,
     once the CLI trusted the served root again), and the console's table
     (`t018-11-certificates`, the issuer under "From": `CN=Pebble
     Intermediate CA …` on ACME).
   - **A failed renewal** (`t018-failrenew.txt`): with the RFC2136 key
     replaced by a wrong one, a forced renewal's DNS challenge failed ("DNS
     update failed: dns: bad authentication"); after 10 minutes the
     wildcard showed `RenewalFailed` (ChallengeFailing): "issuing since …,
     and the DNS challenge fails: DNS update failed: dns: bad
     authentication; it's retried, and finishes once that's fixed". The
     event `CertificateRenewalFailed` was logged, the alert rule
     `t018-certificates` (`certificateHealth`) fired, and the webhook
     channel received it. With the right key again, the renewal finished
     (732 s later: cert-manager backs off retrying a failing challenge,
     RP-330) and the alert resolved.
   - **Near expiry** (`t018-imported.txt`): the 10-day upload showed
     `Expiring` (an upload isn't renewed, so its renewal is always due) and
     the alert fired for it.
   - The bed needed three repairs on the way, none Serendip's: Pebble reuses
     a valid authorization for half its orders, so a renewal could skip
     DNS-01 entirely (`PEBBLE_AUTHZREUSE=0` set on the bed); its restart
     dropped cert-manager's ACME account (the order failed with "Key ID
     (kid) in JWS header missing expected URL prefix", which Serendip
     reported as `RenewalFailed` IssuerRefused; the account key was removed
     so cert-manager registered again); and the test's forced renewal left
     out the generation that `cmctl renew` stamps on the `Issuing`
     condition, which the provider rightly ignores.

   Found and fixed in T018: a served certificate's status had no issuer, so
   the API, CLI, MCP and console couldn't say which CA signed it (Let's
   Encrypt's staging and production would have looked alike in T019). The
   provider now reports the leaf's issuer (`CertificateObservation.Issuer`,
   `CertificateStatus.issuer`), and the console's certificates table shows
   it under "From".

9. **The agent channel over TLS: PASS** on Google Cloud (T020). The primary,
   `t034-p`, was installed by `install.sh` (96 s, `t020-install.txt`) and set
   up through the CLI with setup's recommended HTTPS choice: the address name
   of its address, `10-148-0-10.sslip.io`, with Serendip's CA (the check
   passed for the console's, sign-in's and an app's name; installed 172 s
   after confirm, the setting Ready 55 s later; `t020-setup.txt`). The agent
   channel was turned on as `operations.md` says (`SERENDIP_AGENT_ADDR=
   10.148.0.10:8089`, `SERENDIP_AGENT_BINARIES`, a restart) and served TLS 31 s
   later. From another VM its certificate names the address and verifies
   against the internal CA alone, and plain HTTP serves no install script
   (403; `t020-channel.txt`). The primary then joined itself through an
   invitation, approved as the control plane: adopted, nothing installed
   (`t020-adopt.txt`).
   - **A new machine joins with the printed command** (`t034-n2`,
     `t020-join.txt`). The pin in the command `serendip node invite create`
     printed is the SHA-256 of the key n2 sees on the channel. Run as
     printed, the command (3 s) said which CA it trusts by its SHA-256,
     downloaded the agent through that CA alone, and asked to join. The
     agent keeps `ca.pem`, whose SHA-256 is the one `GET
     /v1/platform/https/ca` gives (`d96c7b93…`), and `https://10.148.0.10:8089`
     (files 0600 in a 0700 folder). Approved as a worker, it was Joined 110 s
     later, its first TLS use recorded, and `serendip node list` shows
     `channel tls`.
   - **A channel answering with another certificate is refused before
     anything is downloaded or any code sent** (`t034-n4`, a fresh machine
     that never joined; `t020-refusal.txt`). On n4 the channel's address was
     redirected (iptables) to an impostor (`t020-impostor.py`) serving a
     look-alike: the real certificate's empty subject, its issuer name
     `CN=Serendip internal CA` and its critical IP SAN for the address, with
     another key from another CA. Three tries with one invitation:
     1. **The printed command:** curl exited 90, "SSL: public key does not
        match pinned public key". The impostor saw the handshake complete
        (curl's OpenSSL checks the pin right after it) and curl close without
        one byte of HTTP. `sh` was handed nothing.
     2. **The install script**, fetched through the real channel with the
        command's pin, then run with the code against the impostor: its
        download, trusting the script's CA alone, failed in the handshake
        (unknown CA). "the download failed", nothing installed.
     3. **`serendip-agent join`** with the script's CA and SHA-256, straight
        at the address: "x509: certificate signed by unknown authority" in
        the handshake (bad certificate), and no state kept.

     No request reached the impostor in any try. The machine had no marker
     (the file the impostor's script would have made), no agent, no state
     and no unit afterwards, and the invitation was still Active and unused.
     It was revoked after.
   - **The code is sent only once the channel checks out** (`t034-n3`,
     `t020-impostor.txt`): the same three tries, then the redirect removed
     and **the same printed command** joined n3, since its invitation was
     still unspent. Approved as a worker, it was Joined 121 s later, over
     TLS. This first run has three FAIL lines that are the harness's, not
     the product's. Its own look at what answered (`echo | openssl
     s_client`) sent a newline, logged as the only request (07:15:05, before
     the invitation existed). And its look-alike check also compared the
     SAN's `critical` flag (the impostor's wasn't critical then) and missed a
     lower-case fingerprint label. Hence the second run on n4, with the
     harness's looks sending nothing and each try in its own section of the
     impostor's log.
   - No invitation code, setup code or password is in `serendipd`'s or the
     agents' journals on the three machines (`leaks`).

10. **Agents joined before move over: PASS** on the L480
    (`t019-agent.txt`). The L480's agent had joined over plain HTTP
    (`node.json`: `http://…:8089`). After the upgrade it was restarted once
    and moved by itself: its log says "moved to the agent channel's TLS at
    https://…:8089, trusting its CA (SHA-256 56dd8b71…) alone; the credential
    is unchanged", `node.json` names `https://`, with the same node ID. `serendip
    node list` shows it "Joined, channel tls", its Node Ready with fresh
    heartbeats. Once every live Node had used TLS, plain HTTP closed (one
    `AgentChannel` audit row, `plainHTTP: closed`, as `node:serendip-l480`),
    and a plain request is refused (403). The channel's certificate is from
    Serendip's internal CA for the LAN address. (The four other Nodes in the
    store are `Removed` VMs from spec 031.)

11. **An old install isn't changed by the upgrade: PASS**
    (`testdata/t018-upgrade.py`, `t018-upgrade-*.txt`). A new kind cluster,
    `serendip-t034u` (the bed stopped meanwhile, for memory), on the same
    ports. `main`'s `serendipd` (`c0478da`, before this spec) installed it on
    a new store, set up through the API (210 s), and the same app was
    deployed (`hello`, its URL `http://env-…localhost:30080/cmp-…-http`).
    What it served was recorded (`t018-upgrade-before.txt`): the gateway's
    listeners, every route, the certificates and issuers, the console on
    `http://localhost:8098` and where its sign-in sends a browser, sign-in's
    discovery, the app's URL and answer. Then `main`'s `serendipd` stopped
    and this branch's started on the same store and environment: nothing
    differed (`t018-upgrade-after.txt`, "none"), the HTTPS setting was the
    default (`localhost`, generation 0, every condition `HTTPSOff`), and no
    TLS listener opened. Then, with `SERENDIP_TLS_ADDR` as the bed has it,
    `PUT /v1/platform/https` (t034.test, the internal CA) made it what the
    wizard made the bed: the same listeners, routes (the app's, sign-in's,
    the redirect, the console's passthrough), certificates, issuers,
    sign-in issuer and endpoints, and redirect URIs, compared field by field
    with names that differ per install as placeholders
    (`t018-upgrade-domain.txt`, "none"). The console signed in over https,
    the app answered over https (200), and http redirected (301). The
    setting was Ready 24.6 s after the change and the app's reported URL
    followed at 24.7 s; on the first try (the run made the change twice,
    the second from `localhost` again) the URL still showed `http://` at
    30 s and the new name by 48 s, so the comparison now waits for it.

12. **Changing the domain: PASS** (`t018-domain.txt`). Through the API:
    `t034.test` → `192-168-56-1.sslip.io` (the address name, resolved by
    public DNS to the desktop's VirtualBox host-only address, where
    `t018-forward.py` relayed 80 and 443 to the gateway) → `t034.test`, the
    second being the criterion's direction. Each way: the check passed first
    (all three names resolve to one of this machine's addresses); the
    change's answer listed what clients must update (six items, the CLI's
    line with `--ca-sha256 b548fdb4…`); both certificates named the new
    domain; sign-in's issuer was `https://identity.<new>`; the app answered
    at `https://env-…<new>/…` 28.7 s after the change (it doesn't answer at
    either name in between), when the setting was Ready too; a token from
    before was refused (401) and a new sign-in worked; the console session
    from before had ended. Found and fixed in T018: nothing listed what clients must update after a change (the form
    only warned that everyone signs in again). `PUT /v1/platform/https` now
    answers `clientUpdates` (`core/reconcile/https_clients.go`, `ClientUpdates`), computed from the
    setting before and after: sign-in, browsers and devices (the address and
    the CA to trust), the CLI's `serendip login` line (with `--ca-sha256` on
    the internal CA, `--reset-trust` when the root changes), MCP, apps, and
    agents (nothing: the channel is named by its address and keeps the
    internal CA). The CLI and MCP show it in the change's answer; the
    console lists it after a save ("What clients must update").

13. **Loopback recovery: PASS** (`t018-recovery.txt`). The served upload's
    Secret was replaced by hand, first with an expired pair, then with one
    for `other.test`. Expired: `t034.test` and `identity.t034.test` served it
    and failed verification ("certificate has expired"). Another name: the
    gateway served it for `identity.t034.test` ("Hostname mismatch"), while
    `serendipd` refused to load it for the console ("doesn't name
    t034.test") and kept the pair it had. Both times
    `http://127.0.0.1:8098/` answered (a 307 to `http://localhost:8098/`, the
    console's loopback origin), which served the console's page, and the API
    answered there with a token. From another machine (the L480, over
    Tailscale) both 8098 and 8443 timed out: they listen on 127.0.0.1 only
    (netstat). The fix went through the loopback: the internal CA again,
    verified.

14. **Backup and restore: PASS** (T017, `t017-live.txt`).

15. **The CLI trusts by fingerprint:** first half **PASS**
    (`t018-cli.txt`): `serendip login --server https://t034.test` showed the
    internal CA's root (`CN=Serendip internal CA`, SHA-256
    `b548fdb4…14656387`) once, asked, and kept it in `trusted-roots.json`
    for `t034.test`; a command afterwards and a second sign-in asked nothing.
    No flag turns verification off (`--insecure` is plain http to another
    machine, and says so), and the CLI's code has no `InsecureSkipVerify`
    outside the test that forbids it. Second half **PASS** on ACME
    (`t018-cli.txt`): once the console served Pebble's certificate,
    `serendip https show` stopped: "t034.test's certificate (issued by
    "CN=Pebble Intermediate CA …") isn't from the root this CLI trusts for
    https://t034.test, SHA-256 b548fdb4…". Then, as the change's
    `clientUpdates` said, `serendip login --reset-trust` forgot the old
    root and stopped, because the server shows no root of its own to offer
    for a CA other than the internal one: "isn't signed by a root this
    machine trusts, and the server doesn't name its root … Install the CA
    that signed it in this machine's trust store". That is the design
    (a public CA verifies as usual, so only a test or staging CA needs it);
    the clientUpdates' CLI line now says so for ACME and uploads. (The run
    log's FAIL at 01:34:57 is the test's first expectation, which was
    wrong; `acme-cli` checks what the CLI does.)

16. **Interfaces and audit: PASS** (`t018-audit.txt`, `t018-remove.txt`).
    Changes went through each interface: the API (the domain, the source,
    uploads, the removal with its Approval, 204), the CLI (`https set` to
    ACME), MCP (`certificate_import`) and the console (the switch to the
    upload); the CLI and MCP reach every route through the same catalogue
    (their parity tests), so each change is open to each. A Reader at `/`
    (`t018-reader`, an API key) read the setting and the certificates (200)
    and was refused every change, each 403 naming the missing action
    (`serendip/platform/https/write`, `…/https/check/action`,
    `serendip/platform/certificates/write`, `…/certificates/delete`); a
    Contributor at `/` is in `TestSpec034_*`, which since T022's security
    review refuses a Contributor's change (the check stays theirs); an
    Owner's assistant, through MCP, changes the setting and uploads, and is
    refused the removal ("T022's reviews" below). Every change has an audit row
    with actor, diff and interface, and no secret (the TSIG key, tokens, the
    password, a key's text) is in an audit row or `serendipd`'s log. Found
    and fixed in T018: the console's changes were recorded as `http`, like
    any API call; the console's session cookie now marks its requests
    `console` (authoritative, set from the credential; the CLI and MCP stay
    `cli (declared)`, `mcp (declared)`).

17. **Honest reporting: PASS.** The address-name half on the L480
    (`t019-address.txt`), the more-than-one-Node half on Google Cloud (below).

    **The address name: PASS** on the L480. Set through the API to the address name `100-80-135-53.sslip.io` (the Tailscale
    address; written `192-0-2-53` in the files) with Serendip's CA, Ready in
    36 s: `PublicDNSName` says "… is an address name: it resolves through a
    public wildcard DNS service, and stops working if the address changes",
    `serendip https show` the same, and the console's page (copied by the
    person, who saw it with no warning once the desktop trusted the CA) adds
    "sslip.io's public DNS answers this name: if it's unreachable, or the
    machine's address changes, the names stop working. A domain of your own
    avoids both." With one Node, `SingleNodeEndpoints` is False (`OneNode`).
    Both names verified with the internal CA alone, and with the desktop's
    trust store after the person installed it (Windows' TLS and Python);
    `http://` redirected to `https://`.

    Found and fixed in T019 (`4c4a1ff`): on the L480 the gateway answered on
    none of the Tailscale address's names. Cilium without kube-proxy
    replacement serves no pod `hostPort`, so K3s's ServiceLB pods never got 80
    and 443, and the LoadBalancer Service was reached only at the Node's
    InternalIP. Core now finds the primary Node's addresses that `D`'s and
    `identity.D`'s records name, and the kgateway provider puts them on the
    gateway's Service as `externalIPs` (RP-332: deprecated in Kubernetes 1.36,
    to replace before 1.40). Live: the Service lists the Tailscale address and
    `GatewayReady` says "it takes connections on … itself".

    **More than one Node: PASS** on Google Cloud (T020, `t020-report.txt`,
    `t020-01-domain-*.png`, `t020-02-nodes-*.png`). Through the run,
    `SingleNodeEndpoints` was False (`OneNode`, "one Node runs") with no Node
    joined and with the primary adopted, then True 16 s after n2 joined: "2
    Nodes run, but 10-148-0-10.sslip.io and *.10-148-0-10.sslip.io point at
    one machine's address: if it stops, so does HTTPS (no failover)". It said
    the same with three Nodes after n3. The API and `serendip https show` say
    it, and so does the console's Domain and certificates page, signed in at
    `https://10-148-0-10.sslip.io/` through `https://identity.10-148-0-10.sslip.io`
    by `t020-walk.mjs`. The walk ran through an SSH SOCKS proxy on `t034-p`,
    so the names resolved as on the VMs' network, and its Chrome accepted only
    the console's and the wildcard's keys. The page shows the address name's
    notice beside it; its Nodes page shows the three machines, each on the TLS
    channel.

    Fixed after the walk: the notice's second sentence repeated the
    condition's message ("Every name points at one machine: if it stops, the
    platform's addresses stop answering, whatever the other machines do."). It
    now says what goes through that machine: "The console, sign-in and every
    app are reached through that machine alone, whatever the other machines
    run." (`ui/src/screens/HTTPSSettings.tsx`, its test; the screenshots show
    the build that ran.)

    Seen on the way, logged rather than changed (RP-336): after `serendipd`'s
    restart to turn the agent channel on, the setting read not Ready for
    about a minute (07:09:14 to 07:10:13), while the gateway and application
    platform capabilities re-checked the installed stack, as RP-036 describes
    for apps. Nothing stopped serving.

18. **Footprint: PASS**, recorded, with RP-335
    (`profiles/edge-1/bench/results/2026-12-26-spec034-l480/summary.md`).
    `serendipd` alone at idle with HTTPS off: spec 034's build +0.95 MiB at
    the median over the release (43.25 against 42.3 MiB, two interleaved runs
    each), CPU within 0.05% of a core. With HTTPS on (Let's Encrypt
    production), ten one-minute samples against ten with it off: what HTTPS
    adds or changes is about **+11.6 MiB** (cert-manager +8 Mi, kgateway's
    controller +5 Mi, `serendipd` +2.6 MiB, ServiceLB's pod +2 Mi, ThunderID
    +2.1 Mi, the gateway's Envoy −7.9 Mi) and about **+0.5% of a core** of
    CPU. The memory is over 10 MiB, so RP-335 records it. The node used 67 MiB
    more overall, but the samples are an hour apart and the observability
    package grows as it ingests.

## T019's findings

Beside the two above, the check's suggested records (`2e8fff9`): on the
L480 they offered the pod network's address (`cilium_host`'s, `10.42.0.214`)
as an A value, which no other machine reaches, and the L480's public IPv6
address as an AAAA value with no word about the internet. The API now leaves
the cluster's pod and Service ranges out of the Node's addresses, and the
records, address names and a wrong-address message prefer addresses that
aren't public; public ones are listed apart with a note, and a record naming
one is a `Warning` (RP-334). Live (`t019-records.txt`): no `10.42.` address
offered, the records name the LAN and Tailscale addresses, the public one is
listed apart, and the check passes.

Also recorded (`t019-tls.txt`, `t019-apps.txt`):

- TLS 1.3 negotiated, 1.2 accepted, 1.1 refused, on the console and sign-in.
  Offered `X25519MLKEM768` alone (Go 1.24's client; the desktop's OpenSSL
  3.2.4 predates it), the console (`serendipd`'s own TLS) agreed and sign-in
  and an app (Envoy's) refused: kgateway 2.4.6's Envoy doesn't offer the
  post-quantum group by default (hardening backlog H2).
- The app's access log saw a request from the desktop as `10.42.0.214`, the
  L480's own pod-network address, also in `X-Forwarded-For`: kube-proxy
  rewrites the source on the way to Envoy, so RP-321 (one sign-in bucket over
  the TLS listener) stands.
- `serendipd`'s TLS listener is on `*:8443` (RP-320 as accepted).

## T022's reviews

Over the whole branch (`upstream/main...spec-034`, 58 commits, 85 Go source
files): `go-reviewer` in three parts (core; providers; cmd, api, agent and
MCP), `contract-guardian` over core and providers, and `/security-review`
in three slices (TLS, trust and the agent channel; the API, authorization,
setup, the check and the console; providers, the store, backup and
restore), each finding then checked on its own for false positives. Fixed,
each with a test that fails without it:

- **Changing one DNS credential removed the others.** A change that kept
  the rest as `"<set>"` wrote only the new one, and the provider applies
  the whole Secret, so Route 53's or Akamai's other keys went and the next
  renewal failed. Now a change that keeps the provider and its settings
  replaces only what it sends (`PutDNSCredentials`' `keepOthers`, merged by
  the provider).
- **Stored DNS credentials followed a changed setting** (security, MEDIUM,
  confirmed at 8/10). `acmeDNS`'s `host` says where cert-manager sends the
  account's username and password, so someone allowed to change the setting
  but not to read Secrets could send them to a server they run, then get
  trusted certificates for `D`. Now a change of the provider *or its
  settings* needs every credential again; `"<set>"` is refused then
  (RP-301's note). The console asks for them again when the settings move.
- **Choosing the domain is an Owner's** (security, confirmed
  at 7/10, below the security review's reporting bar of 8 but fixed). A
  Contributor at `/` could set a domain they control; the identity switch
  then registers `https://D/auth/callback` on the public `serendip` client
  and moves sign-in there, which can hand them an Owner's session. Now
  `serendip/platform/https/write` and `…/certificates/write` and `/delete`
  are in Contributor's NotActions; a Contributor keeps the check, and an
  Owner's assistant keeps changes and uploads through MCP (plan decision
  13, "As built in T022"; `authorization.md`). Making the writes a
  person's alone was tried first and dropped after `contract-guardian`
  saw it would leave MCP's `https_set` and `certificate_import` answering
  only 403, against criterion 16. The internal CA's lack of name constraints,
  which the same choice reached, is RP-337 and hardening S13.
- **After a failed sign-in switch, going back reported Ready while sign-in
  was broken.** The chart could already serve the new issuer (a helm wait
  that timed out, or `Use` failing after the upgrade), and asking for the
  issuer still current took the "nothing to do" path. Now a switch is
  `unsettled` until it applies, and asking for current again runs a switch
  back (chart, route, `serendipd`). A failed switch's registered URIs go to
  the leftovers a tidy removes, so an abandoned domain keeps no redirect
  (RP-323's note), but never the install's own `<issuer>/console`, which
  a failed switch back to it registers too; and every edit of the clients
  takes its turn (`AddRedirects` could put an older copy back over a
  switch's).
- **A resolver that didn't answer used up the whole reconcile:** the
  address look had 10 s inside the engine's 10 s, so the gateway, the later
  steps and the status never ran. The reconciler now gives it 3 s.
- **Staged setup material that kept failing to write held every step
  back,** even after a change to a source that doesn't read it. A change
  now drops what the stored spec doesn't read.
- **A restore kept the old machine's gateway addresses,** which a failed
  first look would have put on the new gateway. Restore preparation clears
  them.
- **A foreign Secret by a material name made the clean-up fail for ever**;
  it's now nothing to remove.
- **"Keeping" credentials that were never written stored a partial
  Secret.** The spec naming the credentials Secret doesn't say it exists:
  setup's credentials may still be staged. A change that keeps the rest
  now takes them from what's staged, and with neither staged nor stored it
  needs every credential.
- **The CLI accepted `--ca-sha256` naming another root** when a root was
  already kept, and said it "wasn't needed": now refused, naming both, with
  `--reset-trust` the way out. A server addressed by an IP address is no
  longer offered trust by fingerprint (a kept root verifies names only).
- **`GET /v1/platform/https/ca` read the cluster on the caller's context
  under a lock:** a caller hanging up made everyone's answer a failure for
  10 s, and a stuck API server held every caller. It reads with its own 5 s
  bound now.
- **`run` could replace a state `join` saved meanwhile** with the CA it
  fetched over plain HTTP; it reads the state again just before saving.
- Docs that named the old interfaces (`provider-model.md`, `gateway.md`,
  `application-platform.md`) and `identity.md`'s "writes nothing to the
  identity provider" are corrected.

Recorded, not fixed: RP-337 (the internal CA has no name constraints;
hardening S13), RP-338 (a join code an old agent sends over plain HTTP is
refused unread, so it stays redeemable), RP-339 (replacing the internal CA
isn't handled). The Certificates capability stays out of the setup
catalogue on purpose (`capability-model.md`: no choice to make, it comes
with the application platform). A restart still loses pending redirect
removals (RP-323, as accepted).

Nothing else rose to a defect: the two console listeners (cookies, Origin,
`r.TLS` only), plain HTTP on the agent channel (only node routes with a
node token, encoded paths included), the first-byte sniff, the join
command's and script's quoting, the agent's and the CLI's trust (no
`InsecureSkipVerify`), the material label on every Secret write and
removal, the restore's fixed Secret names, the gateway's listeners (a
wildcard can't take `D`; app names can't be `identity.D`), parameterized
SQL, and no secret in a log, answer, event or audit row.

After the fixes: `go vet ./...` clean, `go test ./...` (every package),
`go test -race` on the identity provider and the agent, `vitest run` and
`tsc` pass. The live beds weren't run again: each fix has a unit test, and
on the paths the live runs took (an Owner changing the setting; one-key DNS providers; switches that succeeded; lookups that
answered) they behave as before. The role table's change is checked route
by route in `TestSpec034_Roles`.
