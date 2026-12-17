#!/usr/bin/env bash
set -euo pipefail

# With BLOCK_LAN the orchestrator starts this script as root with NET_ADMIN.
# Close the routes to private networks, then continue as the runner user with
# NET_ADMIN removed for good: it leaves the bounding set, so not even a job's
# sudo gets it back. `exec` leaves no process behind that still has it.
if [[ -n "${BLOCK_LAN:-}" ]]; then
  if ((EUID != 0)); then
    echo "BLOCK_LAN needs a start as root with NET_ADMIN" >&2
    exit 1
  fi
  read -r _ _ gateway _ device _ < <(ip -4 route show default)
  # Only the gateway stays reachable on the container network itself, not
  # other jobs' containers.
  ip route add "${gateway}/32" dev "${device}"
  while read -r subnet _; do
    ip route del "${subnet}" dev "${device}"
  done < <(ip -4 route show dev "${device}" proto kernel)
  for subnet in 10.0.0.0/8 100.64.0.0/10 169.254.0.0/16 172.16.0.0/12 192.168.0.0/16; do
    ip route add unreachable "${subnet}"
  done
  if [[ -n "$(ip -6 route show default)" ]]; then
    ip -6 route add unreachable fc00::/7
  fi

  groups="$(id -G runner | tr ' ' ',')"
  if [[ -n "${DOCKER_HOST:-}" ]]; then
    groups+=",$(stat -c %g "${DOCKER_HOST#unix://}")"
  fi
  unset BLOCK_LAN
  export HOME=/home/runner
  exec setpriv --reuid runner --regid runner --groups "${groups}" \
    --inh-caps=-net_admin --bounding-set=-net_admin "$0" "$@"
fi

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

# HOST_WORK_DIR (docker tier only — see internal/runner/spec.go) is bind-mounted from the host at an identical path, so it needs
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
#
# Run.sh in the background with a watchdog rather than `exec`: a JIT-registered
# runner's assigned job can be cancelled/superseded on GitHub's side (e.g. a
# concurrency-group cancellation racing this container's own startup) before
# it manages to connect — the runner has no way to know and just sits
# "Listening for Jobs" forever, silently occupying a concurrency slot.
# Reproduced live: a runner idle 50+ minutes with zero queued/in_progress jobs
# for that repo. Normal job pickup is single-digit seconds in every real run
# observed, so a generous timeout well above that catches only genuinely
# orphaned runners. `exec` couldn't coexist with this since we need to keep
# running after the runner process to decide whether to kill it and clean up.
JOB_PICKUP_TIMEOUT_SECONDS=120
JOB_LOG="$(mktemp)"
trap 'rm -f "${JOB_LOG}"' EXIT
# Forward termination signals to the runner (and the watchdog) — `exec`
# used to get this for free by replacing the shell outright; backgrounding
# the runner means this script is PID 1 now and must forward explicitly, or
# a `podman stop` would just wait out the full timeout before SIGKILL.
trap 'kill -TERM "${RUNNER_PID:-}" "${WATCHDOG_PID:-}" 2>/dev/null || true' TERM INT

./run.sh --jitconfig "${JIT_CONFIG}" > >(tee "${JOB_LOG}") 2>&1 &
RUNNER_PID=$!

(
  elapsed=0
  while ((elapsed < JOB_PICKUP_TIMEOUT_SECONDS)); do
    grep -q "Running job:" "${JOB_LOG}" 2>/dev/null && exit 0
    kill -0 "${RUNNER_PID}" 2>/dev/null || exit 0
    sleep 5
    elapsed=$((elapsed + 5))
  done
  if kill -0 "${RUNNER_PID}" 2>/dev/null && ! grep -q "Running job:" "${JOB_LOG}" 2>/dev/null; then
    echo "No job picked up within ${JOB_PICKUP_TIMEOUT_SECONDS}s — assuming the assigned job was cancelled/superseded before this runner connected. Terminating to free the concurrency slot." >&2
    kill "${RUNNER_PID}" 2>/dev/null || true
  fi
) &
WATCHDOG_PID=$!

# Not a bare `./run.sh ...; status=$?` — under `set -e`, run.sh (or here,
# `wait`) failing as a standalone statement would exit the script immediately,
# skipping the HOST_WORK_DIR cleanup below entirely on any failed job. Wrapped
# as an `if` condition is exempt from errexit.
if wait "${RUNNER_PID}"; then
  status=0
else
  status=$?
fi
kill "${WATCHDOG_PID}" 2>/dev/null || true

# HOST_WORK_DIR (docker tier only) needs removing once the job is done, or it
# accumulates under /tmp forever (unlike the cache volumes, this path is
# unique per job, not reused). sudo covers files left root-owned by a nested
# `docker run` inside the job (e.g. a tool container that writes as root).
if [[ -n "${HOST_WORK_DIR:-}" ]]; then
  # Only the contents: the folder itself is a mount point in here, so removing
  # it fails with "Device or resource busy". The orchestrator removes it.
  sudo find "${HOST_WORK_DIR}" -mindepth 1 -delete
fi

exit "${status}"
