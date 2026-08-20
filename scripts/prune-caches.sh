#!/usr/bin/env bash
set -euo pipefail

# Deletes top-level cache entries untouched for more than MAX_AGE_DAYS from each
# shared cache volume. Run via host cron (see deploy/RUNBOOK.md) — not invoked
# by the orchestrator itself. Starting retention of 14 days is a tuning default,
# not a hard requirement; adjust once real disk usage is observed.
#
# Pruning whole shallow directories rather than individual files is deliberate:
# file-level deletion can strip a Playwright browser's binary while leaving its
# directory and bookkeeping behind, so Playwright believes the browser is
# installed and fails confusingly much later, far from prune time.
MAX_AGE_DAYS="${MAX_AGE_DAYS:-14}"

# Picks the real binary, not a shell alias — cron runs this non-interactively,
# so a `docker=podman` alias set up in an interactive shell's rc file is
# invisible here and would otherwise fail with "command not found". Podman is
# checked first (matches src/container-runtime.ts's default preference); set
# CONTAINER_ENGINE explicitly to skip detection.
if [[ -z "${CONTAINER_ENGINE:-}" ]]; then
  if command -v podman >/dev/null 2>&1; then
    CONTAINER_ENGINE="podman"
  elif command -v docker >/dev/null 2>&1; then
    CONTAINER_ENGINE="docker"
  else
    echo "No container engine found on PATH (looked for podman, docker)." >&2
    exit 1
  fi
fi

for volume in deno-cache npm-cache playwright-cache toolcache-cache \
              deno-cache-public npm-cache-public playwright-cache-public toolcache-cache-public; do
  echo "Pruning ${volume} (older than ${MAX_AGE_DAYS} days) via ${CONTAINER_ENGINE}..."
  "$CONTAINER_ENGINE" run --rm \
    -v "${volume}:/data" \
    docker.io/library/ubuntu:24.04 \
    find /data -mindepth 1 -maxdepth 2 -type d -mtime "+${MAX_AGE_DAYS}" -exec rm -rf {} +
done
