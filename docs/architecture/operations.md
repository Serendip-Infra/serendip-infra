# Operations

Serendip owns incident, alerting, and SLO semantics natively — this is one
of the areas the project is explicitly meant to differentiate on, rather
than embed a third-party ITSM/observability product wholesale
(`capability-model.md`'s native/external split).

## Installing (spec 033, ADR 0033)

A new install is one command, then the setup wizard in a browser.

### 1. The command

On a fresh Ubuntu 22.04+ or Debian 12+ machine with systemd (amd64 or
arm64), as a user with `sudo`:

```sh
curl -fsSL https://github.com/Serendip-Infra/serendip-infra/releases/latest/download/install.sh | sudo sh
```

Or download it, read it, then run it:

```sh
curl -fsSLO https://github.com/Serendip-Infra/serendip-infra/releases/latest/download/install.sh
less install.sh
sudo sh install.sh --dry-run    # every check and step, nothing changed
sudo sh install.sh
```

- **The downloads** are a **preview release**: unversioned, titled
  "Preview", tagged `preview-YYYYMMDD-<sha7>`, built by
  `scripts/release-preview.sh`. Each holds `serendipd`, `serendip-agent` and
  the `serendip` CLI for Linux amd64 and arm64, the CLI for Windows and
  macOS, `install.sh` and `SHA256SUMS`. `install.sh` is rendered at release
  time with every download's SHA-256 inside, so GitHub's HTTPS and the
  repo's owners are what's trusted (RP-297). Semver, a changelog and signed
  downloads come after v1 GA.
- **It checks before it changes anything:** the OS and systemd, the
  architecture, root, memory (refused under 3.5 GiB, a warning under 7
  GiB), 20 GB free disk, the ports it needs (6443, 8088, 10250), and the
  checksums. A failed check names itself and nothing is changed.
- **Then six steps:** the binaries to `/usr/local/bin`; a pinned `helm`
  to `/usr/local/lib/serendip/bin` (only `serendipd` uses it); K3s through
  `serendip-agent bootstrap` (Cilium, or `--cni default` for Flannel); a
  `serendip` system user and `/var/lib/serendip`; `/etc/serendip/serendipd.env`
  and the `serendipd` unit (sandboxed, RP-296); then it starts `serendipd`
  and waits for it to answer.
- **It ends with** the address, the SSH tunnel to use from another machine,
  and the setup code:
  ```
  ssh -L 8088:127.0.0.1:8088 -L 30080:127.0.0.1:30080 <you>@<machine>
  ```
  `serendipd` listens on 127.0.0.1:8088 only; sign-in goes through the
  gateway's port 30080, so both are tunnelled.
- **Running it again is safe:** a done step is skipped, a changed env file
  is kept, and it refuses to run over a Serendip it didn't install (its
  marker, `/var/lib/serendip/.install`).
- **`--uninstall [--yes]`** removes the service, the binaries and K3s,
  once you type `uninstall` (or with `--yes`). The store, the setup code and
  `/etc/serendip` are moved aside to `/var/lib/serendip.removed-<time>`, not
  deleted.

**The files it lays out:**

| Path | What |
|---|---|
| `/etc/serendip/serendipd.env` | `serendipd`'s settings (`SERENDIP_*`); change it, then `sudo systemctl restart serendipd` |
| `/etc/systemd/system/serendipd.service` | The unit: runs as `serendip`, restarts on failure (exit 75 after a restore) |
| `/var/lib/serendip/serendip.db` | The store |
| `/var/lib/serendip/serendip.db.setup-code` | The setup code, 0600, until setup ends |
| `/var/lib/serendip/kubeconfig` | `serendipd`'s own, in Serendip's name (`provider-model.md`, "Who Serendip is in the cluster"): made or kept as root before each start, which waits up to a minute for K3s to answer. K3s's own is only read |
| `/var/lib/serendip/secrets/` | OpenBao's keys |
| `/usr/local/lib/serendip/bin/helm` | The `helm` `serendipd` runs |

### Moving an install to another release

`install.sh` refuses a machine that holds another release of it, so this is
by hand. The binaries and the service's unit must change **together**: the
unit runs `serendipd cluster-identity` as root before each start, and a
`serendipd` from before spec 035 takes that for a start of the server.

1. Download the other release's `install.sh`; `TAG` is its release tag.
2. Stop, and keep what's there (the copy holds OpenBao's keys):
   ```sh
   sudo systemctl stop serendipd
   sudo cp -a /var/lib/serendip /var/lib/serendip.before-$TAG
   sudo mkdir -p /usr/local/lib/serendip.before-$TAG
   sudo mv /usr/local/bin/serendipd /usr/local/bin/serendip /usr/local/bin/serendip-agent \
     /usr/local/lib/serendip/bin/helm /usr/local/lib/serendip.before-$TAG/
   ```
3. Let the script put its own in place. It writes the unit too, and starts
   `serendipd`; K3s and a changed env file stay as they are:
   ```sh
   sudo sed -i "s/^tag=.*/tag=$TAG/" /var/lib/serendip/.install
   sudo sh install.sh
   ```

**To a release with spec 035 from one before it,** the first start replaces
the copy of K3s's kubeconfig with Serendip's own. `journalctl -u serendipd`
says `in the cluster as serendip:control-plane`. The cluster then warns about
changes to the platform's objects that aren't Serendip's, and lets them
through. To refuse them: `serendip protection set --mode enforce` (an Owner at
`/`).

**Back to a release from before spec 035,** two things first:
- **It uses the administrator's credential,** which the protection of the
  platform's objects refuses while it's enforced. Turn it to report first
  (`serendip protection set --mode report`), and check: `sudo k3s kubectl get
  validatingadmissionpolicybindings -o yaml` must show no `serendip-platform-…`
  binding with `Deny`. The older release can't check this itself.
- **It doesn't know the newer store,** and doesn't refuse it. Between steps 2
  and 3 put back the copy of `/var/lib/serendip` made before the move
  forward. What changed since is lost.

### 2. The setup code

A new store waits to be set up: `serendipd` installs nothing, every API
route but `/v1/setup*`, readiness and the console's files answers 409
`not-set-up`, and `GET /v1/setup` says `notSetUp`. It makes a one-time code,
`XXXX-XXXX-XXXX-XXXX` (80 bits), keeps its hash in the store and writes it
to `<store>.setup-code`, readable by `serendipd`'s user only. It's printed
by `install.sh`, and logged only when the log is a terminal (RP-298).

- Every setup call needs it, as `Authorization: Setup <code>`. The caller is
  the private `setup` actor, which can call the setup routes and nothing
  else; every try is audited.
- Five wrong codes in a minute lock setup for everyone for 1, 2, 4, 8, then
  15 minutes (RP-289).
- It stops working once every required capability is ready (`installed`).

An install that predates spec 033 (a store with a Project, a package or a
paused restore, or a cluster with the administrator's Secret) is adopted
as `done`: no wizard, nothing reinstalled. If the cluster can't be read on
a new store's first start, that start goes ahead without waiting (RP-288).

### 3. The wizard

Open `http://localhost:8088/` and give the code. The console's `/setup`:

1. **The machine:** the nodes, CPU, memory, disk and CNI found, the profile
   recommended (`edge-1` for one machine) and what it doesn't have (no high
   availability, no replicated storage, no VMs).
2. **Start fresh, or restore** from a platform backup ("Recovering from a
   lost machine", 2a).
3. **Each required capability** with what runs it (`provider-model.md`, "The
   catalogue and setup"). It's a choice only where this version has more than
   one built provider; planned ones are listed under "Other choices, not
   available here". The CNI and cluster are shown as found.
4. **Optional packages** with their measured cost; those recommended that
   fit start ticked (the fit: RP-290). What this machine can't run is under
   "Not for this machine", with the reason.
5. **The first administrator:** a username (3–32 of `a-z 0-9 . _ -`) and a
   password (12+ characters), or a generated one shown once
   (`identity.md`, "The first administrator").
6. **Review, then confirm.** Nothing is installed before confirm. The
   progress shows each capability and package as it installs (`installing`;
   RP-291).
7. **Sign in, then finish.** At `installed` the code stops working; the
   administrator signs in and goes on to `/setup/finish`: the cost currency
   and Serendip's own backup (recommended; skipping it takes a second
   click). **Finish** (`POST /v1/setup/finish`, Owner only) makes it
   `done`. A setup nobody finishes is `done` 24 hours after `installed`.

After setup, `GET /v1/setup` gives anyone the state and build
(`version`, RP-294); a Reader at `/` also gets the record: the choices, and
when and by whom it was confirmed, installed and finished.

**From a terminal**, the same calls: `serendip setup options`, `review
--file draft.json`, `confirm --file draft.json [--password-stdin]`,
`progress`, with the code in `SERENDIP_SETUP_CODE` or `--code-file`
(`docs/cli-and-mcp.md`, "Setting up a new install"). MCP reads the state
only (`setup_get`): setup carries a password and the recovery kit.

### Where to use it

- **API:** `GET /v1/setup` (public), `GET /v1/setup/options`, `POST
  /v1/setup/review`, `POST /v1/setup/confirm`, `GET /v1/setup/progress`, the
  restore's three routes (setup code); `POST /v1/setup/finish` (an Owner).
  Authorization: `authorization.md`, "Setup".
- **CLI and MCP:** `serendip setup …`; MCP `setup_get`.
- **Console:** `/setup` and `/setup/finish`.
- **Without the script:** put `serendipd` and `helm` on a machine with a
  cluster yourself (`GETTING-STARTED.md`), start it, and give the code
  from `<store>.setup-code`. A restore through the wizard then needs a
  person to start `serendipd` again after it exits with 75 (RP-299).

## HTTPS (spec 034, ADR 0034)

Every install starts on plain HTTP at `localhost`, and an upgrade never
changes that. Choosing a domain `D` serves everything on 443: the console
and API at `https://D`, sign-in at `https://identity.D`, apps at
`https://<environment>-<app>-<project>.D/`. Port 80 only redirects. The
node's own `http://127.0.0.1:8088` stays, for recovery. Design:
`gateway.md` and `identity.md` ("HTTPS"), ADR 0034, spec 034's plan.

**Nothing inbound.** The records point at a private or Tailscale address,
which the internet can't connect to, and ACME through DNS needs only
outbound calls. Forward no router port and open no tunnel: reaching the
platform from the internet waits for spec 039 (rate limits, a check of what a
node exposes, a threat model; `../hardening-backlog.md`).

### Choosing a domain and certificates

- **The domain:**
  - **An address name**, `<a-b-c-d>.sslip.io` for one of the primary
    Node's addresses (LAN or Tailscale): nothing to buy, no records to make,
    the internal CA only. It depends on sslip.io's public DNS and changes
    with the address (RP-308), so give the machine a fixed address (a DHCP
    reservation).
  - **Your own domain**: any name you control. You make the records below.
  - **`localhost`**: back to plain HTTP.
- **The certificates:**
  - **Serendip's internal CA**: works at once; each browser and device
    trusts it once (below), the CLI by its fingerprint.
  - **A public CA by ACME**, such as Let's Encrypt, with your own domain:
    cert-manager proves the name with DNS-01 records it writes through your
    DNS provider's API with a token. Cloudflare is tested; cert-manager's
    other built-in solvers are offered as "supported, not tested here". Try
    Let's Encrypt's staging directory first: its certificates aren't
    trusted, but its limits are loose. A change of directory issues every
    certificate again.
  - **Your own certificate**: a key pair covering `D` and `*.D`, valid at
    least 7 more days. Serendip doesn't renew it, and says so 21 days before
    it ends.
- **Where:** the wizard's "Domain and certificates" page; afterwards
  Settings › Domain and certificates; `serendip https show`, `check` and
  `set --file setting.json`; `PUT /v1/platform/https`. Changing it takes an
  Owner at `/` (or an Owner's assistant): the domain also says where sign-in
  sends its codes (`authorization.md`, "HTTPS and certificates"). A
  Contributor can run the check. Changing the DNS provider's settings
  needs its credentials again.
- **Check first.** `serendip https check --file setting.json` (`POST
  /v1/platform/https/check`, which the console runs before saving) changes
  nothing: it looks up `D`, `identity.D` and an app's name and compares them
  with the primary Node's addresses, fetches the ACME directory, tries the
  DNS token, reads `D`'s CAA records and checks an uploaded certificate.
  Each finding names its likely cause.
- **What a change does:** it's applied in the background. The setting's
  conditions follow each step (`CertificatesReady`, `GatewayReady`,
  `AppsReady`, `IdentityReady`, `ConsoleListening`, then `Ready`).
  - Every app and the gateway's proxy restart once: a few seconds of 503s
    (RP-317).
  - Sign-in moves, so everyone signs in once more (RP-306).
  - The answer lists what clients must update (`clientUpdates`): browsers'
    address and the CA to trust, the CLI's `serendip login` line (with
    `--ca-sha256` on the internal CA), AI assistants, apps' URLs. Agents
    need nothing.
  - On the kind bed an app answered at its new address 29 s after a
    domain change, the setting Ready with it.
- **Two informational conditions:** `PublicDNSName` (an address name,
  RP-308) and `SingleNodeEndpoints` (more than one Node, but the names
  point at one: no failover, RP-309). Both show on the console's page.
- **Cost:** about 11.6 MiB of idle memory on the L480 (RP-335).

### The DNS records (your own domain)

- **`D` and `*.D`**, A (or AAAA) records to one address of the primary
  Node, the one the check and the form suggest (they prefer addresses that
  aren't public, RP-334). With Cloudflare, "DNS only", not proxied. The
  gateway takes connections on the addresses the records name (RP-332).
- **CAA** on the domain allowing only your CA, such as `0 issue
  "letsencrypt.org"`. The check warns when there's none, and when it
  doesn't allow the chosen CA.
- **If the domain sends no mail:** `TXT "v=spf1 -all"` on it, `_dmarc`
  `TXT "v=DMARC1; p=reject"`, and a null MX (`MX 0 .`), so nobody can send
  mail as it.
- **The DNS account is the trust anchor:** whoever controls it can get
  certificates for `D` (RP-310). Turn on two-factor sign-in there. Give
  Serendip a token limited to editing DNS in this one zone (Cloudflare:
  Zone:DNS:Edit and Zone:Zone:Read), entered through the console or from a
  file, never pasted into a chat or a command line. It's kept as a Secret in
  `serendip-system` (RP-301) and answered as `"<set>"`.
- **What becomes public:** the names and the address in DNS, and with ACME
  `D` and `*.D` in certificate transparency logs. The wildcard keeps each
  app's name out of them.

### DNS-rebinding protection

Some routers and resolvers drop answers to public names that resolve to
private addresses, to stop DNS rebinding. Then `D` resolves everywhere but
on your network, and the check says the name doesn't resolve, naming this
as a likely cause. Allow the domain there rather than turning the
protection off:
- dnsmasq (OpenWrt and many home routers): `rebind-domain-ok=/D/`
  (OpenWrt: `list rebind_domain 'D'` in `/etc/config/dhcp`);
- Unbound (pfSense, OPNsense): `private-domain: "D"`;
- other routers: look for "DNS rebind protection" and add `D` as an
  exception.

An address name (`sslip.io`) needs `sslip.io` allowed the same way.

### Trusting the internal CA

- **Get it** from Settings › Domain and certificates (DER `.cer` or PEM
  `.crt`), `serendip https ca --out ca.crt`, or `GET /v1/platform/https/ca`
  (no sign-in). Compare its SHA-256 with the one the console shows, or
  with `serendip https ca --server http://127.0.0.1:8088` on the node.
- **Windows** (Edge, Chrome): open the `.cer`, Install Certificate ›
  Current User › Trusted Root Certification Authorities; restart the
  browser. `certutil -hashfile ca.cer SHA256` prints the fingerprint.
  Windows' own curl also needs `--ssl-no-revoke`: the CA publishes no
  revocation list.
- **macOS:** open the `.cer` (Keychain Access, login keychain), then
  Trust › Always Trust. `shasum -a 256 ca.cer`.
- **Linux:** Debian and Ubuntu, `sudo cp ca.crt
  /usr/local/share/ca-certificates/ && sudo update-ca-certificates`;
  Fedora and RHEL, `sudo trust anchor ca.crt`. Chrome: Settings › Privacy
  and security › Security › Manage certificates, as an authority for
  websites.
- **Firefox** (every system) keeps its own list: Settings › Privacy &
  Security › Certificates › View Certificates › Authorities › Import, and
  tick "Trust this CA to identify websites".
- **Android:** Settings › Security › Encryption & credentials › Install a
  certificate › CA certificate (the path differs between makers). Chrome
  trusts it then; other apps only if they choose to.
- **iPhone and iPad:** download it in Safari, install the profile under
  Settings › General › VPN & Device Management, then turn on full trust
  under General › About › Certificate Trust Settings.
- **The CLI** doesn't use the machine's store: `serendip login --server
  https://D` shows the root's SHA-256 once and keeps it for `D` and the
  names under it; `--ca-sha256` gives it in a script, `--reset-trust`
  forgets it (`cli-and-mcp.md`, RP-326). Nothing turns verification off.
- **Agents** need nothing: the install script carried the CA.

The console's page has the same steps for each system. Trusting the CA
trusts it for every name, so install it only on devices you manage (RP-208:
its key is a Secret in `serendip-system`).

### Certificates and renewal

- **`serendip certificates list`** (`GET /v1/platform/certificates`, the
  console's table) shows each served certificate: the console's
  (`serendip-console`, `D`), the wildcard (`serendip-wildcard`, `*.D`), the
  agent channel's (always the internal CA), or the uploaded one, with its
  issuer, dates and conditions: `Ready`, `Renewing`, `RenewalFailed`
  (issuing for 10 minutes with a challenge failing), `Expiring` (21 days
  left and not renewing) and `Expired`.
- **Renewal** is cert-manager's, for the internal CA and ACME; `serendipd`
  reads the console's key pair again every 30 s (RP-322). A DNS token that
  stops working leaves a renewal issuing, then `RenewalFailed`; fixed
  credentials take effect at cert-manager's next retry (RP-330).
- **Alerts:** the `certificateHealth` rule ("Alerts", above) and a banner in
  the console when a certificate is failing, expiring or expired.
- **Your own certificate** is replaced with `serendip certificates import`
  (or the console) before it ends. Removing it takes an Approval and is a
  person's only, and is refused while it's the source.
- **Backup:** the certificates' Secrets (the internal CA, the ACME account,
  the DNS token, an upload) go into Serendip's own backup, so a restore
  serves the same names with the same CA ("Serendip's own backup"; RP-328).

### Recovering over loopback

When a certificate is broken (expired, the wrong name) or `D` stops
resolving, `https://D` fails but the node's own listener doesn't:
`http://127.0.0.1:8088` keeps serving the API and the console, and other
machines can't reach it.

1. On the node, or through `ssh -L 8088:127.0.0.1:8088 <node>`, open
   `http://localhost:8088`. A session or token you already hold works
   there.
2. Sign-in itself is at `https://identity.D`, so with the wildcard broken a
   browser can't sign in. Use an API key instead: add
   `SERENDIP_API_KEYS=<a long random key>:recovery` to
   `/etc/serendip/serendipd.env` and `sudo systemctl restart serendipd`
   (a key that never had a role assignment becomes Owner at `/`).
3. Put the setting back on a source that works, such as the internal CA
   (`{"domainSource": "ownDomain", "domain": "D", "certificateSource":
   "internalCA"}`) or plain HTTP (`{"domainSource": "localhost"}`):
   `SERENDIP_API_KEY=<key> serendip --server http://127.0.0.1:8088 https
   set --file setting.json`.
4. Take the key's line out of the file and restart again: the key loses
   its assignment at the next start.

### The agent channel

The channel is TLS from the internal CA whatever the HTTPS setting, and
agents that joined before spec 034 move to it by themselves: "Nodes",
"Turning on the agent channel", below.

### Where to use it

- **API:** `GET`, `PUT /v1/platform/https`, `POST
  /v1/platform/https/check`, `GET /v1/platform/https/ca` (public), `GET
  /v1/platform/certificates`, `PUT` and `DELETE
  /v1/platform/certificates/imported`; during setup, `POST
  /v1/setup/https/check`.
- **CLI and MCP:** `serendip https show|check|set|ca`, `serendip
  certificates list|import|remove`; MCP `https_show`, `https_check`,
  `https_set`, `certificates_list`, and `certificate_import` in `serendip
  mcp` (`cli-and-mcp.md`, "HTTPS and certificates").
- **Console:** the wizard's "Domain and certificates" page, Settings ›
  Domain and certificates, the certificate banner, each Node's channel on
  the Nodes screen.

## Protection of the platform's objects (spec 035, ADR 0035)

The cluster itself refuses a change to the application platform's objects
that isn't Serendip's, also while Serendip is stopped. A new install does so
from the start. An upgraded one only warns until an Owner at `/` turns it on.

- **To turn it on or off:** Settings › Protection, or `serendip protection set
  --mode enforce|report`. It's applied within seconds.
- **To see where it stands:** the same page, or `serendip protection show`:
  what the cluster holds now, whether it knows Serendip by its own name, and
  whether a network rule closes the platform's own API to other pods (not whether
  the cluster's network enforces such rules).
- **What was changed around Serendip:** the same page, or `serendip protection
  changes`. It names the tool, not the person. A deletion, a change written over
  since, and one by a tool that goes by a name the platform uses itself (`helm`,
  for example) aren't in it (RP-357).
- **What it's for:** mistakes and side doors. It doesn't stop a cluster
  administrator, who can do what follows.

### Break-glass

For an administrator of the cluster, when the platform's objects must change
and Serendip can't do it. (An Owner who is missing is another thing:
`serendipd break-glass grant-owner`, in `authorization.md`.) On a machine that
`install.sh` set up, `kubectl` is `sudo k3s kubectl`.

**If Serendip still answers,** none of this is needed: make the change in
Serendip, or let changes through for a while with `serendip protection set
--mode report`.

**(a) One fix, with the protection left on.** Make it in Serendip's name, by
adding `--as serendip:control-plane` to the command. This shows whether that
works, and changes nothing:

```sh
kubectl --as serendip:control-plane auth can-i update releasebindings.openchoreo.dev -n openchoreo-control-plane
```

`yes` means go on. `no` means that Serendip's rights in the cluster are gone:
use (b). For example, to edit how an app runs in an environment (`kubectl get
releasebindings.openchoreo.dev -A` lists them):

```sh
kubectl --as serendip:control-plane edit releasebindings.openchoreo.dev NAME -n openchoreo-control-plane
```

**(b) Everything open, while Serendip is broken for longer.** Stop Serendip
first: while it runs, it puts the protection back within 30 seconds.

```sh
sudo systemctl stop serendipd
kubectl delete validatingadmissionpolicybinding serendip-platform-objects serendip-platform-containers
```

Changes by any administrator now go through, a few seconds later and with no
warning. The apps go on running.

**The way back** is to start Serendip:

```sh
sudo systemctl start serendipd
kubectl get validatingadmissionpolicybinding serendip-platform-objects serendip-platform-containers
```

Within a minute both are listed again, and `serendip protection show` says
`"inCluster": "enforce"` (or `report`, if that's the setting). Then:

- **Activity** has two entries for the cluster's protection, by Serendip: it was
  missing, and it's back. They're from when Serendip came back. When it was
  removed, and by whom, is recorded only if the cluster has an audit log turned
  on, which `install.sh` doesn't do.
- **Look at what was changed:** `serendip protection changes`.
- **Make a change that should last in Serendip too.** Serendip writes its
  objects again as it has them, so a fix made only in the cluster can be undone
  at any time.

**To remove the platform from a cluster for good,** delete the two bindings
first, as in (b): the protection also refuses deleting the platform's
Namespaces.

### Where to use it

- **API:** `GET` and `PUT /v1/platform/protection`, `GET
  /v1/platform/protection/changes`.
- **CLI and MCP:** `serendip protection show|set|changes`; MCP
  `protection_show` and `protection_changes`. Agents and assistants can't change
  it; an Owner's API key can.
- **Console:** Settings › Protection.

## Incident lifecycle

```
Alert → Incident → Diagnosis → Recommendation → Approval → Action → Verification → Postmortem
```

- **Alert** — a single detected anomaly (metric threshold, log pattern,
  synthetic check). Built in spec 024: "Alerts (spec 024)" below.
- **Incident** — one or more correlated Alerts, triaged with a severity and
  affected-resource set. First-class Serendip resource (`resource-model.md`).
- **Diagnosis** — AI or human analysis of probable cause, using the
  resource graph and recent-change history (see below). Built in spec 029
  as an Investigation: "AI diagnosis (spec 029)" below.
- **Recommendation** — a proposed remediation, often referencing a Runbook.
  Built in spec 029 as an Investigation's recommendations, each
  `suggested` until a person applies or dismisses it.
- **Approval** — required before any non-pre-approved action executes
  (constitution 5).
- **Action** — the executed remediation, always via
  `AI → Serendip Action → Policy → Provider → Execution` (never direct
  infra access). In v1 a person applies it, as themselves.
- **Verification** — confirms the action actually resolved the symptom
  before the Incident is closed.
- **Postmortem** — recorded root cause, timeline, and action taken, once
  resolved.

### Incident shape (the target, illustrative)

The built Incident is in "Incidents (spec 028)" below; its numbers are
`INC-<n>` and its severities `high` to `informational`. This sketch is
where spec 029 took it: diagnosis and proposed actions on top. What was
built differs: confidence is a category (`high`, `medium`, `low`), never
a number like `0.91`, and the diagnosis is an Investigation record, not
a field ("AI diagnosis (spec 029)" below).

```yaml
Incident:
  id: INC-2026-001
  severity: SEV2
  service: payments
  environment: production
  detected_by: [metric, log, trace]
  symptoms:
    - HTTP 500 increased
    - DB latency increased
  # Not built in this form: the diagnosis is an Investigation record
  # (confidence high/medium/low, never a number) and its recommendations
  # are applied by a person; see "AI diagnosis (spec 029)".
```

This structure is what makes AI diagnosis operate on something concrete
rather than free text — see `ai-operations.md`.

## Alerts (spec 024)

The first step of the lifecycle is built: alert rules, Alerts and
notification channels. Incidents and correlation are spec 028's
("Incidents (spec 028)" below); runbooks are not built yet.
`serendipd` evaluates every rule itself and sends every notification
through one validating client (ADR 0022). OpenChoreo's alerting path,
Alertmanager and the Prometheus Operator aren't used. Design detail:
`specs/024-alerts/plan.md`.

### Rules

An `AlertRule` is owned by a Component or an Application, with an
`environmentId`. Its spec is a `condition`, a `severity` (`info`,
`warning`, `critical`), a `summary`, its `channelIds` (or the Project's
default channels when empty), an `interval` (1–60 minutes, default 1) and
`enabled`.

| Condition | Data | Fires when |
|---|---|---|
| `metric`: `cpu` or `memory`, as `value` (millicores or MiB), `percentOfRequest` or `percentOfLimit`; `above`; `for` | the metrics adapter | every point in `for` is above |
| `restarts`: `above` within `window` | kube-state-metrics' restart counter through Prometheus (max − min per container, summed) | the count is above |
| `logMatch`: `text`, `above` (at most 999, RP-073) within `window` | the logs adapter's `total` | more lines match |
| `requestErrorRate`: `abovePercent`, `minRequests` within `windowMinutes` (spec 025) | Hubble's request metrics through Prometheus, 5xx over all, server side | the rate is above, with at least `minRequests` |
| `requestLatency`: `percentile` 95 or 99, `aboveMs` within `windowMinutes` (spec 025) | Hubble's latency histogram (interpolated in its buckets, RP-085) | the percentile is above |
| `traceErrors`: `above` within `windowMinutes` (spec 025) | the stored traces, `count(DISTINCT trace_id)` with an error | more traces failed |
| `packageDisk`: `percentOfBudget` | the package's `usage` | built-in only |

The three request and trace conditions need their source: on a CNI
without request metrics, or without the tracing package, the rule reads
`ConditionRefused` with the reason (`networking.md`).

- **Every query is Serendip's,** a fixed template filled from validated
  IDs, scoped by all three OpenChoreo UIDs. There's no query language.
- **The evaluator** (`core/reconcile/alerts.go`) ticks every 15 s, runs
  at most 2 queries at once (20 s each), and caps an install at 200
  enabled rules with a 1-minute floor. Next runs count from the due
  time, not the tick.
- **Status:** `active` with its reason (`PackageNotReady` while the
  observability package isn't Ready), `lastEvaluated` and `lastValue`,
  `silence` (who, why, until, at most 30 days), and an `Evaluating`
  condition. A query error, a refused condition or no data
  (`QueryFailed`, `ConditionRefused`, `NoData`) sets the condition and
  never changes an Alert. Values are held in memory and written on a change, with an
  hourly refresh of `lastEvaluated`; the API answers the live time
  (RP-080).
- **The built-in disk rule** (`observability-disk`, warning at 85% of the
  budget) is created when the package becomes Ready, notifies the
  platform's default channels, and can be silenced, retuned or disabled
  but not deleted (409). It goes with the package, so removal needs
  `cascade=true`.

### Alerts

An `Alert` is written only by `serendipd` and owned by its rule; there's
no generic write or delete route.
- **Folding:** the fingerprint is `rule|component|environment`, or
  `rule|node/<id>|` for a `nodeHealth` rule's Alert, which names its
  Node (`nodeId`) and no Component or Environment. While it fires,
  evaluations update the one Alert; a firing within 5 minutes of its
  last resolution reopens the same Alert, so a flapping rule is one
  record.
- **Status:** `state` (`firing` or `resolved`), `startedAt`, `resolvedAt`
  with its reason (`clear`, `ruleDeleted`, `packageRemoved`,
  `componentGone`, `ruleDisabled`, `nodeGone`), `value` and
  `threshold`, `acknowledged` (who, when), and up to 20 `deliveries`.
- **A `logMatch` Alert records the count,** never the log lines.
- **`nodeHealth` (spec 031):** reads Serendip's own Node records, never
  the observability package, so it fires with that package removed. It
  watches one Node, or every Node in the cluster (joined or draining),
  one Alert each. The value is the whole minutes the Node's `Healthy`
  condition has been False, and it fires at `forMinutes`. A Node that is
  removed or leaving resolves its Alert as `nodeGone`. `Healthy`
  Unknown (or not set yet) is no data, which never resolves an Alert.
  The rule reads `NodeGone` or `NotJoined` when there's nothing to
  watch. The delay adds up: 90 s of missed heartbeats (or the cluster's NotReady), the Node
  reconciler's 30 s requeue, then `forMinutes`, then the rule's interval.
- **`backupHealth` (spec 032):** reads the `BackedUp` Condition of an app's
  Volumes (`storage.md`), so it needs no package and works for an app that
  isn't deployed. `{"volume": "data"}` watches one, `{}` all of them. The
  value is how many have a failed or overdue backup, and it fires above 0.
  With nothing backed up, the rule reads `NoData`.
- **`certificateHealth` (spec 034):** platform-wide, `{}`. It reads the
  HTTPS setting's status (`GET /v1/platform/certificates`): the value is
  how many served certificates have `RenewalFailed`, `Expiring` or
  `Expired` True, and it fires above 0. Before HTTPS is on there are none,
  so it never fires. The HTTPS reconciler refreshes those conditions every
  engine resync (30 s), and logs a `CertificateRenewed`,
  `CertificateRenewalFailed`, `CertificateExpiring` or `CertificateExpired`
  line once per change (`specs/034-https/plan.md` decision 5).
- **Retention:** resolved Alerts older than 30 days are removed hourly,
  at most 500 a pass, through one policy-decided Approval per rule
  (RP-071).

### Channels and delivery

| Type | Settings | Secrets |
|---|---|---|
| `telegram` | `chatId`; the host is always `api.telegram.org` | `botTokenSecretId` (the whole credential, RP-069) |
| `email` | `smtpServerId`, `to` (at most 20) | the SMTP server's username and password |
| `webhook` | `url`, or `urlSecretId` when the URL holds a token (only its host is stored) | `signingSecretId` (optional) |

- **A channel** is platform-wide or owned by a Project, with a
  `minSeverity` (default `info`) and `default`. An `SMTPServer`
  (platform-only: `host`, `port`, `tls` of `starttls` or `implicit`,
  `from` and its two Secrets) is a relay Projects use without holding
  its credentials. A Gmail app password or Brevo works; a mail server on
  the laptop doesn't.
- **The sender** (`core/notify`) checks the address actually dialed and
  refuses loopback, unspecified, private (RFC 1918, ULA), link-local,
  CGNAT, multicast, broadcast and the cluster's own pod, Service and node
  ranges (RP-076), for IPv4, IPv6 and IPv4-mapped IPv6. It follows no
  redirects, uses no proxy, needs TLS 1.2 or later and pools no
  connections. The check runs at save, at test send and at every
  delivery. Only an Owner can set `allowPrivateDestination` (an in-house
  LAN receiver; the cluster's ranges and loopback stay refused) or
  `allowPlainHTTP`, each with a reason.
- **Delivery** (`core/reconcile/delivery.go`) keeps pending deliveries on
  the Alert, so a restart resumes them. Up to 5 attempts, waiting 10 s,
  30 s, 1 min and 5 min; a 4xx other than 408 or 429 isn't retried. A 429's
  `Retry-After` (Telegram's `retry_after`) is honoured up to 15 minutes.
  At most one send a second per channel, and 20 a minute to a Telegram
  group; when more are queued, Telegram and email get one digest.
- **Recorded on each delivery,** so "why wasn't I told" has an answer:
  `pending`, `sent`, `failed` with its host-only error, `silenced`, or
  `belowMinSeverity`. Silences suppress deliveries, not Alerts.
- **Alert content leaves the machine** (RP-070): the summary, names,
  values and a console link, never log lines. The channel form says so.

### The bodies

**Telegram** (`sendMessage`, HTML). A firing is:
- a bold first line, "🔴 FIRING · critical" (🟠 warning, 🔵 info);
- the Component in bold, then "Environment · Project";
- a detail line: the value against the threshold, and when it started;
- "Summary: <summary>";
- an italic footer, "Rule <name>";
- a "View in console" URL button.

A resolution is one line, "✅ RESOLVED · Component · Environment ·
Project", plus its detail (how long it lasted), sent as a reply to the
firing. A test is "🧪 TEST". A `localhost` console URL can't be a button,
so the link goes in the text. Every value is HTML-escaped.

**Email:** the subject "[CRITICAL] firing: <summary>" or "[RESOLVED]
<summary>", a plain-text and an HTML part with the same fields and the
link, and `Message-ID`/`In-Reply-To` so the resolution threads under the
firing.

**Webhook, `serendip.alert.v1`:** a `POST` with
`Content-Type: application/json`, `X-Serendip-Event` (`firing`,
`resolved` or `test`), `User-Agent: serendip-notify/1`, one body per
Alert (never a digest):

```json
{
  "version": "serendip.alert.v1",
  "event": "firing",
  "alert": {
    "id": "…", "rule": "checkout-memory", "severity": "critical",
    "summary": "checkout memory above 400 MiB", "state": "firing",
    "project": "shop", "application": "storefront",
    "component": "checkout", "environment": "production",
    "startedAt": "2026-11-15T12:25:39Z",
    "value": 412.5, "threshold": 400,
    "consoleUrl": "https://…/alerts/…"
  }
}
```

`project`, `application`, `component`, `environment`, `resolvedAt` and
`consoleUrl` are left out when empty; times are UTC. The shape is fixed
for `v1`: a change to it is a new version, never people's templates.

**The signature,** when the channel has a `signingSecretId`:

```
X-Serendip-Signature: t=<unix seconds>,v1=<hex HMAC-SHA256(secret, t + "." + raw body)>
```

A receiver recomputes the HMAC over the raw bytes it received, compares
in constant time, and refuses a `t` more than a few minutes old (a
replay). `docs/guides/alert-integrations.md` has a working check.

### Heartbeat

One platform `Heartbeat` (`PUT /v1/heartbeat`, Owners) sends `GET` or an
empty `POST` to an outside monitor's URL (a Secret) every 1–10 minutes,
through the same checked client. **It sends only while Serendip can
alert:** the evaluator ticked within 2 minutes, the delivery loop ran and
the store answers. Otherwise it sends nothing, and the monitor's own
timeout raises the alarm; it never sends a "fail". It proves Serendip
can alert, not that a message reached a person (RP-074). The monitor
must not run on the same machine (the guide).

### Where to use it

- **API:** `/v1/alertrules` (CRUD, `…/silence`, `…/unsilence`),
  `/v1/alerts` (list with filters and `limit`, `summary`, get,
  `…/acknowledge`), `/v1/notificationchannels` (CRUD, `…/test`),
  `/v1/smtpservers`, `/v1/heartbeat` (`PUT`, `GET`, `DELETE`, `…/test`),
  and `POST /v1/secrets/{id}/telegramchats` to find a chat ID.
  Authorization: `authorization.md` "Alerts and notifications".
- **CLI and MCP:** `docs/cli-and-mcp.md` "Alerts and notifications".
  Channel, SMTP and heartbeat writes are CLI-only.
- **Console:** the Alerts page of a Project, an app group and an app,
  the bell in the top bar and `/alerts`, and Settings ›
  Notifications (channels, SMTP servers, the heartbeat).

## Incidents (spec 028)

The second step of the lifecycle. An Incident groups related Alerts,
gives the problem an owner, keeps notes, shows what changed before it
began, and records what was learnt. ADR 0026; design detail in
`specs/028-incidents/plan.md`. The model is Microsoft Sentinel's
incident (severity, New/Active/Closed, an owner, a classification to
close, a sequential number, comments, alert grouping on the rule, the
Responder role). **The one departure** is a Resolved step and a
postmortem: Sentinel leaves verification and postmortems to ticketing
tools, and Serendip has none.

### The Incident

Owned by a Project, or by the platform (no owner) for platform Alerts
(the built-in disk rule) and Incidents made at `/`.
- **Spec (people set it):** `title`, `description`, `severity` (`high`,
  `medium`, `low`, `informational`), `status` (`new`, `active`,
  `resolved`, `closed`), `owner` (a principal such as `person:ana`),
  `classification` (`truePositive`, `benignPositive`, `falsePositive`,
  `undetermined`) with `classificationComment`, `resolution` (`summary`,
  `overrideReason`), `affected` (resources added by hand) and
  `postmortem` (`summary`, `impact`, `rootCause`, up to 20 `actions` with
  `text`, `owner`, `done`; 8 000 characters a field).
- **Status (the server sets it):** `number` (shown as `INC-<n>`), a copy
  of each Alert (`alerts`: rule, Component, Application, Environment,
  severity, summary, state, start, resolution, when it joined, whether
  by hand), `affected` (its Alerts' Components, Applications and
  Environments plus `spec.affected`), `severityPinned`, `openedAt`,
  `resolvedAt`, `closedAt`, `openedBy` (a rule or a principal) and
  `deliveries`. The copies keep the record after the Alerts' 30-day
  retention.
- **Numbers** come from one store-wide sequence (`sqlite.NextSequence`,
  migration 0011), never reused, even after a failed create or a delete.
- **Comments** (`IncidentComment`, its children): plain text, at most
  30 000 characters and 100 an Incident; the author is set by the
  server, and only the author edits one. The console never renders
  them as HTML or Markdown, and they're data, never instructions to an
  AI.

### The lifecycle

`resource.ValidateIncidentTransition` holds every rule; status changes
go through `POST /v1/incidents/{id}/status`, never the whole-document
`PUT`, so a client can't skip one. A refused change is 422.

```
new ──take/owner──▶ active ──resolve──▶ resolved ──close──▶ closed
 │                    ▲                    │                  │
 └──close (false or benign positive)───────┼──────────────────▶
                      └────reopen──────────┴───────reopen─────┘
```

- **Resolve** needs `resolution.summary`, and is refused while an Alert
  fires unless `resolution.overrideReason` says why (the Verification
  step).
- **Close** needs a `classification`. A `high` `truePositive` also needs
  a postmortem with a summary and a root cause (the Postmortem step).
  Only a false or benign positive closes straight from `new` or
  `active`; the rest resolve first.
- **The postmortem** is written from `resolved` on, and stays editable
  after `closed`, the only thing that does.
- **Reopen** (`closed` or `resolved` → `active`) is open to anyone with
  write.
- **Severity** follows the Alerts (`critical` → `high`, `warning` →
  `medium`, `info` → `low`) until a person sets it; then the person's
  choice stays (`severityPinned`), and a higher Alert joining is noted on
  the timeline only.

### From Alerts to Incidents

The alert evaluator calls the correlator (`core/reconcile/incidents.go`)
in its own path when an Alert opens, reopens or resolves, before it
queues the Alert's notifications.
- **A rule's `incidents` settings** (Sentinel: an analytics rule's
  incident settings): `create` (default: only `critical` rules create
  Incidents), `grouping` and `windowMinutes` (5 minutes to 7 days,
  default 5 hours).
- **Grouping:** `none` (the default): each Alert opens its own Incident.
  `applicationEnvironment` (Sentinel: matching entities): it joins an
  open (`new` or `active`) Incident on the same Application and
  Environment, including one made by hand (RP-122). `rule` (Sentinel:
  all alerts from the rule): it joins an open Incident from the same
  rule. Only Incidents opened within the window take it.
- **A resolved Incident** whose Alert fires again goes back to `active`.
  A closed one never takes new Alerts.
- **At most 150 Alerts an Incident** (Sentinel's cap); the next opens a
  new one. An Alert is in at most one Incident (`AlertStatus.incidentId`).
- **An Alert in an Incident doesn't notify by itself;** the Incident does.
  If placing it fails, the Alert notifies as before: a missed Incident
  never means a missed alert.
- **Alert retention skips** Alerts in an Incident that isn't closed
  (RP-117).

### By hand

`POST /v1/incidents` opens one with a title and severity, optionally
with `alertIds`. `POST /v1/incidents/{id}/alerts` (`{add, remove}`) adds
or removes Alerts; one already in another Incident that isn't closed is
refused with 409, naming that Incident. A hand-made Incident notifies
its Alerts' rules' channels, or the Project's default channels when it
has none (RP-118).

### Notifications

An Incident notifies on **opened**, **severityRaised**, **reopened** (an
Alert fired again in a resolved one) and **resolved**, through the
channels of its Alerts' rules, each at its `minSeverity` (`high` counts
as `critical`, `medium` as `warning`, `low` and `informational` as
`info`). A person's resolve, reopen or higher severity notifies too. The
delivery loop sends them with the Alerts' rules: retries, rate limits,
digests and the recorded outcome per delivery.
- **Telegram and email** use the Alert layouts: "INC-7 opened: <title>",
  the Alert count and how many fire, and a link to the Incident's page.
  A resolution replies to the opening.
- **Webhook, `serendip.incident.v1`**, signed like `serendip.alert.v1`:

  ```json
  {
    "version": "serendip.incident.v1",
    "event": "opened",
    "incident": {
      "id": "…", "number": 7, "title": "checkout memory above 400 MiB",
      "severity": "high", "status": "new", "alerts": 1, "firing": 1,
      "project": "shop", "application": "storefront",
      "environment": "production",
      "openedAt": "2026-11-29T09:12:03Z",
      "consoleUrl": "https://…/incidents/…"
    }
  }
  ```

  `event` is `opened`, `severityRaised`, `reopened` or `resolved`.
  `project`, `application`, `environment`, `resolvedAt` and `consoleUrl`
  are left out when empty.

### The timeline

`GET /v1/incidents/{id}/timeline` is built on read
(`api/incident_timeline.go`); nothing extra is stored (RP-116). Oldest
first:
- the Alerts (joined, fired, resolved), from the Incident's copies and
  its audit rows;
- the Incident's own changes (status, severity, owner, classification,
  Alerts added or removed, the postmortem), with who made each and
  through which interface;
- the comments;
- **changes** from 24 hours before it opened until it closed (or now),
  from the audit log, to the affected resources (Components,
  Applications, Environments, those Components' Deployments there,
  Alert rules, what was added by hand) and the related ones, one
  `depends-on` step each way. Secrets count only for value writes, and
  status-only and label-only writes don't show.

A change to a resource the reader can't read keeps its kind, time and
change, without a name or diff (RP-120: a deleted resource's changes
are judged at `/`). At most 50 resources are read; the rest are counted
(`omittedResources`), and past 1 000 rows the answer says `truncated`.
On the L480 a timeline of 50 Alerts and 200 changes took 49.8 ms
(median; spec 028 T013).

### Retention and deletes

- **Deleting an Incident** goes through an Approval, with `cascade=true`
  for its comments. Its Alerts stay and no longer name it. Deleting a
  comment needs `serendip/incidents/comments/delete` (Contributor and
  Owner), also through an Approval.
- **Closed Incidents older than 365 days** are removed hourly, at most
  500 a pass, through policy-decided Approvals (`sqlite.PurgeClosedIncidents`),
  as resolved Alerts are.

### Where to use it

- **API:** `/v1/incidents` (list with `status`, `severity` and `owner`
  filters, newest first; create, get, update, delete), `…/status`,
  `…/alerts`, `…/timeline`, `…/comments` (list, create) and
  `…/comments/{commentId}` (update, delete). Authorization:
  `authorization.md` "Incidents".
- **CLI and MCP:** `docs/cli-and-mcp.md` "Incidents".
- **Console:** `/incidents` (counts by status, filters), an Incident's
  page (take, resolve, close, reopen; Alerts; affected and related
  resources; the timeline; comments; the postmortem), a link from each
  Alert (or open an Incident from it) and from a Component's Overview,
  and the rule form's incident settings. Incident Responder is in Access
  control's role list.

## AI diagnosis (spec 029)

The lifecycle's Diagnosis and Recommendation steps. ADR 0027; the design
is in `ai-operations.md` "AI diagnosis (spec 029)", detail in
`specs/029-ai-diagnosis/plan.md`. The model is Azure Monitor's deep
investigation on an issue.

- **An Investigation** is a child of an Incident
  (`/v1/incidents/{id}/investigations`): purpose `diagnosis` or
  `postmortem`, trigger `onDemand` or `automatic`, a window (30 minutes
  by default), an access level (`stored` or `cluster`). One is active per
  Incident; up to 20 are kept, and they go with the Incident.
- **States:** `pending` (waiting for a runner), `running` (claimed, under
  a lease), then `succeeded`, `failed` (with a reason such as `noRunner`)
  or `cancelled`.
- **The report:** root causes with confidence `high`/`medium`/`low` and
  evidence from numbered reads, excluded causes, the path of reads,
  `noRootCauseIdentified` with an outcome, recommendations. A person
  judges each cause and recommendation.
- **What a run is given up front:** the Incident, its Alerts, affected
  resources, timeline (change intelligence, below), comments, earlier
  judgements and the accepted causes of similar closed Incidents (the
  same AlertRule or Component, the last 90 days, `…/history`). Runtime,
  logs, metrics, traces and the graph it reads through tools.
- **Automatic runs:** an alert rule's `incidents.investigate` (off by
  default) starts one with each new Incident, and its result is sent
  once through the Incident's channels.
- **Chat:** an Incident's conversations, private to the person who
  started them.
- **Postmortem draft:** `…/postmortem/draft` on a resolved Incident,
  shown in the postmortem editor, saved only by the person.

### Where to use it

- **API:** `…/investigations` (start, list, get, cancel, judge, access,
  apply a recommendation), the runner's claim, renew, release and submit,
  `…/conversations`, `…/postmortem/draft`, `…/history`; `/v1/ai`
  (runners, tier, hardware), `/v1/ai/connection`, `/v1/ai/settings`,
  `/v1/ai/work`. Authorization: `authorization.md` "AI diagnosis".
- **CLI and MCP:** `docs/cli-and-mcp.md` (`serendip incidents
  investigations`, `serendip incidents chat`, `serendip ai`, `serendip
  investigate --watch`, `serendip mcp --investigate`).
- **Console:** the Investigation panel and the chat card on an Incident's
  page, **Draft with AI** on its postmortem, and Settings, AI.
- **Set-up:** `docs/guides/ai-diagnosis.md`.

## Networking (spec 025)

Design: `networking.md`, ADR 0023. What an operator does with it:

- **Which CNI runs:** `serendip networking show` (or Settings › Platform › Network
  layer) gives the plugin, version, policy enforcement and every reason
  something is unavailable, refreshed every 5 minutes.
- **Changing a cluster's CNI is a reinstall.** K3s's CNI is fixed at
  install, and `serendipd` never changes it. To move from Flannel to
  Cilium (or back): back up what the store and the platform hold,
  uninstall K3s (below), bootstrap again with `serendip-agent
  bootstrap --cni cilium|default`, and let `serendipd` re-ensure the
  platform. The new networking provider is detected on its next pass.
- **Uninstalling K3s with Cilium** (checked on the L480, 2026-11-28,
  RP-083). `k3s-uninstall.sh` leaves Cilium's links (`cilium_host`,
  `cilium_net`, `cilium_vxlan`), the route to the pod range through
  `cilium_host`, `/run/cilium` with its cgroup2 mount, BPF maps pinned
  in `/sys/fs/bpf`, about 44 iptables rules, and its CNI files. Clean up
  with:

  ```sh
  sudo /usr/local/bin/k3s-uninstall.sh
  sudo rm -f /etc/cni/net.d/05-cilium.conflist /opt/cni/bin/cilium-cni /opt/cni/bin/loopback
  sudo reboot
  ```

  The reboot clears the links, route, mounts, maps and rules; the host
  was clean afterwards. The uninstall's closing "Failed to reset failed
  state of unit k3s.service" is harmless. Move `serendipd`'s store and
  `openbao-init.json` aside before the next bootstrap: they belong to the
  old cluster.
- **Drift:** if Cilium's pinned values change (Hubble's metrics or
  export, or Envoy's retry and path settings), the facts say so. On the
  Envoy settings, request visibility is removed until they're back
  (RP-081). Re-check on every Cilium upgrade
  (`providers/networking/cilium/VERSIONS.md`).
- **Flows** (`serendip flows <deployment>`, an app's **Network**
  page): drops first, with the policy reason. A dropped
  connection between two Components usually means the platform's
  NetworkPolicy refuses it (a missing dependency). Records are per
  minute, not per packet, kept 3 days.
- **Requests and traffic:** the HTTP requests on an app's **Metrics** page and
  "Live traffic" on an app group's **Topology**. A Component without request
  metrics says why (TCP-only, a policy shape skipped, an `external`
  CNI).
- **Traces:** install the `tracing` package (Packages), then
  redeploy a Component to give it the OTLP endpoint (`serendip traces
  list|show`, an app's **Traces** page). Removing the package deletes
  the stored traces, through an Approval, and rolls each traced
  Component once.
- **Disk:** flows and traces share the logs store's 5 GiB and its 3-day
  retention, and count towards the built-in `observability-disk` rule
  (RP-088, RP-092).

## Secrets encryption at rest (spec 026)

Design: `secrets.md`, "Encryption at rest in the cluster". New installs
by `serendip-agent bootstrap` start K3s with `--secrets-encryption`.
Clusters installed before then keep Secrets unencrypted in the
datastore, and Serendip reports `off` for them. To turn encryption on
for a single K3s server, follow K3s's own `secrets-encrypt` guide. These
steps were run on the L480 (K3s v1.36.4+k3s1, 2026-11-28), in both
directions:

1. Back up the datastore and the key first, with K3s stopped so the
   datastore copy is consistent: `/var/lib/rancher/k3s/server/db` and
   `/var/lib/rancher/k3s/server/cred` (keep the archive 0600).
2. `sudo k3s secrets-encrypt enable` (or `disable`).
3. `sudo systemctl restart k3s`, then wait until
   `kubectl get --raw /readyz` answers `ok`. `secrets-encrypt status`
   fails with "runtime core not ready" until then.
4. `sudo k3s secrets-encrypt reencrypt --force --skip`, so Secrets
   written earlier are rewritten under the new setting (37 Secrets on
   that node).
5. `sudo k3s secrets-encrypt status` shows `Encryption Status: Enabled`
   (or `Disabled`). Its stage stayed `start` rather than
   `reencrypt_finished`, which didn't matter.

The key is in `/var/lib/rancher/k3s/server/cred/`, so back it up with the
datastore. A kind dev cluster has no
encryption configured, so it reads `off`.

**Serendip follows it** (bug #403, fixed): `serendip secrets status`
reads how the API server stores Secrets since it started (`secrets.md`),
so after step 3's restart it says `on` or `off` to match. Before the fix
it read a K3s node annotation that never changes, and said `on` after a
disable.

### Running secret variables

Design: `application-platform.md`, "Secret variables".
- **Check delivery** on the Deployment: `SecretEnvDelivered` and
  `status.secretEnvVersion` (`serendip deployments get <id>`, or the
  app's **Deployments** page). Messages name the variable, Secret and key.
- **Rotate** by writing the Secret's new value (`serendip secrets value
  set <id> --data -`, or `POST /v1/secrets/{id}/value`). Every Deployment using it rolls, one
  rolling restart each (RP-098). On a full node the surge pod can wait
  Pending.
- **If OpenBao's pod restarts,** it comes back sealed. `serendipd`
  unseals it again with the stored key within a resync (spec 026 T012,
  ADR 0009). Until then Deployments whose secret variables changed read
  `ProviderNotReady`, and running pods keep their values. If it stays
  sealed, look for "uninitialized" in `serendipd`'s log: that means
  OpenBao's storage was lost, and Serendip won't initialize it again.
- **Upgrading to spec 026** gives every Component a new release, because
  the component type changed, so every Deployment that follows the
  latest release rolls once. A Deployment pinned to an older release
  doesn't roll, and reads `NeedsNewRelease` if it gains secret
  variables: deploy a newer release to it (RP-099).
- **Downgrading** to a build older than spec 026 drops secret variables
  from running pods: the type loses the property, so the pods roll
  without them until the upgrade comes back. The `<component>-secret-env`
  Secrets stay in the namespaces (RP-099).
- **Who can read the values in the cluster:** anyone with `get secrets`
  in the Environment's namespace, or a cluster-admin kubeconfig
  (RP-096). Keep the kubeconfig as guarded as OpenBao's credentials
  file. For a value that mustn't rest in the cluster, use a secret file
  instead (spec 036, below): remove the variable and add the file.

## Workload identity and secret files (spec 036)

Design: `application-platform.md`, "Workload identity and secret files";
`secrets.md`, "Workload identity"; ADR 0030.

### Giving a Deployment access to a Secret

1. **Turn its identity on:** `serendip deployments update <id> --identity
   system-assigned`, or "Give it its own identity here" in the console (the
   app's settings for one environment, under Advanced).
   The answer's `status.identity.principalId` is the workload's principal.
   The pods roll once.
2. **Assign it a role,** as User Access Administrator or Owner at the
   scope: Secrets User to read, Secrets Officer to read and write.
   ```
   serendip access assignments create --assignment '{"spec": {
     "principal": {"type": "workload", "id": "<principalId>"},
     "roleDefinitionId": "0190d1c0-0000-7000-8000-000000000007",
     "scope": {"kind": "Secret", "id": "<secret-id>"}}}'
   ```
   (`…0006` is Secrets Officer.) The console's "Assign it a role in the
   Project" link opens the form filled in. Assign at the Secret where you
   can: anyone who can change what the Deployment runs can read whatever
   its identity reads (RP-233).
3. **Check it:** `IdentityReady` is `Ready`, and its message says how
   many Secrets the identity reaches. An assignment reaches the pod within
   seconds; the 30 s resync is the backstop.

The application then reads the Secret itself (`secrets.md`, "Where an
application finds a Secret": the Secret's `providerPath` and the pod's
`SERENDIP_*` variables), or mounts it as a file (below).

### Secret files

- **Install the `secretfiles` package** first (Packages, or a
  ProviderInstance naming it). It costs about 35 MiB idle per node, 40
  MiB in use, measured on the L480.
- **Name the files:** `serendip components update <id> --secret-file
  db.conf=<secret-id>:password`, or on one Deployment with `serendip
  deployments update <id> --secret-file …`. `--secret-files-path` sets
  the directory (default `/etc/serendip/secrets`). The Deployment needs
  its identity on and a Secrets role on each named Secret; the person
  naming a file needs none.
- **Check delivery:** `SecretFilesDelivered` on the Deployment. Each
  reason names its fix: `IdentityOff` (turn the identity on),
  `PackageNotInstalled`, `NotAuthorized` (assign a role on the Secret
  named), `SecretHasNoValue` or `KeyNotFound` (write the value),
  `MountFailed` (the pod's mount failed: read its events). Fixing the
  cause clears it with no other edit.
- **Rotate** by writing the new value, through Serendip or by a Secrets
  Officer workload. The file changes in place, with no restart, within
  the refresh interval plus about 90 s (3m30s at the default 2 m).
  `status.secretFiles.valueChangedAt` says when the value changed.
- **The refresh:** `serendip packages update secretfiles --rotation
  false`, or `--rotation-poll-interval 5m` (1 m to 1 h). The driver's
  pods restart; workload pods don't, and their mounts keep working. With
  refresh off, a file keeps its value until its pod restarts.
- **Removing the package** is refused (409) while any Deployment names
  secret files (`users` in `serendip packages get secretfiles`), and
  waits for pods that still mount one. Its two CRDs stay.

### TLS to OpenBao

OpenBao serves TLS only, with a certificate from a cert-manager internal
CA (`secrets.md`, "TLS").
- **Renewal needs nothing.** `serendipd` sends OpenBao `SIGHUP` once the
  renewed file is mounted, within about a minute. If that check fails,
  the `secrets` capability stays ready with reason `CheckFailing` and
  the error in `GET /v1/readiness`; look at cert-manager's Certificate
  `openbao-tls` in `serendip-system`.
- **The Secrets capability needs cert-manager.** While it's missing or
  its webhook is down, the `secrets` capability reads `SettingUp` in
  `GET /v1/readiness`, with the message "waiting for cert-manager: …".
  There's no plain-HTTP fallback.
- **To check by hand** from inside a pod with an identity:
  `curl --cacert "$SERENDIP_SECRETS_CACERT" "$SERENDIP_SECRETS_ADDR/v1/sys/health"`.
  Plain HTTP gets 400.

### The workload audit

- **Turn it on** as an Owner at `/`: `serendip secrets settings set
  --workload-audit true`, or Settings › Secrets. `WorkloadAuditApplied`
  says when OpenBao has it (15 s to about 1.5 min; RP-232).
- **Read it** per Secret, as a Log Reader there: `serendip secrets
  access-log <id>`, or the Secret page's access log. It needs the
  observability package, which keeps the entries for its retention (3
  days by default).
- **Its cost:** every call to OpenBao is logged, Serendip's own
  included, about 3.9 KB per read on the L480 (RP-225). Turn it off when
  you don't need it.
- **If OpenBao can't write its audit log** it refuses requests (RP-227):
  turn the audit off.

### Upgrading to spec 036

- OpenBao rolls once, for its own ServiceAccount and TLS: Secrets answer
  not ready for about 11 s, and `serendipd` unseals the new pod.
- No Deployment without an identity rolls, and spec 026's variables keep
  working. Bindings move to new releases of the changed component type.
- Each Secret's existing value is recorded as a baseline, not a write.

### Who may reach OpenBao

On Cilium, a network policy keeps pods without an identity away from
OpenBao: `serendip secrets status` says `podAccessRestricted: true`. On
other networks it says `false`, and only the sign-in and its role keep a
pod out. The policy is applied when `serendipd` starts, so restart it
after a hand edit to restore it (RP-230).

## Cost and delivery insights (spec 030)

ADR 0028; detail in `specs/030-cost-and-delivery-insights/plan.md`. The
models are Azure Cost Management (cost analysis, budgets, forecast) and
DORA's metric definitions.

- **Three layers, never mixed:** resource units, measured (core-hours,
  GiB-hours); expenses, entered by an Owner at `/`; and money, derived
  at query time and never stored. Every figure is labelled `measured`,
  `entered`, `estimated` or `unavailable`. With no expenses an answer is
  units only, never 0.
- **Collection:** one goroutine samples every 5 minutes, UTC-aligned,
  and applies each interval in one transaction with the node's
  checkpoint, so a restart re-applies nothing and loses nothing
  measured. Gaps count as unobserved hours, never filled. It works
  without the observability package. The sampler lists pods and claims
  from the API server's watch cache (`resourceVersion=0`): K3s answered
  the same list through its datastore in 6–850 ms, the cache in 5 ms.
  The cache may trail by a moment, which a 5-minute sample doesn't
  notice. An app's volume counts under the Deployment whose pods mount it
  (spec 032); one that no app uses is unattributed.
- **Measured on the L480** (T025,
  `profiles/edge-1/bench/results/2026-12-06-spec030-cost/`): one sample
  with 50 Deployments takes 73 ms CPU and 90 ms wall (median; RP-165);
  `serendipd` idles 4.9 MiB higher than without spec 030 (RP-166); a
  simulated year's store is 10.8 MB; a Project's 30-day costs answer in
  151 ms and an Application's 90-day insights in 21 ms (median).
- **Accounting is on requests,** reconciled per interval: each holder
  gets its request × min(1, allocatable ÷ requested), and idle,
  overcommitment and non-allocatable are lines of their own, so the
  lines add up to the node's capacity. Measured use is shown beside
  requests, never charged.
- **Pricing:** a node's hourly cost (its amortized hardware, other
  linked expenses, electricity from `nodeWatts` × `kWhPrice`) is split
  between CPU and memory by `cpuWeightPercent` (50 by default).
  Storage has no cost of its own. Shared expenses (no node link) stay
  a line at `/`, never spread over Projects.
- **What each scope sees:** `/` has the platform, unattributed, idle,
  unobserved-hours, shared and no-running-node lines and the expense
  categories; a Project, Application or Environment has only its own
  Deployments, priced. `component` narrows any of them to one Component.
- **Parts over time** (spec 035): with `partDays`, every group, line and
  category carries its own days, and they add up to each day exactly.
  With `forecast`, this month's answer says what it comes to by its end,
  by the same calculation as a budget's (`analysis.ForecastMonth`).
- **Budgets:** after each hour closes, every Budget is analysed for its
  month: spend, data quality and a forecast (observed + estimated gaps
  + a straight-line projection). The status is written only on change.
  Each threshold notifies once a month through the Budget's channels,
  by spec 024's delivery loop (event `thresholdCrossed`, webhook
  version `serendip.budget.v1`, never folded into a digest, counted as
  a warning for `minSeverity`). A forecast threshold never fires while
  data is insufficient.
- **Delivery insights** (per Application, in one Environment; the
  pipeline's last by default): deployment days with per-Component
  counts, change lead time (commit to Ready; median and P90, or each
  value under 5), the rollout failure rate (platform-observed) and the
  change fail rate (interventions Serendip sees) kept apart, deployment
  recovery and Incident resolution. An Incident during a release is
  context, never a failure. Records come from the API's writes,
  advanced by the Deployment reconciler; deploys before spec 030 are
  rebuilt from the audit log and not counted. Every answer lists its
  limitations. A Project's view shows its Applications side by side,
  never one blended figure.

### Where to use it

- **API:** `GET /v1/costs`, `GET /v1/costs/nodes`, `/v1/expenses`,
  `/v1/budgets`, `GET`/`PUT /v1/insights/settings`,
  `GET /v1/deliveries`, `GET /v1/insights/delivery`. Authorization:
  `authorization.md` (spec 030 rows).
- **CLI and MCP:** `docs/cli-and-mcp.md` (`serendip cost show|nodes`,
  `serendip cost expense`, `serendip cost settings`, `serendip budget`,
  `serendip deliveries`, `serendip insights delivery`). MCP reads cost
  and insights; it doesn't write expenses, budgets or settings.
- **Console:** Costs, platform-wide and in a Project, an Application and
  an app: the month's total against its budget, spend building up, and
  where it goes; choosing a part shows only that. Expenses, machines,
  platform budgets and prices are one step from the platform's page; a
  Project's budgets are in its Settings. Delivery, in a Project and an
  Application: four figures for 4 weeks, 12 weeks or a year, a chart of the
  one chosen, and the deploys behind it. It follows the environment switch;
  with "All environments" it's the last stage. There is no platform-wide
  page, as figures of different applications are never summed.

## Nodes (spec 031)

Design: `deployment-profiles.md` ("Joining a node", "Topology planner
behavior", "Availability per layer"), `bootstrap-agent.md`, ADR 0029.
Versions, node minimums and ports: `profiles/small-3/README.md`. What an
operator does:

### Turning on the agent channel

The console stays on 127.0.0.1. Agents on other machines reach
`serendipd` through a second listener, off unless set:

- `SERENDIP_AGENT_ADDR=<the primary's LAN address>:8089` (not the
  console's `SERENDIP_ADDR`). It must name the address new machines reach
  (an IP address or a name): the channel's certificate names it, so
  `0.0.0.0`, `::` or `:8089` stop `serendipd` at startup.
- `SERENDIP_AGENT_BINARIES=<a directory>` holding
  `serendip-agent-linux-amd64` and/or `-arm64`, served to new machines
  with their SHA-256 in the install script.
- **The channel is TLS** (spec 034), whatever the HTTPS setting, with the
  certificate `serendip-agent-channel` from the internal CA. The HTTPS
  reconciler issues it once setup is done; until `serendipd` has read it,
  the port is bound but serves nothing, and `GET /v1/readiness`'s
  `agentChannel` entry says why. The invitation's command pins the
  channel's key:

  ```
  curl -fsSL --insecure --pinnedpubkey 'sha256//<pin>' https://<addr>/agent/install.sh | sudo sh -s -- <code>
  ```

  `--insecure` only turns off the chain check that the pin replaces: curl
  checks the key before it sends anything, and refuses another (RP-304).
  The script carries the internal CA; the download and the agent trust
  only that CA for the channel from then on, never the system's roots.
  curl is required on the new machine. A certificate renewal changes the
  key, so a command printed just before one fails with curl's pin error:
  make a new invitation.
- **Agents that joined before spec 034** keep plain HTTP on the same port
  for their own node routes, with their credential, until they move to TLS;
  plain HTTP serves nothing else (RP-170). Replace the agent's binary with a
  build from spec 034 on and it moves by itself, keeping its credential: it
  asks `GET /v1/agent/nodes/{id}/ca` over plain HTTP (a trust on first use,
  RP-305), checks a call over TLS works, keeps the CA in `ca.pem` and saves
  the `https://` address. Running a new invitation's command on the machine
  does the same with the CA the script carries, behind the command's pin,
  and doesn't spend the code. `serendip node list` shows each Node's channel
  as `tls` or `plain`. Once every Node with a live credential has used TLS,
  plain HTTP is refused for good (logged, and audited as `AgentChannel`); an
  agent still on `http://` after that gets 403s until a new invitation's
  command is run on its machine. A machine switched off and never removed
  keeps plain HTTP open: `serendipd` logs the Nodes holding it open when
  the list changes and daily; remove a machine that's gone for good.
- **Ports between nodes** (open them on any host firewall; nodes have
  none by default, RP-167): TCP 6443 to control-plane members, TCP
  2379–2380 between members, TCP 10250 between all, UDP 8472 (Cilium
  VXLAN), TCP 4240 (Cilium health) and 4244 (Hubble) between all, and
  the agent channel's port from every node to the primary.

### Adopting the first node

Run an invitation's command on the primary too (the machine running
`serendipd`). Its agent finds K3s already there and the local
`serendipd`'s instance ID, so the join request is an *adopt*: approving
it installs nothing, and the Node is marked **primary**. Joins of other
machines need the primary adopted first (its agent makes their join
tokens).

### Joining

1. `serendip node invite create [--role worker|controlPlane]` (or Nodes ›
   Invitations) prints the command once: `curl -fsSL --insecure
   --pinnedpubkey 'sha256//<pin>' https://<addr>/agent/install.sh | sudo
   sh -s -- <code>` (the pin is the channel's key, see above). The code is
   single-use and expires in an hour; `serendip node invite revoke <id>`
   ends it early.
2. Run it on the new machine (Ubuntu 24.04 or another Linux with
   systemd). It installs the agent and asks to join; nothing joins
   until approved. Follow it there with `journalctl -u serendip-agent
   -f`. A refused code says why (used, expired, revoked, unknown).
3. The join request (Nodes › Join requests, `serendip node get <id>`)
   shows the report, compatibility and the recommended role. A blocking
   finding offers no approval: fix the machine and run the command from
   a new invitation.
4. Approve as a worker (`serendip node approve-join <id> --role worker
   --address <ip>`), approve the HA plan when the 3rd machine asks
   (`serendip plan apply <id>`), or reject (`serendip node reject-join
   <id>`: the machine is left without K3s, its credential revoked). An
   unanswered request expires in 24 h and is rejected.
5. The Node is `Joined` once the cluster shows it Ready. A failed join is
   `Failed` with a `Joined` condition saying why.

### The HA plan

Applying it runs eight steps (`deployment-profiles.md`); the plan's page
(`serendip plan get <id>`) shows each step's progress. The primary's
Kubernetes API restarts during the conversion; pods keep serving. A
failed step stops the plan `Failed`, with the step, the cluster's state
and, from step 2 on, the backup's path. Nothing is undone automatically.
What to do depends on the step: the plan's message says it, and the two
by-hand cases are below.

**Workers that joined before a third machine:** the HA plan is proposed
only when a machine asks to join a cluster of one member and at least
one worker. If every machine already joined as a worker (approved as a
worker, or joined before the third arrived), no plan promotes them.
Remove one worker (`serendip node remove <id>`), then run the install
command on it again with a new invitation: it asks to join and the HA
plan is offered (spec 031 T028 F7, RP-198). A plan that promotes joined
workers is left to the proposed Node pools spec (`PRD.md`).

### Restore after a failed datastore conversion

When step 3 (convert) or step 4 (compare) failed, the primary may be on
etcd with objects missing, or half converted. To put back the SQLite
datastore from step 2's backup, on the **primary**, as root (the
backup's directory, `<time>-<operation ID>`, is in the plan's message):

```sh
B=/var/lib/serendip-agent/backups/<the directory from the plan's message>
D=/var/lib/rancher/k3s/server/db
cat $B/serendip-backup.json          # the files, sizes and SHA-256
cd $B && sha256sum state.db*         # must match the manifest
systemctl stop k3s
rm /etc/rancher/k3s/config.yaml.d/50-serendip-cluster-init.yaml
mkdir $D/failed && { [ ! -d $D/etcd ] || mv $D/etcd $D/failed/; }
mv $D/state.db* $D/failed/
cp -p $B/state.db* $D/
systemctl start k3s
```

- K3s starts etcd whenever `server/db/etcd` exists, so that directory
  must move aside with the file that asked for the conversion.
- Check: `k3s kubectl get nodes` shows the primary Ready, and within a
  minute the Node's datastore reads SQLite again (its agent's
  heartbeat). Writes made between the backup and the conversion are
  lost (RP-182).
- The plan stays `Failed`, and the machine it was joining is handed
  back `Failed`: remove it. The same plan isn't proposed again for the
  same cluster; look for the cause (the plan's message, `journalctl -u
  k3s` on the primary) before inviting the machine again.
- Not yet run live: T026 checks it on Google Cloud. Keep the
  `failed` directory until the cluster is checked.

### After a datastore conversion

Step 5 restarts every workload that ran through the conversion, and
each other machine's K3s: the new datastore numbers its changes from
lower than the old one, so a client that kept running waits for changes
from a number not reached yet. Until it restarts, it sees no change (a
new Service doesn't resolve, a new pod gets no network policy). Every
workload restarts once, through its own rollout; a single-instance one
is briefly down. A pod nothing would start again (no controller) is
named in the step's message and left running: delete and recreate it.
A workload with no available replica when the step restarts it (it
wasn't serving before: crash-looping, or an image it can't pull) is
restarted but not waited for, and named in the message: check it.

If step 5 stopped (a machine's K3s didn't come back, or a workload or
the DNS check didn't within 30 minutes), the datastore is converted and
every object kept. Restart what the message names as waiting, on the
primary:

```sh
k3s kubectl -n <namespace> rollout restart deployment/<name>   # or daemonset/, statefulset/
k3s kubectl -n <namespace> delete pod <name>                    # one that rolls only on delete
sudo systemctl restart k3s-agent                                 # on each other machine, if needed
```

Then check that a new Service resolves (`k3s kubectl create service
clusterip dns-check --tcp=80`, then `nslookup
dns-check.default.svc.cluster.local 10.43.0.10` on the primary, then
delete it), and apply the new plan the planner proposes (it no longer
converts).

### Finishing a promotion or demotion by hand

If a promotion (step 7) or a `PlanDown` demotion stopped past its
drain, the machine may be out of the cluster, half reinstalled, or a
member already. First check the members, on the primary:
`k3s kubectl get nodes -o wide` (roles `control-plane,etcd` for
members). With two members the cluster stops if either is lost, so act
soon:

- **The Serendip way (preferred; no token is handled by a person):**
  remove the Node (`serendip node remove <id>`), which uninstalls what's
  left, then join the machine again from a new invitation. With three
  machines the planner proposes a new plan for it.
- **By hand, when `serendipd` can't** (it's down, or the agent won't
  answer): uninstall what's on the machine (below), then install it in
  the role it was going to: as a member, with the primary's K3s
  version and exactly the server flags in its `k3s.service` and
  `/etc/rancher/k3s/config.yaml*`, `--server https://<primary>:6443`
  and the server token from the primary's
  `/var/lib/rancher/k3s/server/token`; as a worker, with a token from
  `k3s token create --ttl 30m` on the primary. Either way a person then
  holds a cluster credential: delete it from the shell history. Serendip
  sees the result at its next pass; a Node it can't match stays
  `Failed`, so remove it and adopt the machine through an invitation.

### Leaving: cordon, drain, remove

- **Cordon / uncordon** (`serendip node cordon|uncordon <id>`): no
  approval, audited.
- **Drain** (`serendip node drain <id>`) and **remove** (`serendip node
  remove <id> [--acknowledgeVolumes NAME ...]`) are approval requests:
  an Owner's are decided at once, an AI agent's wait for a person. The
  request's preview lists the pods, the volumes (an app's with its
  Component, Environment and last backup) and what happens to the
  control plane.
- **Refused:** removing the primary; removing a node that has a volume's
  only copy, until each is acknowledged by name (its data is lost). That's
  every local volume, and a replicated one with no other usable copy now.
- **Copies move first** (spec 032): with the replicated storage package, a
  drain or removal makes the node's copies on other nodes before it asks any
  pod to leave. `Drained` is `MovingCopies` meanwhile, with the volumes. It
  takes as long as copies keep being made, up to 12 hours, and stops after 10
  minutes without one.
  - **`CopiesRemain`:** it stopped. The message says which volume has no
    other copy, or what couldn't be moved. Bring back or add a node with
    room, then ask again. Don't delete the storage package's pods.
  - **The package's own helpers** (`csi-attacher`, `csi-provisioner`) are
    restarted on another node by the drain, as their budgets allow no eviction
    (RP-266).
  - **With nowhere to go,** a copy stays if the volume has another whole one.
    The volume then says "1 of 2" until a node can take the second.
- **A drain** evicts for up to 10 minutes and ends with the node still
  cordoned; `Drained` False names the pods that wouldn't leave.
- **A removal** drains, takes the node out of the cluster (a member
  leaves etcd with it), uninstalls K3s through its agent (and Cilium's
  leftovers), revokes its credential and ends `Removed`. The record stays
  for history; delete it afterwards like any resource.
- **What stays on its disk:** `/var/lib/longhorn`, with any copies that
  weren't moved (a dead machine's, or those acknowledged). Delete it by hand
  before the machine is used for something else.
- **Going down to one member:** a removal that leaves an even count of
  members makes the planner propose `PlanDown`. Remove members while
  both are up; the cluster stays on etcd at one member.

### Uninstalling by hand after a removal whose agent was silent

When the node's agent sent nothing for 90 s, a removal goes on without
the uninstall, and the Node's `Removed` condition says so. Before the
machine is used again, on it, as root:

```sh
/usr/local/bin/k3s-agent-uninstall.sh   # a worker; a member: k3s-uninstall.sh
rm -f /etc/cni/net.d/05-cilium.conflist /opt/cni/bin/cilium-cni /opt/cni/bin/loopback
systemctl disable --now serendip-agent
rm -rf /var/lib/serendip-agent /etc/systemd/system/serendip-agent.service /usr/local/bin/serendip-agent
reboot
```

The reboot clears Cilium's links, maps and rules ("Uninstalling K3s
with Cilium" above). The credential was already revoked, so the agent
stopped itself (exit status 3) if it came back.

### Health and alerts

- A Node is **Healthy** when its agent's heartbeat is under 90 s old
  and the cluster shows it Ready. A change logs `NodeUnhealthy` or
  `NodeRecovered`; after a `serendipd` restart there's a 90 s grace.
- **`AddressChanged`:** a machine the cluster reports not Ready, whose
  connected agent reports none of the addresses the cluster knows it
  by, reads `Healthy=False` with this reason, naming the old and the new
  address. A control-plane member's datastore won't start on a new
  address, so give the machine its old one back (a DHCP reservation or a
  static address; spec 031 T028 F9). Serendip doesn't move a member to
  a new address.
- **Alerts:** a `nodeHealth` rule (Alerts › Node health, or
  `/v1/alertrules` with no owner and no Environment) fires while a
  chosen Node, or any joined one, is unhealthy for the given minutes. It
  reads the Node store, so it works with observability off.
- `SettingsDrift` on a Node means its K3s settings differ from the
  cluster's; Serendip doesn't fix it.

### The bundled ingress controller (spec 037)

K3s ships Traefik as a bundled addon. Serendip doesn't use it (routes go
through the Gateway capability), and its CRD chart claims the Gateway
API definitions Serendip installs itself (bug #515; ADR 0011,
"Amendment"). New installs turn it off before K3s installs
(`bootstrap-agent.md`). A cluster set up before spec 037 still has it:

- **Found:** the primary Node's `BundledIngress` condition is True,
  naming what's left (HelmCharts `traefik`, `traefik-crd`, the
  Deployment, the Service, installer pods). The console shows it as a
  notice on the primary's page. A cluster without it says False.
- **The plan:** the planner proposes a topology plan with the goal
  `removeBundledIngress` and files its `apply` Approval; only a person
  decides it (`serendip plan list`, `serendip plan get <id>`, `serendip
  plan apply <id>`, the Nodes screen, or the MCP tools). The preview
  names each server that restarts, in order, and counts the Gateway API
  definitions kept. Its steps, each checked before the next:
  1. count the objects Serendip manages, the Gateway API definitions
     included (Traefik's own Deployment, Service and ServiceLB DaemonSet
     aren't Serendip's and aren't counted: they're what goes);
  2. `claimDefinitions`: every Gateway API CRD K3s's chart owns (or
     nobody owns) is marked `helm.sh/resource-policy: keep` and loses
     Helm's ownership marks, so the uninstall keeps it;
  3. `disableBundledIngress`, one step per control-plane member, the
     primary last: the agent writes
     `/etc/rancher/k3s/config.yaml.d/60-serendip-bundled-ingress.yaml`
     and restarts K3s (about a minute; workloads keep running; on the
     primary the Kubernetes API is down for that minute);
  4. compare with step 1 (a missing definition stops the plan);
  5. final check: K3s's uninstall of Traefik finished (it runs after
     the primary's restart; up to the step's limit), the definitions
     Serendip's alone, every member's settings the primary's.
- **What's deleted:** Traefik and its own `traefik.io` CRDs, with
  anything made from them (an IngressRoute someone wrote by hand).
  Nothing in Serendip uses them. Gateways and HTTPRoutes are kept. The
  plan takes no copy (RP-193): export what you made by hand first
  (`k3s kubectl get ingressroutes.traefik.io -A -o yaml`).
- **One plan at a time:** the runner starts a plan only when no other
  is Running, so an HA plan approved alongside waits.
- **After a failure, a new plan is proposed** while Traefik is still
  there (spec 037 plan Amendment 1): every step is safe to repeat, and
  the new plan waits for a person like the first. Fix what the failed
  step names first. It's not proposed while the cluster is changing,
  nor while a member is unhealthy.

**By hand, when the plan stopped.** The plan's message names the step
and the cluster's state. Every step is safe to repeat, so the usual way
on is to fix what the step names (a server that didn't come back: its
`journalctl -u k3s`) and apply the new plan the planner proposes; that
also keeps Serendip's record of each member's settings current. If a
server finishes on its own (its drop-in was written before a failed
restart, and a later restart reads it), Traefik goes without a plan.
To finish by hand instead, on the primary, as root:

```sh
# step 2, if it stopped there: claim the definitions K3s's chart owns, or nobody owns
for c in $(k3s kubectl get crd -o name | grep 'gateway.networking.k8s.io$'); do
  rel=$(k3s kubectl get $c -o jsonpath='{.metadata.annotations.meta\.helm\.sh/release-name}')
  case "$rel" in ''|traefik-crd) ;; *) echo "skipping $c: release $rel"; continue ;; esac
  k3s kubectl annotate $c helm.sh/resource-policy=keep meta.helm.sh/release-name- meta.helm.sh/release-namespace- --overwrite
  k3s kubectl label $c app.kubernetes.io/managed-by-
done
```

Then on each control-plane member not yet done, the primary last:

```sh
cat > /etc/rancher/k3s/config.yaml.d/60-serendip-bundled-ingress.yaml <<'YAML'
disable+:
  - traefik
YAML
systemctl restart k3s
k3s kubectl get nodes        # the machine Ready again before the next
```

Check, on the primary: `k3s kubectl -n kube-system get
helmchart,deploy,svc,pod | grep traefik` prints nothing (within a
minute or two), and `k3s kubectl get crd | grep gateway.networking`
lists the definitions as before. The primary's condition turns False at
the Node reconciler's next pass.
- **Recorded settings stay as before:** Serendip records a machine's
  K3s settings from its agent's operations (adopt, and this plan's
  step), so a machine changed by hand keeps its old record. A member
  may show `SettingsDrift`, and a later server join would copy the
  primary's old settings, Traefik on; the primary's condition would
  then turn True again and the planner propose the plan again (RP-193).
- **If a definition went missing** (step 4 stopped): the gateway
  provider puts the definitions back from its pin at its next
  re-ensure, and Serendip's Gateway and routes come back from their
  reconcilers. A route made by hand is gone unless exported.

**Putting Traefik back** (outside Serendip's support): on every
control-plane member, delete the drop-in and restart `k3s`, one at a
time. K3s re-installs its chart. If Serendip's Gateway API definitions
are already there, K3s's `traefik-crd` chart can't adopt them and its
installer crash-loops (the bug #515 case); Serendip doesn't fix that.
The primary's condition turns True and the planner proposes the
removal again; leave it unapproved.

### Losing the primary

The primary runs `serendipd`, its store and the platform services
(spec 031 Out 2, 3; RP-171):

- **Workloads on other nodes keep running.** With three members the
  Kubernetes API keeps answering through the other two; with one
  member (the primary) it's gone until the primary is back, though
  running pods keep serving.
- **Nothing can be managed**: no console, API, CLI or MCP, no joins,
  drains or removals, no alerts or notifications, no cost samples.
  Agents keep heartbeating and retrying, and catch up when it returns.
- **Platform services on it stop** (identity, secrets, observability,
  OpenChoreo's control plane): sign-in fails, and anything that needs
  them waits for the primary.
- **Back:** bring the primary up again. Promoting another node to
  primary isn't built (Out 7). If the primary is lost for good, recover
  onto a new machine from a platform backup ("Recovering from a lost
  machine", spec 038).

### Where to use it

- **API:** `/v1/nodes` (with `/cordon`, `/uncordon`, `/rejectJoin`,
  `/revokeCredential`), `/v1/joininvitations` (and `/revoke`),
  `/v1/topologyplans` (the HA, `PlanDown`, `removeBundledIngress` and
  `prepareReplicatedStorage` plans), `GET /v1/availability`, and `POST /v1/approvals`
  with the verbs `join`, `drain`, `remove`, `apply`. Authorization:
  `authorization.md` (spec 031 rows).
- **CLI and MCP:** `docs/cli-and-mcp.md` (`serendip node …`, `serendip
  node invite …`, `serendip plan …`, `serendip availability`). MCP reads
  nodes, invitations (never codes), plans and availability; its drains,
  removes and applies wait for a person.
- **Console:** Nodes (join requests, machines, availability,
  invitations, plans), a Node's and a plan's pages, and the node verbs
  on Approvals.

## Serendip's own backup (spec 038)

A platform backup (Azure has no analogue: it runs its own control plane; the
shapes come from Azure Backup) is one recovery point of everything an app's
backup doesn't hold. ADR 0032 has the decisions, `storage.md` "Platform
backups in a vault" how it's stored.

| Part | What | How it's copied |
|---|---|---|
| `secrets` | OpenBao's data: every Secret's value | its volume, with OpenBao stopped |
| `identity` | ThunderID's data: people, groups, passwords, sign-in clients, signing keys | its three volumes, with ThunderID stopped |
| `host` | the store (every resource, role assignment, Approval and the audit log), OpenBao's unseal key and root token, the secret `serendipd` signs in to ThunderID with (before backup format 4, the administrator's password), `serendipd`'s settings, each app's releases and a manifest | from `serendipd`'s machine, sent into a Job through the Kubernetes API |

- **Whole or failed.** The `host` part is written last, and its manifest
  names the other parts and every file's checksum. A backup without it isn't
  listed. A part that fails fails the backup by name (`PartUnsupported` when a
  provider can't hand over its state), and what was uploaded is deleted.
- **The parts agree.** Both services are stopped while the store is copied,
  so a restored store never names a Secret value or a person the backup
  lacks.
- **Not in it:** the cluster's own datastore, anything made in the cluster by
  hand with `kubectl`, logs, metrics and traces, images (apps built from
  source are built again, "After the resume" below), apps' volumes (their own
  backups, `storage.md`), and the kubeconfig and the service's unit file on
  the machine.

### The stop

Each platform backup stops sign-in and Secrets: nobody can sign in, and no
Secret can be read or written, for **about 12 seconds** on kind (11.0 s median,
12.7 s worst, T007) plus the copy. On the L480 it was 10 s, and the whole
backup took 51 s (spec 038 T019,
`profiles/edge-1/bench/results/2026-12-22-spec038-l480/`). Running apps keep serving: they hold their
Secrets already. Nothing is uploaded during the stop.

- The limit is **2 minutes.** Then the backup fails and both services start
  again.
- The stop is recorded on the backup before it happens, as an Approval decided
  by policy. Every start of `serendipd` and every reconcile pass starts the
  services again if a stop was left with no copy under way (a killed
  `serendipd`). While `serendipd` is down, nothing starts them (RP-282).
- The console shows the last stop measured here before the schedule is turned
  on. Choose a quiet time.

### Setting it up

Only an Owner at `/` sets it up, runs it or deletes a backup, and only a
person (an AI assistant reads the status, nothing else).

1. A backup vault, as for apps (`storage.md`, "Backup vaults"), with its key
   saved and confirmed. It may be the apps' vault.
2. The policy: `serendip platform-backup policy set --policy @policy.json`,
   with `{"spec": {"vault": "<vault ID>", "schedule": {"frequency":
   "daily", "at": "03:00", "timeZone": "UTC"}, "keep": 7}}`. Daily at 03:00,
   keeping 7, is recommended. It's off until saved. A vault made a moment
   ago answers 409 until its first check ends: try again.
3. **The recovery kit:** `serendip platform-backup kit create > kit.txt`. It
   holds where the vault is (endpoint, bucket, prefix, region, CA), its two
   store keys, its encryption key and this install's ID: everything a
   restore needs. It's shown only in that answer. **Whoever has it and can
   reach the vault can read every Secret and sign in as anyone** (RP-281).
   Keep it offline, away from the cluster, such as printed and in a safe, or
   in a password manager no one shares.
4. Confirm it: `serendip platform-backup kit confirm --lastCharacters
   <the kit's check code, its last characters, hyphen included>`. No
   platform backup runs before that.
5. Check one now: `serendip platform-backup run`, then `serendip
   platform-backup list`.

Making the kit needs the right to read the values of the vault's three
Secrets, too. If the vault, its endpoint or one of its keys changes, the
saved kit no longer opens the backups: the status says `RecoveryKitOutOfDate`
and backups go on; make and confirm a new kit. Changing the policy's vault
drops the saved kit, so nothing runs until one for the new vault is
confirmed.

### Health, alerts and retention

`GET /v1/availability` has `platformBackup`, and the policy's Ready Condition
says the same:

| Status | Reason | Meaning |
|---|---|---|
| True | `BackedUp` | the last one was good, and none is overdue |
| Unknown | `NeverBackedUp` | never backed up, or no policy |
| Unknown | `NoSchedule` | good backups exist, but nothing makes new ones |
| False | `LastBackupFailed` | the newest one failed; the message names the part |
| False | `BackupOverdue` | none began within an hour of its time |
| False | `RecoveryKitNotSaved` | nobody confirmed the kit |
| False | `RecoveryKitOutOfDate` | the saved kit no longer opens the backups |
| False | `VaultNotFound` | the policy's vault was deleted |
| False | `TakenOver` | an install restored from this one's backup uses the vault now ("If the old machine comes back") |

A `platformBackupHealth` alert rule (platform-wide, like `nodeHealth`) fires
while it's False. Retention keeps the newest `keep` good backups: an older one
is deleted from the vault under an Approval decided by policy, audited, and
only after a newer good one.

### Where to use it

- **API:** `/v1/platformbackup/policy` (with `/kit` and `/confirmkit`),
  `/v1/platformbackup/backups`, `GET /v1/availability`; after a restore,
  `/v1/platform/restore` (with `/resume` and `/approvals/{id}/cancel`).
  Authorization: `authorization.md`, "Platform backups".
- **CLI and MCP:** `serendip platform-backup …` and `serendip
  platform-restore …` (`docs/cli-and-mcp.md`). MCP reads the policy, the
  backups and the review only.
- **Console:** Backup (`/backup`), one backup's
  page, and, after a restore, the paused banner and the review
  (`/backup/restore`).
- **The restore itself** runs through the setup wizard (spec 033: `POST
  /v1/setup/restore/look`, `POST /v1/setup/restore`, `GET
  /v1/setup/restore`, with the setup code) on a new install, or as
  `serendipd restore`, on the machine with `serendipd` stopped (ADR 0032, as
  amended).

## Recovering from a lost machine (specs 032 and 038)

For when the machine running `serendipd`, its disk or the whole cluster is
lost. Everything comes back from the recovery kit: the same people with the
same passwords and roles, every Secret, every Project and app, the audit log,
and each app's volume from its own backups. What changed after the backup
was made is lost, and what was removed after it comes back.

**Before it happens, keep somewhere other than the cluster:** the recovery
kit (above). Without it nothing can be read, by anyone. If there's no
platform backup, see "Without a platform backup" at the end.

### 1. A new machine

1. Make the new cluster as for a new install, on the same or other hardware.
   The simplest is "Installing" above: one command installs K3s and a
   `serendipd` that waits for setup, and prints the setup code. Otherwise
   `serendip-agent bootstrap` (`bootstrap-agent.md`). Its machines' names
   and addresses may differ.
2. Without `install.sh`, put `serendipd` on the machine, of the same version
   as the lost one or newer, and `helm` on the `PATH`. For the wizard (2a
   below), start it: a new install waits for setup. For the command (2b), don't start it, or stop it;
   one that started already is fine as long as it holds no Project.
3. Copy the recovery kit to the machine, say `kit.txt`, readable by you only.
4. **Make sure the lost machine stays off.** If it may come back, see "If the
   old machine comes back".

### 2. The restore

**2a. Through the setup wizard** (spec 033). Open the console's `/setup`,
give the setup code that `install.sh` printed (or `<store>.setup-code`), and
choose "Restore from a backup". Give the recovery kit: the wizard
shows the backups, the chosen one and, if it can't be restored here, why,
with the same checks as the command below. It asks for the word `restore`,
then shows the six steps as they run. The setup state is `restoring` until it
ends. Through the API: `POST /v1/setup/restore/look` with `{"kit": "<the
kit's text>"}` writes nothing; `POST /v1/setup/restore` with `{"kit": …,
"backup": "<id; leave out for the newest>", "confirm": "restore"}` starts it
(202); `GET /v1/setup/restore` gives the steps. The kit goes in the body only
(a query string is refused), is kept in memory for the restore only, and is
never logged. From a terminal, with the code in `SERENDIP_SETUP_CODE` or
`--code-file <store>.setup-code`: `serendip setup restore look --kit kit.txt`,
`serendip setup restore run --kit kit.txt [--backup <id>] --confirm restore`,
then `serendip setup restore status`.

- **When it ends,** the store is in place under the running `serendipd`,
  which logs why and exits with code 75. An install made by `install.sh`
  restarts on its own; started any other way, start `serendipd` again. It
  starts paused (step 3, item 4 on).
- **Cut short?** `serendipd` starts anyway, with the setup state
  `restoring`: the wizard says a restore was cut short and asks for the kit
  to go on from the step it reached.

**2b. On the machine, with `serendipd` stopped.** Run it as the user `serendipd` runs as, with `serendipd`'s own
kubeconfig for the new cluster, its
store's path and the Secrets service's keys' path (the defaults are `serendip.db` in the current
folder and `/var/lib/serendip/secrets/openbao-init.json`, or
`SERENDIP_DB_PATH` and `SERENDIP_OPENBAO_CREDENTIALS_PATH` when set). An
install made by `install.sh` has that kubeconfig from its first start
(`/var/lib/serendip/kubeconfig`). Otherwise make it first, as root on K3s; with
another one the restore works, and says it isn't Serendip's own:

```
serendipd cluster-identity ensure --admin-kubeconfig /etc/rancher/k3s/k3s.yaml \
  --kubeconfig ~/.serendip/kubeconfig --owner <serendipd's user>
serendipd restore --kit kit.txt \
  --kubeconfig ~/.serendip/kubeconfig \
  --db ~/.serendip/serendip.db \
  --credentials ~/.serendip/secrets/openbao-init.json
```

1. **It looks first, and writes nothing:** it opens the vault with the kit,
   lists the platform backups and shows the newest (or `--backup <id>`): its
   time, the versions that made it and its parts. A wrong key says so
   (`another encryption key`), and so do wrong store keys.
2. **It refuses,** writing nothing, if the store here holds a Project, if a
   `serendipd` is running on it, if the backup comes from a newer Serendip
   (store schema, backup format, OpenBao or ThunderID), or if another install
   has taken the vault already. A backup from an older Serendip is brought up
   to date.
3. **It asks** for the word `restore` (`--yes` skips this, for scripts).
4. Then six steps, each printed: fetch the files and check every checksum;
   fill the Secrets service's volume and write its keys; write Serendip's
   own sign-in credential, install sign-in with nothing running and fill its
   volumes; prepare the store (migrations, a new install ID, paused, the old
   cluster's claims dropped); take the vault's mark for the new install;
   **move the store into place, last.**

- **Cut short?** Run the same command again: it goes on from the step it
  reached (a journal, `<store>.restore.json`). While it's unfinished,
  `serendipd` starts only on an install that waits for setup (the wizard then
  goes on with it), and refuses to start on any other. What was there before
  is moved aside, never deleted.
- **When it ends** it prints the new install's ID and puts the backup's
  `serendipd` settings in place (step 3), saying by name how they differ
  from this machine's.

### 3. Settings, then the start

Both forms of the restore handle the backup's settings the same way:

- **With `SERENDIP_SETTINGS_FILE` set** (an install made by `install.sh`
  sets it to `/etc/serendip/serendipd.env`), the backup's settings are
  merged into that file: lines for settings that belong to a machine (below)
  keep this machine's values, every other line the backup sets takes the
  backup's value, and the backup's settings the file didn't have are added
  at its end (a machine's commented out). The file as it was is kept as
  `<file>.before-restore`. Only item 2 below is left before the start.
- **Otherwise** they're written to `restored-settings.env` beside the store:

1. Open `restored-settings.env`. It holds secrets: keep it private. Settings
   that belong to a machine (`…_PATH`, `…_ADDR`, `…_HOST`, `…_KUBECONFIG`,
   `…_URL`, `…_ISSUER`, `…_ORIGIN`, …) are commented out: set them for this
   one. Keep the rest.
2. **Keep `SERENDIP_API_KEYS` as it was** if scripts or agents used API keys.
   At the resume, a key that's no longer configured loses its role
   assignments.
3. Put them where `serendipd`'s service takes its environment from (its unit
   file isn't Serendip's and isn't restored), and start `serendipd`.
4. It logs `PAUSED: restored from platform backup …` and starts the platform's
   services: storage, gateway, the application platform, Secrets and sign-in.
   **Nothing else runs:** nothing is deployed, deleted, backed up, expired or
   sent. The API answers reads and refuses every other write with 409
   `paused`, audited. A restart stays paused. Each app reads "Restored, not
   running yet" (Ready `Unknown`, reason `RestoredFrom`) until it runs on the
   new cluster after the resume.
5. Sign in as before (`serendip login`, or the console): the same people,
   passwords and roles. The console shows a banner on every page.

### 4. The review

`serendip platform-restore review`, or the console's Restore review page
(the banner's "Review the restore"). Only an Owner at `/` acts on it; a Reader at `/` may read it.

- **What the backup can't know:** access removed, keys revoked and Secrets
  changed after the backup's time are back as they were. So are people:
  someone removed or blocked since may be back, with the password they had
  then. Check them now, and remove or block again who and what was (RP-285).
- **Approvals approved but not run.** They run at the resume. Cancel one that
  shouldn't: `serendip platform-restore cancel-approval <id>`.
- **Machines of the old cluster:** marked `Removed`, reason `LostInRestore`.
  Their credentials and invitations are revoked; join the new machines again.
- **What ended:** node operations, plans, backups and restores that were under
  way are `Failed`, reason `LostInRestore`.
- **Images:** each app built from source whose image was in the old cluster,
  with the commit it's built again at. A rebuilt image isn't byte for byte
  the old one, since its base image may have moved.
- **Missing releases:** a Deployment pinned to a release the backup doesn't
  hold waits, naming it.
- **Volumes:** each app's volume with its last good backup and a choice:
  - `restore` a backup (the default when there is one);
  - `empty`, to start on new, empty storage (never preselected);
  - `later`, to leave the app waiting with its data missing.
  A volume with no backup must be named.

### 5. The resume

```
serendip platform-restore resume --version <the review's version> \
  --volumes '{"<volume ID>": {"choice": "empty"}}'
```

The version is the review's, so nobody resumes on a list that has changed
since. A volume left out restores its last good backup. It's audited, then
everything starts: the reconcile loops, alerts, schedules, the agent channel,
and the Approvals left approved.

### 6. After the resume

- **Apps come back by ordinary reconciling.** Each Component's releases are
  put back first, with their names, so a pinned Deployment runs its own and
  a rollback finds its history.
- **Volumes:** each choice is carried out once Serendip sees the old storage
  is gone. Storage that came back with the cluster keeps its data, and the
  choice is dropped. A restored volume is filled before its app starts on it.
- **Apps built from source** wait for their image: each missing image is
  built again at its own commit (`system:auto-build`), then its Deployments
  start. One whose repository or commit is gone is `Lost`: the review and the
  Component's `Built` Condition name the repository, branch and commit
  (RP-276). Build it again from another commit.
- **Join** the other machines again (`serendip node invite`).
- **Make a new recovery kit** (`kit create`, then `kit confirm`): the kit
  you used names the old install, so the health says `RecoveryKitOutOfDate`
  until then. The schedule goes on, into the new install's folder in the
  vault; run one now to have a backup of the restored install.

### If the old machine comes back

The restore took the vault's mark (`platform/owner.json`) for the new install.
An old install that starts again reads it before each write to the vault and,
seeing another install's mark, writes nothing there: no app backups, restores
or deletes, no platform backups. It says `TakenOver` on the vault and the
platform backup's health (RP-280).

It doesn't stop anything else (RP-284): its own cluster, apps and
notifications carry on, and if it can't reach the vault it doesn't know it
was replaced. Turn it off, or wipe it, before it runs again.

### Without a platform backup

With only apps' backups (spec 032), start from an empty Serendip: people,
Secrets, Projects and role assignments are made again by hand. You need the
vault's endpoint, bucket, prefix and region, its two store keys and its
encryption key. A backup holds an app's files and the names of what they
belonged to, not its settings, image or Secrets' values.

1. Install Serendip on the new cluster.
2. Make three Secrets with the two store keys and the encryption key as
   values (role Secrets Officer).
3. Make a vault with the same endpoint, bucket, prefix and region, naming
   them (`encryptionKeySecretId` is the encryption key's). Confirm the key:
   `serendip backup vault confirm-key <vault> --lastCharacters …`
4. Look: `serendip backup vault search <vault>`, then `serendip backup vault
   get <vault>`. `status.search` lists each volume by its old names, with its
   backups. `WrongKey` means another key.
5. Make the Project, Environment, app and Component, with the same volume
   name and path. **Don't deploy it yet:** a deployed app gets a new, empty
   volume.
6. Record the backups in the Project: `serendip backup vault search <vault>
   --project <project>`. Leave out other apps' with `--volumes`, since
   everyone who may read the Project sees what's recorded there.
7. Restore: `serendip backup restore <backup> --component <component>
   --environment <environment>`. The volume is filled, then the app starts on
   it. You can deploy at once: the app waits for its files.
8. Make the backup policies again.

In the console, steps 4 and 6 are on the vault's page, under "What's in the
vault". **Only one Serendip may use a vault's prefix at a time:** if the old
install may come back, give the new one another prefix (RP-256). Checked on
kind (`specs/032-storage/testdata/t014-live.py`).

## SLOs and error budgets

SLO/SLI/error-budget/burn-rate are first-class Serendip concepts, not just a
Grafana dashboard convention:

```
Application
├── SLO (e.g. 99.95%)
├── SLI
├── Error Budget
├── Burn Rate
└── SLO Alerts
```

The observability backend (`capability-model.md`) may *visualize* these
(e.g. via Grafana-style dashboards), but Serendip owns the semantics —
computing burn rate and firing SLO alerts is not delegated to the backend
provider.

## Change intelligence

Serendip tracks changes as first-class events and correlates them against
degradation:

```
Change (deployment, config, Terraform/Crossplane, Helm, Kubernetes,
        secret rotation, infra change)
  → Metric degradation
  → Alert
  → Incident
```

This is powered by the resource graph (`resource-model.md`): an Incident on
a Component can be correlated against the most recent Change on that
Component or its dependencies (e.g. "the strongest correlation is a
PostgreSQL connection-saturation event that began 4 minutes after
deployment #184").

## Runbooks

A Runbook is a structured, referenceable remediation procedure:

```yaml
Alert: PostgreSQL connections > 90%
Runbook:
  1. Inspect connection pool
  2. Check recent deployments
  3. Check DB CPU
  4. Check long-running queries
  5. Scale pool if approved
```

AI recommendations reference Runbook steps rather than inventing arbitrary
actions — this keeps recommendations auditable and keeps the
severity-based autonomy matrix (`ai-operations.md`) meaningful.

Not built yet: a post-GA epic (PRD, "After v1 GA"). It includes
read-only diagnostic runbooks, pre-approved scripts an investigation may
ask Serendip to run; an AI never writes or runs a script of its own
(constitution 5).

## Resource / service graph

Incident diagnosis depends on the same resource graph defined in
`resource-model.md` (`depends-on` / `runs-on` edges). Example:

```
Internet → Gateway → Frontend → API → {Redis, PostgreSQL} → Kubernetes → Node
```

When the API degrades, the graph is what lets diagnosis walk from symptom to
probable cause instead of surfacing an undifferentiated pile of alerts.

## Ticketing / ITSM

Incidents (operational, Serendip-native) and Tickets (ITSM, e.g. a customer
support request) overlap but are not the same resource. Native Incidents are
always available; ITSM systems (ServiceNow, Jira, Zammad, GLPI) are optional
providers for the Ticketing capability (`capability-model.md`) that
Serendip correlates against, rather than replaces.

## Open questions

- On-call scheduling/paging is explicitly deferred — the source material
  marks it "integrate/provider initially," not a native capability for v1.
- Security posture, vulnerability scanning, status pages, and synthetic
  monitoring are all marked "later" in the source discussion — not
  scoped for v1, not designed yet. (Cost/FinOps was too; spec 030 built
  it, "Cost and delivery insights" above.)
