#!/usr/bin/env bash
set -euo pipefail

# Pulls the orchestrator's secrets from pass-cli and writes them into
# deploy/orchestrator.env (private key + webhook secret) and
# deploy/cloudflared-credentials.json (tunnel credentials).
#
# Run once after copying orchestrator.env.example to orchestrator.env and
# filling in the non-secret fields (GITHUB_APP_ID, GITHUB_INSTALLATIONS,
# GITHUB_REPOS, tier/concurrency settings, image tags) — this script only
# touches the secret fields it owns, so it won't clobber anything else in
# the file. Re-run any time a secret rotates in pass-cli; idempotent.

PRIVATE_KEY_PATH="pass://Homelab/github-runners/private-key"
WEBHOOK_SECRET_PATH="pass://TODO"
CLOUDFLARED_CREDENTIALS_PATH="pass://TODO"

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ENV_FILE="${SCRIPT_DIR}/orchestrator.env"
CREDENTIALS_FILE="${SCRIPT_DIR}/cloudflared-credentials.json"

if [[ ! -f "$ENV_FILE" ]]; then
  echo "Missing ${ENV_FILE} — copy orchestrator.env.example to orchestrator.env" \
    "and fill in the non-secret fields first." >&2
  exit 1
fi

# Replaces the line "KEY=..." in $ENV_FILE with "KEY=<value>", or appends it
# if the key isn't present yet. $value may safely contain /, +, =, and
# literal backslash-n sequences. Deliberately uses ENVIRON rather than awk's
# -v (which performs its own backslash-escape processing on -v values per
# POSIX — it would silently turn our flattened key's literal "\n" back into
# real newlines; ENVIRON does not do this).
set_env_var() {
  local key="$1" value="$2"
  KEY="$key" VALUE="$value" awk '
    BEGIN { key = ENVIRON["KEY"]; value = ENVIRON["VALUE"]; done = 0 }
    $0 ~ "^" key "=" { print key "=" value; done = 1; next }
    { print }
    END { if (!done) print key "=" value }
  ' "$ENV_FILE" > "${ENV_FILE}.tmp"
  mv "${ENV_FILE}.tmp" "$ENV_FILE"
}

echo "Fetching GitHub App private key..."
# Flatten to one line with literal \n — see config.ts's loadConfig, which
# unescapes this back into real newlines before parsing the PEM.
private_key_flat="$(pass-cli item view "$PRIVATE_KEY_PATH" | sed -z 's/\n/\\n/g')"
set_env_var "GITHUB_APP_PRIVATE_KEY" "$private_key_flat"

echo "Fetching webhook secret..."
webhook_secret="$(pass-cli item view "$WEBHOOK_SECRET_PATH")"
set_env_var "WEBHOOK_SECRET" "$webhook_secret"

echo "Fetching cloudflared tunnel credentials..."
pass-cli item view "$CLOUDFLARED_CREDENTIALS_PATH" > "$CREDENTIALS_FILE"

echo "Done. Updated ${ENV_FILE} and ${CREDENTIALS_FILE}."
