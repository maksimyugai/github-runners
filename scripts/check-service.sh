#!/usr/bin/env bash
# Sends a Telegram message when the orchestrator is stopped, paused, or stuck,
# which it cannot report itself, and another when it works again. Run by the
# systemd timer in deploy/systemd (see deploy/RUNBOOK.md).
#
# Uses TELEGRAM_BOT_TOKEN and TELEGRAM_CHAT_ID from deploy/orchestrator-go.env.
set -euo pipefail

CONTAINER="${CONTAINER:-github-runners-orchestrator-go}"
HEARTBEAT="${HEARTBEAT:-/tmp/github-runners-work/heartbeat}"
MAX_AGE_SECONDS="${MAX_AGE_SECONDS:-180}"
STATE_DIRECTORY="${STATE_DIRECTORY:-${XDG_STATE_HOME:-${HOME}/.local/state}/github-runners}"
repo_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ENV_FILE="${ENV_FILE:-${repo_dir}/deploy/orchestrator-go.env}"

# shellcheck source=scripts/telegram.sh
source "${repo_dir}/scripts/telegram.sh"

if [[ -z "${CONTAINER_ENGINE:-}" ]]; then
  CONTAINER_ENGINE="$(command -v podman || command -v docker)" || {
    echo "No container engine found on PATH (looked for podman, docker)." >&2
    exit 1
  }
fi

# Prints what is wrong, or nothing.
problem() {
  local status modified
  status="$("${CONTAINER_ENGINE}" container inspect --format '{{.State.Status}}' "${CONTAINER}" 2>/dev/null)" || status="missing"
  if [[ "${status}" != "running" ]]; then
    echo "the orchestrator is ${status}"
    return
  fi
  modified="$(stat -c %Y "${HEARTBEAT}" 2>/dev/null)" || modified=0
  if (($(date +%s) - modified > MAX_AGE_SECONDS)); then
    echo "the orchestrator is running but does not respond"
    return
  fi

  local images image
  if ! images="$("${CONTAINER_ENGINE}" container inspect --format '{{range .Config.Env}}{{println .}}{{end}}' "${CONTAINER}" |
    sed -nE 's/^IMAGE_RUNNER_(BASE|DOCKER)=//p')"; then
    echo "the orchestrator's runner image settings could not be read"
    return
  fi
  while IFS= read -r image; do
    if [[ -n "${image}" ]] && ! "${CONTAINER_ENGINE}" image inspect "${image}" >/dev/null 2>&1; then
      echo "the configured runner image ${image} is missing"
      return
    fi
  done <<<"${images}"
}

mkdir -p "${STATE_DIRECTORY}"
state_file="${STATE_DIRECTORY}/check-service"
state="$(cat "${state_file}" 2>/dev/null || echo ok)"
now="$(problem)"

# Report only the second failure in a row: an upgrade or waking the host from
# sleep can cause a single one. The state changes only after a message was
# sent, so a failed one is repeated next time.
case "${state}:${now:+failing}" in
  ok:failing)
    echo "${now}, waiting for the next check"
    echo suspect >"${state_file}"
    ;;
  suspect:failing)
    echo "${now}"
    telegram_send "⚠️ Jobs do not start: ${now}"
    echo reported >"${state_file}"
    ;;
  reported:failing)
    echo "${now}, already reported"
    ;;
  reported:)
    echo "works again"
    telegram_send "✅ Resolved: the orchestrator works again"
    echo ok >"${state_file}"
    ;;
  *)
    echo ok >"${state_file}"
    ;;
esac
