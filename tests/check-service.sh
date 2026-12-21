#!/usr/bin/env bash
# Simulate a host with two missing runner images and record Telegram deliveries.
set -euo pipefail
trap 'echo "Failed at line $LINENO" >&2' ERR
root="$(cd "$(dirname "$0")/.." && pwd)"
tmp="$(mktemp -d /tmp/github-runners-check.XXXXXXXX)"
trap 'rm -rf -- "$tmp"' EXIT
cd "$tmp"
touch heartbeat messages
printf 'TELEGRAM_BOT_TOKEN=test\nTELEGRAM_CHAT_ID=test\n' >settings

cat >engine <<'ENGINE'
#!/usr/bin/env bash
set -eu
case "$1 $2 ${4:-}" in
  "image inspect "*) [[ -f "$3" ]] ;;
  "container inspect {{.State.Status}}") echo running ;;
  "container inspect {{range"*) printf 'IMAGE_RUNNER_BASE=base\nIMAGE_RUNNER_DOCKER=docker\n' ;;
  *) exit 1 ;;
esac
ENGINE
cat >curl <<'CURL'
#!/usr/bin/env bash
set -eu
cat >/dev/null
[[ ! -f offline ]] || exit 22
printf '%s\n' "${!#}" >>messages
CURL
chmod +x engine curl

check() {
  env -i HOME="$tmp" PATH="$tmp:/usr/bin:/bin" STATE_DIRECTORY="$tmp/state" \
    ENV_FILE="$tmp/settings" CONTAINER_ENGINE="$tmp/engine" HEARTBEAT="$tmp/heartbeat" \
    MAX_RESTARTS=0 bash "$root/scripts/check-service.sh"
}

check
[[ ! -s messages ]]
check
check
[[ "$(grep -c 'image base is missing' messages)" == 1 ]]

# Restoring only the first image exposes a different failure. Retry after
# Telegram becomes reachable, then suppress further copies of that alert.
touch base offline
result=0
check || result=$?
[[ "$result" == 22 ]]
rm offline
check
check
[[ "$(grep -c 'image docker is missing' messages)" == 1 ]]

touch docker
check
check
[[ "$(grep -c 'Resolved:' messages)" == 1 ]]
[[ "$(grep -c '^text=' messages)" == 3 ]]

# An upgrade can leave the old marker on disk without a reason.
echo gave-up >state/check-service
check
[[ "$(grep -c 'Resolved:' messages)" == 2 ]]
