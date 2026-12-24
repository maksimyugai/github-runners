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
runs-on: ${{ ((github.event_name == 'pull_request' && github.event.pull_request.head.repo.full_name != github.repository) || vars.RUNNER_MODE == 'hosted') && 'ubuntu-latest' || fromJSON('["self-hosted", "general"]') }}
```

Swap the tier label (`general`/`docker`/`deploy`) in the `fromJSON(...)` array
per job. `push` events have no `pull_request` context, so the fork part is
always false for them: pushes to main get the self-hosted runner unless the
[runner switch](#both-hosts-are-off) says otherwise.

**This condition is not a security boundary.** It keeps ordinary fork PRs off
these runners, but GitHub reads the workflow from the PR itself, so a fork can
replace `runs-on` with a self-hosted label. The actual protection is the approval
setting, which every public repo here must have:

```bash
gh api -X PUT repos/OWNER/REPO/actions/permissions/fork-pr-contributor-approval \
  -f approval_policy=all_external_contributors
```

Before approving a fork's run, read its changes to `.github/` and to every script
the workflows call.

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

## Cache pool isolation

Every job's cache mounts (`~/.cache/deno`, `~/.npm`, `~/.cache/ms-playwright`,
`/opt/hostedtoolcache`, `~/.cargo`, `~/.rustup`) are backed by one of **four
separate named-volume pools**, chosen per job by a suffix on the volume names:

| Repository                                      | `general`, `docker` | `deploy`         |
| ----------------------------------------------- | ------------------- | ---------------- |
| private                                         | no suffix           | `-deploy`        |
| public, or its visibility could not be determined | `-public`         | `-public-deploy` |

The `deploy` tier has its own volumes because jobs run the tools they find in the
cache without verifying them. Otherwise a compromised dependency in any CI job
could replace `deno` or `node` there, and the next deploy would run it with
production credentials. Keep jobs that execute third-party code but need no
production access, such as tests, out of the `deploy` tier where possible.

The image has no Rust. A job installs it with rustup into `~/.cargo` and
`~/.rustup`, and the next job of the same pool finds the toolchain and the
downloaded crates there. Install rustup only when `command -v rustup` finds
none, then run `rustup toolchain install`, which takes seconds once the volume
has it. `~/.cargo/bin` comes last on PATH, so a binary that a job leaves there
cannot replace a system tool. Build folders (`target`) are not cached: a shared
one would lock parallel jobs and mix the builds of different repositories.
Prefer this to `Swatinem/rust-cache`, whose upload to the GitHub cache took
longer than the build itself here.

This does not contain the `docker` tier. Its jobs control the host's container
engine, so they can reach every volume and the orchestrator's GitHub App key. Use
that tier only for jobs that need `docker run`.

Public repositories are separate because a repo that becomes public can receive fork-PR-triggered
jobs even behind org-level manual approval, and a shared cache is a natural
cross-repo poisoning vector — a malicious cache entry planted by a public-repo
job would otherwise be picked up by a private-repo build sharing the same
volume. The orchestrator looks up the repository's visibility on GitHub
(`internal/github/visibility.go`) and uses the private pool only for an explicit
`private: true`. Anything else, including a failed lookup, gets the public pool.
`scripts/prune.sh` limits the size of every pool.

No action is needed to opt a repo in or out — visibility is read live from
GitHub on every job. If a repo flips from private to public, its next job simply
starts cold in the public pool rather than reusing (and potentially poisoning)
the private one.

## One-time setup

On a further host, with the GitHub App in place, a script does most of this.
The repository is private, and updates fetch it every day, so give the host a
deploy key without write access. It can read only this repository, unlike a
personal token. Add `~/.ssh/github_deploy.pub` under Settings → Deploy keys,
then clone:

```bash
ssh-keygen -t ed25519 -N '' -f ~/.ssh/github_deploy
git clone -c core.sshCommand="ssh -i ~/.ssh/github_deploy -o IdentitiesOnly=yes" \
  git@github.com:maksimyugai/github-runners.git && cd github-runners
cp deploy/orchestrator-go.env.example deploy/orchestrator-go.env
chmod 600 deploy/orchestrator-go.env   # then fill it in, see step 3
CHECK_ONLY=1 ./scripts/install-host.sh # reports what is missing
./scripts/install-host.sh
```

It needs rootless Podman with `podman-compose`, and starts the orchestrator,
makes it come back after a reboot, and installs the timers of steps 9 to 11.
Packages at GHCR that are not public need a login with a classic token that
has only `read:packages`, also for later updates. GHCR does not accept
fine-grained tokens. Keep the login in a file that survives a reboot:

```bash
podman login ghcr.io -u <github-user> --authfile ~/.config/containers/auth.json
```

A plain `podman login` writes to `/run/user/<uid>`, which a reboot clears. The
service then keeps running, but updates cannot pull the next release, and
`install-host.sh` reports this. Podman reads the runtime file first, so after a
login there with an old token, remove `/run/user/<uid>/containers/auth.json`.
When a token expires, log in again the same way.

So a host needs two credentials for updates: the deploy key to read the
repository and the ghcr.io login to pull images. `install-host.sh` checks both,
and the daily update reports in Telegram when GitHub or GHCR refuses one. For a
checkout that already exists with an HTTPS origin, add the key and switch it:

```bash
git config core.sshCommand "ssh -i ~/.ssh/github_deploy -o IdentitiesOnly=yes"
git remote set-url origin git@github.com:maksimyugai/github-runners.git
```

The steps below explain each part.

1. Create a GitHub App ("shared-runner-orchestrator"):
   - Repository permissions: **Administration: Read and write** (GitHub has no
     narrower permission for self-hosted runner management — the
     `generate-jitconfig` endpoint is bundled under Administration along with
     repo settings/deletion/collaborators; there's no way to scope it more
     tightly. Mitigate by installing the App only on the repos it serves, never
     on "all repositories"), **Actions: Read-only**.
   - Leave "Identifying and authorizing users" (Redirect URI, "Request user
     authorization (OAuth) during installation", "Enable Device Flow") and
     "Setup URL" untouched/off — this App never authenticates a human user, only
     itself (JWT + installation tokens), so none of that OAuth machinery
     applies. The auto-generated Client ID/Client secret are likewise unused —
     ignore them.
   - Webhook: clear **Active**. The orchestrator polls GitHub, so it needs no
     inbound address.
   - Generate a private key (PEM); download it, then flatten it to a single line
     with literal `\n` in place of real newlines (`orchestrator-go.env` doesn't
     reliably support real multi-line values) and save that as
     `GITHUB_APP_PRIVATE_KEY`:
     ```bash
     sed -z 's/\n/\\n/g' downloaded-key.pem
     ```
     paste the single-line output as the value. (If you keep secrets in pass-cli
     instead of pasting by hand, see the note at the end of step 3 —
     `deploy/fetch-secrets.sh` does this flattening for you.)
   - Note the App ID; save as `GITHUB_APP_ID`.
   - **"Where can this GitHub App be installed?": Any account** — not "Only on
     this account". This App is created under one owner (e.g. your personal
     account) but needs installing on a _second_, separate owner (the `iumalabs`
     org) too — "Only on this account" hides every other account from the
     Install App picker, which is confusing to hit after the fact (the org just
     silently doesn't show up as an install target).
2. Install the App:
   - On the `iumalabs` org and on the personal `maksimyugai` account, selecting
     only the repositories to serve. Note each installation ID from the URL after
     installing (or `gh api /orgs/iumalabs/installation`).
3. Copy `orchestrator-go.env.example` to `orchestrator-go.env`, `chmod 600` it,
   and fill in the values from steps 1–2, the repositories with their tiers, and
   the limits.

   **If you keep secrets in pass-cli:** leave `GITHUB_APP_ID` and
   `GITHUB_APP_PRIVATE_KEY` blank, edit the `pass://...` paths at the top of
   `deploy/fetch-secrets.sh` to match your vault, and run the script. Run it
   again whenever a value rotates.
   `RUNNER_MEMORY_GB`, `RUNNER_CPUS`, and `RUNNER_MAX_LIFETIME` limit each runner
   in every tier. Without them, one job can exhaust the host or hold a slot until
   someone notices. They do not cover containers that a `docker` tier job starts
   itself. When a runner is stopped for its lifetime, the log says so, and GitHub
   marks the job as failed after some minutes.
   `RUNNER_BLOCK_LAN=true` closes the private address ranges for runners: the
   local network, other runners, and the host. The internet stays reachable,
   because DNS uses public resolvers. The entrypoint sets this up with
   `NET_ADMIN` before the job starts and gives that right up for good, so a job
   cannot undo it with `sudo`. If it fails, the runner does not start. Containers
   that a `docker` tier job starts are not restricted. Update the runner images
   before you turn it on: with older ones, no job runs.
   Each runner gets a bridge network of its own, named like its container and
   deleted with it. On a shared bridge, a runner that exits can change the
   gateway's MAC address, which cuts off the others for some seconds. Netavark
   before 1.9 does not prevent this. Containers that a `docker` tier job starts
   still share the engine's default network. On Docker, the default address pools
   allow about 30 networks at a time, including those of other projects.
4. Point the stack at your container engine. Copy `deploy/.env.example` to
   `deploy/.env` and set `HOST_DOCKER_SOCKET_PATH` to the same value there (for
   the orchestrator's own mount) and in `orchestrator-go.env` (for `docker` tier
   runners):
   - **Real Docker:** `/var/run/docker.sock`, the default.
   - **Rootless Podman (this project's primary target):** the service's own
     socket, `/run/user/<uid>/github-runners/podman.sock`, from the user units
     `deploy/systemd/github-runners-podman.socket` and `.service`.
     `scripts/install-host.sh` installs them and sets both values. Do not use
     Podman's default socket: desktop tools such as Podman Desktop replace it
     with their own service when they start and remove it when they quit.
5. **Use the published images.** The `Publish images` workflow publishes the
   orchestrator, `runner-base`, and `runner-docker` to GHCR. Each release gets
   `vX.Y.Z` and moves `latest`. Pushes to `main` only move `edge`, which is
   unreleased code for testing. The Compose file pins the orchestrator to the
   newest release, and `orchestrator-go.env.example` uses `latest` for the
   runners. To deploy from another machine, copy the Compose file and the
   environment file templates, and fill in the secrets.

   **Old versions** are deleted every Monday by the `Prune packages` workflow,
   which can also be run by hand. It keeps the newest 5 untagged versions and
   the newest 10 versions overall, so `latest`, `edge` and the recent releases
   stay available. A host that pins an older release keeps running on its local
   copy but cannot pull it again. The workflow needs the **Admin** role for this
   repository under each package's Package settings → Manage Actions access.

   **Update the Actions Runner version** on the Podman host with
   `./scripts/update-runner-version.sh 2.339.0`. The script builds and verifies
   both images and recreates the orchestrator with the new local image tags.
   Running jobs are not interrupted. It saves the version in
   `docker/runner-base/runner-version.txt`. Running the script without a version
   uses that file. A change to the version file reaches the published images with
   the next release.

   **Update the orchestrator** after merging a release PR and waiting for its
   `Publish images` run: `git pull`, then run the `up` command from step 6. To go
   back, set `ORCHESTRATOR_TAG=vX.Y.Z` in `deploy/.env` and run it again. Step 11
   does this every day by itself.

   **Refresh preinstalled system packages.** `runner-base` includes the apt
   packages Playwright needs for Chromium. They age with the image, and E2E jobs
   download newer versions again once Ubuntu publishes them. If
   `playwright install --with-deps` gets slow, run
   `podman build --no-cache docker/runner-base`, then
   `./scripts/update-runner-version.sh`, which reuses the fresh layers.

   **Test a local change before it is published:** build the runner images with
   `podman build` and point `IMAGE_RUNNER_BASE` and `IMAGE_RUNNER_DOCKER` in
   `orchestrator-go.env` at the local tags. For the orchestrator, add `--build`
   to the `up` command.
6. Start or recreate the orchestrator, from `deploy/`:
   ```bash
   podman-compose -p github-runners-scaleset -f docker-compose.scaleset.yml up -d --force-recreate
   ```
   With `METRICS_PORT` set, run `METRICS_PORT=<port>` in front of it and add
   `-f docker-compose.metrics.yml` after the other file. The scripts do that
   themselves.
7. **Make the stack survive a reboot** (only needed for rootless Podman — real
   Docker's system-wide `dockerd` already restarts `--restart` containers on
   boot on its own):
   - `loginctl enable-linger $(whoami)` — without this, rootless Podman's entire
     user session (socket, storage, everything) only exists while you're
     actually logged in; on a bare reboot before login there's no rootless
     Podman running at all to restart anything.
   - `systemctl --user enable --now podman-restart.service` — the unit that
     walks containers and restarts eligible ones whenever the user's systemd
     session starts (which linger now guarantees happens at boot).
   - `systemctl --user enable --now github-runners-podman.socket` — this is
     what actually creates `/run/user/<uid>/github-runners/podman.sock` on disk
     (systemd socket-activation; the path doesn't exist until this unit is
     active). Without it enabled, `podman-restart.service` can win the race at
     boot and try to start the orchestrator before the socket file exists: its
     bind mount source is missing, so `podman start` fails with `crun:
     cannot stat` `.../podman.sock`: No such file or directory` and the
     container is left in `Created` status — never running, and
     `podman-restart.service` won't retry it. Confirmed live: this is
     exactly what happened after a reboot with the socket unit left at its
     default `disabled` state. Fix if it's already happened: `systemctl --user enable
     --now github-runners-podman.socket && podman start github-runners-orchestrator-go`.
     The same error, or `permission denied` on the socket in docker tier
     jobs, also means a host still uses Podman's default socket and a desktop
     tool replaced or removed it. Run `./scripts/install-host.sh`, which moves
     the host to the service's own socket.
   - This is why `docker-compose.scaleset.yml` uses `restart: always`, not the more
     conservative `unless-stopped`: Podman's built-in `podman-restart.service`
     filters strictly on `--filter restart-policy=always` — verified live that
     `unless-stopped` containers are silently invisible to that filter and never
     come back after a reboot, even with linger and the service both enabled.
     The tradeoff: an explicit `podman stop` won't "stick" across a later
     session restart the way `unless-stopped` would — acceptable here since this
     stack is meant to run continuously.
8. Symlink the real rootless Podman socket to the conventional Docker path —
   several tools beyond this service assume `/var/run/docker.sock` by default,
   and it's a prerequisite for a job step's own `docker run` under the `docker`
   tier. See the Troubleshooting entry below ("A GitHub Actions container job
   ... fails ... mkdir /var/run/docker.sock: permission denied") for the exact
   commands. **Note:** this alone does not make GitHub Actions
   `container: image: ...` jobs work — see the next Troubleshooting entry for
   why that YAML feature specifically isn't supported on this infra even with
   the symlink in place.
9. Schedule the cleanup of caches and old images. From the repository root:

   ```bash
   DRY_RUN=1 ./scripts/prune.sh   # shows what it would delete
   ./scripts/install-timers.sh prune
   ```

   It runs every night at 04:00, or after the next start if the host was off.
   It needs the linger setting from above. The script empties a cache volume that
   exceeds 5 GB, unless a container is using it, and keeps the three newest
   images of each kind plus the ones in `orchestrator-go.env`. The next jobs fill
   an emptied cache again. Change the limits with `Environment=` lines
   (`systemctl --user edit github-runners-prune.service`), and read the results
   with `journalctl --user -u github-runners-prune`.

10. Set up alerts in Telegram (optional):

    1. Create a bot with `@BotFather`, and send it any message from the chat that
       should receive the alerts.
    2. Find the chat's ID. This keeps the token off the screen and out of the
       shell history (zsh):

       ```bash
       read -rs "T?Bot token: "; echo
       curl -s -K - <<< "url = \"https://api.telegram.org/bot$T/getUpdates\"" \
         | jq '.result[].message.chat // empty | .id'
       unset T
       ```

    3. Set `TELEGRAM_BOT_TOKEN` and `TELEGRAM_CHAT_ID` in `orchestrator-go.env`,
       recreate the orchestrator, and send a test message:

       ```bash
       podman exec github-runners-orchestrator-go /orchestrator test-alert
       ```

    4. Schedule the check from outside, which notices a stopped, paused, or stuck
       orchestrator within about ten minutes and restarts it unless it is paused
       (see [Runner outages](#runner-outages)). It also works without Telegram.
       From the repository root:

       ```bash
       ./scripts/install-timers.sh check
       ```

    The orchestrator reports a lost connection to GitHub, runners that cannot
    start or run no job, jobs that wait longer than 15 minutes for a slot, a
    container engine that does not respond, and runners stopped for their
    lifetime. It sends one message when a problem lasts and one when it is over.
    Messages name repositories and tiers but contain no error details, because
    they pass through Telegram. Nobody reports a host that is off or offline.

11. Update to new releases automatically (optional). On each laptop, after
    setting up the orchestrator, run these commands from the checkout it uses:

    ```bash
    DRY_RUN=1 ./scripts/update-host.sh   # shows what it would do
    ./scripts/install-timers.sh update
    ```

    The installer uses this checkout's absolute path and enables the timer
    for the current user. Rerun it after moving the checkout or changing the
    schedule in `deploy/systemd/github-runners-update.timer`.

    Every day at 18:00 Asia/Bishkek, or after the next start if the host was
    off, the script looks for a newer release. It pulls the images unless the
    `Publish images` run built them on this host. It waits up to two hours for a moment with no busy
    runner, then moves this checkout to the release tag, sets the runner image
    tags in `orchestrator-go.env`, and recreates the orchestrator. Running jobs are not
    interrupted even if the wait runs out. Before updating, the script checks
    that the current orchestrator and runner images are still available for
    rollback. If the new orchestrator cannot start with its runner images
    and connect every scale set within two minutes, the script restores the
    previous checkout and runner image tags and skips the release until
    the next one. Delete
    `~/.local/state/github-runners/update-failed` to try it again.

    It leaves the host alone and reports why in Telegram, once per release,
    when the checkout is not on `main` or has changes, when `ORCHESTRATOR_TAG`
    in `deploy/.env` pins a version, and for a new major version, which may need
    new settings. Runner images that do not use a release tag, such as a local
    build, keep their tag.

    Update by hand at any time:

    ```bash
    systemctl --user start github-runners-update   # like the timer
    MAX_WAIT_MINUTES=0 ./scripts/update-host.sh    # right away
    ```

    Read the results with `journalctl --user -u github-runners-update`.

## Runner outages

The check that runs every five minutes replaces the orchestrator's container when
it is stopped, missing, or does not respond twice in a row. It keeps the
version, and running jobs continue. After three restarts in 24 hours it stops
trying and asks for help in Telegram. To let it try again, delete
`~/.local/state/github-runners/restarts`. Change the limit with
`systemctl --user edit github-runners-check.service` and
`Environment=MAX_RESTARTS=5`; `0` only reports.

The check also brings back an orchestrator that somebody stopped on purpose. To
take it out of service, pause it, or stop the check first:

```bash
podman pause github-runners-orchestrator-go        # podman unpause to continue
systemctl --user stop github-runners-check.timer   # then podman stop
```

The check reports the first missing runner image it finds. If restoring that
image reveals another missing image, the next check reports it too. It suppresses
repeat alerts for the same missing image and sends one recovery message when
all checks pass.

Read what it did with `journalctl --user -u github-runners-check`.

GitHub queues jobs whose `runs-on` labels have no available runner and fails
them after 24 hours. When no host can take them, use the
[runner switch](#both-hosts-are-off). See [GitHub's routing rules](https://docs.github.com/en/actions/reference/runners/self-hosted-runners#routing-precedence-for-self-hosted-runners).

A service with a fresh heartbeat can still fail to start a job. If it reports
`no such image`, check the image references used by the running container.
This can happen when Podman removes a local tag. `podman image inspect`
shows each image's `NamesHistory`, which can identify an untagged image.
Restoring the original tag lets the orchestrator retry queued jobs. Use
`podman untag IMAGE TAG` when removing a test tag. With only the image
argument Podman removes every tag of that image.

## Two hosts

Two hosts can serve the same repositories, such as a server and a laptop that
fills in when the server has no power. Set `HOST_ROLE=primary` on the one that
normally runs the jobs and `HOST_ROLE=standby` on the other, in
`orchestrator-go.env`, and recreate both orchestrators. Both need the same
GitHub App and the same `GITHUB_REPOS`. Limits and images may differ.

- **The primary goes away** (no power, no internet, stopped, or paused): the
  standby takes over within about four minutes. GitHub needs about one of them
  to end the sessions of a host that lost power. Jobs wait in the queue
  meanwhile.
- **The primary comes back**: it takes the jobs back within about three minutes.
- **A short restart or an update** of the primary changes nothing.
- Jobs that already run finish on the host where they started. The ones on a
  host that lost power fail, and GitHub does not start them again by itself.

The standby must be on, awake, and online to help. It sends a Telegram message
when it takes over and when it gives the jobs back, and
`/orchestrator status` shows what it does.

The hosts do not talk to each other. GitHub allows one session per scale set,
which decides who works. A primary that finds its scale sets taken creates one
named `github-runners-handover` in the alphabetically first repository. The
standby deletes it and closes its sessions.

To move the jobs to the standby on purpose, pause the primary with
`podman pause github-runners-orchestrator-go`. `podman unpause` moves them back.
**Never run two hosts without roles**: they would split the scale sets at
random.

### A host that is also a desktop

A laptop standby may run Podman Desktop or other desktop tools. Podman Desktop
starts its own Podman service on Podman's default socket,
`/run/user/<uid>/podman/podman.sock`, and removes that file when it quits. The
service therefore uses its own socket, `/run/user/<uid>/github-runners/podman.sock`,
and nothing on the host may point the runners at the default one. On such a
host check three things:

1. `HOST_DOCKER_SOCKET_PATH` in `deploy/orchestrator-go.env` and `deploy/.env`
   is the service's socket. `./scripts/install-host.sh` installs the socket unit
   and moves a host that still uses the default socket.
2. `systemctl --user is-enabled github-runners-podman.socket` says `enabled`.
3. `/var/run/docker.sock`, which `container:` jobs need, points at the
   service's socket, and its `tmpfiles.d` rule is one line (see
   [Troubleshooting](#troubleshooting), the container job entry).

The signs that a host still uses the default socket: docker tier jobs fail
with `permission denied while trying to connect to the docker API` right after
Podman Desktop starts, or every new runner fails after it quits.
`podman inspect github-runners-orchestrator-go --format '{{range .Mounts}}{{.Source}} {{end}}'`
shows which socket the orchestrator uses.

## Both hosts are off

When neither host can run jobs, for example during a power cut with the laptop
closed, move every served repository to GitHub-hosted runners:

1. In this repository open **Actions → Switch runners → Run workflow**, choose
   `hosted` and run it. The GitHub mobile app works too.
2. Its summary lists every repository it switched. A `FAILED` line names a
   repository the App could not change; the run then fails.
3. New jobs now run on `ubuntu-latest`. Jobs that were already waiting keep
   their labels: re-run them or push again.
4. When a host is back, run the workflow again with `self-hosted`.

While switched, private repositories spend GitHub Actions minutes; public ones
run for free. Jobs that depend on the runner image, such as screenshot tests
made on it, may fail on GitHub's runners.

The workflow sets the repository variable `RUNNER_MODE=hosted` in every
repository the App's `maksimyugai` and `iumalabs` installations reach, or
deletes it, with
`scripts/switch-runners.sh`. Every self-hosted `runs-on` reads it:

```yaml
runs-on: ${{ vars.RUNNER_MODE == 'hosted' && 'ubuntu-latest' || fromJSON('["self-hosted", "general"]') }}
```

Public repositories use the [fork-safe form](#fork-safe-runs-on-for-public-repos-with-an-unrestricted-pull_request-trigger),
which includes the same check. Without the variable, or with any other value,
jobs stay on the self-hosted runners.

An installation on another account needs its own token and switch steps in
`.github/workflows/switch-runners.yml`.

The workflow needs the App's **Variables: write** permission, accepted on both
installations, its client ID in
the variable `RUNNER_APP_CLIENT_ID` and its private key in the secret
`RUNNER_APP_PRIVATE_KEY` of this repository. When the key is rotated, update
the secret as well as the hosts.

## Serve another repository

1. Install the GitHub App on it.
2. Add it to `GITHUB_REPOS` in `orchestrator-go.env`. `tiers` lists the
   `runs-on` labels its workflows use. With [two hosts](#two-hosts), do this on
   both: the file is not in Git, and a standby without the repository leaves
   its jobs waiting while the primary is away.
3. Recreate the orchestrator with the command from step 6 above, on each host.
   Running jobs are not interrupted.
4. Change `runs-on` in its workflows to the form that reads the
   [runner switch](#both-hosts-are-off). Public repositories need the fork-safe
   form above. Start with CI, and move production deploys last.
5. Run a workflow and check `podman logs github-runners-orchestrator-go` for
   `runner started` and `job completed`.

**To stop serving a repository,** change its `runs-on` back, remove it from
`GITHUB_REPOS` on every host, and recreate the orchestrator. Then delete its scale sets with
`podman exec github-runners-orchestrator-go /orchestrator delete-scale-sets
owner/repo`.

**`another session is still open` in the log** is normal after a crash or
`podman kill`. GitHub drops the old session after about a minute. If it
continues for longer, a second orchestrator is serving the same repository.

## See what the service is doing

```bash
podman exec github-runners-orchestrator-go /orchestrator status         # busy and broken scale sets
podman exec github-runners-orchestrator-go /orchestrator status --all   # every scale set
```

It shows the used runner slots per tier and, for each scale set, its running
runners, the jobs that wait for one, and whether its connection to GitHub works.
The service updates this every few seconds in `/tmp/github-runners-work/status.json`.
A warning at the top means it stopped updating it.

For scripts, run `podman exec github-runners-orchestrator-go /orchestrator status --check`.
It prints the same table and exits with code 1 if the displayed age exceeds one
minute or any scale set is disconnected. A standby waiting for the primary
only needs a fresh status file. Add `--all` to include idle scale sets.
A missing or unreadable file fails with or without `--check`. This checks the
last snapshot only. It does not try to start a runner.

## Metrics

With `METRICS_PORT` set in `orchestrator-go.env`, such as 9464, the orchestrator
serves metrics for Prometheus at `/metrics`. Recreate it after a change. The
port opens on every address of the host and has no login, so let a firewall
admit only Prometheus. Everybody who can read the metrics sees the repository
names, private ones included, but no job names, branches, or secrets.

| Metric | Labels | Meaning |
|---|---|---|
| `github_runners_runners` | `repo`, `tier` | Runner containers on this host, one per job |
| `github_runners_jobs_waiting` | `repo`, `tier` | Assigned jobs without a runner |
| `github_runners_connected` | `repo`, `tier` | 1 if the session with GitHub works |
| `github_runners_tier_runners_limit` | `tier` | Most runners of a tier at once |
| `github_runners_runners_limit` | | Most runners of all tiers at once |
| `github_runners_jobs_completed_total` | `repo`, `tier`, `result` | Finished jobs: `succeeded`, `failed`, `canceled`, or `other` |
| `github_runners_job_wait_seconds` | `repo`, `tier` | Histogram: from queueing a job, or from its assignment if GitHub does not say, until a runner took it |
| `github_runners_job_duration_seconds` | `repo`, `tier` | Histogram: how long a job ran |
| `github_runners_job_memory_peak_bytes` | `repo`, `tier` | Histogram: most memory a finished runner used, without page cache, read every two seconds |
| `github_runners_runner_memory_limit_bytes` | | Memory limit of each runner, 0 for none |
| `github_runners_host_memory_total_bytes` | | Memory of the host |
| `github_runners_host_memory_available_bytes` | | Memory of the host that programs can still get |
| `github_runners_standby` | | 1 on a standby host while the primary runs the jobs |
| `github_runners_status_timestamp_seconds` | | When the service last looked at its runners. Old means stuck |

Counters and histograms start at zero when the orchestrator restarts, so use
`rate()` or `increase()`. A host counts the jobs whose end it was told, so jobs
that end on the other host during an outage are missing here.

## Troubleshooting

- **The log shows errors opening a session or finding a scale set**: check that
  the App is installed on that repository and that `GITHUB_INSTALLATIONS` has the
  right `installationId` for its owner.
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
  mountpoint there. Fixed in `internal/runner/spec.go`: the `docker` tier's work folder is placed
  at an identical absolute path on both sides
  (`/tmp/github-runners-work/<runner-name>`, bind-mounted into the container at
  that same path and set as the runner's own `_work` folder through its JIT
  config), so any `$PWD`-relative bind mount a job makes resolves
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
  or anything else we control, so our source==target socket
  mount (which does fix plain `docker run` steps, e.g. example-web's gitleaks) does
  not reach this code path at all. Confirmed live: the generated `docker create`
  command was byte-identical before and after that fix. Under rootless Podman
  (real socket under `/run/user/<uid>/podman/`, not `/var/run/`) the host daemon
  has nothing to bind-mount at literal `/var/run/docker.sock` and fails.

  **Fix (one-time, host-level, requires root):** make `/var/run/docker.sock`
  literally exist on the host, pointing at the real rootless socket:
  ```bash
  s=/run/user/1000/github-runners/podman.sock
  sudo ln -sf "$s" /var/run/docker.sock
  echo "L+ /var/run/docker.sock - - - - $s" | sudo tee /etc/tmpfiles.d/podman-docker-compat.conf
  ```
  The symlink alone works immediately but doesn't survive a reboot (`/var/run`
  is tmpfs); the `tmpfiles.d` rule makes systemd recreate it at every boot, the
  same mechanism the linger/podman-restart fix above relies on. Substitute your
  actual rootless socket path/uid if different from `/run/user/1000/...`.
  Hosts set up before the service had its own socket point this link at
  `/run/user/1000/podman/podman.sock`; run the commands again to move it.

  The rule must be one line. A terminal that wraps a pasted command can split
  it: the file then has a line without a target, and after a reboot the link
  points nowhere. Check it:
  ```bash
  cat -A /etc/tmpfiles.d/podman-docker-compat.conf   # one line, ending in podman.sock$
  readlink /var/run/docker.sock                      # the socket above
  curl -s --unix-socket /var/run/docker.sock http://d/_ping   # OK
  ```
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
- **Intermittent DNS timeouts during CI.** Jobs have reported both
  `getaddrinfo EAI_AGAIN` and Go DNS timeouts, including during artifact
  uploads and package downloads. The entrypoint's warm-up only covers startup.
  Earlier tests used Podman's default network and its generated resolver list.
  Current runners explicitly request `1.1.1.1` and `8.8.8.8` in
  `internal/runner/spec.go`. Both can still share an upstream route such as
  WARP. The last resolver named in an error does not identify the failing hop.

  To compare the host and a disposable runner during an incident, use the
  locally available runner image from the affected host. For example, from
  the checkout with Go installed:

  ```bash
  ROUNDS=60 bash scripts/check-dns.sh ghcr.io/maksimyugai/github-runners-runner-base:v1.8.0
  ```

  This builds one Go binary and runs it on both sides. The container uses
  a separate temporary Podman bridge and explicit DNS settings. It skips the entrypoint,
  including LAN route changes, and needs no GitHub credentials or engine
  socket inside the container. It never pulls the image. Each process looks up
  `proxy.golang.org.` through the configured resolver and each public server
  independently. The default is 20 rounds (1–300) with a five-second deadline
  per lookup. Exit status is nonzero if any lookup or process fails.

  Compare UTC start times, not round numbers. Slow requests delay later
  samples. A cached host answer can hide a network problem, so compare the
  same explicit server on both sides. Check `ip route get 1.1.1.1` and
  `ip route get 8.8.8.8` on the host and correlate the interval with tunnel
  health and job logs. One missed deadline on a direct query does not imply
  the configured resolver failed after retries.

  **When other jobs finish, check the gateway MAC.** In a rootless Podman
  4.9.3 bridge test, removing a peer changed the bridge MAC. A surviving
  container still had the previous MAC cached for its gateway. Both DNS and
  HTTPS to a numeric address failed until the neighbor entry refreshed.
  A separate bridge with its original MAC explicitly set before adding peers
  passed five start/stop cycles. This does not establish the cause of every
  historical timeout. The probe above isolates its bridge to avoid triggering
  this failure on running jobs.

  For a live incident, compare the gateway neighbor entry on the affected
  runner with the bridge address at the same time. Run these read-only
  commands as the Podman user, substituting the running container name:

  ```bash
  podman exec "$runner" ip -4 route show default
  podman exec "$runner" ip -4 neigh show
  bridge=$(podman network inspect podman | jq -r '.[0].network_interface')
  podman unshare --rootless-netns ip -br link show "$bridge"
  ```

  Use the runner's actual network name in place of `podman` on custom
  networks. Record the gateway's `lladdr`, the bridge MAC, and peer exit
  times during the failure and again after recovery. Avoid starting a
  diagnostic container on the live bridge or changing its address mid-job.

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
