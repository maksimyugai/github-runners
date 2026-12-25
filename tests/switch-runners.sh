#!/usr/bin/env bash
# Exercise the runner switch against a fake gh.
set -euo pipefail
trap 'echo "Failed at line $LINENO in ${scenario:-setup}" >&2' ERR

root="$(cd "$(dirname "$0")/.." && pwd)"
tmp="$(mktemp -d /tmp/github-runners-switch.XXXXXXXX)"
trap 'rm -rf -- "$tmp"' EXIT
mkdir -p "$tmp/bin"

# Two repositories. Each scenario names the calls that fail.
cat >"$tmp/bin/gh" <<'GH'
#!/usr/bin/env bash
set -eu
echo "$*" >>"$calls"
case "$1" in
  api)
    [[ "$scenario" == empty ]] || printf 'o/a\no/b\n'
    ;;
  variable)
    repo="${*: -1}"
    case "$scenario:$2:$repo" in
      self-hosted:delete:o/a)
        echo 'HTTP 404: Not Found (https://api.github.com/repos/o/a/actions/variables/RUNNER_MODE)' >&2
        exit 1
        ;;
      partial:set:o/a)
        echo 'HTTP 403: Resource not accessible by integration' >&2
        exit 1
        ;;
    esac
    ;;
  *) exit 1 ;;
esac
GH
chmod +x "$tmp/bin/gh"

run() {
  scenario="$1"
  shift
  export scenario calls="$tmp/$scenario.calls" PATH="$tmp/bin:$PATH" GH_TOKEN=test
  : >"$calls"
  set +e
  bash "$root/scripts/switch-runners.sh" "$@" >"$tmp/$scenario.out" 2>&1
  status=$?
  set -e
}

fail() {
  echo "FAIL ${scenario}: $*" >&2
  cat "$tmp/$scenario.out" >&2
  exit 1
}

run hosted hosted
[[ "$status" == 0 ]] || fail "exit $status"
grep -qx 'variable set RUNNER_MODE --body hosted --repo o/a' "$calls" || fail "o/a not set"
grep -qx 'variable set RUNNER_MODE --body hosted --repo o/b' "$calls" || fail "o/b not set"
grep -qx 'o/a: hosted' "$tmp/$scenario.out" || fail "no line for o/a"

run self-hosted self-hosted
[[ "$status" == 0 ]] || fail "exit $status"
grep -qx 'variable delete RUNNER_MODE --repo o/b' "$calls" || fail "o/b not deleted"
grep -qx 'o/a: self-hosted' "$tmp/$scenario.out" || fail "missing variable treated as failure"

run partial hosted
[[ "$status" == 1 ]] || fail "exit $status, want 1"
grep -qx 'variable set RUNNER_MODE --body hosted --repo o/b' "$calls" || fail "stopped after o/a"
grep -qx 'o/a: FAILED' "$tmp/$scenario.out" || fail "o/a not reported"

run empty hosted
[[ "$status" == 1 ]] || fail "exit $status, want 1"
grep -q 'no repositories' "$tmp/$scenario.out" || fail "no message about the empty installation"
! grep -q '^variable' "$calls" || fail "changed a variable"

run bad-mode cloud
[[ "$status" == 2 ]] || fail "exit $status, want 2"
[[ ! -s "$calls" ]] || fail "touched GitHub"

run no-mode
[[ "$status" == 2 ]] || fail "exit $status, want 2"
[[ ! -s "$calls" ]] || fail "touched GitHub"

echo "switch-runners: all scenarios passed"
