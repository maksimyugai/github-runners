#!/usr/bin/env bash
# Retry only the Go proxy DNS timeout seen on self-hosted runners.
set -euo pipefail

export GOBIN="${RUNNER_TEMP:?}/bin"
# A versioned go install ignores the project go.mod. Build the scanner
# with the same Go version as the packages it will load.
GOTOOLCHAIN="$(go env GOVERSION)"
export GOTOOLCHAIN
for attempt in 1 2 3; do
  if output="$(go install golang.org/x/vuln/cmd/govulncheck@v1.11.0 2>&1)"; then
    exit 0
  else
    status=$?
  fi
  printf '%s\n' "$output" >&2
  if (( attempt == 3 )) || ! grep -Eq 'dial tcp: lookup proxy\.golang\.org .*: i/o timeout$' <<<"$output"; then
    exit "$status"
  fi
  delay=$((attempt * 5))
  echo "Go proxy DNS lookup timed out. Retrying installation in ${delay}s." >&2
  sleep "$delay"
done
