# github-runners

A shared self-hosted GitHub Actions runner service. Six Cloudflare Workers/Pages
projects — [example-game](https://github.com/maksimyugai/example-game),
[example-web](https://github.com/iumalabs/example-web),
[example-bot](https://github.com/iumalabs/example-bot),
[example-pdf](https://github.com/maksimyugai/example-pdf),
[example-api](https://github.com/iumalabs/example-api), and
[example-site](https://github.com/iumalabs/example-site) — ran out of GitHub Actions
minutes. This service replaces their GitHub-hosted runners with a pool of
ephemeral, self-hosted Docker containers running on the operator's own hardware.

## How it works

A single Deno process sits behind a Cloudflare Tunnel, authenticated to GitHub
as a GitHub App installed on both the `iumalabs` organization and the
`maksimyugai` personal account. On a `workflow_job: queued` webhook event
matching a configured tier's labels, it calls GitHub's official
`generate-jitconfig` API and spawns a `docker run` of the matching runner image.
The container self-registers as a one-shot ephemeral runner, executes exactly
one job, deregisters, and is removed. A periodic backstop poll covers any missed
webhook deliveries.

```
GitHub App (workflow_job webhook)
  → Cloudflare Tunnel
    → Deno orchestrator (src/server.ts)
      → generate-jitconfig (official GitHub API)
      → docker run <runner-base | runner-docker>
        → actions/runner: registers, runs one job, exits
```

Three runner tiers, selected via `runs-on: [self-hosted, <tier>]` in each
project's own workflow files:

| Tier      | Used for                                                                                            | Image                                                               |
| --------- | --------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------- |
| `general` | fmt/lint/typecheck/test/build — most CI jobs                                                        | `runner-base`                                                       |
| `docker`  | jobs needing a Docker daemon (e.g. a `docker run`-based scanner, a native Actions `container:` job) | `runner-docker` (adds the Docker CLI, talks to the _host's_ socket) |
| `deploy`  | production-mutating jobs (D1 migrations, `wrangler deploy`)                                         | `runner-base`                                                       |

Four cache volumes (`deno-cache`, `npm-cache`, `playwright-cache`,
`toolcache-cache`) are shared across every container and every project, so
dependency resolution and browser/tool downloads aren't repeated cold on every
single job.

## Repo layout

```
src/            orchestrator source (Deno/TypeScript) — see below
docker/
  runner-base/    the general/deploy-tier image (actions/runner + Deno + git + gh)
  runner-docker/  runner-base + Docker CLI, for the docker tier
scripts/
  prune-caches.sh cron job to trim the shared cache volumes
deploy/
  RUNBOOK.md              operator playbook: App setup, tunnel, build, rollout
  docker-compose.yml       orchestrator + cloudflared
  orchestrator.Dockerfile
  orchestrator.env.example
  cloudflared-config.yml.example
docs/
  requirements.md          consolidated cross-project requirements
  briefs/                  per-project CI requirements (source material)
  superpowers/specs/       design spec
  superpowers/plans/       implementation plan
```

`src/` modules, each independently unit-tested with injected dependencies (no
module touches a real network/process/clock except `server.ts`):

| Module          | Responsibility                                                     |
| --------------- | ------------------------------------------------------------------ |
| `config.ts`     | env var parsing → `Config`/`TierConfig`                            |
| `dedup.ts`      | TTL-based dedup for retried webhook deliveries                     |
| `webhook.ts`    | HMAC signature verification, event parsing, tier matching          |
| `github-app.ts` | GitHub App JWT auth + installation token cache                     |
| `jit-config.ts` | `generate-jitconfig` API client                                    |
| `docker-run.ts` | pure `docker run` argv builder                                     |
| `launcher.ts`   | per-tier/global concurrency gating, in-flight dedup, orchestration |
| `backstop.ts`   | periodic poll for jobs a webhook delivery may have missed          |
| `server.ts`     | composition root — HTTP server + backstop timer                    |

A Go replacement for `src/` lives in `cmd/` and `internal/`. It uses GitHub
runner scale sets instead of webhooks and takes over one repository at a time.
See the [design](docs/superpowers/specs/2026-12-16-go-scaleset-orchestrator-design.md)
and "Move a repository to scale sets" in the [runbook](deploy/RUNBOOK.md).

## Development

Requires [Deno](https://deno.com) 2.x.

```bash
deno task test    # run the test suite
deno task check   # fmt --check + lint + typecheck
go test ./...     # the Go orchestrator; add -race if a C compiler is installed
```

## Deploying

See [`deploy/RUNBOOK.md`](deploy/RUNBOOK.md) for the full operator playbook:
creating and installing the GitHub App, setting up the Cloudflare Tunnel,
building the runner images, bringing the stack up, and the staged rollout order
(`example-bot`'s `general` tier first — it has no deploy jobs in Actions at all,
the lowest-blast-radius starting point — then the rest).

## Status

Implemented and merged; not yet deployed anywhere. The runner images have not
been build-verified against a real Docker daemon (the development sandbox had
neither one nor network access to test it) — that's the first real check to run
when following the RUNBOOK.
