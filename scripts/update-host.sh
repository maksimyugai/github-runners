#!/usr/bin/env bash
# Updates this host to the newest release: moves the checkout to the release
# tag, points the runner images in orchestrator-go.env at it, recreates the
# orchestrator, and checks that every scale set connects. If one does not, it
# goes back to the previous version. Run by the systemd timer in deploy/systemd
# once a day (see deploy/RUNBOOK.md), or by hand.
#
#   DRY_RUN=1             only print what would happen
#   MAX_WAIT_MINUTES=120  how long to wait for idle runners; after that it
#                         updates anyway, which leaves running jobs alone.
#                         0 updates right away.
#
# A release that did not start is skipped until the next one. To try it again,
# delete ~/.local/state/github-runners/update-failed.
#
# It does nothing when the orchestrator is not running a release, the checkout
# has changes, the release images are not on the host yet, or the release is a
# new major version, which may need new settings. Those cases are reported once
# in Telegram if it is set up.
set -euo pipefail

DRY_RUN="${DRY_RUN:-}"
MAX_WAIT_MINUTES="${MAX_WAIT_MINUTES:-120}"
VERIFY_SECONDS="${VERIFY_SECONDS:-120}"
CONTAINER="${CONTAINER:-github-runners-orchestrator-go}"
PROJECT="${PROJECT:-github-runners-scaleset}"
STATUS_FILE="${STATUS_FILE:-/tmp/github-runners-work/status.json}"
STATE_DIRECTORY="${STATE_DIRECTORY:-${XDG_STATE_HOME:-${HOME}/.local/state}/github-runners}"
IMAGE_PREFIX="ghcr.io/maksimyugai/github-runners-"
repo_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ENV_FILE="${ENV_FILE:-${repo_dir}/deploy/orchestrator-go.env}"

# shellcheck source=scripts/telegram.sh
source "${repo_dir}/scripts/telegram.sh"

for setting in MAX_WAIT_MINUTES VERIFY_SECONDS; do
  if ! [[ "${!setting}" =~ ^[0-9]+$ ]]; then
    echo "${setting} must be a number, got '${!setting}'." >&2
    exit 1
  fi
done

if [[ -z "${CONTAINER_ENGINE:-}" ]]; then
  CONTAINER_ENGINE="$(command -v podman || command -v docker)" || {
    echo "No container engine found on PATH (looked for podman, docker)." >&2
    exit 1
  }
fi
engine() { "${CONTAINER_ENGINE}" "$@"; }
git() { command git -C "${repo_dir}" "$@"; }

# Reports a problem in Telegram once, so a daily run does not repeat it.
report_once() {
  local key="$1" message="$2" file="${STATE_DIRECTORY}/update-reported"
  echo "${message}"
  if [[ "$(cat "${file}" 2>/dev/null)" != "${key}" ]]; then
    telegram_send "${message}"
    echo "${key}" >"${file}"
  fi
}

running_tag() {
  local image
  image="$(engine container inspect --format '{{.ImageName}}' "${CONTAINER}" 2>/dev/null)" || return 0
  echo "${image##*:}"
}

# The status file is fresh if the orchestrator wrote it in the last minute.
status_fresh() {
  local modified
  modified="$(stat -c %Y "${STATUS_FILE}" 2>/dev/null)" || return 1
  (($(date +%s) - modified < 60))
}

idle() {
  jq -e '.total.used == 0 and all(.pools[]; .waiting == 0)' "${STATUS_FILE}" >/dev/null
}

recreate() {
  (cd "${repo_dir}/deploy" &&
    podman-compose -p "${PROJECT}" -f docker-compose.scaleset.yml up -d --no-build --force-recreate)
}

# Waits until the orchestrator runs the version and every scale set connected.
healthy() {
  local version="$1" since="$2" deadline=$((SECONDS + VERIFY_SECONDS)) modified
  while ((SECONDS < deadline)); do
    sleep 5
    [[ "$(running_tag)" == "${version}" ]] || continue
    modified="$(stat -c %Y "${STATUS_FILE}" 2>/dev/null)" || continue
    ((modified > since)) || continue
    if jq -e '(.pools | length) > 0 and all(.pools[]; .connected)' "${STATUS_FILE}" >/dev/null; then
      return 0
    fi
  done
  return 1
}

# Points the runner images that use a release tag at the version. Other tags,
# such as a local build or latest, stay as they are.
set_runner_images() {
  sed -i -E "s#^(IMAGE_RUNNER_(BASE|DOCKER)=${IMAGE_PREFIX//./\\.}runner-(base|docker)):v[0-9]+\.[0-9]+\.[0-9]+\$#\1:$1#" "${ENV_FILE}"
}

main() {
  mkdir -p "${STATE_DIRECTORY}"
  exec 9>"${STATE_DIRECTORY}/update.lock"
  if ! flock -n 9; then
    echo "Another update is running."
    return 0
  fi

  local current latest
  current="$(running_tag)"
  if ! [[ "${current}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    echo "The orchestrator does not run a release (${current:-not running}), leaving it alone."
    return 0
  fi
  git fetch --quiet --tags origin
  latest="$(git tag --list 'v*' --merged origin/main --sort=-v:refname | head -1)"
  if [[ -z "${latest}" || "$(printf '%s\n' "${current}" "${latest}" | sort -V | tail -1)" == "${current}" ]]; then
    echo "${current} is the newest release."
    return 0
  fi
  if [[ "$(cat "${STATE_DIRECTORY}/update-failed" 2>/dev/null)" == "${latest}" ]]; then
    echo "${latest} did not start before, waiting for the next release."
    return 0
  fi
  if [[ "${latest%%.*}" != "${current%%.*}" ]]; then
    report_once "${latest}" "ℹ️ ${latest} is out. It is a new major version, so update by hand after reading its release notes."
    return 0
  fi

  local name
  for name in orchestrator-go runner-base runner-docker; do
    if ! engine image exists "${IMAGE_PREFIX}${name}:${latest}"; then
      echo "${IMAGE_PREFIX}${name}:${latest} is not on this host yet, trying next time."
      return 0
    fi
  done

  if [[ "$(git symbolic-ref --quiet --short HEAD)" != "main" ]] ||
    [[ -n "$(git status --porcelain --untracked-files=no)" ]] ||
    ! git merge-base --is-ancestor HEAD "${latest}"; then
    report_once "${latest}" "⚠️ Cannot update to ${latest}: the checkout in ${repo_dir} is not on main, has changes, or has commits that the release lacks."
    return 0
  fi
  if [[ -n "$(sed -n 's/^ORCHESTRATOR_TAG=//p' "${repo_dir}/deploy/.env" 2>/dev/null)" ]]; then
    report_once "${latest}" "⚠️ Cannot update to ${latest}: ORCHESTRATOR_TAG in deploy/.env pins the orchestrator."
    return 0
  fi

  local deadline=$((SECONDS + MAX_WAIT_MINUTES * 60))
  while :; do
    if ! status_fresh; then
      echo "The orchestrator does not update ${STATUS_FILE}, leaving it alone."
      return 0
    fi
    if idle; then
      echo "No runner is busy."
      break
    fi
    if [[ -n "${DRY_RUN}" ]]; then
      echo "Runners are busy, would wait up to ${MAX_WAIT_MINUTES} minutes."
      break
    fi
    if ((SECONDS >= deadline)); then
      echo "Runners are still busy, updating anyway: running jobs keep going."
      break
    fi
    sleep 60
  done

  if [[ -n "${DRY_RUN}" ]]; then
    echo "Would update from ${current} to ${latest}."
    return 0
  fi

  echo "Updating from ${current} to ${latest}."
  local old_head start
  old_head="$(git rev-parse HEAD)"
  git merge --quiet --ff-only "${latest}"
  set_runner_images "${latest}"
  # The old orchestrator may write the status file until it is gone.
  if recreate && start="$(date +%s)" && healthy "${latest}" "${start}"; then
    echo "Updated to ${latest}."
    telegram_send "✅ Updated to ${latest}"
    return 0
  fi

  echo "${latest} did not start, going back to ${current}." >&2
  git reset --quiet --hard "${old_head}"
  set_runner_images "${current}"
  echo "${latest}" >"${STATE_DIRECTORY}/update-failed"
  if recreate && start="$(date +%s)" && healthy "${current}" "${start}"; then
    report_once "${latest}" "⚠️ ${latest} did not start, so the host went back to ${current}. Update by hand to see why."
  else
    report_once "${latest}" "🚨 ${latest} did not start, and going back to ${current} did not work either. Jobs do not run."
  fi
  return 1
}

# The checkout, this script included, changes while it runs. Bash has read the
# whole function by then.
main "$@"
exit
