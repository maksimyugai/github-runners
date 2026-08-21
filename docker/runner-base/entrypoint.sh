#!/usr/bin/env bash
set -euo pipefail

if [[ -z "${JIT_CONFIG:-}" ]]; then
  echo "JIT_CONFIG env var is required" >&2
  exit 1
fi

# The Dockerfile chowns these paths to runner:runner at build time, but a
# named volume mounted over them at container start doesn't reliably inherit
# that — Docker's "copy the image directory's content (and ownership) into a
# fresh volume on first mount" isn't consistently replicated by Podman,
# especially rootless, so the mount can land root-owned regardless of what
# the image set up. Re-assert ownership every start rather than assuming the
# engine got it right; reproduced live as "Permission denied" caching an npm
# package under /home/runner/.cache/deno on a real job run.
sudo chown -R runner:runner \
  /home/runner/.cache/deno \
  /home/runner/.npm \
  /home/runner/.cache/ms-playwright \
  /opt/hostedtoolcache

# HOST_WORK_DIR (docker tier only — see src/docker-run.ts's hostWorkDir doc
# comment) is bind-mounted from the host at an identical path, so it needs
# the same ownership fix as the cache volumes above.
if [[ -n "${HOST_WORK_DIR:-}" ]]; then
  sudo chown -R runner:runner "${HOST_WORK_DIR}"
fi

# Best-effort warm-up for a DNS race reproduced live under rootless Podman:
# a job's very first external DNS lookup intermittently fails with
# "getaddrinfo EAI_AGAIN", while later lookups in the same job succeed —
# consistent with slirp4netns's DNS proxy not being fully ready in the
# first moment after container start (the container's resolvers are its
# own, not the host's real ones — confirmed live they differ). Bounded to
# a few seconds; if DNS is genuinely unavailable this just falls through
# and the job fails with its own clear error, same as before.
for _ in 1 2 3 4 5; do
  getent hosts github.com >/dev/null 2>&1 && break
  sleep 1
done

# The official actions/runner binary accepts a base64 JIT config directly,
# self-registers, runs exactly one job, then exits — no config.sh/registration
# token flow needed (see spec §2 / GitHub's generate-jitconfig docs).
if [[ -n "${HOST_WORK_DIR:-}" ]]; then
  # Can't just `exec` here: the host-side directory this job wrote into
  # needs removing once the job is done, or it accumulates under /tmp
  # forever (unlike the cache volumes, this path is unique per job, not
  # reused). sudo covers files left root-owned by a nested `docker run`
  # inside the job (e.g. a tool container that writes as root).
  ./run.sh --jitconfig "${JIT_CONFIG}"
  status=$?
  sudo rm -rf "${HOST_WORK_DIR}"
  exit "${status}"
else
  exec ./run.sh --jitconfig "${JIT_CONFIG}"
fi
