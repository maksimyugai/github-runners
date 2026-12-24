# github-runners

[![CI](https://github.com/maksimyugai/github-runners/actions/workflows/ci.yml/badge.svg?event=pull_request)](https://github.com/maksimyugai/github-runners/actions/workflows/ci.yml)
[![Publish images](https://github.com/maksimyugai/github-runners/actions/workflows/publish-images.yml/badge.svg)](https://github.com/maksimyugai/github-runners/actions/workflows/publish-images.yml)
[![release-please](https://github.com/maksimyugai/github-runners/actions/workflows/release-please.yml/badge.svg)](https://github.com/maksimyugai/github-runners/actions/workflows/release-please.yml)
[![License: AGPL-3.0-only](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](LICENSE)

A shared self-hosted GitHub Actions runner service for the `iumalabs` and
`maksimyugai` projects, which ran out of GitHub Actions minutes. It replaces
GitHub-hosted runners with a pool of ephemeral containers on the operator's own
hardware.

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

Three runner tiers, selected via `runs-on: [self-hosted, <tier>]` in each
project's own workflow files:

| Tier      | Used for                                                                                            | Image                                                               |
| --------- | --------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------- |
| `general` | fmt/lint/typecheck/test/build — most CI jobs                                                        | `runner-base`                                                       |
| `docker`  | jobs needing a Docker daemon (e.g. a `docker run`-based scanner, a native Actions `container:` job) | `runner-docker` (adds the Docker CLI, talks to the _host's_ socket) |
| `deploy`  | production-mutating jobs (D1 migrations, `wrangler deploy`)                                         | `runner-base`                                                       |

Dependencies, browsers, and tools are cached in volumes shared between projects.
Private and public repositories use separate volumes, and so does the `deploy`
tier, so that a CI job cannot change what a production deploy runs.

## Repo layout

```
cmd/orchestrator/     entry point, and the delete-scale-sets command
internal/
  config/             settings from the environment
  budget/             limits per tier and in total
  github/             repository visibility, which selects the cache pool
  orchestrator/       scale set sessions and the reconcile loop
  runner/             runner containers
docker/
  runner-base/        the general/deploy-tier image (actions/runner + Deno + git + gh)
  runner-docker/      runner-base + Docker CLI, for the docker tier
scripts/              runner version update, cache pruning
deploy/               Compose file, settings templates, RUNBOOK.md
docs/                 requirements, project briefs, design specs and plans
```

The current design is
[Go orchestrator on runner scale sets](docs/superpowers/specs/2026-12-16-go-scaleset-orchestrator-design.md).
Older specs describe the webhook service it replaced.

## Development

Use the Go version in `go.mod`. CI runs the race detector, which requires
cgo and a C toolchain (`gcc` and `libc6-dev` on Ubuntu).

```bash
go vet ./...
go test -race ./...
```

Run `bash tests/update-host.sh` on Linux with Git, jq, flock and GNU coreutils
to test automatic updates and rollback. It uses temporary local repositories
and simulates the container engine and Compose. It needs no running service
or network access.

## Deploying

See [`deploy/RUNBOOK.md`](deploy/RUNBOOK.md) for setting up the GitHub App,
starting the service, updating it, and adding a repository.

## License

Copyright (C) 2026 Max Yugai.

This program is free software: you can redistribute it and/or modify it under
the terms of the GNU Affero General Public License, version 3, as published by
the Free Software Foundation. See [`LICENSE`](LICENSE).

SPDX-License-Identifier: AGPL-3.0-only
