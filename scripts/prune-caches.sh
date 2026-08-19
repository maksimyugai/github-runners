#!/usr/bin/env bash
set -euo pipefail

# Deletes files untouched for more than MAX_AGE_DAYS from each shared cache
# volume. Run via host cron (see deploy/RUNBOOK.md) — not invoked by the
# orchestrator itself. Starting retention of 14 days is a tuning default,
# not a hard requirement; adjust once real disk usage is observed.
MAX_AGE_DAYS="${MAX_AGE_DAYS:-14}"

for volume in deno-cache npm-cache playwright-cache; do
  echo "Pruning ${volume} (older than ${MAX_AGE_DAYS} days)..."
  docker run --rm \
    -v "${volume}:/data" \
    ubuntu:24.04 \
    find /data -type f -mtime "+${MAX_AGE_DAYS}" -delete
done
