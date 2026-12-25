# agent/ — serendip-agent (node bootstrap agent)

Single static Go binary that lives on the host OUTSIDE Kubernetes.
Responsibilities: hardware discovery (CPU/RAM/disks/network/virt), node
identity, K3s bootstrap/join (ADR 0001), health reporting, emergency
diagnostics, low-level upgrades.

Hard rules:
- Zero heavy deps; must build CGO-free and run on a bare Debian/Ubuntu host.
- Must function when the cluster is down — never assume the API server exists.
- Target: <30MB binary, <50MB RSS idle.
- All host mutations (installing K3s, formatting a disk) are explicit
  subcommands with --confirm; discovery is always safe/read-only.
- In `run` mode (spec 031, `agent/run/`) there is no one to type
  --confirm: the consent for a host mutation is the executed Approval
  (or approved topology plan step) that created the NodeOperation. The
  agent runs only operations the control plane hands it, of the fixed
  types it knows (`run.Ops`); it never invents one, and there is no
  free-form command (RP-175). The manual subcommands keep --confirm.
- `join` changes nothing on the host but the agent's state directory
  (`/var/lib/serendip-agent`, 0700; `credential` and `node.json` 0600).
- An operation claimed before a crash, or whose claim answer was lost,
  is verified (`Executor.Verify`), never run again: work that isn't
  done is reported Failed (`ErrNotDone`). A join's token comes only in
  its claim answer, once.
- No token or credential in a progress line, result, error or log line:
  mark every secret an operation reads or makes with `Session.Secret`,
  and send progress through `Session.Progress`. Only a token
  operation's `Outcome.JoinToken` carries one, to the server's memory.
- A 401 stops `run` with exit status 3 (`run.ExitRevoked`); the unit
  doesn't restart on it.
- The install script (`agent/install/install.sh.tmpl`, T016) runs
  piped into `sh` as root: keep its body in `main`, called last; give
  every child `</dev/null`; only values `install.Render` checks go into
  it; `join` runs before the unit is installed.
- The agent channel is TLS (spec 034 T013): the script came through the
  printed command's key pin and carries the internal CA. Every later call
  (the script's download, `join`, `run`) trusts that CA alone
  (`client.NewAgent`'s `ca`), never the system's roots, and never turns
  verification off. `join` takes https only and checks `--ca-sha256` before
  it sends anything; the CA is kept in `ca.pem` beside the credential. A
  plain `http://` server is only an agent that joined before spec 034.
- Such an agent moves to TLS (T014, `cmd/serendip-agent/move.go`) and keeps
  its credential: `run` asks `GET /v1/agent/nodes/{id}/ca` over plain HTTP
  (a trust on first use, RP-305), and `join`, run again by the install
  script, uses the CA it was handed. Either way a call over TLS trusting
  that CA alone must pass before the state is saved, and the state is
  saved before any other call goes over TLS (the server counts the Node as
  moved at its first TLS heartbeat). `run` never replaces a state `join`
  already moved.
