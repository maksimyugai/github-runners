# github-runners

[![CI](https://github.com/maksimyugai/github-runners/actions/workflows/ci.yml/badge.svg?event=pull_request)](../../actions/workflows/ci.yml)
[![Publish images](https://github.com/maksimyugai/github-runners/actions/workflows/publish-images.yml/badge.svg)](../../actions/workflows/publish-images.yml)
[![release-please](https://github.com/maksimyugai/github-runners/actions/workflows/release-please.yml/badge.svg)](../../actions/workflows/release-please.yml)
[![Latest release](https://img.shields.io/github/v/release/maksimyugai/github-runners)](../../releases/latest)
[![License: AGPL-3.0-only](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](LICENSE)

Self-hosted GitHub Actions runners for several repositories, on your own
hardware. Each job runs in a fresh container that is removed afterwards, and
one small Go service manages them all through GitHub's runner scale sets. It
needs rootless Podman or Docker, a GitHub App, and no inbound network access.

## Features

- **One container per job.** A runner registers, runs exactly one job and is
  removed, so no job sees what the previous one left behind.
- **Runner tiers** chosen with `runs-on`: `general` for most CI, `docker` for
  jobs that need a container engine, and `deploy` for jobs with production
  credentials.
- **Shared caches** for dependencies, browsers and toolchains, kept in volumes.
  Private and public repositories, and the `deploy` tier, get separate volumes,
  so that a CI job cannot change what a deploy runs.
- **Limits** per runner (CPU, memory), per tier, and in total.
- **Two hosts**, such as a server and a laptop: the standby takes over within
  minutes when the primary goes away and gives the jobs back when it returns.
- **A runner switch**: one workflow moves every served repository to
  GitHub-hosted runners when no host is available, and back.
- **Daily self-update** to the newest release, going back to the previous one
  if the new version does not start, with optional Telegram alerts and
  Prometheus metrics.

## How it works

A Go service, authenticated as a GitHub App, registers one
[runner scale set](https://github.com/actions/scaleset) for each repository and
tier. It long-polls GitHub for assigned jobs, so it needs no inbound address, and
GitHub keeps the queue while it is down. For each job it starts a container that
registers as a one-shot runner, executes exactly one job, and is removed.

```
GitHub (job queue of each scale set)
  ← long polling — orchestrator (cmd/orchestrator)
                     → starts <runner-base | runner-docker> through Podman or Docker
                         → actions/runner: registers, runs one job, exits
```

| Tier      | Used for                                                                     | Image                                                       |
| --------- | ---------------------------------------------------------------------------- | ----------------------------------------------------------- |
| `general` | formatting, linting, tests and builds: most CI jobs                          | `runner-base`                                               |
| `docker`  | jobs that need a container engine, such as `docker run` or `container:` jobs | `runner-docker` (adds the Docker CLI and the host's socket) |
| `deploy`  | jobs that change production, such as deploys and database migrations         | `runner-base`                                               |

A workflow picks a tier with `runs-on: [self-hosted, <tier>]`.

## Security

These runners are not a hardened sandbox. The runner user has `sudo` inside its
container, and the `docker` tier reaches the host's container engine. Never let
a fork's pull request run on them. Public repositories need the fork-safe
`runs-on` form and approval of outside contributors' runs, both described in
[`deploy/RUNBOOK.md`](deploy/RUNBOOK.md).

## Getting started

[`deploy/RUNBOOK.md`](deploy/RUNBOOK.md) covers creating the GitHub App,
setting up a host with `scripts/install-host.sh`, serving a repository,
running two hosts, updates, alerts, metrics and troubleshooting. The images are
published to GHCR with every release.

## Repository layout

```
cmd/orchestrator/     entry point, and the delete-scale-sets command
internal/
  config/             settings from the environment
  budget/             limits per tier and in total
  github/             repository visibility, which selects the cache pool
  orchestrator/       scale set sessions and the reconcile loop
  runner/             runner containers
docker/
  runner-base/        the general and deploy tier image (actions/runner, Deno, git, gh)
  runner-docker/      runner-base and the Docker CLI, for the docker tier
scripts/              host setup, updates, health checks, cache pruning, runner switch
deploy/               Compose file, settings templates, systemd units, RUNBOOK.md
docs/                 design specs and plans
```

The current design is
[Go orchestrator on runner scale sets](docs/superpowers/specs/2026-12-16-go-scaleset-orchestrator-design.md).

## Development

Use the Go version in `go.mod`. CI runs the race detector, which requires
cgo and a C toolchain (`gcc` and `libc6-dev` on Ubuntu).

```bash
go vet ./...
go test -race ./...
bash tests/update-host.sh
bash tests/check-service.sh
bash tests/switch-runners.sh
```

The Bash tests need Linux with Git, jq, flock and GNU coreutils. They use
temporary local repositories and fake the container engine, Compose and `gh`,
so they need no running service or network access.

## License

Copyright (C) 2026 Max Yugai.

This program is free software: you can redistribute it and/or modify it under
the terms of the GNU Affero General Public License, version 3, as published by
the Free Software Foundation. See [`LICENSE`](LICENSE).

SPDX-License-Identifier: AGPL-3.0-only
