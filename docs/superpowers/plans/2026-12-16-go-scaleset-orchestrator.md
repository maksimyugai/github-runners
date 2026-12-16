# Go Scale Set Orchestrator Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [x]`) syntax for tracking.

**Goal:** A Go service that runs GitHub Actions jobs in local containers through runner scale sets, ready to take over one repository at a time.

**Architecture:** One poll loop per (repository, tier) records how many jobs GitHub assigned. A single reconcile goroutine compares that with the real containers, starts missing runners, and computes the capacity each loop reports. Slot sharing is a pure function, so it can be tested without GitHub or Podman.

**Tech Stack:** Go 1.27.3, `github.com/actions/scaleset` v0.5.0, `github.com/moby/moby/client`, `github.com/golang-jwt/jwt/v5`.

**Spec:** `docs/superpowers/specs/2026-12-16-go-scaleset-orchestrator-design.md`

## Global Constraints

- Module `github.com/maksimyugai/github-runners` at the repository root; `go 1.27.3`.
- `actions/scaleset` stays pinned to v0.5.0. Use its session API, not its `listener` package.
- Container names start with `shared-runner-`. Work folders live in `/tmp/github-runners-work/<name>`.
- DNS is `1.1.1.1`, then `8.8.8.8`.
- Limits come from the existing variables: `MAX_CONCURRENT_TOTAL`, `TIER_GENERAL_MAX_CONCURRENT`, `TIER_DOCKER_MAX_CONCURRENT`, `TIER_DEPLOY_MAX_CONCURRENT`.
- Only an explicit `private: true` selects the private cache pool. Any error selects the public pool.
- Secrets and JIT configs never appear in logs, errors, or process arguments.
- The TypeScript service stays untouched and deployable until Task 8 succeeds.
- Conventional Commits, in English, with `Refs #13`.

## Measurements

Made with the spike (#12) before this plan.

| Question | Result |
| --- | --- |
| Does lowering capacity stop new assignments? | Yes. With capacity 0, a queued job stayed unassigned for two minutes. |
| Does raising it take effect at once? | Yes. The job was assigned one second after the open poll was canceled and repeated with capacity 1. |
| How long can an assigned job wait for a runner? | Five minutes. GitHub then withdraws the assignment and assigns the job again. The same happened after the second five minutes. The third assignment lasted longer, and the job was still queued after 18 minutes. |

## Review Focus

- A container exits before its `JobCompleted` message arrives: no spare runner starts. (Task 5)
- `JobCompleted` arrives while the container is still exiting, and another job is already assigned: the new job gets a runner once the slot is free. (Task 5)
- GitHub or Podman fails for one repository: the others keep running. (Task 5)
- A repository in `GITHUB_REPOS` has no matching installation, or has an unknown tier: startup fails and names the entry. (Task 1)
- The process restarts while more containers run than the new, lower limit allows: nothing is killed, and nothing starts until there is room. (Task 2)

## File Structure

| File | Responsibility |
| --- | --- |
| `cmd/orchestrator/main.go` | Flags, wiring, signals, `delete-scale-sets` |
| `internal/config/config.go` | Environment to validated `Config` |
| `internal/budget/budget.go` | Pure slot allocation |
| `internal/runner/spec.go` | Container options for a runner |
| `internal/runner/engine.go` | Docker Engine API calls |
| `internal/github/visibility.go` | App token and cached repository visibility |
| `internal/orchestrator/manager.go` | Pool state, reconcile loop |
| `internal/orchestrator/poll.go` | Scale set session and poll loop |
| `deploy/orchestrator-go.Dockerfile` | Static image; replaces the old one at retirement |
| `.github/workflows/ci.yml` | Go and Deno checks |

---

### Task 0: Let the old orchestrator skip migrated repositories

- [x] `SKIP_REPOS`, in PR #15.

### Task 1: Configuration

**Files:** Create `go.mod`, `internal/config/config.go`; Test `internal/config/config_test.go`

**Interfaces, produced:**

```go
type Tier struct { Name, Image string; Max int; UseSocket bool }
type Repo struct { Owner, Name string; InstallationID int64; Tiers []string }
type Config struct {
	AppID, PrivateKey string
	Repos             []Repo
	Tiers             map[string]Tier // general, docker, deploy
	MaxTotal          int
	HostSocketPath    string // default /var/run/docker.sock
}
func Load(getenv func(string) string) (Config, error)
```

- [x] **Step 1: Write failing tests**
  - `TestLoad`: a complete environment. A literal `\n` in the key becomes a newline. General and deploy use `IMAGE_RUNNER_BASE`; docker uses `IMAGE_RUNNER_DOCKER` with `UseSocket: true`.
  - `TestLoadSkipsReposWithoutTiers`: an entry without `tiers` is left out of `Repos`, because the old service still owns it.
  - `TestLoadErrors`, table-driven. Each error names the variable or entry: missing `GITHUB_APP_ID`, invalid JSON, limit `0`, limit `abc`, unknown tier `gpu`, owner without an installation, duplicate repository.
- [x] **Step 2: Run** `go test ./internal/config`. Expected: FAIL, `undefined: Load`.
- [x] **Step 3: Implement `Load`.** Report all problems together with `errors.Join`.
- [x] **Step 4: Run** the same command. Expected: PASS.
- [x] **Step 5: Commit** `feat: load the Go orchestrator configuration`

### Task 2: Slot allocation

**Files:** Create `internal/budget/budget.go`; Test `internal/budget/budget_test.go`

**Interfaces, produced:**

```go
type Key struct { Repo, Tier string } // Repo is "owner/name"
type Pool struct {
	Key          Key
	Assigned     int       // jobs GitHub assigned, running ones included
	Occupied     int       // containers holding a slot
	Served       int       // assigned jobs that already have a runner
	WaitingSince time.Time // when Assigned first exceeded Served
}
type Limits struct { Total int; Tier map[string]int }
// Allocate returns runners to start, in order, and the capacity to report.
func Allocate(l Limits, pools []Pool) (start []Key, capacity map[Key]int)
```

Rules: a pool needs `Assigned - Served` runners. Serve the pool with the oldest
`WaitingSince` fully before the next, within the tier and total limits. A pool
blocked by its tier does not block other tiers. Afterwards, `free` is the smaller
of the tier and total slots left. With free slots, capacity is `Assigned` plus
the larger of 1 and `free` divided by the number of pools in the tier. Without
them it is `Assigned`.

Sharing the free slots follows from the measurements. A raised capacity takes
effect within a second, so small offers cost little, while offering every slot to
every pool could assign far more jobs than fit within five minutes.

- [x] **Step 1: Write failing table tests** for the rules above, a lowered limit, an unreported finish, and a runner that is shutting down.
- [x] **Step 2: Run** `go test ./internal/budget`. Expected: FAIL, `undefined: Allocate`.
- [x] **Step 3: Implement `Allocate`.**
- [x] **Step 4: Run** the same command. Expected: PASS.
- [x] **Step 5: Commit** `feat: share runner slots between scale sets`

### Task 3: Runner containers

**Files:** Create `internal/runner/spec.go`, `internal/runner/engine.go`; Modify `docker/runner-base/entrypoint.sh`; Test `internal/runner/spec_test.go`, `internal/runner/engine_test.go`

**Interfaces, produced:**

```go
type Spec struct {
	Name, Image, Repo, Tier, JITConfig string
	Private                            bool
	SocketPath, SocketGID, WorkDir     string // docker tier only
}
type Container struct {
	ID, Name, Repo, Tier string
	State                State // Running, Created, Exited
	Created              time.Time
}
func options(s Spec) client.ContainerCreateOptions
type Engine struct{ /* *client.Client */ }
func NewEngine(host string) (*Engine, error)
func (e *Engine) EnsureImage(ctx context.Context, image string) error // pulls only if missing
func (e *Engine) Start(ctx context.Context, s Spec) error             // removes the container if start fails
func (e *Engine) List(ctx context.Context) ([]Container, error)       // stopped ones too
func (e *Engine) Remove(ctx context.Context, c Container) error       // container, then its empty work folder
func (e *Engine) Result(ctx context.Context, id string, lines int) (exitCode int, tail string, err error)
```

Labels: `github-runners.managed-by=scaleset`, `github-runners.repo`,
`github-runners.tier`. `List` filters on the first, so it never touches
containers of the old orchestrator.

- [x] **Step 1: Write failing tests for `options`**, porting every case in `src/docker-run.test.ts`: DNS order, four cache mounts, socket at the same path with `DOCKER_HOST`, group added only when known, work folder with `HOST_WORK_DIR`. Add: `Private: false` mounts the four `-public` volumes, and `AutoRemove` is false.
- [x] **Step 2: Write failing tests for `Engine`** against an `httptest` server: `Start` removes the container when the start call returns 500, and its error does not contain the JIT config; `List` maps labels and state; `Remove` treats 404 as success.
- [x] **Step 3: Run** `go test ./internal/runner`. Expected: FAIL to compile.
- [x] **Step 4: Implement both files.**
- [x] **Step 5: Change the cleanup in `entrypoint.sh`** to `sudo find "${HOST_WORK_DIR}" -mindepth 1 -delete`. The folder is a mount point, so the container cannot remove it.
- [x] **Step 6: Run** `go test ./internal/runner` and `bash -n docker/runner-base/entrypoint.sh`. Expected: PASS, no output.
- [x] **Step 7: Commit** `feat: run job containers through the Engine API`

### Task 4: Repository visibility

**Files:** Create `internal/github/visibility.go`; Test `internal/github/visibility_test.go`

**Interfaces, produced:**

```go
func NewVisibility(appID, privateKeyPEM string, opts ...Option) (*Visibility, error) // options: base URL, clock
func (v *Visibility) Private(ctx context.Context, owner, repo string, installationID int64) bool
```

- [x] **Step 1: Write failing tests** with `httptest`: true only for `"private": true`; false for `"private": false`, a missing field, 404, and a timeout; a second call within five minutes sends no request, and one after that does; a failure is logged and not cached.
- [x] **Step 2: Run** `go test ./internal/github`. Expected: FAIL to compile.
- [x] **Step 3: Implement.** Sign an RS256 JWT, exchange it at `POST /app/installations/{id}/access_tokens`, then call `GET /repos/{owner}/{repo}`. Use a 10 second timeout.
- [x] **Step 4: Run** the same command. Expected: PASS.
- [x] **Step 5: Commit** `feat: select the cache pool by repository visibility`

### Task 5: Manager and poll loops

**Files:** Create `internal/orchestrator/manager.go`, `internal/orchestrator/poll.go`; Test `internal/orchestrator/manager_test.go`, `internal/orchestrator/poll_test.go`

**Interfaces:** Consumes everything above. Produces:

```go
type Containers interface { Start; List; Remove; Result } // signatures from Task 3
type Session interface { // satisfied by *scaleset.MessageSessionClient
	GetMessage(ctx context.Context, lastMessageID, maxCapacity int) (*scaleset.RunnerScaleSetMessage, error)
	DeleteMessage(ctx context.Context, messageID int) error
	AcquireJobs(ctx context.Context, requestIDs []int64) ([]int64, error)
	Session() scaleset.RunnerScaleSetSession
	Close(ctx context.Context) error
}
type ScaleSet interface { // one per pool, wraps *scaleset.Client
	Open(ctx context.Context) (Session, error) // creates the scale set if missing
	JITConfig(ctx context.Context, runnerName, workFolder string) (string, error)
}
func NewManager(cfg config.Config, c Containers, sets map[budget.Key]ScaleSet, private func(context.Context, config.Repo) bool, socketGID string) *Manager
func (m *Manager) Run(ctx context.Context)
```

Behavior:

- Poll loops only record state and wake the reconcile goroutine, the sole caller of `Containers`. It also runs every 2 seconds. This replaces the exit events in the spec and is simpler.
- `Served` is running containers whose `JobCompleted` has not arrived, plus exited ones in the same situation, for up to 60 seconds.
- The runner exits with code 0 even when it cannot register, so a container that never logged `Running job:` is reported as failed too.
- A container in state `created` for over a minute is removed.
- A failed start delays that pool by 10 seconds. A start has a 30 second timeout.
- A changed capacity cancels the open poll. A message is acknowledged after its state is recorded. State comes from `Statistics.TotalAssignedJobs`, including the initial session statistics.
- A session conflict retries every 10 seconds. Other errors back off from 1 to 60 seconds and reopen the session.
- On cancellation, loops close their sessions with a 10 second timeout. Containers keep running.

- [x] **Step 1: Write failing manager tests** with fakes and `testing/synctest`:
  - `TestStartsAssignedJobs`, `TestAdoptsRunningContainersAfterRestart`
  - `TestNoSpareRunnerBeforeCompletionArrives`: assigned 1, container exits, no second start within 60 seconds; after 60 seconds one start
  - `TestNextJobStartsWhenCompletionArrivesFirst`
  - `TestStartFailureDoesNotAffectOtherPools`
  - `TestFailedContainerLogsTailAndIsRemoved`
  - `TestShutdownLeavesContainersRunning`
- [x] **Step 2: Write failing poll tests:** capacity change repeats the poll with the new value and the same last message ID; a message is acknowledged once, after it is recorded; `JobAvailable` messages are acquired; a conflict retries after 10 seconds; the session closes on cancellation.
- [x] **Step 3: Run** `go test -race ./internal/orchestrator`. Expected: FAIL to compile.
- [x] **Step 4: Implement both files.**
- [x] **Step 5: Run** the same command. Expected: PASS.
- [x] **Step 6: Commit** `feat: reconcile scale set jobs with runner containers`

### Task 6: Command, image, and CI

**Files:** Create `cmd/orchestrator/main.go`, `deploy/orchestrator-go.Dockerfile`, `.github/workflows/ci.yml`; `deploy/docker-compose.scaleset.yml`; Modify `.gitignore`, `deploy/orchestrator.env.example`, `.github/workflows/publish-images.yml`

- [x] **Step 1: Implement `main.go`.** `orchestrator` runs the service; `orchestrator delete-scale-sets owner/repo` deletes that repository's scale sets and works after the repository has left `GITHUB_REPOS`, as long as its owner has an installation. Log JSON through `slog`. At startup, call `EnsureImage` for every image in use. Read the socket group from `/var/run/docker.sock`.
- [x] **Step 2: Write the Dockerfile:** build with `CGO_ENABLED=0`, then copy into `gcr.io/distroless/static-debian12`.
- [x] **Step 3: Add `deploy/docker-compose.scaleset.yml`** with the service `orchestrator-go`. The installed `podman-compose` 1.0.6 does not support profiles. It mounts the socket and `/tmp`, whose subfolder would be missing after a reboot, uses its own `orchestrator-go.env`, and has `stop_grace_period: 30s` and `restart: always`.
- [x] **Step 4: Add `ci.yml`** on pull requests, `runs-on: [self-hosted, general]`: `gofmt -l .`, `go vet ./...`, `go test ./...` (the runner image has no C compiler for `-race`), `deno test -A`, `deno lint`. Publish the new image as `github-runners-orchestrator-go`.
- [x] **Step 5: Verify** `go build ./...`, `podman build -f deploy/orchestrator-go.Dockerfile .`, and that the image exits with a clear error when `GITHUB_APP_ID` is missing.
- [x] **Step 6: Commit** `feat: package the Go orchestrator`

### Task 7: Runbook

**Files:** Modify `deploy/RUNBOOK.md`, `README.md`

- [x] **Step 1: Document** how to move one repository, how to move it back, how limits are split while both services run, and the expected session conflict after a crash.
- [x] **Step 2: Commit** `docs: describe the scale set migration`

### Task 8: Pilot on the host

The owner confirms before this task, because it changes the live service. Use
`github-runners` with limits of 2 general, 1 docker, and 1 deploy, and lower the
old service by the same amounts.

- [ ] **Step 1:** Add the repository to `SKIP_REPOS` while it has no queued jobs, restart the old service, then start the new one.
- [ ] **Step 2:** `SIGKILL` the service during a job. Expected: the job succeeds, and the queued jobs start after the session conflict clears.
- [ ] **Step 3:** Queue six jobs. Expected: all succeed, with never more than two general containers.
- [ ] **Step 4:** Run a docker tier job with `docker run -v "$PWD:/x"`. Expected: it succeeds, and its work folder is gone afterwards.
- [ ] **Step 5:** Record the results in #13, then move the other repositories in the order given in the spec.

Removing the TypeScript service, the tunnel, and the webhook gets its own issue
after a week without a lost job.
