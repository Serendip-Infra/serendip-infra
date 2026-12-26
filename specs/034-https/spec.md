# Spec 034: HTTPS

Status: Approved, 2026-12-24. The user bought `serendipinfra.com` for the
live run (open question 3); the recommendation taken on the others.

Epic: #75 (opened 2026-11-14 as a placeholder; its body is rewritten when the
tasks are approved).

Azure analogue: App Service and Container Apps **custom domains with
certificate bindings** (a hostname bound to a certificate, a managed
certificate renewed for you, or your own imported one), and **Key Vault
certificates** with an issuer policy (self-signed, a public CA, or imported)
and lifetime actions (renew N days before expiry, then notify). Azure has no
equivalent of the internal CA for a laptop on a LAN; Azure Stack Hub and
Azure Local come closest: they ask for the operator's own certificates for
their public endpoints and an external DNS zone at deployment time.

## Problem

Everything a person or a machine reaches from outside the node is plain HTTP
today:

1. **The console and the API.** `serendipd` listens on `127.0.0.1:8088`.
   Another machine reaches it only through an SSH tunnel (`operations.md`,
   the install's last lines). Over plain HTTP from another host, browsers
   refuse OIDC and the session cookie can't be `Secure` (ADR 0013,
   `identity.md` "Limits").
2. **Sign-in.** The identity provider's endpoints are on the gateway as
   `http://identity.<host>:30080`, so passwords and tokens cross the LAN in
   clear once anyone uses them off the node.
3. **Apps.** A Component's exposed port is
   `http://<env>-<org>.<host>:30080/<component>-<port>`: HTTP only, an odd
   port, and with the default host `localhost` it works only on the node
   (`gateway.md`, "Exposure and addressing").
4. **The agent channel** (spec 031) serves the install script, the agent's
   binaries, invitation codes, node credentials and join tokens over HTTP
   on the LAN (RP-170, RP-175, RP-179).

Behind all four is the question the epic names: **where do trusted names
come from on an edge-1 laptop?** A laptop on a home or office LAN has no
public DNS name, often no domain, and an address DHCP may change. Public CAs
issue only for names in public DNS. A private CA works anywhere but every
client has to trust it.

Earlier specs left these here: RP-170 and RP-175 (TLS on the agent channel),
RP-208 (the internal CA, revisit with this spec), RP-294 (`GET /v1/setup`'s
build stamp, revisit when `serendipd` listens beyond loopback), ADR 0013
("HTTPS lands": the `Secure` cookie), `identity.md` (registering the
console's URIs itself), ADR 0011 and spec 037 (serving on ports 80/443).

## Scope

### In

**Names (the platform domain).**

1. **One platform domain per install**, from which every name is made:
   the console and API, sign-in, the agent channel, and each Environment's
   apps (a wildcard under it). Azure analogue: an App Service Environment's
   or Container Apps environment's default domain plus custom domain.
2. **Where the domain comes from**, each offered with what it needs and
   what it costs, the recommended one labelled (PRD, "Setup wizard
   philosophy"):
   - **Your own domain** (recommended for anything long-lived): a name the
     operator controls, with a wildcard DNS record pointing at the node,
     made by the operator in their DNS. Serendip says exactly which records
     to create and checks that they resolve.
   - **A name from the node's address** with a public wildcard-DNS service
     (`<address>.sslip.io` style), for a LAN with no domain. It needs
     internet DNS, it puts the LAN address into public DNS queries, and it
     changes when the address changes. Serendip says all three plainly.
   - **`localhost` only**, as today: nothing leaves the node. The default
     for an install that hasn't chosen.
3. **Changing the domain later** (an address that moved, a domain bought
   later). Every name, certificate, URL and sign-in registration follows;
   Serendip reports what changed and what clients must update.

**Certificates (the Certificates capability, its first real use for
people).**

4. **Three ways to get certificates**, chosen per install, with the same
   recommended/alternative presentation:
   - **Serendip's own CA** (the default when there's no domain to prove):
     the internal CA spec 036 created for OpenBao issues the platform's
     certificates. Works offline, on any name. Every client has to trust
     the CA once: Serendip offers the CA certificate for download with
     instructions per OS (Windows, macOS, Linux, Android, iOS) and a
     fingerprint to compare.
   - **A public ACME CA** (Let's Encrypt by default; any ACME directory),
     proving control of the domain through DNS, so it works for a laptop
     whose name points at a private address. Needs a token for the
     operator's DNS provider, stored as a Secret. Recommended with "your
     own domain".
   - **Your own certificate** (bring your own): a certificate and key, or
     a wildcard, uploaded by the operator; Serendip warns before it
     expires and doesn't renew it.
5. **Renewal without anyone acting**, for the first two: renewed well
   before expiry, the new certificate served without a restart and without
   dropping sessions. A failed renewal is visible (below) and retried.
6. **Status everyone can read** (Key Vault's certificate view): for each
   certificate the platform serves: its names, issuer, not-before and
   not-after, when it renews next, and a condition (`Ready`, `Renewing`,
   `RenewalFailed`, `Expiring`, `Expired`) with the reason. Expiry and
   failed renewals raise an event, so the alert rules of spec 024 can
   notify on them.

**HTTPS on every outside-facing endpoint.**

7. **The console and the API** at `https://<console name>/`, from another
   machine on the LAN, with no SSH tunnel and no port in the URL. The
   session cookie is `Secure`; the console's sign-in addresses are
   registered with the identity provider by Serendip itself, replacing the
   manual step in `identity.md`.
8. **Sign-in** at `https://<identity name>/`. The issuer becomes the https
   URL; Serendip, the CLI and the console follow it.
9. **Apps** at `https://<env>-<org>.<domain>/<component>-<port>` on port
   443, under each Environment's wildcard certificate. Port 80 redirects to
   443. The `localhost` choice keeps today's URLs.
10. **The agent channel over TLS.** A new machine's install command carries
    what it needs to trust the channel before it has anything else (the
    CA's fingerprint, as kubeadm's join does), so the script, the binaries,
    the code and the tokens are never readable or changeable on the path.
    Agents joined before this spec move to TLS without being joined again.
11. **On the node itself, `http://127.0.0.1:8088` keeps working** for the
    setup code, `serendipd restore` and recovery when names or certificates
    are broken. It's never offered to other machines.
12. **The CLI and MCP** use the https address; with Serendip's own CA they
    trust it by its fingerprint, confirmed once at `serendip login` (as SSH
    does), never by turning verification off.

**Setup, upgrade, backup.**

13. **The setup wizard (spec 033) gains a page** for the domain and the
    certificate source, each choice with its default and alternatives, its
    checks (the DNS records resolve, the ACME account and DNS token work)
    before anything is applied, and a review step.
14. **An install from before this spec keeps working unchanged** (HTTP,
    `localhost`, the SSH tunnel) until an administrator chooses a domain
    and a certificate source, through the API, CLI, console or MCP.
15. **Serendip's own backup (spec 038) carries** the domain, the
    certificate source, uploaded certificates and keys, the ACME account
    and DNS token, and the internal CA, so a restored install serves the
    same names under a CA clients already trust.

**Reporting (constitution 6).**

16. **One name, one node.** The names point at one node's address. With
    more nodes, Serendip says plainly that HTTPS endpoints have no failover
    when that node is down; it doesn't imply otherwise.

### Out

- **Custom domains per Component** (an app at `shop.example.com` with its
  own certificate, App Service's custom domain binding). Apps get names
  under the platform domain only. A later spec (open question 1).
- **Certificates for workloads to use** (Key Vault certificates that an app
  fetches, mTLS between services, encrypting pod-to-pod traffic). Spec 036
  covered workload identity; in-cluster encryption is Cilium's (a later
  decision).
- **Making DNS records.** Serendip tells the operator what to create and
  checks it; it doesn't write to the DNS provider beyond ACME's challenge
  records (no external-dns). Serendip doesn't run a DNS server
  (constitution 10).
- **ACME over HTTP** (the HTTP-01 challenge): it needs the node reachable
  from the internet on port 80, which an edge-1 laptop isn't. DNS only.
- **Reaching the platform from the internet** (port forwarding, tunnels
  such as Cloudflare Tunnel, a public load balancer): the operator's
  network choice, not this spec's.
- **Tailscale certificates** (`*.ts.net`): one name per machine and no
  wildcard, so they cover the console but not apps. Noted in
  `docs/build-vs-adopt.md` as considered; an operator can still bring one
  as their own certificate.
- **Replacing the internal CA's key**, or keeping the CA outside the
  cluster (RP-208 stays accepted; revisited after GA).
- **Revocation** (CRL, OCSP) and HSTS preload.
- **High availability of the endpoints** (a virtual IP or DNS across
  nodes): with the Node pools spec or later.
- **Serendip Cloud.** SaaS is deferred, not ruled out.

## Affected resources and capabilities

- **Capabilities:** Certificates (cert-manager, its first use beyond
  OpenBao), Gateway (HTTPS listeners, ports 80/443), Identity (the https
  issuer and the console's registered addresses), Secrets (the DNS token,
  the uploaded keys, the ACME account key), Compute (the agent channel).
- **Resources:**
  - a new platform setting: the domain and how it was chosen, and the
    certificate source with its settings (one per install, like spec 033's
    setup record);
  - a read-only view of the certificates the platform serves, with status
    and conditions;
  - an uploaded certificate (bring your own): created, replaced, removed;
  - Invitations (spec 031) carry the channel's fingerprint;
  - Components' and Environments' reported URLs become https.
- **Interfaces:** API, CLI, console, MCP for all of the above
  (constitution 7); the setup wizard's new page; `install.sh`'s last
  lines.
- **Docs:** `gateway.md`, `identity.md`, `operations.md`, `secrets.md`,
  `deployment-profiles.md`, `capability-model.md`, an ADR (the
  naming and certificate model), `docs/build-vs-adopt.md`,
  `docs/risk-register.md`.

## Acceptance criteria

Each is checked on kind unless it says otherwise; "on the L480" means the
real node.

1. **Setup with a domain name from the address and Serendip's CA:** a new
   install, through the wizard, ends with the console at
   `https://<console name>/` on another machine on the LAN, once that
   machine trusts the downloaded CA. No SSH tunnel; the browser shows no
   warning. (On the L480, from the desktop.)
2. **Setup with your own domain and ACME:** with a wildcard record and a
   DNS token, certificates come from an ACME CA through DNS, and the
   console, sign-in and an app load with no CA installed on the client.
   (Against a test ACME CA; live against Let's Encrypt's staging, then
   production, on the user's domain: open question 3.)
3. **Bring your own certificate:** an uploaded wildcard certificate and key
   are served; a certificate that doesn't match the domain, a key that
   doesn't match the certificate, or an expired one is refused with the
   reason, and nothing changes.
4. **The wizard checks before it applies:** a DNS record that doesn't
   resolve to the node, a wrong DNS token, or an unreachable ACME directory
   is reported on the page, before anything is changed.
5. **Sign-in over HTTPS:** the console, the CLI and MCP sign in through
   the https issuer; the session cookie is `Secure`; the console's
   addresses are registered with the identity provider by Serendip, with no
   manual step.
6. **Apps over HTTPS:** an exposed Component answers at its https URL on
   port 443 with a valid certificate; `http://` on port 80 redirects to it;
   its reported URL is the https one.
7. **Renewal:** a certificate renewed (forced, with a short lifetime) is
   served by the console, sign-in and apps within the documented bound,
   with no restart and no signed-in session lost.
8. **Status and alerts:** every served certificate shows its names,
   issuer, dates and condition through API, CLI, console and MCP; a failed
   renewal and a certificate near expiry show a condition and raise an
   event an alert rule can notify on.
9. **The agent channel over TLS:** a new machine joins with the printed
   command and trusts the channel by its fingerprint; a channel answering
   with another certificate is refused before anything is downloaded or
   any code sent. (On Google Cloud VMs or the desktop VMs, as spec 031.)
10. **Agents joined before move over:** an agent already joined over HTTP
    moves to TLS after the upgrade, without a new invitation, and its Node
    stays healthy. (On the L480.)
11. **An old install isn't changed by the upgrade:** after upgrading, an
    install with no domain chosen serves exactly as before (HTTP,
    `localhost`, the tunnel), and choosing a domain later through the API
    gives the same result as the wizard.
12. **Changing the domain:** from one domain to another (an address name
    to your own domain), every certificate, URL and sign-in registration
    follows; signed-in people sign in again once; Serendip lists what
    clients must update (the CA, the CLI's address, agents).
13. **Loopback recovery:** with a broken certificate (expired, wrong name),
    `http://127.0.0.1:8088` on the node still serves the API and the
    console; from another machine, it isn't reachable.
14. **Backup and restore:** a restore onto a new machine (spec 038's
    restore) serves the same names with a certificate from the same CA,
    and a client that trusted it before is still satisfied.
15. **The CLI trusts by fingerprint:** with Serendip's CA, `serendip login`
    shows the fingerprint once and pins it; a different certificate on the
    same address later is refused with a clear message. No command or flag
    turns verification off silently.
16. **Interfaces and audit:** every change (domain, certificate source,
    upload, removal) is possible through API, CLI, console and MCP, each
    under RBAC (Owner/Contributor at `/`; readers see status only), and
    each is an audit record with actor, diff and interface. Secrets (keys,
    tokens) never appear in an answer, a log or an audit diff.
17. **Honest reporting:** on more than one node, the API and console say
    the HTTPS endpoints depend on one node; with the address-based name,
    they say it depends on public DNS and changes with the address.
18. **Footprint (constitution 4):** idle memory and CPU of the control
    plane and the cluster, before and after turning HTTPS on, measured on
    the L480 and recorded; any increase over 10 MiB or 1% CPU gets an RP
    entry.

## Open questions (each with the recommendation)

1. **Custom domains per Component** (an app on its own name with its own
   certificate). Recommendation: **out**, a later spec. The platform domain
   covers v1's need (HTTPS everywhere); per-Component names touch the
   Component model, OpenChoreo's routes and validation of ownership.
2. **The default certificate source when the operator picks nothing.**
   Recommendation: **Serendip's own CA** with the address-based name, shown
   as "works now, every client trusts the CA once"; your own domain with
   ACME shown as recommended for long-lived installs. An install never
   turns HTTPS on by itself after an upgrade (criterion 11).
3. **Testing ACME without a public domain.** **Decided (the user,
   2026-12-24): the user buys a domain**, on Cloudflare, for the live run.
   Automated checks still run against a test ACME CA with a local DNS
   server on kind; criterion 2 also runs live against Let's Encrypt's
   staging, then production. The records point at private addresses only
   and DNS-01 opens no inbound port, so this exposes nothing to the
   internet; what becomes public is the domain's names in DNS and
   certificate transparency logs (a wildcard hides each app's name), and
   the LAN address in DNS. The Cloudflare token is scoped to DNS edit on
   that one zone. Routers or resolvers with DNS-rebinding protection may
   drop public names that resolve to private addresses; the wizard's DNS
   check reports it (criterion 4) and the docs say how to allow the domain.
4. **Which DNS providers for ACME.** Recommendation: cert-manager's
   built-in DNS solvers only (no extra webhooks), with Cloudflare tested
   live and the others offered as "supported, not tested here". The plan
   names the list.
5. **Where the console's HTTPS is served** (by `serendipd` on the host, or
   through the gateway on 443 with `serendipd` behind it). Recommendation:
   the plan decides after a spike, with the constraint that one port 443
   serves console, sign-in and apps and that loopback HTTP stays.
