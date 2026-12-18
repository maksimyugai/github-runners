# Sourced by the scripts that send Telegram messages. Reads TELEGRAM_BOT_TOKEN
# and TELEGRAM_CHAT_ID from ENV_FILE.

telegram_setting() { sed -n "s/^$1=//p" "${ENV_FILE}" | tail -1; }

# Sends a message, or nothing if Telegram is not set up. The URL contains the
# token, so it goes to curl on stdin and not as an argument.
telegram_send() {
  local token chat
  token="$(telegram_setting TELEGRAM_BOT_TOKEN)"
  chat="$(telegram_setting TELEGRAM_CHAT_ID)"
  if [[ -z "${token}" || -z "${chat}" ]]; then
    echo "TELEGRAM_BOT_TOKEN and TELEGRAM_CHAT_ID are not set, sending nothing." >&2
    return 0
  fi
  printf 'url = "https://api.telegram.org/bot%s/sendMessage"\n' "${token}" |
    curl --config - --silent --show-error --fail --max-time 15 --output /dev/null \
      --data-urlencode "chat_id=${chat}" --data-urlencode "text=github-runners
$1"
}
