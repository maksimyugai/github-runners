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
# cannot fetch or has changes, the release images cannot be pulled, or the release is a
# new major version, which may need new settings. Those cases are reported once
# in Telegram if it is set up.
set -euo pipefail

DRY_RUN="${DRY_RUN:-}"
MAX_WAIT_MINUTES="${MAX_WAIT_MINUTES:-120}"
VERIFY_SECONDS="${VERIFY_SECONDS:-120}"
START_WAIT_SECONDS="${START_WAIT_SECONDS:-300}"
CONTAINER="${CONTAINER:-github-runners-orchestrator-go}"
STATUS_FILE="${STATUS_FILE:-/tmp/github-runners-work/status.json}"
STATE_DIRECTORY="${STATE_DIRECTORY:-${XDG_STATE_HOME:-${HOME}/.local/state}/github-runners}"
IMAGE_PREFIX="ghcr.io/maksimyugai/github-runners-"
repo_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ENV_FILE="${ENV_FILE:-${repo_dir}/deploy/orchestrator-go.env}"

# shellcheck source=scripts/telegram.sh
source "${repo_dir}/scripts/telegram.sh"
# shellcheck source=scripts/recreate.sh
source "${repo_dir}/scripts/recreate.sh"

for setting in MAX_WAIT_MINUTES VERIFY_SECONDS START_WAIT_SECONDS; do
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
  local message="$1" file="${STATE_DIRECTORY}/update-reported"
  echo "${message}"
  if [[ -z "${DRY_RUN}" && "$(cat "${file}" 2>/dev/null)" != "${message}" ]]; then
    telegram_send "${message}"
    echo "${message}" >"${file}"
  fi
}

running_tag() {
  local image
  image="$(engine container inspect --format '{{if .State.Running}}{{.ImageName}}{{end}}' "${CONTAINER}" 2>/dev/null)" || return 0
  if [[ "${image}" == "${IMAGE_PREFIX}orchestrator-go:"* ]]; then
    echo "${image##*:}"
  fi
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

# Waits until the orchestrator runs the version and every scale set connected. A
# standby host opens no sessions while the primary works.
healthy() {
  local version="$1" since="$2" base="$3" docker="$4"
  local deadline=$((SECONDS + VERIFY_SECONDS)) modified
  while ((SECONDS < deadline)); do
    sleep 5
    [[ "$(running_tag)" == "${version}" ]] || continue
    engine image exists "${base}" && engine image exists "${docker}" || continue
    modified="$(stat -c %Y "${STATUS_FILE}" 2>/dev/null)" || continue
    ((modified > since)) || continue
    if jq -e '(.pools | length) > 0 and (.waiting == true or all(.pools[]; .connected))' "${STATUS_FILE}" >/dev/null; then
      return 0
    fi
  done
  return 1
}

# Changes only settings whose existing value is the expected one. Configuring
# a custom runner image leaves it in place during both upgrade and rollback.
set_runner_images() {
  local base="$1" docker="$2"
  local edits=()
  # A changed reference contains only the standard registry name and a release tag.
  if [[ "${base}" != "$3" ]]; then
    edits+=(-e "s|^IMAGE_RUNNER_BASE=${base//./\\.}\$|IMAGE_RUNNER_BASE=$3|")
  fi
  if [[ "${docker}" != "$4" ]]; then
    edits+=(-e "s|^IMAGE_RUNNER_DOCKER=${docker//./\\.}\$|IMAGE_RUNNER_DOCKER=$4|")
  fi
  if ((${#edits[@]})); then
    sed -i "${edits[@]}" "${ENV_FILE}"
  fi
}

runner_image_for() {
  local configured="$1" name="$2" version="$3"
  local prefix="${IMAGE_PREFIX}runner-${name}:" tag="${configured##*:}"
  if [[ "${configured}" == "${prefix}"* && "${tag}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    echo "${prefix}${version}"
  else
    echo "${configured}"
  fi
}

checkout_ready() {
  [[ "$(git symbolic-ref --quiet --short HEAD)" == "main" ]] &&
    [[ -z "$(git status --porcelain --untracked-files=no)" ]] &&
    git merge-base --is-ancestor HEAD "$1"
}

main() {
  mkdir -p "${STATE_DIRECTORY}"
  exec 9>"${STATE_DIRECTORY}/update.lock"
  if ! flock -n 9; then
    echo "Another update is running."
    return 0
  fi

  local current latest output
  current="$(running_tag)"
  # After a boot the timer catches up at the same moment as
  # podman-restart.service, which starts the orchestrator a little later.
  if [[ -z "${current}" ]] && engine container inspect "${CONTAINER}" >/dev/null 2>&1; then
    echo "The orchestrator is not running yet, waiting up to ${START_WAIT_SECONDS} seconds for it to start."
    local start_deadline=$((SECONDS + START_WAIT_SECONDS))
    while [[ -z "${current}" ]] && ((SECONDS < start_deadline)); do
      sleep 2
      current="$(running_tag)"
    done
  fi
  if ! [[ "${current}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    echo "The orchestrator does not run a release (${current:-not running}), leaving it alone."
    return 0
  fi
  if ! output="$(GIT_TERMINAL_PROMPT=0 git fetch --quiet --tags origin 2>&1)"; then
    echo "${output}" >&2
    # GitHub turns away a checkout without access to the private repository.
    # Retrying does not help, unlike a host that is offline for a while.
    if grep -qiE 'could not read (username|password)|permission denied \(publickey|authentication failed|repository not found|error: 40[13]' <<<"${output}"; then
      report_once "⚠️ Cannot look for updates: GitHub refused to let ${repo_dir} fetch the repository. Give the checkout a read-only deploy key and an SSH origin, see deploy/RUNBOOK.md."
    else
      echo "Cannot fetch from origin, trying next time."
    fi
    return 0
  fi
  latest="$(git tag --list 'v*' --merged origin/main --sort=-v:refname |
    awk '/^v[0-9]+\.[0-9]+\.[0-9]+$/ && !found { print; found = 1 }')"
  if [[ -z "${latest}" || "$(printf '%s\n' "${current}" "${latest}" | sort -V | tail -1)" == "${current}" ]]; then
    echo "${current} is the newest release."
    return 0
  fi
  if [[ "$(cat "${STATE_DIRECTORY}/update-failed" 2>/dev/null)" == "${latest}" ]]; then
    echo "${latest} did not start before, waiting for the next release."
    return 0
  fi
  if [[ "${latest%%.*}" != "${current%%.*}" ]]; then
    report_once "ℹ️ ${latest} is out. It is a new major version, so update by hand after reading its release notes."
    return 0
  fi

  local name image
  for name in orchestrator-go runner-base runner-docker; do
    image="${IMAGE_PREFIX}${name}:${latest}"
    # The host that ran the Publish images job has the images already.
    engine image exists "${image}" && continue
    if [[ -n "${DRY_RUN}" ]]; then
      echo "${image} is not on this host yet, would pull it."
      return 0
    fi
    if output="$(timeout 1800 "${CONTAINER_ENGINE}" pull --quiet "${image}" 2>&1)"; then
      continue
    fi
    echo "${output}" >&2
    # Without a login, GHCR refuses private images. Retrying does not help, and
    # the host stays on the old version until someone logs in again.
    if grep -qiE 'unauthorized|denied|forbidden|authentication required|status code 40[13]' <<<"${output}"; then
      report_once "⚠️ Cannot update to ${latest}: GHCR refused to download ${name}. Log in again with a token that has read:packages: podman login ghcr.io --authfile ~/.config/containers/auth.json"
    else
      echo "${image} is not on this host yet, trying next time."
    fi
    return 0
  done

  if ! checkout_ready "${latest}"; then
    report_once "⚠️ Cannot update to ${latest}: the checkout in ${repo_dir} is not on main, has changes, or has commits that the release lacks."
    return 0
  fi
  if [[ -n "${ORCHESTRATOR_TAG:-}" || -n "$(sed -n 's/^ORCHESTRATOR_TAG=//p' "${repo_dir}/deploy/.env" 2>/dev/null)" ]]; then
    report_once "⚠️ Cannot update to ${latest}: ORCHESTRATOR_TAG in deploy/.env pins the orchestrator."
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

  # Recheck live state after waiting for idle. Keep the prior image references
  # exactly, since the runner tags can differ from the orchestrator's tag.
  local old_base old_docker new_base new_docker image
  if [[ "$(running_tag)" != "${current}" ]] || ! checkout_ready "${latest}"; then
    echo "The service or checkout changed while waiting, leaving it alone."
    return 0
  fi
  old_base="$(sed -n 's/^IMAGE_RUNNER_BASE=//p' "${ENV_FILE}" | tail -1)"
  old_docker="$(sed -n 's/^IMAGE_RUNNER_DOCKER=//p' "${ENV_FILE}" | tail -1)"
  new_base="$(runner_image_for "${old_base}" base "${latest}")"
  new_docker="$(runner_image_for "${old_docker}" docker "${latest}")"
  for image in "${IMAGE_PREFIX}orchestrator-go:${current}" "${old_base}" "${old_docker}"; do
    if [[ -z "${image}" ]] || ! engine image exists "${image}"; then
      report_once "⚠️ Cannot update to ${latest}: the image ${image:-for a runner} is missing, so the current setup cannot be restored."
      return 0
    fi
  done

  if [[ -n "${DRY_RUN}" ]]; then
    echo "Would update from ${current} to ${latest}."
    return 0
  fi

  echo "Updating from ${current} to ${latest}."
  local old_head start
  old_head="$(git rev-parse HEAD)"
  git merge --quiet --ff-only "${latest}"
  # The old orchestrator may write the status file until it is gone.
  if set_runner_images "${old_base}" "${old_docker}" "${new_base}" "${new_docker}" &&
    recreate && start="$(date +%s)" && healthy "${latest}" "${start}" "${new_base}" "${new_docker}"; then
    echo "Updated to ${latest}."
    telegram_send "✅ Updated to ${latest}"
    return 0
  fi

  echo "${latest} did not start, going back to ${current}." >&2
  echo "${latest}" >"${STATE_DIRECTORY}/update-failed"
  if git reset --quiet --keep "${old_head}" &&
    set_runner_images "${new_base}" "${new_docker}" "${old_base}" "${old_docker}" &&
    recreate && start="$(date +%s)" && healthy "${current}" "${start}" "${old_base}" "${old_docker}"; then
    report_once "⚠️ ${latest} did not start, so the host went back to ${current}. Update by hand to see why."
  else
    report_once "🚨 ${latest} did not start, and going back to ${current} did not work either. Jobs do not run."
  fi
  return 1
}

# The checkout, this script included, changes while it runs. Bash has read the
# whole function by then.
main "$@"
exit
