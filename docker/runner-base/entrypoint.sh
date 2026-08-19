#!/usr/bin/env bash
set -euo pipefail

if [[ -z "${JIT_CONFIG:-}" ]]; then
  echo "JIT_CONFIG env var is required" >&2
  exit 1
fi

# The official actions/runner binary accepts a base64 JIT config directly,
# self-registers, runs exactly one job, then exits — no config.sh/registration
# token flow needed (see spec §2 / GitHub's generate-jitconfig docs).
exec ./run.sh --jitconfig "${JIT_CONFIG}"
