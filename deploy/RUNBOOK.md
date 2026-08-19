# Operator runbook

## One-time setup

1. Create a GitHub App ("shared-runner-orchestrator"):
   - Permissions: **Self-hosted runners: Read and write**, **Actions:
     Read-only**.
   - Subscribe to webhook event: **Workflow job**.
   - Webhook URL: `https://runner-webhook.<your-domain>/webhook` (matches the
     cloudflared ingress hostname below).
   - Generate a webhook secret; save it as `WEBHOOK_SECRET`.
   - Generate a private key (PEM); save its contents as
     `GITHUB_APP_PRIVATE_KEY`.
   - Note the App ID; save as `GITHUB_APP_ID`.
2. Install the App:
   - On the `iumalabs` org, selecting: example-web, example-bot, example-site. Note the
     installation ID from the URL after installing (or
     `gh api /orgs/iumalabs/installation`).
   - On the personal `maksimyugai` account, selecting: example-game,
     example-pdf, example-api. Note that installation ID
     too.
   - Fill both into `GITHUB_INSTALLATIONS` in `orchestrator.env`.
3. Create a Cloudflare Tunnel (`cloudflared tunnel create shared-runner`), point
   `runner-webhook.<your-domain>` at it, fill the tunnel ID into
   `cloudflared-config.yml` (copied from `cloudflared-config.yml.example`).
4. Copy `orchestrator.env.example` to `orchestrator.env` and fill in every value
   from steps 1–2.
5. Build the runner images:
   `docker build -t runner-base:latest docker/runner-base` and
   `docker build -t runner-docker:latest docker/runner-docker`.
6. `docker compose -f deploy/docker-compose.yml up -d`.
7. Add `MAX_AGE_DAYS=14 0 3 * * * /path/to/scripts/prune-caches.sh` to host
   crontab.

## Rollout order (spec §7)

1. Add `runs-on: [self-hosted, general]` to **example-bot**'s `ci.yml` only — it
   has no deploy/migrate jobs in Actions at all, so this is the
   lowest-blast-radius first test. Push a PR, confirm the job picks up a
   self-hosted runner and completes.
2. Repeat for the remaining five repos' `general`-tier CI jobs once example-bot's
   has run cleanly for a few PRs.
3. Add `runs-on: [self-hosted, docker]` to example-web's `gitleaks` job. Confirm
   `docker run` inside the job succeeds (proves the socket mount works) before
   touching example-pdf's heavier `sast` container job.
4. Add `runs-on: [self-hosted, deploy]` to the D1-migration/deploy jobs
   (example-game, example-pdf, example-api, example-site) last, one repo at a time.

## Troubleshooting

- **Webhook returns 401**: `WEBHOOK_SECRET` mismatch between the GitHub App
  config and `orchestrator.env` — re-copy it from the App settings page.
- **`generate-jitconfig` returns 404**: the App isn't installed on that repo's
  owner, or `GITHUB_INSTALLATIONS` has the wrong `installationId`.
- **Container exits immediately with "JIT_CONFIG env var is required"**: the
  launcher failed before reaching `docker run` — check orchestrator logs for the
  `generate-jitconfig failed` or `Failed to mint installation token` error that
  precedes it.
- **`docker` commands fail with "permission denied" for the `runner` user in
  the `docker` tier, even though the socket is mounted**: the container's
  internal `docker` group GID (baked into the `runner-docker` image at build
  time) doesn't match the GID that owns the host's `/var/run/docker.sock` (or
  Podman's socket) — root inside the container can still reach the socket, but
  the non-root `runner` user can't. Fix by passing
  `--group-add $(stat -c '%g' /var/run/docker.sock)` in the `docker` tier's
  `docker run` launch args so `runner` picks up the host socket's actual gid at
  container-start time, or by baking a matching GID into the image at build
  time via a build-arg.
