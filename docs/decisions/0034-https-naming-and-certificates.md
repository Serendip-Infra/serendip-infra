# ADR 0034: One platform domain: the console passed through at its apex, a wildcard for the rest, and an agent channel always on TLS

Status: Accepted
Date: 2026-12-24 (spec 034 T005)

## Context

Until spec 034 everything Serendip serves is plain HTTP: the console on
`http://127.0.0.1:8088`, sign-in and apps through the gateway's NodePort
30080 under `*.localhost`, and the agent channel, which carries join codes
and node credentials in clear (RP-170, RP-175, RP-179). Reaching the
console from another machine meant a tunnel, and turning on an https issuer
was a manual step in `identity.md`. The target is a laptop on a home or
office network with **nothing reachable from the internet** ("Network
safety", below), which rules out the usual way of getting certificates
(ACME over HTTP).

Six choices need a record:
- the names the platform answers on;
- where certificates come from;
- who terminates TLS for which name;
- how the agent channel gets TLS;
- how the setting is held and applied;
- how clients come to trust an internal CA.

Three upstream facts were unconfirmed when the plan was written. Four
spikes on a throwaway kind cluster checked them (T001–T004, evidence in
`specs/034-https/testdata/`).

## Decision

### One platform domain `D`, from one of three sources

- The console and API answer at `D` itself, sign-in at `identity.D`, and
  apps at `<env>-<org>.D`. Nothing else is published. (Since spec 035 T040
  each app also has a name of its own, `<environment>-<app>-<project>.D`, still one
  label under `D`.)
- **Domain sources:** `localhost` (today's behaviour, the value for every
  install until someone chooses), `addressName` (`<a-b-c-d>.sslip.io`, a
  name for an address of the primary Node, with no domain to buy), and
  `ownDomain` (any name the operator controls; the live run uses
  `lab.serendipinfra.com`).
- The operator makes two records, `D` and `*.D`, pointing at an address of
  the primary Node (a LAN or a Tailscale address). Serendip shows them and
  **checks** them against every address of the primary Node, and reads `D`'s
  CAA records. It never writes DNS.

### Certificates from one of three sources, with cert-manager doing the work

- `internalCA`: spec 036's `serendip-internal-ca` (ADR 0030), unchanged.
- `acme`: an ACME Issuer with a **DNS-01** solver from cert-manager 1.21.2's
  built-in list, Let's Encrypt staging first, then production. DNS-01 needs
  only outbound calls, so it works on a machine nothing can reach. T003
  issued `*.t034.test` and `t034.test` through RFC2136 on Pebble and BIND
  (`t003-issued.txt`). It also showed how a failure surfaces: a refused
  order fails the Certificate, but a wrong DNS token never does. The renewal
  stays `Issuing` with a `pending` Challenge and its reason, retried without
  end, and it finishes once the token is fixed (`t003-renewal-failed.txt`,
  `t003-recovered-and-refused.txt`). So `RenewalFailed` reads the
  Challenge's reason.
- `imported`: an uploaded certificate and key covering `D` and `*.D`, which
  Serendip doesn't renew.
- Valid combinations: `addressName` with `internalCA` only (nobody can
  prove a name in sslip.io's zone), and `ownDomain` with any of the three.

### Three certificates, so the console's key isn't Envoy's

`serendip-wildcard` (`*.D`, served by Envoy), `serendip-console` (`D`,
served by `serendipd`) and `serendip-agent-channel` (the agent address's
IP, always from the internal CA). With `imported`, the one uploaded pair
serves `D` and `*.D`.

### The console passed through by SNI, everything else terminated by Envoy

- The shared Gateway gets, on 443, an HTTPS listener `*.D` (Terminate, the
  wildcard) and a TLS listener `D` (**Passthrough**) to a selector-less
  Service whose EndpointSlice points at `serendipd`'s TLS listener
  (`SERENDIP_TLS_ADDR`, default `:8443`). `*.D` doesn't cover `D`, so the
  two listeners don't overlap. T001 confirmed both `Accepted`, `Conflicted=
  False` and `Programmed` on kgateway 2.4.6 with its experimental flag off.
  The console's name got `serendipd`'s own certificate and an app's name got
  the wildcard (`t001-gateway-status.txt`, `t001-traffic.txt`).
- **Port 80 only redirects:** an HTTP listener with `allowedRoutes: Same`
  carries Serendip's 301 to `https://`. T002 showed this is load-bearing.
  OpenChoreo 1.3.1 puts no `sectionName` on an app's route, so with port 80
  open to all namespaces the app answered in clear beside HTTPS. With
  `Same`, the route is accepted through `https` alone and port 80 answers
  404 for it (`t002-routes.txt`, `t002-traffic.txt`).
- HSTS (`max-age=31536000`, no `includeSubDomains`, no preload) on the
  console and `identity.D`. ThunderID sends none itself (T004).
- `LoadBalancer` on K3s (ServiceLB, 80 and 443 on every node, RP-303),
  `NodePort` 30080/30443 on kind.

### Apps and sign-in over https

- The DataPlane's `gateway.ingress.external` gets the `https` block in place
  of `http`. OpenChoreo then reports `externalURLs.https` and moves the
  route's hostname to `D` (T002, `t002-binding.txt`). The provider reads
  `https` first.
- ThunderID's issuer becomes `https://identity.D`. The chart value
  `configuration.server.publicUrl` alone moves `iss`, discovery and the
  sign-in page's scheme (T004, `t004-evidence.txt`). `serendipd` reaches
  discovery and keys through its back channel, so it never resolves `D`.
  Before switching, the identity step adds `<new issuer>/console` to
  ThunderID's `CONSOLE` client. Its redirect URI is set at install, and
  without the new one `serendipd`'s management sign-in, its directory and
  its client updates fail (seen in T004). Tokens from the old issuer stop
  working everywhere, so everyone signs in once (RP-306).

### The agent channel is always TLS, pinned by the invitation

- Whatever the domain, the channel serves `serendip-agent-channel` from the
  internal CA. The printed join command pins the server's key: `curl
  --insecure --pinnedpubkey 'sha256//…'`. T001 showed curl 8.5.0 (Ubuntu
  24.04) refuse a wrong pin before reading anything, with the server never
  logging the request (`t001-traffic.txt`, `t001-server-log.txt`).
  `--insecure` only drops the chain check the pin replaces (RP-304).
- The install script carries the CA, and the agent trusts only it for the
  channel. Agents joined before keep plain HTTP for the node routes, with
  their credential, until they fetch the CA once and switch (RP-305). Plain
  HTTP closes for good when every Node has used TLS.

### A reconciled setting, secrets in Secrets

- One setting in the store (`platform_https`: domain, sources, ACME fields,
  conditions, generations). `PUT` stores it and returns 202. The HTTPS
  reconciler applies the issuer, then the certificates, the gateway, the
  DataPlane and identity, each step's condition set, and nothing later runs
  after a failed step (constitution 3).
- The DNS token, the ACME account key and an uploaded key are Kubernetes
  Secrets in `serendip-system`. The store, API answers, logs and audit
  diffs hold names, fingerprints and `"<set>"` (RP-301).
- The Certificates capability gets its first Go interface in `core/`, with
  neutral fields. cert-manager stays in `providers/certificates/certmanager`
  (constitution 1, 2).
- Loopback `http://127.0.0.1:8088` stays plain HTTP, never offered to other
  machines, as the way back in.

### Trust in the internal CA

`GET /v1/platform/https/ca` serves the CA and its SHA-256. `serendip login`
shows the root's fingerprint, asks once, and stores the root as the only
extra one for that server. A different root later is refused, naming both
fingerprints. Browsers get a download with per-OS steps.

### Network safety (the user, 2026-12-24)

Nothing inbound: no port forwarding, no public IP, no tunnel. Serendip is
never a DNS server, router or proxy for anyone else. The DNS account is the
trust anchor, so the docs and wizard ask for two-factor sign-in, a token
limited to one zone, and a CAA record naming the chosen CA.

## Rejected

- **One wildcard certificate for everything.** The console's key would sit
  in Envoy, which apps' traffic passes through.
- **The console at `console.D`.** A passthrough listener for `console.D`
  overlaps the HTTPS listener's `*.D` on the same port, which Gateway API
  reports as `Conflicted`.
- **`serendipd` listening on 443 itself.** ServiceLB holds 80 and 443 on
  every K3s node.
- **Envoy terminating `D` and re-encrypting to `serendipd`**
  (BackendTLSPolicy), the plan's fallback. Not needed once T001 showed
  passthrough beside the wildcard, and it puts the console's key in Envoy.
- **ACME over HTTP (HTTP-01).** The CA must reach the node from the
  internet, and nothing inbound is allowed.
- **Tailscale's certificates.** One name per machine under `ts.net`, no
  wildcard, so apps' names can't be covered. It also ties HTTPS to one VPN.
- **Writing DNS records** (external-dns). Another controller to run, and
  write access to the operator's DNS for two records that don't change.
- **Running a DNS server** for the LAN. That's outside the control layer
  (constitution 10), and Serendip would answer for names that aren't its
  own.
- **cert-manager's webhook DNS solvers.** Each is another deployment to run
  and update. The built-in solvers cover the common providers.
- **Trusting both issuers for a while** after a change. Two verifiers for
  one ThunderID, and a router taking either, for a change made once or
  twice in an install's life (RP-306).
- **A CLI flag that skips certificate verification.** Trust is a stored,
  pinned root instead.

## Consequences

- The console, sign-in and apps work from any machine on the network that
  resolves `D` and trusts its CA, with no tunnel. Setup's tunnel stays as
  in spec 033 for installs left on `localhost`.
- Join codes and node credentials no longer cross the network in clear.
  RP-170 and RP-179 close; RP-175 and RP-208 are revisited.
- Turning HTTPS on, or changing the domain, signs everyone out once
  (RP-306).
- The Certificates provider depends on the cert-manager the application
  platform installs (RP-302). ServiceLB holds 80 and 443 on every node
  (RP-303).
- Apps share a site with the console. The console's session cookie becomes
  `__Host-` and the CSRF check matches exact origins (RP-307).
- What becomes public with a real domain: its names in DNS and certificate
  transparency logs, and the address its records point at (RP-308,
  RP-310). The names point at one node, with no failover (RP-309,
  `SingleNodeEndpoints`).

## Revisit

- Exposing the platform to the internet (after spec 035's hardening): then
  ACME over HTTP and a public address become options.
- More than one node answering for `D`: failover for the names.
- Routine domain changes (several domains, one per environment): then
  accept two issuers for a grace period.
- A DNS provider that cert-manager supports only through a webhook, if an
  operator needs one.
