# Go orchestrator on GitHub runner scale sets

Status: awaiting approval. Issue: #13. Evidence: spike in #12, branch
`CL-12-scaleset-spike`.

## Intent

Replace the Deno/TypeScript webhook orchestrator with a Go service. Nothing in
this project runs on Cloudflare Workers, so TypeScript brings no benefit here.
The owner chose Go, with GitHub runner scale sets as the base.

The rewrite also removes a real defect. The current queue lives in memory, and
the backstop poller only looks at workflow runs whose status is `queued`. After
a restart, jobs waiting inside a run that is already `in_progress` are never
picked up.

## Goals

- Jobs survive an orchestrator crash or restart without manual action.
- No inbound endpoint: no webhook, Cloudflare Tunnel, or webhook secret.
- Project workflows keep their `runs-on: [self-hosted, <tier>]` labels.
- Each repository can move to the new service, and back, on its own.

## Non-goals

- Faster jobs. Downloads were the bottleneck, and #10 addresses them.
- Kubernetes, several hosts, warm runner pools, a UI, or a metrics stack.
- Changes to the runner images beyond the cleanup fix described below.

## Anti-goals

- A job silently stuck without a runner.
- Private builds reading caches that public repositories can write.
- A deploy job killed because the orchestrator restarted.

## Approaches

| Approach | Trade-off |
| --- | --- |
| **Scale sets, Go (chosen)** | GitHub keeps the queue, and most delivery code disappears. Depends on a Public Preview client, and we must share capacity between scale sets ourselves. |
| Go port of the webhook design | Known behavior. Keeps the tunnel, deduplication, and backstop, and needs a new durable queue. |
| Keep TypeScript, fix the backstop | Cheapest. Keeps every moving part and the language the owner wants to leave. |

## What the spike showed

- The current GitHub App permissions can create a repository scale set on the
  personal account. Read access also worked for two `iumalabs` repositories.
- A scale set with labels `self-hosted` and `<tier>` received jobs using
  `runs-on: [self-hosted, <tier>]`.
- With capacity 1 and 2, extra jobs waited at GitHub.
- After `SIGKILL`, GitHub refused a new session for 73 seconds, then work
  resumed. After `SIGTERM`, the new session opened immediately.
- An assigned job waited about three minutes without a runner and still ran.
- Messages alone are not enough to start runners. One job stalled because its
  message arrived while the previous container was still exiting.

## Architecture

```
GitHub Actions service
  ^ long poll, one session per (repository, tier)
  |
orchestrator (one Go process)
  |- pool x 14        session loop, desired runner count
  |- budget           shared tier and total limits
  |- reconciler       starts missing runners, cleans up finished ones
  v
Podman or Docker socket -> runner containers
```

### Scale sets

Scale sets are registered per repository, because a personal account has no
organization scope. Using the same scope for `iumalabs` avoids a new App
permission. Only tiers that a repository uses get a scale set:

| Repository | Tiers |
| --- | --- |
| iumalabs/example-bot | general |
| iumalabs/example-site, example-dash, example-api | general, deploy |
| maksimyugai/example-game | general, deploy |
| maksimyugai/example-pdf | general, deploy, docker |
| maksimyugai/github-runners | general, docker |

That is 14 scale sets. `iumalabs/example-web` uses only GitHub-hosted runners, so
it gets none. Each scale set is named after its tier and labeled `self-hosted`
plus the tier. The service creates missing scale sets at startup. It never
deletes them by itself; the `delete-scale-sets` subcommand does that for one
repository.

### Pool

Each pool runs independently. An error in one is logged and retried with
backoff, and does not affect the others. A session conflict is retried every 10
seconds, because it is expected after a crash.

The pool uses the client's session API with its own poll loop instead of the
`listener` package. `listener` applies a new capacity only to the next poll, up
to about 50 seconds later. Our loop cancels the open poll when capacity changes.
A message is acknowledged only after it has been handled, so a canceled poll
loses nothing.

Any `JobAvailable` message is passed to `AcquireJobs`. The spike received none,
but the client documentation requires it.

### Reconciler

The desired number of runners is `TotalAssignedJobs` from the latest statistics,
never a count of messages. The actual number comes from listing containers by
label, so a restarted process finds runners started by its predecessor.

Reconciliation runs after each message, when a container exits, and every 5
seconds. A finished container counts as active until its `JobCompleted` message
arrives or 60 seconds pass. This avoids starting a spare runner from stale
statistics. A spare runner is still harmless: the existing entrypoint watchdog
stops it after 120 seconds.

### Shared limits

The limits keep their current meaning and values: 7 general, 3 docker, 2 deploy,
12 in total, across all repositories. This is the hardest part of the design,
because GitHub only knows the capacity of each scale set.

- A pool reports its active runners plus the slots free in its tier and in
  total. With no free slots it reports only its active runners, so GitHub
  assigns it nothing new.
- When the number of free slots changes, affected pools poll again at once.
- Simultaneous bursts in several repositories can still assign more jobs than
  there are slots. The extra jobs wait locally, oldest first, and take the next
  free slots.
- The limit on running containers is strict. Only assignments can overshoot.

GitHub requeues an assigned job that gets no runner in time, up to three times.
The exact timeout is unknown, so it must be measured before this part is built
(see Verification).

### Containers

The service uses the Docker Engine API over the mounted socket through the
official Go client. Podman serves the same API, and the current orchestrator
already reaches Podman this way through the Docker CLI. The CLI then leaves the
image, and the JIT config no longer appears in process arguments.

Behavior to carry over from `src/docker-run.ts`, with its tests:

- DNS servers `1.1.1.1` and `8.8.8.8`.
- Four cache mounts, with separate private and public volume pools.
- For the docker tier: the socket at the same path on both sides,
  `DOCKER_HOST`, the socket group, and a work folder at an identical host path.
- The `shared-runner-` name prefix.

Containers also get labels for repository, tier, and scale set ID. They are no
longer auto-removed. When one exits, the service logs its exit code, adds the
last log lines if it failed, and removes it.

The docker tier currently ends with `rm: cannot remove ... Device or resource
busy`, because the entrypoint deletes its own mount point. The entrypoint will
delete only the contents, and the orchestrator will remove the empty directory.
For this, Compose mounts `/tmp/github-runners-work` into the orchestrator.

### Cache isolation

The service reads repository visibility from the GitHub API and caches it for
five minutes. Only an explicit `private: true` selects the private pool. Any
error selects the public pool, as today.

### Shutdown

On `SIGTERM` the service stops polling, closes its sessions, and exits. Running
containers continue, and the next process adopts them. Compose gets a 30 second
stop timeout so sessions close cleanly.

### Configuration

`orchestrator.env` stays, so `scripts/update-runner-version.sh` and a rollback
keep working. Entries in `GITHUB_REPOS` gain a `tiers` list, which the old
service ignores. `WEBHOOK_SECRET` and `PORT` become unused.

## Code layout

```
cmd/orchestrator/     flags, wiring, signals, delete-scale-sets
internal/config/      environment parsing and validation
internal/github/      repository visibility
internal/pool/        session loop for one scale set
internal/budget/      tier and total limits, waiting order
internal/runner/      container specification, Engine API, cleanup
```

The module is at the repository root. Dependencies: `actions/scaleset`, pinned to
v0.5.0, and the Docker client. Other needs use the standard library where it is
enough. Logs are structured, through `log/slog`. The image is a static binary on
a minimal base.

## Migration

1. Add a `SKIP_REPOS` setting to the current orchestrator. It launches runners
   for any repository that sends a webhook, so it must learn to ignore migrated
   ones.
2. Build the Go service next to the TypeScript one and add a workflow that runs
   its tests, since the repository has none today.
3. Run both services. Move `github-runners` first, then `example-bot`, the other
   `iumalabs` repositories, `example-game`, and `example-pdf` last. Move a
   repository only while it has no queued jobs.
4. Both services have their own limits during this period. Split the 12 slots
   between them so the host is not overloaded.
5. After a week without a lost job, delete the TypeScript code, `cloudflared`,
   and the tunnel and webhook secrets, then disable the App webhook. Update the
   README, runbook, `fetch-secrets.sh`, and the image workflow.

To roll back a repository, remove it from the Go service, run
`delete-scale-sets` for it, and take it out of `SKIP_REPOS`. Jobs still queued at
that moment may need a manual rerun.

## Verification

Measure these with the spike before building the affected part:

1. How long an assigned job can wait for a runner before GitHub requeues it, and
   what happens after the third time. If waiting jobs can fail, a pool must
   report fewer free slots, at the cost of slower bursts.
2. That canceling a poll and reporting lower capacity stops new assignments.

Automated tests cover capacity sharing, reconciliation after a restart, stale
statistics, container specifications, and cache pool selection. They use fake
GitHub and container clients.

Before the second repository moves, check on the real host:

- `SIGKILL` during a running job: the job finishes, and queued jobs start.
- A burst larger than the limits: every job completes, within the limits.
- A docker tier job that bind-mounts `$PWD`.

## Risks

- The client is in Public Preview. Pin the version and read release notes before
  upgrading.
- After a crash, new jobs wait for the old session to expire, 73 seconds in the
  spike. Running jobs are not affected.
- Free slots go to whichever pool GitHub serves first, so a busy repository can
  delay others. Per-repository limits can be added if that happens.

## Left to the builder

Internal interfaces, backoff values, log field names, and the choice of minimal
base image.
