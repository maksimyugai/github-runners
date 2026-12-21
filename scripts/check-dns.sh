#!/usr/bin/env bash
# Run the same Go resolver on the host and in a disposable runner container.
set -euo pipefail
if [[ $# != 1 ]]; then
  echo "Usage: bash scripts/check-dns.sh RUNNER_BASE_IMAGE" >&2
  exit 2
fi
cd "$(dirname "$0")/.."
tmp="$(mktemp -d)"
network=""
cleanup() {
  rm -rf -- "$tmp"
  if [[ -n "$network" ]]; then
    podman network rm "$network" >/dev/null
  fi
}
trap cleanup EXIT
CGO_ENABLED=0 go build -o "$tmp/probe" ./cmd/dns-probe
rounds="${ROUNDS:-20}"
# Joining or leaving the live bridge can change its MAC and disrupt jobs.
network="$(podman network create --disable-dns "gr-dns-${tmp##*.}")"

measure() {
  local label="$1"
  shift
  "$@" | sed -u "s/^/$label /"
}

measure host "$tmp/probe" -rounds "$rounds" &
host=$!
result=0
measure runner podman run --rm --pull=never --network "$network" \
  --dns 1.1.1.1 --dns 8.8.8.8 -v "$tmp/probe:/probe:ro" \
  --entrypoint /probe "$1" -rounds "$rounds" || result=1
wait "$host" || result=1
exit "$result"
