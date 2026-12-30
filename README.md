# Serendip Infra

[![CI](https://github.com/Serendip-Infra/serendip-infra/actions/workflows/ci.yml/badge.svg)](https://github.com/Serendip-Infra/serendip-infra/actions/workflows/ci.yml)
[![Roadmap](https://img.shields.io/badge/roadmap-project%20board-blue)](https://github.com/orgs/Serendip-Infra/projects/2)
[![License](https://img.shields.io/badge/license-Apache%202.0-green)](LICENSE)

An open-source, self-hostable **platform operating system**: one control
layer over composable open-source infrastructure. It gives you
cloud-provider-shaped capabilities (identity, secrets, storage, an
application platform, builds, observability) on hardware you own.

- **Small first:** it runs comfortably on one old laptop (a ThinkPad
  T470-class machine, 16 GB) and is meant to scale to a multi-node private
  cloud without reinstalling.
- **One control layer:** a resource model, capability and provider
  registries, reconciliation, authorization, approvals and audit, in one
  Go binary (`serendipd`) with embedded SQLite.
- **Bring your own:** every capability is an interface with a default
  provider (K3s, ThunderID, OpenBao, OpenChoreo, kgateway, local-path)
  that can be swapped without code changes.
- **One API for everyone:** the web console, the `serendip` CLI and the
  MCP server for AI assistants all use the same HTTP API, under the same
  roles and approvals.

## Install

On a fresh Ubuntu 22.04+ or Debian 12+ machine (amd64 or arm64, 8 GB
memory recommended, 4 GB at least):

```sh
curl -fsSL https://github.com/Serendip-Infra/serendip-infra/releases/latest/download/install.sh | sudo sh
```

It checks the machine first and changes nothing if a check fails, then
installs K3s and `serendipd` and prints an address and a one-time setup
code. Open the address, give the code, and the setup wizard walks you
through the choices and the first administrator. To read the script
before it runs, download it and use `--dry-run` first. The downloads are
unversioned **preview** releases: no version numbers or signatures before
v1 GA. Details: [`docs/architecture/operations.md`](docs/architecture/operations.md),
"Installing".

## Status

Pre-v1. Specs 001–038 and 040 are done: the proof of concept
(001–022), then the optional observability package, alerts, networking,
secrets reaching workloads, templates, Incidents, AI diagnosis, cost and
delivery insights, clusters of several nodes, workload identity, volumes
with backups for apps, Serendip's own backup, the one-command install
with its setup wizard, HTTPS, a rebuilt console, and people, groups and
sign-in. What's left for v1 is on the
[roadmap board](https://github.com/orgs/Serendip-Infra/projects/2) under
the **v1 GA** milestone. Footprint numbers come from a simulated T470
and, since 2026-11-28, from real hardware: a ThinkPad L480
(`profiles/edge-1/bench/`).

## Getting started

- [Install](#install) (above): one command, then the setup wizard.
- [`GETTING-STARTED.md`](GETTING-STARTED.md): the same install, and how to
  build the console and `serendipd` from source and run them against a
  cluster.
- [`docs/cli-and-mcp.md`](docs/cli-and-mcp.md): the CLI and the MCP
  server.

## How it's built

| Read | For |
|---|---|
| [`docs/constitution.md`](docs/constitution.md) | The non-negotiable rules. |
| [`docs/PRD.md`](docs/PRD.md) | Why, for whom, and the roadmap. |
| [`docs/architecture/`](docs/architecture/) | The design, one area per file. |
| [`docs/decisions/`](docs/decisions/) | Architecture decision records. |
| [`specs/`](specs/) | Each feature's spec, plan and tasks. |
| [`docs/guides/`](docs/guides/) | How to do things: people and groups, alerts, AI diagnosis, the staging cluster. |
| [`docs/risk-register.md`](docs/risk-register.md) | Known risks and accepted trade-offs. |
| [`docs/build-vs-adopt.md`](docs/build-vs-adopt.md) | What Serendip builds, adopts or rejected. |

| Directory | What |
|---|---|
| `core/` | The domain: resources, registries, reconciliation, policy, audit. Imports no providers. |
| `api/` | The HTTP API. |
| `providers/` | Capability implementations (OpenChoreo, OpenBao, ThunderID, kgateway, ...). |
| `agent/` | `serendip-agent`, which bootstraps nodes outside Kubernetes. |
| `cmd/` | `serendipd`, the `serendip` CLI and tools. |
| `mcp/` | The MCP server. |
| `ui/` | The web console (React + Vite). |
| `profiles/` | Topology profiles and their benchmarks. |

## Contributing

See [`CONTRIBUTING.md`](CONTRIBUTING.md). Security problems:
[`SECURITY.md`](SECURITY.md).

## License

[Apache License 2.0](LICENSE).
