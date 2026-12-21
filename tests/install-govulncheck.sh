#!/usr/bin/env bash
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf -- "$tmp"' EXIT
cd "$tmp"

cat >go <<'GO'
#!/usr/bin/env bash
set -eu
if [[ "$*" == "env GOVERSION" ]]; then
  echo go1.27.5
  exit 0
fi
[[ "$GOTOOLCHAIN" == go1.27.5 ]]
[[ "$*" == "install golang.org/x/vuln/cmd/govulncheck@v"* ]]
[[ "$GOBIN" == "$RUNNER_TEMP/bin" ]]
echo install >>calls
case "$scenario" in
  recover) [[ "$(wc -l <calls)" -lt 2 ]] || exit 0 ;;
  database) echo "dial tcp: lookup vuln.go.dev on 8.8.8.8:53: i/o timeout" >&2; exit 1 ;;
  other) echo 'go: unknown revision' >&2; exit 2 ;;
esac
echo 'go: Get "https://proxy.golang.org/example": dial tcp: lookup proxy.golang.org on 8.8.8.8:53: read udp 10.0.0.1:1234->8.8.8.8:53: i/o timeout' >&2
exit 1
GO
cat >sleep <<'SLEEP'
#!/usr/bin/env bash
echo "wait $1" >>calls
SLEEP
chmod +x go sleep

check() {
  echo "Testing $1"
  : >calls
  local result=0
  scenario="$1" PATH="$tmp:$PATH" RUNNER_TEMP="$tmp" \
    bash "$root/scripts/install-govulncheck.sh" 2>log || result=$?
  if [[ "$result" != "$2" || "$(cat calls)" != "$3" ]]; then
    echo "Unexpected result $result" >&2
    cat calls log >&2
    exit 1
  fi
}

check recover 0 $'install\nwait 5\ninstall'
check persistent 1 $'install\nwait 5\ninstall\nwait 10\ninstall'
check other 2 install
check database 1 install
