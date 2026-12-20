#!/usr/bin/env bash
# Installs or updates the timers for the current systemd user: cleanup, service
# check, and daily update. Name some of them to install only those:
#
#   ./scripts/install-timers.sh [prune] [check] [update]
set -euo pipefail

repo_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
unit_dir="${XDG_CONFIG_HOME:-${HOME}/.config}/systemd/user"
templates="${repo_dir}/deploy/systemd"

names=("$@")
((${#names[@]})) || names=(prune check update)
for name in "${names[@]}"; do
  if [[ ! -f "${templates}/github-runners-${name}.timer" ]]; then
    echo "Unknown timer '${name}', use prune, check, or update." >&2
    exit 1
  fi
done

# Verify the user manager is reachable before writing its unit files.
systemctl --user show-environment >/dev/null
install -d "${unit_dir}"

# Quote the checkout path according to systemd's ExecStart syntax. The template
# disables environment expansion, and %% preserves literal percent signs.
systemd_dir="${repo_dir//\\/\\\\}"
systemd_dir="${systemd_dir//\"/\\\"}"
systemd_dir="${systemd_dir//$'\n'/\\n}"
systemd_dir="${systemd_dir//%/%%}"
for name in "${names[@]}"; do
  unit="github-runners-${name}"
  service="$(<"${templates}/${unit}.service")"
  printf '%s\n' "${service//REPO_DIR/"${systemd_dir}"}" >"${unit_dir}/${unit}.service"
  install -m 0644 "${templates}/${unit}.timer" "${unit_dir}/${unit}.timer"
done

systemctl --user daemon-reload
for name in "${names[@]}"; do
  systemctl --user enable "github-runners-${name}.timer"
  systemctl --user restart "github-runners-${name}.timer"
done
systemctl --user list-timers --all 'github-runners-*'
