# Runner Switch Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** One `workflow_dispatch` button in this repository moves every served repository's jobs to GitHub-hosted runners and back.

**Architecture:** A Bash script sets or deletes the `RUNNER_MODE` repository variable in every repository one GitHub App installation can reach. A workflow on `ubuntu-latest` gets one installation token per owner and runs the script once per owner. Every self-hosted `runs-on` reads the variable.

**Tech Stack:** Bash, `gh` CLI (preinstalled on `ubuntu-latest`), GitHub Actions, `actions/create-github-app-token`.

**Spec:** `docs/superpowers/specs/2026-12-24-runner-switch-design.md`

## Global Constraints

- Variable name `RUNNER_MODE`; only the value `hosted` moves jobs; unset or any other value keeps self-hosted.
- Hosted runner label: `ubuntu-latest`.
- Plain form: `runs-on: ${{ vars.RUNNER_MODE == 'hosted' && 'ubuntu-latest' || fromJSON('["self-hosted", "<tier>"]') }}`
- Fork-safe form: `runs-on: ${{ ((github.event_name == 'pull_request' && github.event.pull_request.head.repo.full_name != github.repository) || vars.RUNNER_MODE == 'hosted') && 'ubuntu-latest' || fromJSON('["self-hosted", "<tier>"]') }}`
- Owners: `maksimyugai`, `iumalabs`. App: `shared-runners-orchestrator`.
- Secrets of this repository: variable `RUNNER_APP_CLIENT_ID`, secret `RUNNER_APP_PRIVATE_KEY` (stored by the owner; agents must not read pass-cli).
- Code, comments and commit messages in English; Conventional Commits; no AI attribution.

## Review Focus

- A repository where the variable cannot be set (App lacks access, API error): the run must continue with the others and fail at the end, naming the repository.
- Switching to `self-hosted` when the variable does not exist: not an error.
- Switching to `hosted` when the variable already exists: updates it, not an error.
- An unknown `mode` argument: exit non-zero before touching any repository.
- A fork pull request in a public repository while `RUNNER_MODE=hosted` or unset: always `ubuntu-latest`, never self-hosted.

---

### Task 1: The switch script

**Files:**
- Create: `scripts/switch-runners.sh`
- Create: `tests/switch-runners.sh`
- Modify: `.github/workflows/ci.yml` (add a step `bash tests/switch-runners.sh` next to the other Bash tests)

**Interfaces:**
- Produces: `scripts/switch-runners.sh <hosted|self-hosted>`; reads `GH_TOKEN` (an installation token); lists repositories with `gh api --paginate /installation/repositories --jq '.repositories[].full_name'`; for `hosted` runs `gh variable set RUNNER_MODE --body hosted --repo <repo>`; for `self-hosted` runs `gh variable delete RUNNER_MODE --repo <repo>` and treats "not found" as success. Prints one line per repository (`<repo>: hosted` / `<repo>: self-hosted` / `<repo>: FAILED`). Exits 1 if any repository failed, 2 on a bad argument, else 0.

- [ ] **Step 1: Write the failing test** `tests/switch-runners.sh`, following the style of `tests/update-host.sh`: a fake `gh` in `$tmp/bin` that logs its arguments to `$tmp/calls` and answers from scenario files. Scenarios and assertions:
  - `hosted`: two repositories `o/a`, `o/b` → calls contain `variable set RUNNER_MODE --body hosted --repo o/a` and the same for `o/b`; exit 0.
  - `self-hosted`: fake `gh variable delete` fails with `HTTP 404` for `o/a` → exit 0, output has `o/a: self-hosted`.
  - `partial`: `variable set` fails for `o/a` with `HTTP 403` → `o/b` is still set; output has `o/a: FAILED`; exit 1.
  - `bad-mode`: argument `cloud` → exit 2, `$tmp/calls` is empty.
- [ ] **Step 2: Run `bash tests/switch-runners.sh`** — expected: fails, script missing.
- [ ] **Step 3: Implement `scripts/switch-runners.sh`** per the interface. `set -euo pipefail`; collect failures instead of exiting on the first.
- [ ] **Step 4: Run `bash tests/switch-runners.sh` and `bash -n scripts/switch-runners.sh`** — expected: all scenarios pass.
- [ ] **Step 5: Add the test step to `ci.yml`, commit** `feat: add a script that switches served repositories between runner kinds`.

### Task 2: The button, this repository's own jobs, and the RUNBOOK

**Files:**
- Create: `.github/workflows/switch-runners.yml`
- Modify: `.github/workflows/ci.yml`, `publish-images.yml`, `release-please.yml` (`runs-on` lines)
- Modify: `deploy/RUNBOOK.md`

**Interfaces:**
- Consumes: `scripts/switch-runners.sh` from Task 1.

- [ ] **Step 1: Write `switch-runners.yml`**: `on: workflow_dispatch` with required `choice` input `mode` (`hosted`, `self-hosted`); `permissions: contents: read`; one job on `ubuntu-latest`; steps: checkout; two `actions/create-github-app-token` steps (`owner: maksimyugai`, `owner: iumalabs`; `client-id: ${{ vars.RUNNER_APP_CLIENT_ID }}`, `private-key: ${{ secrets.RUNNER_APP_PRIVATE_KEY }}`); two script runs with `GH_TOKEN` from each token, both allowed to run even if the first fails (`if: ${{ !cancelled() }}`); write output to `$GITHUB_STEP_SUMMARY`; for `hosted` the summary ends with a reminder that private repositories now spend minutes until switched back. Pin action versions like the other workflows.
- [ ] **Step 2: Change `runs-on`** in this repository: `ci.yml` to the fork-safe form with tier `general` (after rebasing on #104 if merged; otherwise from the plain line), `publish-images.yml` plain form `docker`, `release-please.yml` plain form `general`.
- [ ] **Step 3: RUNBOOK**: new section "Both hosts are off" (when to press the button, what it costs, how to switch back, where the secrets live); the "Serve another repository" step that changes `runs-on` points to both forms.
- [ ] **Step 4: Verify** with `podman run --rm -v "$PWD":/repo:ro,Z -w /repo docker.io/rhysd/actionlint:latest -no-color` — expected: no findings except the known custom-label warnings.
- [ ] **Step 5: Commit** `feat: add a button that moves all jobs to GitHub-hosted runners`, rebase on `origin/main`, push, open the PR (Closes #105 only after Task 4; until then Refs #105).

### Task 3: Owner setup and live test (needs the owner)

- [ ] **Step 1: Owner** adds repository permissions Variables: write and Actions: write to the App, accepts them on both installations, stores `RUNNER_APP_CLIENT_ID` (variable) and `RUNNER_APP_PRIVATE_KEY` (secret) in this repository.
- [ ] **Step 2:** Merge of the Task 1–2 PR by the owner. Run the button with `hosted`; expected: summary lists every repository of both installations as `hosted`, `gh variable get RUNNER_MODE --repo maksimyugai/example-applet` prints `hosted`.
- [ ] **Step 3: Queued jobs experiment** (after the first Task 4 PR, `example-applet`, is merged; with the owner's consent, because CI pauses for a few minutes): stop the orchestrator on both hosts, start a `example-applet` CI run so it queues, run the button with `hosted`, cancel the run and `gh run rerun` it, then start both orchestrators again. If the re-run lands on `ubuntu-latest`, add a requeue step to the script in a follow-up PR (cancel queued runs, wait until they complete, re-run them; with a test scenario). Otherwise the RUNBOOK says queued runs must be re-triggered by a push or a manual run.
- [ ] **Step 4:** Run the button with `self-hosted`; expected: variable gone everywhere, next CI run is on a self-hosted runner.

### Task 4: Roll out `runs-on` to the served repositories

One worktree, branch, issue and PR per repository, `<PREFIX>-<issue>-runner-switch`; first `maksimyugai/example-applet` (also used in Task 3), then the rest: example-chat, example-game, example-pdf, example-bot, example-site, example-dash, example-api, example-web, example-feed.

- [ ] **Step 1:** Replace every self-hosted `runs-on` with the plain form, and every fork-safe one with the fork-safe form, keeping each job's tier; leave `ubuntu-latest` jobs alone. Update comments that describe the old line.
- [ ] **Step 2:** Verify with actionlint (same command) and `grep -n 'runs-on' .github/workflows/*` — expected: no bare `[self-hosted, …]` left.
- [ ] **Step 3:** Commit `ci: let the runner switch move jobs to GitHub-hosted runners`, push, open the PR; CI of the PR must still run self-hosted.
- [ ] **Step 4:** After all are merged, close #105 with the list of PRs.
