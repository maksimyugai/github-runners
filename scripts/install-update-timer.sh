#!/usr/bin/env bash
# Installs or updates the daily release check for the current systemd user.
set -euo pipefail

repo_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
unit_dir="${XDG_CONFIG_HOME:-${HOME}/.config}/systemd/user"
unit=github-runners-update
templates="${repo_dir}/deploy/systemd"

# Verify the user manager is reachable before writing its unit files.
systemctl --user show-environment >/dev/null
install -d "${unit_dir}"

# Quote the checkout path according to systemd's ExecStart syntax. The template
# disables environment expansion, and %% preserves literal percent signs.
systemd_dir="${repo_dir//\\/\\\\}"
systemd_dir="${systemd_dir//\"/\\\"}"
systemd_dir="${systemd_dir//$'\n'/\\n}"
systemd_dir="${systemd_dir//%/%%}"
service="$(<"${templates}/${unit}.service")"
printf '%s\n' "${service//REPO_DIR/"${systemd_dir}"}" >"${unit_dir}/${unit}.service"
install -m 0644 "${templates}/${unit}.timer" "${unit_dir}/${unit}.timer"

systemctl --user daemon-reload
systemctl --user enable "${unit}.timer"
systemctl --user restart "${unit}.timer"
systemctl --user list-timers --all "${unit}.timer"
