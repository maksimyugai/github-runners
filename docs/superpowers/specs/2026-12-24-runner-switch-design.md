# Runner switch: send all jobs to GitHub-hosted runners with one button

Issue: #105

## Why

The service has two hosts: the server runs the jobs and the laptop takes over
when the server has no power. When both are off, for example while the owner
works from another computer during a power cut, every job with a self-hosted
`runs-on` waits in the queue and fails after 24 hours. CI and deploys stop.

The owner wants to move all served repositories to GitHub-hosted runners by
hand, with one button, and to move them back the same way. Workflows must not
be edited at switch time.

## Goals

- One "Switch runners" workflow in this repository, started with a choice of
  `hosted` or `self-hosted` from the Actions tab or the GitHub mobile app.
- It works while both hosts are off.
- After a switch, new jobs in every served repository run where the switch
  says. Jobs already waiting in the queue move too, if GitHub allows it (see
  "Queued jobs").
- With the switch unset or broken, jobs run on the self-hosted runners as they
  do today.

## Non-goals

- Automatic switching when both hosts disappear. A watchdog can set the same
  variable later; this design leaves room for it but does not build it.
- Choosing per repository or per job. The switch moves everything at once.
- Making every job pass on GitHub-hosted runners. Jobs that depend on the
  runner image are listed under "Risks" and are fixed only if they fail.

## Anti-goals

- The switch must not weaken the fork protection of public repositories: a
  fork's pull request must never reach a self-hosted runner, whatever the
  switch says.
- A missing, deleted or misspelled variable must not stop jobs from running.

## Approaches considered

1. **A button workflow that sets a variable (chosen).** Each self-hosted
   `runs-on` reads a repository variable once; the button sets or deletes it
   in every repository. Works from a phone, costs about one GitHub-hosted
   minute per switch.
2. **A script on the owner's computer** (`gh variable set` in a loop). Same
   variable, no workflow, but needs a terminal with `gh` logged in; cannot be
   used from a phone. Rejected by the owner in favour of the button.
3. **Automatic switching** by a heartbeat watchdog (for example a Cloudflare
   Worker cron). Covers unplanned outages but needs heartbeats, a watchdog and
   more credentials. Deferred: it can reuse the variable from approach 1.

There is no way to switch without touching `runs-on` once: GitHub routes a job
only to a runner that has every label in `runs-on`, and GitHub-hosted runners
cannot carry the `self-hosted` label.

## Design

### The variable

`RUNNER_MODE`, a repository variable.

- `hosted`: jobs run on `ubuntu-latest`.
- unset, or any other value: jobs run on the self-hosted tier as today.

### `runs-on` in served repositories

A plain self-hosted job:

```yaml
runs-on: ${{ vars.RUNNER_MODE == 'hosted' && 'ubuntu-latest' || fromJSON('["self-hosted", "general"]') }}
```

A job that already uses the fork-safe form:

```yaml
runs-on: ${{ ((github.event_name == 'pull_request' && github.event.pull_request.head.repo.full_name != github.repository) || vars.RUNNER_MODE == 'hosted') && 'ubuntu-latest' || fromJSON('["self-hosted", "general"]') }}
```

The tier label (`general`, `docker`, `deploy`) stays as it is in each job.
Jobs that already run on `ubuntu-latest` are not touched. The change is the
same for every job, so it fits in one commit per repository.

There are 11 served repositories with about 60 self-hosted `runs-on` lines in
about 30 workflow files. The list of served repositories lives in each host's
`deploy/orchestrator-go.env` as `GITHUB_REPOS`.

### The button

`.github/workflows/switch-runners.yml` in this repository:

- trigger: `workflow_dispatch` with a required choice input `mode`
  (`hosted`, `self-hosted`);
- runs on `ubuntu-latest`, because the self-hosted runners may be off;
- gets an installation token for each owner (`maksimyugai`, `iumalabs`) with
  `actions/create-github-app-token`, from the App ID and private key stored as
  secrets of this repository;
- lists the repositories each installation can reach
  (`GET /installation/repositories`) and, in each, sets `RUNNER_MODE=hosted`
  or deletes the variable;
- writes a summary of what it changed to the job summary and fails if any
  repository could not be changed, naming it.

The repositories are taken from the installations, not from a list in the
workflow, so a newly served repository needs no change here. A repository the
App can reach but that no workflow uses only gets an unused variable.

### Queued jobs

When switching to `hosted`, the button also cancels and re-runs the workflow
runs that are queued in each repository, so they pick up the new value.
Whether a re-run evaluates `vars` again or keeps the old labels is not
documented clearly; it must be checked during implementation. If a re-run
keeps the old labels, this step is dropped and the RUNBOOK says to push or
re-trigger instead.

### Permissions

The existing App `shared-runners-orchestrator` gets two more repository
permissions:

- Variables: write, to set and delete `RUNNER_MODE`;
- Actions: write (today read), to cancel and re-run queued runs.

GitHub then asks the owner to accept the new permissions on both installations
(`maksimyugai` and `iumalabs`). The App's private key is already on both
hosts; storing it as an Actions secret of this repository adds one more place
that holds it.

Reusing this App instead of creating a new one is a call made here: one key to
rotate, installations already cover every served repository. The cost is that
the hosts' key can now also change variables.

### Documentation

`deploy/RUNBOOK.md` gets a section "Both hosts are off": when to press the
button, what it costs, how to switch back, and that a newly served repository
needs the `runs-on` form above. The section on serving a new repository points
to the same form.

## Risks

- **Minutes.** In `hosted` mode private repositories spend their GitHub Actions
  minutes. Public repositories run for free.
- **Jobs that depend on the runner image.** Examples to watch: visual
  regression tests whose screenshots were made on the self-hosted image, and
  jobs that expect tools to be preinstalled. These are fixed in their own
  repositories if they fail in `hosted` mode.
- **Forgetting to switch back.** Jobs then keep spending minutes. The summary
  of a switch to `hosted` says so; a reminder is out of scope.

## Rollout

1. This repository: the button, its secrets, its own `runs-on` lines, RUNBOOK.
2. The owner adds the two permissions to the App and accepts them on both
   installations, then stores the App ID and private key as secrets here.
3. Test on one private repository: switch to `hosted`, run CI, check it ran on
   `ubuntu-latest`; switch back and check it returns.
4. One pull request per remaining served repository.

## Left to the builder

- Exact job summary text and the shape of the script inside the workflow.
- Whether to page through `GET /installation/repositories` (fewer than 100
  repositories today).
- How the RUNBOOK section is worded.
