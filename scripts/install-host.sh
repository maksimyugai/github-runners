#!/usr/bin/env bash
# Sets up this host to run the service with rootless Podman: checks what it
# needs, makes it survive a reboot, starts the orchestrator, and installs the
# timers. Safe to run again, and running jobs keep going. See deploy/RUNBOOK.md.
#
#   CHECK_ONLY=1   only report what is missing
#
# Fill in deploy/orchestrator-go.env first.
set -euo pipefail

CHECK_ONLY="${CHECK_ONLY:-}"
VERIFY_SECONDS="${VERIFY_SECONDS:-180}"
STATUS_FILE="${STATUS_FILE:-/tmp/github-runners-work/status.json}"
repo_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
ENV_FILE="${ENV_FILE:-${repo_dir}/deploy/orchestrator-go.env}"

# shellcheck source=scripts/recreate.sh
source "${repo_dir}/scripts/recreate.sh"

problems=0
problem() {
  echo "✗ $1" >&2
  problems=$((problems + 1))
}
setting() { sed -n "s/^$1=//p" "${ENV_FILE}" | tail -1; }

if ((EUID == 0)); then
  echo "Run this as the user that owns the runners, not as root." >&2
  exit 1
fi

# An SSH command without a login session lacks these.
export XDG_RUNTIME_DIR="${XDG_RUNTIME_DIR:-/run/user/${EUID}}"
export DBUS_SESSION_BUS_ADDRESS="${DBUS_SESSION_BUS_ADDRESS:-unix:path=${XDG_RUNTIME_DIR}/bus}"

for command in podman podman-compose git jq curl flock systemctl; do
  command -v "${command}" >/dev/null || problem "${command} is not installed"
done
if ! systemctl --user show-environment >/dev/null 2>&1; then
  problem "the systemd user session does not respond. Is dbus-user-session installed, and did the host restart since?"
fi
if [[ "$(loginctl show-user "${USER:-$(id -un)}" --property=Linger --value 2>/dev/null)" != "yes" ]]; then
  problem "nothing would run after a reboot until you log in. Run: sudo loginctl enable-linger $(id -un)"
fi

# Without systemd cgroups or these controllers, limits for runners do not work.
if command -v podman >/dev/null; then
  if [[ "$(podman info --format '{{.Host.CgroupManager}}' 2>/dev/null)" != "systemd" ]]; then
    problem "Podman does not use systemd for cgroups. Is there a socket at ${XDG_RUNTIME_DIR}/bus?"
  fi
  # Not from `podman info`, which can leave out cpu although its limit works.
  controllers="$(cat "/sys/fs/cgroup/user.slice/user-${EUID}.slice/user@${EUID}.service/cgroup.controllers" 2>/dev/null)" || controllers=""
  for controller in cpu memory pids; do
    [[ " ${controllers} " == *" ${controller} "* ]] ||
      problem "the user session may not limit ${controller}, so limits for runners do not work"
  done
fi
# A plain `podman login` goes to XDG_RUNTIME_DIR, which a reboot clears. The
# service keeps running on its images, but updates can no longer pull.
auth_file="${XDG_CONFIG_HOME:-${HOME}/.config}/containers/auth.json"
if [[ -z "${REGISTRY_AUTH_FILE:-}" ]] && command -v podman >/dev/null &&
  podman login --get-login --authfile "${XDG_RUNTIME_DIR}/containers/auth.json" ghcr.io >/dev/null 2>&1 &&
  ! podman login --get-login --authfile "${auth_file}" ghcr.io >/dev/null 2>&1 &&
  ! podman login --get-login --authfile "${HOME}/.docker/config.json" ghcr.io >/dev/null 2>&1; then
  problem "the login to ghcr.io is lost on reboot, and updates then fail. Run: podman login ghcr.io --authfile ${auth_file}"
fi
# Updates look for releases in the checkout's origin, a private repository.
if command -v git >/dev/null &&
  ! fetch_error="$(GIT_TERMINAL_PROMPT=0 timeout 60 git -C "${repo_dir}" ls-remote --exit-code origin HEAD 2>&1 >/dev/null)"; then
  problem "this checkout cannot read its origin, so updates cannot find releases (${fetch_error##*$'\n'}). Give it a read-only deploy key and an SSH origin, see deploy/RUNBOOK.md"
fi
if [[ "$(stat -f -c %T /tmp)" == "tmpfs" ]]; then
  problem "/tmp is in memory, and docker tier jobs keep their files there. Put it on the disk with: sudo systemctl mask tmp.mount, then reboot"
fi

if [[ ! -f "${ENV_FILE}" ]]; then
  problem "${ENV_FILE} does not exist. Copy orchestrator-go.env.example and fill it in"
else
  for name in GITHUB_APP_ID GITHUB_APP_PRIVATE_KEY GITHUB_INSTALLATIONS GITHUB_REPOS IMAGE_RUNNER_BASE IMAGE_RUNNER_DOCKER; do
    [[ -n "$(setting "${name}")" ]] || problem "${name} is empty in ${ENV_FILE}"
  done
  if [[ "$(stat -c %a "${ENV_FILE}")" != "600" ]]; then
    problem "other users may read the secrets. Run: chmod 600 ${ENV_FILE}"
  fi
  # The service's own socket. The default one, which earlier versions used and
  # which is moved from below, is replaced by desktop tools such as Podman
  # Desktop.
  socket="${XDG_RUNTIME_DIR}/github-runners/podman.sock"
  old_socket="${XDG_RUNTIME_DIR}/podman/podman.sock"
  env_socket="$(setting HOST_DOCKER_SOCKET_PATH)"
  if [[ "${env_socket}" != "${socket}" && "${env_socket}" != "${old_socket}" ]]; then
    problem "HOST_DOCKER_SOCKET_PATH must be ${socket} in ${ENV_FILE}"
  fi
  compose_socket="$(sed -n 's/^HOST_DOCKER_SOCKET_PATH=//p' "${repo_dir}/deploy/.env" 2>/dev/null | tail -1)" || compose_socket=""
  if [[ -n "${compose_socket}" && "${compose_socket}" != "${socket}" && "${compose_socket}" != "${old_socket}" ]]; then
    problem "HOST_DOCKER_SOCKET_PATH must be ${socket} in ${repo_dir}/deploy/.env"
  fi
fi

if ((problems)); then
  echo "Nothing was changed. Fix the above and run this again." >&2
  exit 1
fi
echo "✓ This host has what the service needs"
[[ -z "${CHECK_ONLY}" ]] || exit 0

unit_dir="${XDG_CONFIG_HOME:-${HOME}/.config}/systemd/user"
install -d "${unit_dir}"
for unit in github-runners-podman.socket github-runners-podman.service; do
  install -m 0644 "${repo_dir}/deploy/systemd/${unit}" "${unit_dir}/${unit}"
done
systemctl --user daemon-reload
systemctl --user enable --now github-runners-podman.socket
# Starts the orchestrator after a reboot. Not --now: starting it here would also
# start this user's other stopped containers.
systemctl --user enable podman-restart.service
if [[ "${env_socket}" == "${old_socket}" ]]; then
  echo "Moving the orchestrator and docker tier runners to ${socket}"
  sed -i "s|^HOST_DOCKER_SOCKET_PATH=.*|HOST_DOCKER_SOCKET_PATH=${socket}|" "${ENV_FILE}"
fi
if [[ -z "${compose_socket}" ]]; then
  echo "HOST_DOCKER_SOCKET_PATH=${socket}" >>"${repo_dir}/deploy/.env"
elif [[ "${compose_socket}" == "${old_socket}" ]]; then
  sed -i "s|^HOST_DOCKER_SOCKET_PATH=.*|HOST_DOCKER_SOCKET_PATH=${socket}|" "${repo_dir}/deploy/.env"
fi

tag="$(sed -n 's/^ORCHESTRATOR_TAG=//p' "${repo_dir}/deploy/.env" | tail -1)"
orchestrator="$(sed -nE 's/^ *image: ([^ ]+orchestrator-go:).*/\1/p' "${repo_dir}/deploy/docker-compose.scaleset.yml")"
orchestrator="${orchestrator%%\$*}"
pinned="$(sed -nE 's/^ *image: .*ORCHESTRATOR_TAG:-([^}]+)\}.*/\1/p' "${repo_dir}/deploy/docker-compose.scaleset.yml")"
for image in "${orchestrator}${tag:-${pinned}}" "$(setting IMAGE_RUNNER_BASE)" "$(setting IMAGE_RUNNER_DOCKER)"; do
  podman image exists "${image}" && continue
  echo "Pulling ${image}"
  if ! podman pull --quiet "${image}"; then
    echo "Cannot pull ${image}. Log in with 'podman login ghcr.io --authfile ${auth_file}', or copy it from the other host:" >&2
    echo "  podman save ${image} | ssh THIS_HOST podman load" >&2
    exit 1
  fi
done

started="$(date +%s)"
recreate
echo "Waiting until the orchestrator reaches GitHub"
deadline=$((SECONDS + VERIFY_SECONDS))
until modified="$(stat -c %Y "${STATUS_FILE}" 2>/dev/null)" && ((modified > started)) &&
  jq -e '(.pools | length) > 0 and (.waiting == true or all(.pools[]; .connected))' "${STATUS_FILE}" >/dev/null; do
  if ((SECONDS >= deadline)); then
    echo "It does not serve every scale set. See: podman logs github-runners-orchestrator-go" >&2
    exit 1
  fi
  sleep 2
done
"${repo_dir}/scripts/install-timers.sh"
echo "✓ The service runs"
