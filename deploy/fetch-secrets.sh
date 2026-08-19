#!/usr/bin/env bash
set -euo pipefail

# Pulls the orchestrator's config from pass-cli and writes it into two
# separate env files, kept apart on purpose so each container only ever sees
# the secrets it actually needs:
#   - deploy/orchestrator.env: GitHub App ID + private key + webhook secret
#   - deploy/cloudflared.env:  Cloudflare Tunnel token
#
# Run once after copying both *.env.example files to their real names and
# filling in the remaining non-secret fields in orchestrator.env
# (GITHUB_INSTALLATIONS, GITHUB_REPOS, tier/concurrency settings, image tags)
# — this script only touches the fields it owns, so it won't clobber
# anything else. Re-run any time a value rotates in pass-cli; idempotent.

APP_ID_PATH="pass://Homelab/github-runners/app-id"
PRIVATE_KEY_PATH="pass://Homelab/github-runners/private-key"
WEBHOOK_SECRET_PATH="pass://Homelab/github-runners/webhook-secret"
TUNNEL_TOKEN_PATH="pass://Homelab/github-runners/cf-tunnel-token"

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ORCHESTRATOR_ENV_FILE="${SCRIPT_DIR}/orchestrator.env"
CLOUDFLARED_ENV_FILE="${SCRIPT_DIR}/cloudflared.env"

for f in "$ORCHESTRATOR_ENV_FILE" "$CLOUDFLARED_ENV_FILE"; do
  if [[ ! -f "$f" ]]; then
    echo "Missing ${f} — copy $(basename "$f").example to $(basename "$f")" \
      "first (and fill in orchestrator.env's non-secret fields)." >&2
    exit 1
  fi
done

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
# Flatten to one line with literal \n — see config.ts's loadConfig, which
# unescapes this back into real newlines before parsing the PEM.
private_key_flat="$(pass-cli item view "$PRIVATE_KEY_PATH" | sed -z 's/\n/\\n/g')"
set_env_var "$ORCHESTRATOR_ENV_FILE" "GITHUB_APP_PRIVATE_KEY" "$private_key_flat"

echo "Fetching webhook secret..."
webhook_secret="$(pass-cli item view "$WEBHOOK_SECRET_PATH")"
set_env_var "$ORCHESTRATOR_ENV_FILE" "WEBHOOK_SECRET" "$webhook_secret"

echo "Fetching Cloudflare Tunnel token..."
tunnel_token="$(pass-cli item view "$TUNNEL_TOKEN_PATH")"
set_env_var "$CLOUDFLARED_ENV_FILE" "TUNNEL_TOKEN" "$tunnel_token"

echo "Done. Updated ${ORCHESTRATOR_ENV_FILE} and ${CLOUDFLARED_ENV_FILE}."
