# Operator runbook

## ⚠️ Security: never run fork-PR code on these runners

These runners are **not** a hardened sandbox. The `runner` user has passwordless
`sudo` inside the container, and the `docker` tier additionally mounts the
host's Docker socket — which is root-equivalent access to the **host**, not just
to the container.

Therefore: only add a `self-hosted` label to workflow jobs that never execute
code from a fork pull request. In practice that means the job's triggers must
exclude `pull_request` from forks, and any `pull_request_target` usage must be
carefully gated (no checkout of the PR head ref, no running the PR's scripts,
lockfiles, or build config). A single fork PR against a self-hosted-labeled job
hands an arbitrary external contributor host-level access. This is especially
critical for the `docker` tier because of the socket mount. When in doubt, leave
the job on GitHub-hosted runners.

### Fork-safe `runs-on` for public repos with an unrestricted `pull_request` trigger

A public repo commonly wants `pull_request` (any) as a CI trigger — including
PRs from forks, which is exactly the case the warning above rules out for
`self-hosted`. Don't drop self-hosted CI entirely for these repos; instead make
`runs-on` conditional on whether the PR's head repo is the same repo (same-repo
PRs and pushes to main are trusted — the author already has write access or the
code is already merged) or a fork (untrusted — falls back to GitHub-hosted):

```yaml
runs-on: ${{ (github.event_name == 'pull_request' && github.event.pull_request.head.repo.full_name != github.repository) && 'ubuntu-latest' || fromJSON('["self-hosted", "general"]') }}
```

Swap the tier label (`general`/`docker`/`deploy`) in the `fromJSON(...)` array
per job. `push` events have no `pull_request` context, so the condition is
always false for them — pushes to main always get the self-hosted runner.
`github.event.pull_request.head.repo.full_name` is populated by GitHub itself
from the PR's actual origin, not attacker-controlled content, so it can't be
spoofed from inside the PR's own diff.

This is the standard for every **public** repo in this rollout — a repo's
GitHub-hosted-vs-self-hosted split isn't just "which jobs never see a fork PR,"
it's "which jobs use this conditional." Private repos don't need it (no external
fork PRs possible), but it's harmless to add there too if a repo might go public
later.

Discovered live during example-web's migration (public repo, unrestricted
`pull_request` on `ci.yml`) — and retroactively confirms iumalabs/example-bot
needed the same fix: it was already public and already migrated with a bare
`[self-hosted, general]` on `ci.yml`/`codeql.yml`'s `pull_request`-triggered
jobs, before this pattern existed. No fork PR had actually been opened against
it in the exposure window (verified via `gh pr list`), but the gap was real.
Fixed in the same pass as example-web's rollout.

## Cache pool isolation (public vs private repos)

Every job's cache mounts (`~/.cache/deno`, `~/.npm`, `~/.cache/ms-playwright`,
`/opt/hostedtoolcache`) are backed by one of **two separate named-volume
pools**, chosen per job:

- `deno-cache`, `npm-cache`, `playwright-cache`, `toolcache-cache` — private
  repos only.
- `deno-cache-public`, `npm-cache-public`, `playwright-cache-public`,
  `toolcache-cache-public` — everything else (public repos, and any repo whose
  visibility couldn't be determined).

This exists because a repo that becomes public can receive fork-PR-triggered
jobs even behind org-level manual approval, and a shared cache is a natural
cross-repo poisoning vector — a malicious cache entry planted by a public-repo
job would otherwise be picked up by a private-repo build sharing the same
volume. The orchestrator selects the pool via `src/webhook.ts`'s
`isPrivateRepo()`, which trusts only an explicit `repository.private === true`
from GitHub (webhook payload, or the backstop poller's own
`GET /repos/{owner}/{repo}` lookup) — anything else, including a failed lookup,
defaults to the public/isolated pool. Both pools are pruned the same way by
`scripts/prune-caches.sh`.

No action is needed to opt a repo in or out — visibility is read live from
GitHub on every job. If a repo flips from private to public, its next job simply
starts cold in the public pool rather than reusing (and potentially poisoning)
the private one.

## One-time setup

1. Create a GitHub App ("shared-runner-orchestrator"):
   - Repository permissions: **Administration: Read and write** (GitHub has no
     narrower permission for self-hosted runner management — the
     `generate-jitconfig` endpoint is bundled under Administration along with
     repo settings/deletion/collaborators; there's no way to scope it more
     tightly. Mitigate by installing the App only on the six repos below, never
     on "all repositories"), **Actions: Read-only**.
   - Leave "Identifying and authorizing users" (Redirect URI, "Request user
     authorization (OAuth) during installation", "Enable Device Flow") and
     "Setup URL" untouched/off — this App never authenticates a human user, only
     itself (JWT + installation tokens), so none of that OAuth machinery
     applies. The auto-generated Client ID/Client secret are likewise unused —
     ignore them.
   - Subscribe to webhook event: **Workflow job**.
   - Webhook URL: `https://runner-webhook.<your-domain>/webhook` (matches the
     cloudflared ingress hostname below).
   - Generate a webhook secret; save it as `WEBHOOK_SECRET`.
   - Generate a private key (PEM); download it, then flatten it to a single line
     with literal `\n` in place of real newlines (`orchestrator.env` doesn't
     reliably support real multi-line values) and save that as
     `GITHUB_APP_PRIVATE_KEY`:
     ```bash
     sed -z 's/\n/\\n/g' downloaded-key.pem
     ```
     paste the single-line output as the value. (If you keep secrets in pass-cli
     instead of pasting by hand, see the note at the end of step 4 —
     `deploy/fetch-secrets.sh` does this flattening for you.)
   - Note the App ID; save as `GITHUB_APP_ID`.
   - **"Where can this GitHub App be installed?": Any account** — not "Only on
     this account". This App is created under one owner (e.g. your personal
     account) but needs installing on a _second_, separate owner (the `iumalabs`
     org) too — "Only on this account" hides every other account from the
     Install App picker, which is confusing to hit after the fact (the org just
     silently doesn't show up as an install target).
2. Install the App:
   - On the `iumalabs` org, selecting: example-web, example-bot, example-site,
     example-api. Note the installation ID from the URL after installing (or
     `gh api /orgs/iumalabs/installation`).
   - On the personal `maksimyugai` account, selecting: example-game,
     example-pdf. Note that installation ID too.
   - Fill both into `GITHUB_INSTALLATIONS` in `orchestrator.env`.
3. Create the Cloudflare Tunnel entirely in the dashboard — no local
   `cloudflared` CLI, login, or credentials file needed, so this containerized
   tunnel stays fully isolated from any `cloudflared` you already have installed
   locally:
   - **Zero Trust dashboard** → Networks → Tunnels → **Create a tunnel** →
     connector type **Cloudflared** → name it (e.g. `shared-runner`).
   - The setup screen shows a connector command containing a long token string
     (`cloudflared ... --token eyJ...`) — copy just the token value and save it
     as `TUNNEL_TOKEN` **in `cloudflared.env`, not `orchestrator.env`** (see
     step 4 — the two are deliberately separate files so the cloudflared
     container never sees the GitHub App private key or webhook secret, and the
     orchestrator never sees the tunnel token). The containerized `cloudflared`
     reads it from its own process environment automatically (no `--token` flag
     or config file needed on our side).
   - On the same tunnel's **Public Hostname** tab, add: hostname
     `runner-webhook.<your-domain>` (a single-level subdomain — see the note
     below before nesting one), service type **HTTP**, URL `orchestrator:8787`
     (the orchestrator container's compose-internal DNS name — do not use
     `localhost` here, that would resolve inside the cloudflared container
     itself, not the orchestrator's).
   - **Keep the subdomain to a single level** (`foo.example.com`, not
     `foo.bar.example.com`). Cloudflare's free Universal SSL only auto-covers
     the zone apex and one level of wildcard (`example.com` and `*.example.com`)
     — a second-level subdomain has no matching certificate by default and every
     request fails at the edge with a TLS handshake error
     (`SSL routines::sslv3 alert handshake failure`) before it ever reaches the
     tunnel or the orchestrator; reproduced live during initial setup. Fixable
     with Cloudflare's paid Advanced Certificate Manager if you need the nested
     form, but a single-level subdomain avoids the issue entirely for free.
4. Copy `orchestrator.env.example` to `orchestrator.env` and fill in every value
   from steps 1–2. Separately, copy `cloudflared.env.example` to
   `cloudflared.env` and fill in `TUNNEL_TOKEN` from step 3. These stay two
   separate files on purpose (least privilege — see step 3's note); don't merge
   them.

   **If you keep values in pass-cli instead of pasting them by hand:** fill in
   only the remaining fields in `orchestrator.env` (`GITHUB_INSTALLATIONS`,
   `GITHUB_REPOS`, tier/concurrency settings, image tags — leave
   `GITHUB_APP_ID`, `GITHUB_APP_PRIVATE_KEY`, `WEBHOOK_SECRET`, and
   `cloudflared.env`'s `TUNNEL_TOKEN` blank; both files still need to exist,
   copied from their `.example`s, before running the script below), edit the
   four `pass://...` paths at the top of `deploy/fetch-secrets.sh` to match your
   vault layout, then run:
   ```bash
   chmod +x deploy/fetch-secrets.sh
   ./deploy/fetch-secrets.sh
   ```
   This fetches the App ID, private key (flattening it the same way the manual
   step above describes), and webhook secret into `orchestrator.env`, and the
   tunnel token into `cloudflared.env` — without disturbing the other fields you
   already filled in. Re-run it any time a value rotates in pass-cli.
5. Point the stack at your real container engine — Docker and rootless Podman
   both work, but this needs setting explicitly:
   - Copy `deploy/.env.example` to `deploy/.env`.
   - **Real Docker:** leave `HOST_DOCKER_SOCKET_PATH` at its default
     (`/var/run/docker.sock`) in both `deploy/.env` and `orchestrator.env`.
     `CONTAINER_RUNTIME` in `orchestrator.env` can stay unset — auto-detection
     tries `podman` first, then `docker`, and will find `docker` here.
   - **Rootless Podman (this project's primary dev target):** find the user
     socket path (`systemctl --user status podman.socket`, or
     `podman info --format '{{.Host.RemoteSocket.Path}}'` — typically
     `/run/user/<uid>/podman/podman.sock`) and set `HOST_DOCKER_SOCKET_PATH` to
     it in **both** `deploy/.env` (so Compose mounts the right socket into the
     orchestrator container) **and** `orchestrator.env` (so the orchestrator's
     own Deno process mounts the right socket into spawned `docker`-tier runner
     containers — these are two separate substitution mechanisms, see the
     comments in each file, and both need the same value). Auto-detection
     already prefers `podman`, so `CONTAINER_RUNTIME` can stay unset unless you
     want to force one explicitly.
   - Either way, `command -v podman`/`command -v docker` is what's actually
     probed (`src/container-runtime.ts`) — a `docker=podman` shell alias in your
     interactive shell's rc file does **not** count, since `Deno.Command` execs
     a binary directly via PATH and never goes through a shell. If `docker` is
     only ever an alias on your host (as on this laptop), leave
     `CONTAINER_RUNTIME` unset and let detection find the real `podman` binary
     instead.
6. **Use the published images.** The `Publish images` workflow publishes the
   orchestrators, `runner-base`, and `runner-docker` to GHCR. Each release gets
   `vX.Y.Z` and moves `latest`. Pushes to `main` only move `edge`, which is
   unreleased code for testing. The Compose files pin the orchestrator to the
   newest release, and `orchestrator.env.example` uses `latest` for the runners. To deploy from
   another machine, copy the Compose file and the environment file templates,
   fill in the secrets, and run `docker compose up -d`.

   **Update the Actions Runner version** on the Podman host with
   `./scripts/update-runner-version.sh 2.339.0`. The script builds and verifies
   both images, waits for active runners to exit, and recreates `orchestrator`
   with the new local image tags. It saves the version in
   `docker/runner-base/runner-version.txt`. Running the script without a version
   uses that file. A change to the version file reaches the published images with
   the next release.

   **Update the orchestrator** after merging a release PR and waiting for its
   `Publish images` run: `git pull`, then run the `up` command from step 7. To go
   back, set `ORCHESTRATOR_TAG=vX.Y.Z` in `deploy/.env` and run it again.

   **Refresh preinstalled system packages.** `runner-base` includes the apt
   packages Playwright needs for Chromium. They age with the image, and E2E jobs
   download newer versions again once Ubuntu publishes them. If
   `playwright install --with-deps` gets slow, run
   `podman build --no-cache docker/runner-base`, then
   `./scripts/update-runner-version.sh`, which reuses the fresh layers.

   **If you're testing a local change to `docker/` or
   `deploy/
   orchestrator.Dockerfile` before it's published:** build locally
   as before (`docker build -t runner-base:latest docker/runner-base`, then
   `docker build -t runner-docker:latest docker/runner-docker`, substituting
   `podman build` if that's your real binary) and point `IMAGE_RUNNER_BASE`/
   `IMAGE_RUNNER_DOCKER` in `orchestrator.env` at those local tags instead of
   the `ghcr.io/...` ones; for the orchestrator itself,
   `docker compose
   build` (or `podman-compose build`) picks up
   `deploy/docker-compose.yml`'s `build:` block and uses that instead of
   pulling.
7. `docker compose -f deploy/docker-compose.yml up -d` (or
   `podman-compose -f
   deploy/docker-compose.yml up -d` /
   `podman compose -f
   deploy/docker-compose.yml up -d`, depending on what's
   installed — the compose file format is identical either way).
8. **Make the stack survive a reboot** (only needed for rootless Podman — real
   Docker's system-wide `dockerd` already restarts `--restart` containers on
   boot on its own):
   - `loginctl enable-linger $(whoami)` — without this, rootless Podman's entire
     user session (socket, storage, everything) only exists while you're
     actually logged in; on a bare reboot before login there's no rootless
     Podman running at all to restart anything.
   - `systemctl --user enable --now podman-restart.service` — the unit that
     walks containers and restarts eligible ones whenever the user's systemd
     session starts (which linger now guarantees happens at boot).
   - `systemctl --user enable --now podman.socket` — this is what actually
     creates `/run/user/<uid>/podman/podman.sock` on disk (systemd
     socket-activation; the path doesn't exist until this unit is active).
     Without it enabled, `podman-restart.service` can win the race at boot
     and try to start the orchestrator before the socket file exists: its
     bind mount source is missing, so `podman start` fails with `crun:
     cannot stat` `.../podman.sock`: No such file or directory` and the
     container is left in `Created` status — never running, and
     `podman-restart.service` won't retry it. Confirmed live: this is
     exactly what happened after a reboot with `podman.socket` left at its
     default `disabled` state, while `cloudflared` (no socket dependency)
     started fine. Fix if it's already happened: `systemctl --user enable
     --now podman.socket && podman start github-runners-orchestrator`.
   - This is why `docker-compose.yml` uses `restart: always`, not the more
     conservative `unless-stopped`: Podman's built-in `podman-restart.service`
     filters strictly on `--filter restart-policy=always` — verified live that
     `unless-stopped` containers are silently invisible to that filter and never
     come back after a reboot, even with linger and the service both enabled.
     The tradeoff: an explicit `podman stop` won't "stick" across a later
     session restart the way `unless-stopped` would — acceptable here since this
     stack is meant to run continuously.
9. Symlink the real rootless Podman socket to the conventional Docker path —
   several tools beyond this service assume `/var/run/docker.sock` by default,
   and it's a prerequisite for a job step's own `docker run` under the `docker`
   tier. See the Troubleshooting entry below ("A GitHub Actions container job
   ... fails ... mkdir /var/run/docker.sock: permission denied") for the exact
   commands. **Note:** this alone does not make GitHub Actions
   `container: image: ...` jobs work — see the next Troubleshooting entry for
   why that YAML feature specifically isn't supported on this infra even with
   the symlink in place.
10. Add `0 3 * * * MAX_AGE_DAYS=14 /path/to/scripts/prune-caches.sh` to host
    crontab — `prune-caches.sh` does its own podman/docker detection the same
    way (`command -v`, preferring podman), so no extra `CONTAINER_ENGINE`
    setting is needed unless you want to force one. (The `VAR=value` must come
    _after_ the five time fields — cron treats a leading `VAR=value` as a
    crontab-wide assignment line, not part of a job.) Cron itself runs
    independently of any login session, so it doesn't need the linger fix above.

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

## Move a repository to scale sets

The Go orchestrator polls GitHub instead of receiving webhooks, so its queue
survives a restart. During the migration it runs next to the webhook
orchestrator, and each repository belongs to exactly one of them.

**First time only:**

1. Copy `orchestrator.env` to `orchestrator-go.env` in `deploy/`, then
   `chmod 600` it.
2. The two services do not share limits. Split the slots between the files so
   that `MAX_CONCURRENT_TOTAL` and each `TIER_*` value add up to what the host
   can run. Shift slots as repositories move.

**For each repository**, while it has no queued or running jobs:

1. In `orchestrator.env`, add it to `SKIP_REPOS`, then recreate the webhook
   orchestrator: `podman-compose -p github-runners -f docker-compose.yml up -d
   --force-recreate orchestrator`.
2. In `orchestrator-go.env`, add `"tiers"` to its entry in `GITHUB_REPOS`,
   listing the tiers its workflows use. Entries without `tiers` are ignored.
3. Start or recreate the Go orchestrator: `podman-compose -p
   github-runners-scaleset -f docker-compose.scaleset.yml up -d
   --force-recreate`.
4. Run a workflow and check `podman logs github-runners-orchestrator-go` for
   `runner started` and `job completed`.

**To move a repository back:** remove its `tiers` and recreate the Go
orchestrator. Delete its scale sets with `podman exec
github-runners-orchestrator-go /orchestrator delete-scale-sets owner/repo`.
Then remove it from `SKIP_REPOS` and recreate the webhook orchestrator. Rerun
any job that was queued at that moment.

`scripts/update-runner-version.sh` updates only `orchestrator.env`. After
running it, copy the two `IMAGE_RUNNER_*` values to `orchestrator-go.env` and
recreate the Go orchestrator. Its running jobs are not interrupted.

**`another session is still open` in the log** is normal after a crash or
`podman kill`. GitHub drops the old session after about a minute. If it
continues for longer, a second orchestrator is serving the same repository.

## Troubleshooting

- **Webhook returns 401**: `WEBHOOK_SECRET` mismatch between the GitHub App
  config and `orchestrator.env` — re-copy it from the App settings page.
- **`generate-jitconfig` returns 404**: the App isn't installed on that repo's
  owner, or `GITHUB_INSTALLATIONS` has the wrong `installationId`.
- **Container exits immediately with "JIT_CONFIG env var is required"**: the
  launcher failed before reaching `docker run` — check orchestrator logs for the
  `generate-jitconfig failed` or `Failed to mint installation token` error that
  precedes it.
- **`docker` commands fail with "permission denied" for the `runner` user in the
  `docker` tier, even though the socket is mounted**: the container's internal
  `docker` group GID (baked into the `runner-docker` image at build time)
  doesn't match the GID that owns the host's `/var/run/docker.sock` (or Podman's
  socket) — root inside the container can still reach the socket, but the
  non-root `runner` user can't. The orchestrator handles this automatically: it
  stats `/var/run/docker.sock` at startup and passes `--group-add <gid>` on
  every `docker` tier launch. If you still see this, the orchestrator couldn't
  stat the socket at startup (it starts anyway rather than crashing) — check
  that `/var/run/docker.sock` existed and was mounted into the orchestrator
  container before it started, then restart it. **Under rootless Podman
  specifically**, this may not be fixable by `--group-add` at all: a rootless
  socket is typically owned directly by the invoking user (not a shared group
  like Docker's `docker` group), and rootless Podman's own user-namespace
  UID/GID remapping means a gid passed into the container doesn't necessarily
  correspond to the same gid on the host — this was reproduced in local testing
  (root inside the container could reach the socket; non-root `runner` with a
  matching `--group-add` still couldn't). If you hit this under rootless Podman,
  there's no currently-implemented fix beyond accepting reduced isolation for
  the `docker` tier specifically or investigating your specific subuid/subgid
  mapping — this is a known, documented gap, not something to assume is
  misconfiguration on your part.
- **A `docker`-tier job's own `docker run -v $PWD:/x ...` step fails with
  something like `mkdir /home/runner: permission denied`**: classic
  Docker-outside-of-Docker path mismatch. That `docker run` executes inside the
  ephemeral runner container, but because it's talking to the _host_ daemon over
  the mounted socket, any bind-mount source path it passes (like `$PWD`) is
  resolved against the **host** filesystem — and a path like
  `/home/runner/actions-runner/_work/...` only exists inside the runner
  container, not on the host, so the host daemon fails trying to create a
  mountpoint there. Fixed as of `src/docker-run.ts`'s `hostWorkDir` /
  `src/jit-config.ts`'s `workFolder`: the `docker` tier's work folder is placed
  at an identical absolute path on both sides
  (`/tmp/github-runners-work/<runner-name>`, bind-mounted into the container at
  that same path and set as the runner's own `_work` folder via
  `generate-jitconfig`), so any `$PWD`-relative bind mount a job makes resolves
  to a real host path. `entrypoint.sh` chowns it (same ownership issue as the
  cache volumes) and removes it after the job exits, since — unlike the cache
  volumes — it's unique per job and would otherwise accumulate under `/tmp`
  forever. Reproduced live via example-web's `gitleaks` job
  (`docker run -v "$PWD:/repo" ghcr.io/gitleaks/gitleaks ...`).
- **A GitHub Actions _container job_ (`container: image: ...`) fails on the
  `docker`-tier with `mkdir /var/run/docker.sock: permission denied`, even
  though a job step's own `docker run` works fine**: the same
  Docker-outside-of-Docker path-mismatch class of bug as above, but a different
  code path — this one is actions-runner's own container-job feature
  auto-injecting the Docker socket into the job's container via a nested
  `docker create -v /var/run/docker.sock:/var/run/docker.sock`. Unlike a job
  step's own `docker run`, this specific auto-injection is **hardcoded** to that
  literal path inside actions-runner itself — it does not consult `DOCKER_HOST`
  or anything else we control, so `src/docker-run.ts`'s source==target socket
  mount (which does fix plain `docker run` steps, e.g. example-web's gitleaks) does
  not reach this code path at all. Confirmed live: the generated `docker create`
  command was byte-identical before and after that fix. Under rootless Podman
  (real socket under `/run/user/<uid>/podman/`, not `/var/run/`) the host daemon
  has nothing to bind-mount at literal `/var/run/docker.sock` and fails.

  **Fix (one-time, host-level, requires root):** make `/var/run/docker.sock`
  literally exist on the host, pointing at the real rootless socket:
  ```bash
  sudo ln -sf /run/user/1000/podman/podman.sock /var/run/docker.sock
  echo 'L /var/run/docker.sock - - - - /run/user/1000/podman/podman.sock' \
    | sudo tee /etc/tmpfiles.d/podman-docker-compat.conf
  ```
  The symlink alone works immediately but doesn't survive a reboot (`/var/run`
  is tmpfs); the `tmpfiles.d` rule makes systemd recreate it at every boot, the
  same mechanism the linger/podman-restart fix above relies on. Substitute your
  actual rootless socket path/uid if different from `/run/user/1000/...`.
  Symlink target permissions are unchanged (still owner/group-only on the real
  socket), so this doesn't grant any new access — it only adds an alias path at
  the location several tools (not just actions-runner) assume by default.
  Verified live: the same `docker create -v /var/run/docker.sock:...` mount that
  failed before now succeeds. Reproduced/fixed live via example-pdf's `sast` job
  (`container: image: semgrep/semgrep`).
- **GitHub Actions container jobs (`container: image: ...`) are not
  well-supported on the `docker` tier under rootless Podman, full stop — avoid
  the feature rather than chasing it.** Beyond the Docker-socket mount above,
  actions-runner's container-job feature bind-mounts _more_ of its own internal
  paths into the job container as part of the same `docker create` — confirmed
  live it also does `-v
  /home/runner/actions-runner/externals:/__e:ro` (its
  bundled Node runtime, used to drive the job container) — which hits the
  identical Docker-outside-of-Docker path-mismatch as `_work` did, since
  `externals` only exists inside the ephemeral runner container, not the real
  host. Unlike `_work`, this one isn't a per-job unique directory — it's static
  content baked into the `runner-base` image — so the fix shape is different
  (extract it once per image build to a fixed host path, bind-mount read-only),
  and there's no guarantee it's the _last_ internal path actions-runner's
  container-job machinery bind-mounts; a future actions-runner version could add
  more without warning. **Given that, the recommended fix is to not use
  `container: image: ...` jobs on this infrastructure at all** — rewrite the job
  as a regular job whose steps invoke `docker run` explicitly instead (exactly
  the pattern example-web's `gitleaks` job already uses successfully, e.g.
  `docker run --rm -v
  "$PWD:/src" -w /src <image> <command...>`). A job step's
  own `docker run` only ever needs `$PWD` to resolve (already fixed via
  `hostWorkDir`) — it never triggers any of actions-runner's own extra internal
  bind-mounts, because those are specific to the `container:` YAML sugar, not to
  a step that manually shells out to `docker`. Reproduced live via example-pdf's
  `sast` job; resolved by rewriting it as an explicit `docker run` step rather
  than continuing to chase individual internal mount paths.
- **A job's very first external DNS lookup intermittently fails with
  `getaddrinfo EAI_AGAIN <host>`, while later lookups in the same job (or a
  concurrent job's jobs) succeed fine**: reproduced live, general-tier, not tied
  to any particular job's own steps. Root cause not fully proven, but a real
  discrepancy was confirmed: on a laptop running Cloudflare WARP, the host's
  actual DNS resolvers (via `resolvectl status`, routed through the
  `CloudflareWARP` interface) are different addresses than what a rootless
  Podman container's own `/etc/resolv.conf` gets (slirp4netns's own DNS proxy
  plus a raw, non-WARP-routed resolver) — containers can't reach the host's
  WARP-routed resolvers directly since those are host-loopback-only, outside the
  container's network namespace. Whether the actual failure mode is
  slirp4netns's DNS proxy having a brief cold-start race, or WARP inconsistently
  intercepting the container's own DNS traffic, wasn't isolated further.
  Attempted mitigation (not root-caused) in `entrypoint.sh`: a bounded
  best-effort retry loop (up to 5 seconds) resolves a real hostname before
  handing off to the actual job. **Confirmed live this doesn't fully hold** —
  recurred on example-pdf's `gitleaks` job (a Node-based action) after the
  mitigation was deployed. Direct reproduction attempts failed to reproduce it
  at all: 150 concurrent plain `getent hosts` lookups (5 containers × 30) and
  200 concurrent Node `dns.lookup()` calls (5 containers × 40, since the
  failures observed were specifically in Node-based actions/npm, and Node's own
  DNS path via libuv differs from glibc's) both came back 100% clean. So either
  it's a genuinely low-probability race rarer than ~350 synthetic attempts would
  catch, or it depends on real CI-run conditions the synthetic test didn't
  replicate (several different tier images starting concurrently, real disk I/O
  from checkouts, etc. — not just N copies of one cached image). Current
  guidance: treat as known, occasional CI-infra flakiness — rerun the failed job
  (self-resolves historically) or add a step-level retry wrapper (e.g.
  `nick-fields/retry`) around network-sensitive steps in the affected repo's own
  workflow. Revisit with more targeted instrumentation if this becomes frequent
  rather than occasional.
  **Update — confirmed broader than first thought:** example-pdf reported four
  more failures, all `[self-hosted, general]`, none at the "very first lookup"
  — mid-job, against varied external hosts (`www.nbkr.kg`, `api.github.com` +
  an Azure blob endpoint in the cache/upload-artifact steps, `api.binance.com`,
  another Azure blob host in a later `upload-artifact` step), and a fifth run
  where a lookup didn't fail outright but hung for two consecutive ~10s
  timeouts. So the existing entrypoint.sh retry (which only covers the
  container's first lookup before the job starts) doesn't cover this shape at
  all. Confirmed live via a throwaway container's `/etc/resolv.conf`:
  `nameserver 10.0.2.3` (slirp4netns's own proxy) then `nameserver
  192.168.10.1` (the host's real LAN router resolver, reached bypassing WARP
  entirely) — never the host's actual WARP-routed resolvers, which are
  loopback-only and unreachable from the container's netns. slirp4netns is a
  single-threaded user-space proxy shared across every concurrently-running
  container, which fits the reported correlation (failures landed specifically
  when a PR's CI and E2E jobs were running in parallel). Not reproduced
  synthetically yet (15 sequential lookups from one idle container: 15/15
  clean, consistent with the earlier failed reproduction attempts above) — a
  concurrent-load repro hasn't been tried. Candidate fix, not yet implemented:
  pin an explicit resolver for job containers (e.g. `1.1.1.1`, or a local
  caching resolver) instead of relying on Podman's host-resolv.conf-derived
  fallback chain.
  **Application-level lesson worth repeating to other repos on this
  infra:** in example-pdf's case, the DNS failure crashed the entire `workerd`
  isolate rather than failing one request, because the outbound `fetch` calls
  had no timeout — a transport-level DNS failure hung/killed the whole worker
  instead of just that call, taking ~15 unrelated tests down with it in one
  run. example-pdf fixed this on their side (`AbortSignal.timeout(5_000)` plus
  error handling on every outbound fetch, including a JWKS call in
  auth-middleware that ran on every request). Any project running in
  `workerd` (or similar) on these shared runners should give every outbound
  `fetch` an explicit timeout for the same reason — it turns an infra-side DNS
  flap into one failed operation instead of a crashed process.
- **A runner container sits alive for a long time (`podman ps` shows it `Up` for
  many minutes) contributing nothing — its logs show "Listening for Jobs" and
  never "Running job: ..."**: the job it was JIT-registered for was cancelled or
  superseded on GitHub's side (e.g. a `concurrency:
  cancel-in-progress: true`
  group cancelling it in favor of a newer push) before this runner managed to
  connect and get assigned that job. The runner has no way to know and just sits
  there — reproduced live as a container idle 50+ minutes with zero
  `queued`/`in_progress` runs left for that repo on GitHub's side (checked via
  `gh api
  "repos/<owner>/<repo>/actions/runs?status=in_progress"`), silently
  occupying one of the tier's concurrency slots the whole time and starving
  other real jobs behind it (surfaces to the user as "there are free-looking
  runners but my job is still queued"). Fixed in `entrypoint.sh`: a watchdog
  kills the runner if it hasn't logged "Running job:" within 2 minutes (normal
  pickup is single-digit seconds in every real run observed, so this has
  generous margin). If you still see a long-idle runner after this fix shipped,
  that's worth investigating rather than assuming — the timeout may need to be
  shorter, or something else is wrong.
- **`cloudflared` container exits or the tunnel shows down in the dashboard**:
  `TUNNEL_TOKEN` is missing, wrong, or the tunnel was deleted/recreated in the
  dashboard (which invalidates the old token) — check
  `docker compose logs cloudflared`.
- **Tunnel is up but the webhook still doesn't arrive**: check the Public
  Hostname's Service URL is `orchestrator:8787`, not `localhost:8787` —
  `localhost` inside the `cloudflared` container refers to that container
  itself, not the `orchestrator` service.
