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

for volume in deno-cache npm-cache playwright-cache toolcache-cache; do
  echo "Pruning ${volume} (older than ${MAX_AGE_DAYS} days)..."
  docker run --rm \
    -v "${volume}:/data" \
    ubuntu:24.04 \
    find /data -mindepth 1 -maxdepth 2 -type d -mtime "+${MAX_AGE_DAYS}" -exec rm -rf {} +
done
