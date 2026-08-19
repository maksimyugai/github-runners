# Shared self-hosted CI runner service — design

Status: approved by user, pending written-spec review
Serves: example-game, example-web, example-bot, example-pdf,
example-api, example-site (see `docs/requirements.md` and `docs/briefs/*.md` for
per-project source material this design is built from).

## 1. Goal

Replace GitHub-hosted Actions runners with a self-hosted ephemeral-container
pool for six projects that exhausted their GitHub Actions minutes. Runs on
the operator's own laptop initially, migrating to a dedicated home server
("ATM server") shortly after — the design must not hardcode host-specific
assumptions beyond "a single Docker-capable Linux host reachable outbound
to the internet, not necessarily reachable inbound."

## 2. Architecture

```
GitHub App "shared-runner-orchestrator"
  installed on: org iumalabs (example-web, example-bot, example-site)
             + personal account maksimyugai (example-game,
               example-pdf, example-api)
  subscribed webhook event: workflow_job
        │
        │  single webhook URL, HMAC-SHA256 signed, for both installations
        ▼
Cloudflare Tunnel  →  Orchestrator (one Deno process, two responsibilities)
                         │
                         ├─ Webhook receiver
                         │    verify signature, dedupe by job id,
                         │    filter to jobs whose labels include
                         │    one of our tier labels
                         │
                         └─ Launcher
                              1. authenticate as the GitHub App installation
                                 owning this repo, POST
                                 .../actions/runners/generate-jitconfig
                                 (official ephemeral-runner API — no
                                 registration-token dance)
                              2. pick image + resource limits by tier
                              3. docker run --rm <image>
                                   env: JIT config
                                   mounts: shared cache volumes
                                           [+ /var/run/docker.sock if
                                             tier == docker]
                              4. track container as in-flight; release
                                 slot when it exits
        ▼
Ephemeral runner container
  actions/runner self-registers with the JIT config, executes exactly
  one job, deregisters, container removed (--rm)
```

One process, not two separate services — simplest to run and reason about
on a single host. Splitting webhook-receiver from launcher later (e.g. after
the ATM-server move, if load grows) is a straightforward extraction, not a
redesign.

### Why a GitHub App, not a PAT or per-repo webhooks

A single GitHub App installed twice (once on the `iumalabs` org, once on
the personal `maksimyugai` account, each install scoped to just the three
relevant repos) gets us:
- One webhook URL and one webhook secret for all six repos — the App
  forwards `workflow_job` events for every repo it's installed on
  automatically; no per-repo or per-org webhook configuration to maintain.
- Fine-grained, revocable permissions (`Self-hosted runners: read & write`
  is the only permission the orchestrator needs) instead of a broad
  classic PAT tied to a personal account.
- Installation access tokens are short-lived and scoped per-installation,
  so a leaked orchestrator credential doesn't imply standing access beyond
  what generate-jitconfig needs.

## 3. Runner tiers and images

Each of the six repos adds its own `runs-on: [self-hosted, <tier>]` — this
service does not modify those repos' workflow files.

| Tier | Used for | Image | Docker socket |
|---|---|---|---|
| `general` | fmt/lint/typecheck/test/build — the majority of every project's CI | `runner-base` | no |
| `docker` | example-web's `gitleaks` job (`docker run ...`), example-pdf's `sast` job (native `container:` step) | `runner-docker` | yes (host socket mounted — Docker-outside-of-Docker, not nested DinD) |
| `deploy` | D1 migrations / `wrangler deploy` — example-game, example-pdf, example-api, example-site | `runner-base` | no |

`deploy` reuses the `general` image — it doesn't need anything the other
CI jobs don't already need (wrangler resolves per-project via each repo's
own manifest, same as any other job). The distinction is purely about
scheduling priority and concurrency, not container contents.

**`runner-base`** contains: `actions/runner`, Deno 2.x, Node 22 and Node 24
(example-pdf pins 24, example-web's e2e sidecar pins 22 — both needed), git, `gh`
CLI, and passwordless sudo/apt inside the container (needed for
`playwright install --with-deps` and example-pdf's `fonts-dejavu-core` — safe
here since the container is single-job and destroyed after, so root inside
it doesn't extend blast radius outward). wrangler is **not** baked in; each
project resolves its own pinned/floating version at job time exactly as it
does today.

**`runner-docker`** is `runner-base` plus the `docker` CLI, talking to the
host's Docker daemon via a mounted `/var/run/docker.sock`.

## 4. Caching

Three host-side Docker named volumes, mounted at fixed paths in every
`runner-base`/`runner-docker` container:

- `deno-cache` → `$DENO_DIR`
- `npm-cache` → `~/.npm`
- `playwright-cache` → `~/.cache/ms-playwright`

Shared across all six projects and both tiers — these caches are
content/version-addressed (Deno by URL+hash, npm by package+version+
integrity, Playwright by browser build), so cross-project sharing is safe
and concurrent writes from parallel containers don't corrupt each other
(this is standard, documented behavior for all three tools' cache
directories, not something we need to build locking around).

A periodic prune job (cron, e.g. weekly) trims each volume to a size cap to
prevent unbounded growth — the exact cap and retention policy is a tuning
detail to set once real usage is observed, not a day-one blocker.

This directly closes the caching gap every one of the six per-project
briefs independently flagged (see `docs/requirements.md` §Caching).

## 5. Concurrency and capacity

- Global cap on concurrent containers (start conservative — a handful,
  tuned to the host's actual CPU/RAM; the laptop is a smaller box than the
  eventual ATM server, so this should be a config value, not a constant).
- `deploy` tier gets a lower per-tier concurrency cap (e.g. 1–2) so a
  noisy `general`-tier CI burst across multiple repos can't starve or
  contend with a production deploy/migration for host resources — this
  mirrors the production-blast-radius tiering already identified in
  `docs/requirements.md`.
- When the global or per-tier cap is reached, additional queued-job events
  wait in an in-memory queue and launch as running containers exit.

## 6. Reliability

- **Dedup**: GitHub retries webhook delivery on non-2xx responses; track
  in-flight/recently-launched job IDs and ignore duplicate `queued` events
  for a job already launched or launching.
- **Missed-webhook backstop**: a lightweight periodic poll (e.g. every few
  minutes) of queued `workflow_job`s across the six repos as a safety net
  in case a webhook delivery is ever lost (Tunnel hiccup, App delivery
  failure) — not the primary mechanism, just insurance. Cheap given
  GitHub's API rate limits at this scale.
- **Crash recovery**: the orchestrator holds no durable state that can't be
  reconstructed — JIT configs are single-use and short-lived, containers
  are self-contained. A restart simply resumes handling new events (plus
  whatever the backstop poll picks up) rather than needing a recovery
  procedure.
- **Launch failures**: if `docker run` fails or a runner fails to register,
  log with enough detail to diagnose (job id, repo, tier, error) to a local
  file. GitHub's own job will eventually show as failed/timed-out on their
  side and can be re-run manually — no automatic retry loop in v1, that's
  extra complexity not justified until real failure patterns are observed.

## 7. Rollout order

Migrate one repo at a time rather than flipping all six simultaneously:

1. **`general` tier only, starting with example-bot** — example-bot has no
   deploy/migrate jobs running through GitHub Actions at all (production
   deploys go through Cloudflare Workers Builds independently), so it's
   the lowest-blast-radius repo to validate the end-to-end path against.
2. Add the remaining projects' `general`-tier CI once example-bot's proves
   stable.
3. **`docker` tier**, validated against example-web's `gitleaks` job
   specifically (the narrowest, clearest test of the Docker-socket path)
   before example-pdf's heavier `sast` container job.
4. **`deploy` tier last** — highest stakes, brought in only after the
   other two tiers have run cleanly for a while.

## 8. Explicit non-goals for v1

- No Kubernetes / multi-node orchestration — single Docker host only.
- No autoscaling to cloud burst capacity (e.g. Cloudflare Containers) —
  evaluated and rejected for this use case, see `docs/requirements.md`
  discussion; may revisit later as a burst pool for `general`-tier only.
- No web dashboard/UI — structured logs to a local file are sufficient at
  this scale; revisit if the number of projects grows meaningfully beyond
  six.
- No automatic retry-on-failure loop for launch failures — manual re-run
  via GitHub's UI is sufficient at current volume.
