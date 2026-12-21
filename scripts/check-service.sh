#!/usr/bin/env bash
# Restarts the orchestrator when it is stopped or stuck, and reports that and
# other failures it cannot report itself in Telegram. Run by the systemd timer
# in deploy/systemd (see deploy/RUNBOOK.md).
#
# It restarts at most MAX_RESTARTS times in 24 hours. 0 only reports. A paused
# orchestrator stays paused, so `podman pause` takes it out of service.
#
# Uses TELEGRAM_BOT_TOKEN and TELEGRAM_CHAT_ID from deploy/orchestrator-go.env.
set -euo pipefail

CONTAINER="${CONTAINER:-github-runners-orchestrator-go}"
HEARTBEAT="${HEARTBEAT:-/tmp/github-runners-work/heartbeat}"
MAX_AGE_SECONDS="${MAX_AGE_SECONDS:-180}"
MAX_RESTARTS="${MAX_RESTARTS:-3}"
STATE_DIRECTORY="${STATE_DIRECTORY:-${XDG_STATE_HOME:-${HOME}/.local/state}/github-runners}"
repo_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ENV_FILE="${ENV_FILE:-${repo_dir}/deploy/orchestrator-go.env}"

# shellcheck source=scripts/telegram.sh
source "${repo_dir}/scripts/telegram.sh"
# shellcheck source=scripts/recreate.sh
source "${repo_dir}/scripts/recreate.sh"

if [[ -z "${CONTAINER_ENGINE:-}" ]]; then
  CONTAINER_ENGINE="$(command -v podman || command -v docker)" || {
    echo "No container engine found on PATH (looked for podman, docker)." >&2
    exit 1
  }
fi

# Sets now to what is wrong, or to nothing, and restartable to whether a restart
# can help.
check() {
  local status modified
  now="" restartable=""
  status="$("${CONTAINER_ENGINE}" container inspect --format '{{.State.Status}}' "${CONTAINER}" 2>/dev/null)" || status="missing"
  if [[ "${status}" != "running" ]]; then
    now="the orchestrator is ${status}"
    [[ "${status}" == "paused" ]] || restartable=1
    return
  fi
  modified="$(stat -c %Y "${HEARTBEAT}" 2>/dev/null)" || modified=0
  if (($(date +%s) - modified > MAX_AGE_SECONDS)); then
    now="the orchestrator is running but does not respond"
    restartable=1
    return
  fi

  local images image
  if ! images="$("${CONTAINER_ENGINE}" container inspect --format '{{range .Config.Env}}{{println .}}{{end}}' "${CONTAINER}" |
    sed -nE 's/^IMAGE_RUNNER_(BASE|DOCKER)=//p')"; then
    now="the orchestrator's runner image settings could not be read"
    return
  fi
  while IFS= read -r image; do
    if [[ -n "${image}" ]] && ! "${CONTAINER_ENGINE}" image inspect "${image}" >/dev/null 2>&1; then
      now="the configured runner image ${image} is missing"
      return
    fi
  done <<<"${images}"
}

# Replaces the container, keeping its version. A plain restart is not enough:
# when conmon is gone, Podman cannot stop the container and only removes it by
# force. Runner containers keep running.
restart() {
  local image
  image="$("${CONTAINER_ENGINE}" container inspect --format '{{.ImageName}}' "${CONTAINER}" 2>/dev/null)" || image=""
  if [[ "${image}" == ghcr.io/maksimyugai/github-runners-orchestrator-go:* ]]; then
    export ORCHESTRATOR_TAG="${image##*:}"
  fi
  if [[ -n "${image}" ]]; then
    timeout 120 "${CONTAINER_ENGINE}" rm --force --time 30 "${CONTAINER}" || return
  fi
  recreate || return
  # podman-compose succeeds even if the container did not start.
  [[ "$("${CONTAINER_ENGINE}" container inspect --format '{{.State.Running}}' "${CONTAINER}" 2>/dev/null)" == "true" ]]
}

mkdir -p "${STATE_DIRECTORY}"
state_file="${STATE_DIRECTORY}/check-service"
restarts_file="${STATE_DIRECTORY}/restarts"
state="$(cat "${state_file}" 2>/dev/null || echo ok)"
check

if [[ -z "${now}" ]]; then
  # Older versions recorded gave-up without the failure reason.
  if [[ "${state}" == "reported" || "${state}" == "gave-up" || "${state}" == gave-up:* ]]; then
    echo "works again"
    telegram_send "✅ Resolved: the orchestrator works again"
  fi
  echo ok >"${state_file}"
  exit
fi

# Act only on the second failure in a row: an upgrade or waking the host from
# sleep can cause a single one.
if [[ "${state}" == "ok" ]]; then
  echo "${now}, waiting for the next check"
  echo suspect >"${state_file}"
  exit
fi

# One line with the time of each restart in the last 24 hours.
restarts="$(awk -v since="$(($(date +%s) - 86400))" '$1 > since' "${restarts_file}" 2>/dev/null)" || restarts=""
count="$(grep -c . <<<"${restarts}")" || count=0

if [[ -n "${restartable}" ]] && ((count < MAX_RESTARTS)); then
  exec 9>"${STATE_DIRECTORY}/update.lock"
  if ! flock -n 9; then
    echo "${now}, but an update is running"
    exit
  fi
  # An update may have just finished.
  found="${now}"
  check
  if [[ -z "${now}" || -z "${restartable}" ]]; then
    echo "${found}, but that changed, waiting for the next check"
    exit
  fi
  count=$((count + 1))
  echo "${now}, restarting it (${count} of ${MAX_RESTARTS})"
  printf '%s\n' ${restarts:+"${restarts}"} "$(date +%s)" >"${restarts_file}"
  # Before the message, which fails without a network. The next check then still
  # reports whether the restart helped.
  echo reported >"${state_file}"
  if restart; then
    telegram_send "🔄 Restarted the orchestrator (${count} of ${MAX_RESTARTS} in 24 hours), because it ${now#the orchestrator }"
  else
    telegram_send "⚠️ Jobs do not start: ${now}, and restart ${count} of ${MAX_RESTARTS} failed"
  fi
  exit
fi

# The state changes only after the message was sent, so a failed one is
# repeated next time.
# Fixing one missing runner image can expose another before a healthy check.
if [[ "${state}" == "gave-up:${now}" ]]; then
  echo "${now}, already reported"
  exit 0
fi
if [[ -n "${restartable}" ]] && ((count > 0)); then
  echo "${now}, giving up after ${count} restarts"
  telegram_send "🚨 Jobs do not start: ${now}. It was restarted ${count} times in 24 hours, so it needs a look by hand"
else
  echo "${now}"
  telegram_send "⚠️ Jobs do not start: ${now}"
fi
printf 'gave-up:%s\n' "${now}" >"${state_file}"
