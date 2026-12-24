# Security policy

## Supported versions

Only the newest release is supported. Hosts update to it every day, and fixes
are not backported.

## Reporting a vulnerability

Please do not open a public issue. Report it privately on GitHub: open the
**Security** tab of this repository and choose **Report a vulnerability**.

Include what is affected (the orchestrator, a runner image, a script or a
workflow), the release, how to reproduce it, and what an attacker gains. You
will get an answer within a week. Once a fix is released, the advisory is
published, with credit if you want it.

## Scope

In scope:

- the orchestrator in `cmd/` and `internal/`;
- the runner images in `docker/`;
- the host scripts and systemd units in `scripts/` and `deploy/`;
- the workflows in `.github/workflows/`, for example a way for an untrusted
  pull request to reach secrets or a self-hosted runner.

Out of scope, because these are documented limitations rather than flaws:

- **The runners are not a sandbox.** The runner user has `sudo` inside its
  container, and the `docker` tier reaches the host's container engine, which
  amounts to control of that user on the host. A workflow that sends untrusted
  code to these runners, such as a fork's pull request, is a configuration
  error. See the security section at the top of [`deploy/RUNBOOK.md`](deploy/RUNBOOK.md).
- Jobs of one repository can read what other jobs of the same cache pool left
  in the shared caches. Pools separate private repositories, public
  repositories and the `deploy` tier, not individual repositories.
- Anything that needs control of the host or of the GitHub App's private key.
