#!/usr/bin/env bash
set -euo pipefail

# Pulls the GitHub App ID and private key from pass-cli and writes them into
# deploy/orchestrator-go.env.
#
# Run once after copying orchestrator-go.env.example to orchestrator-go.env and
# filling in the remaining non-secret fields
# (GITHUB_INSTALLATIONS, GITHUB_REPOS, tier/concurrency settings, image tags)
# — this script only touches the fields it owns, so it won't clobber
# anything else. Re-run any time a value rotates in pass-cli; idempotent.

APP_ID_PATH="pass://Homelab/github-runners/app-id"
PRIVATE_KEY_PATH="pass://Homelab/github-runners/private-key"

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ORCHESTRATOR_ENV_FILE="${SCRIPT_DIR}/orchestrator-go.env"
# The rewritten file must stay private.
umask 077

if [[ ! -f "$ORCHESTRATOR_ENV_FILE" ]]; then
  echo "Missing ${ORCHESTRATOR_ENV_FILE}. Copy orchestrator-go.env.example to it" \
    "and fill in the non-secret fields first." >&2
  exit 1
fi

# Replaces the line "KEY=..." in $file with "KEY=<value>", or appends it if
# the key isn't present yet. $value may safely contain /, +, =, and literal
# backslash-n sequences. Deliberately uses ENVIRON rather than awk's -v
# (which performs its own backslash-escape processing on -v values per
# POSIX — it would silently turn our flattened key's literal "\n" back into
# real newlines; ENVIRON does not do this).
set_env_var() {
  local file="$1" key="$2" value="$3"
  KEY="$key" VALUE="$value" awk '
    BEGIN { key = ENVIRON["KEY"]; value = ENVIRON["VALUE"]; done = 0 }
    $0 ~ "^" key "=" { print key "=" value; done = 1; next }
    { print }
    END { if (!done) print key "=" value }
  ' "$file" > "${file}.tmp"
  mv "${file}.tmp" "$file"
}

echo "Fetching GitHub App ID..."
app_id="$(pass-cli item view "$APP_ID_PATH")"
set_env_var "$ORCHESTRATOR_ENV_FILE" "GITHUB_APP_ID" "$app_id"

echo "Fetching GitHub App private key..."
# Flatten to one line with literal \n — see internal/config, which
# unescapes this back into real newlines before parsing the PEM.
private_key_flat="$(pass-cli item view "$PRIVATE_KEY_PATH" | sed -z 's/\n/\\n/g')"
set_env_var "$ORCHESTRATOR_ENV_FILE" "GITHUB_APP_PRIVATE_KEY" "$private_key_flat"

echo "Done. Updated ${ORCHESTRATOR_ENV_FILE}."
