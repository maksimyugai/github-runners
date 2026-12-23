#!/usr/bin/env bash
# Exercise the real updater against a local origin and a simulated container host.
set -euo pipefail
trap 'echo "Failed at line $LINENO in ${scenario:-setup}" >&2' ERR

root="$(cd "$(dirname "$0")/.." && pwd)"
tmp="$(mktemp -d /tmp/github-runners-test.XXXXXXXX)"
trap 'rm -rf -- "$tmp"' EXIT
export HOME="$tmp" GIT_CONFIG_NOSYSTEM=1 GIT_ALLOW_PROTOCOL=file
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE
mkdir -p "$tmp/bin" "$tmp/origin/scripts"
cp "$root"/scripts/{update-host,recreate,telegram}.sh "$tmp/origin/scripts/"
cd "$tmp/origin"
git init -q -b main
git config user.name Fixture
git config user.email fixture@example.invalid
for version in v1.0.0 v1.1.0; do
  echo "$version" >version
  git add version scripts
  git commit -qm "$version"
  git tag "$version"
done

cat >"$tmp/bin/engine" <<'ENGINE'
#!/usr/bin/env bash
set -eu
case "$1 $2" in
  "container inspect")
    # At boot the container exists, but podman-restart has not started it yet.
    if [[ "$scenario" == booting && ! -e "$host/booted" ]]; then
      touch "$host/booted"
      exit 0
    fi
    echo "${prefix}orchestrator-go:$(cat "$host/running")"
    ;;
  "image exists") [[ "$3" != "${missing:-}" ]] ;;
  "pull --quiet")
    echo "pull $3" >>"$host/pulls"
    case "$scenario" in
      unauthorized) echo 'Error: initializing source docker://'"$3"': unable to retrieve auth token: invalid username/password: unauthorized' >&2 ;;
      *) echo 'Error: initializing source docker://'"$3"': reading manifest v1.1.0: manifest unknown' >&2 ;;
    esac
    exit 125
    ;;
  *) exit 1 ;;
esac
ENGINE

cat >"$tmp/bin/podman-compose" <<'COMPOSE'
#!/usr/bin/env bash
set -eu
# Compose runs in deploy/. Record what the new container would actually use.
version="$(cat ../version)"
echo "$version" >>"$host/recreates"
cp orchestrator-go.env "$host/$version.env"
if [[ "$scenario" == rollback-failed ]]; then
  exit 1
fi
echo "$version" >"$host/running"
COMPOSE

# Simulate the next status update during the verification wait. The updater
# requires an mtime strictly newer than the second when Compose returned.
cat >"$tmp/bin/sleep" <<'SLEEP'
#!/usr/bin/env bash
set -eu
# The wait for the orchestrator to start after a boot.
[[ "$1" == 2 ]] && exit 0
[[ "$1" == 5 ]]
connected=true
waiting=false
if [[ "$(cat "$host/running")" == v1.1.0 ]]; then
  case "$scenario" in
    standby) waiting=true; connected=false ;;
    disconnected) /bin/sleep 0.2; connected=false ;;
    stale) /bin/sleep 0.2; exit 0 ;;
  esac
fi
echo "{\"waiting\":$waiting,\"pools\":[{\"connected\":$connected}]}" >"$STATUS_FILE"
touch -d '+5 seconds' "$STATUS_FILE"
SLEEP
# Stands in for ssh to GitHub: a checkout without a deploy key, or a host offline.
cat >"$tmp/bin/fake-ssh" <<'SSH'
#!/usr/bin/env bash
case "$scenario" in
  unfetchable) echo 'git@github.com: Permission denied (publickey).' >&2 ;;
  offline) echo 'ssh: Could not resolve hostname github.com: Temporary failure in name resolution' >&2 ;;
esac
exit 255
SSH
chmod +x "$tmp/bin/"*
export prefix=ghcr.io/maksimyugai/github-runners-
export PATH="$tmp/bin:$PATH"
update() {
  env -i HOME="$tmp" PATH="$PATH" GIT_CONFIG_NOSYSTEM=1 GIT_ALLOW_PROTOCOL=file:ssh \
    host="$host" scenario="$scenario" prefix="$prefix" missing="$missing" \
    STATUS_FILE="$host/status" STATE_DIRECTORY="$host/state" \
    CONTAINER_ENGINE="$tmp/bin/engine" MAX_WAIT_MINUTES=0 VERIFY_SECONDS=2 \
    bash scripts/update-host.sh
}

for scenario in success booting standby disconnected stale rollback-failed missing-image unauthorized unpublished unfetchable offline; do
  echo "Testing $scenario"
  host="$tmp/$scenario"
  git clone -q "$tmp/origin" "$host"
  cd "$host"
  git switch -q -C main v1.0.0
  mkdir deploy
  echo v1.0.0 >running
  echo '{"total":{"used":0},"pools":[{"waiting":0,"connected":true}]}' >status
  touch -d '10 seconds ago' status
  docker="${prefix}runner-docker:v1.0.0"
  new_docker="${prefix}runner-docker:v1.1.0"
  missing=""
  case "$scenario" in
    standby|stale) docker=local/custom:dev; new_docker="$docker" ;;
    missing-image) missing="${prefix}runner-base:v0.9.0" ;;
    unauthorized|unpublished) missing="${prefix}orchestrator-go:v1.1.0" ;;
    unfetchable|offline)
      git remote set-url origin git@github.com:maksimyugai/github-runners.git
      git config core.sshCommand "$tmp/bin/fake-ssh"
      ;;
  esac
  printf 'IMAGE_RUNNER_BASE=%s\nIMAGE_RUNNER_DOCKER=%s\n' "${prefix}runner-base:v0.9.0" "$docker" >original
  printf 'IMAGE_RUNNER_BASE=%s\nIMAGE_RUNNER_DOCKER=%s\n' "${prefix}runner-base:v1.1.0" "$new_docker" >expected
  cp original deploy/orchestrator-go.env

  result=0
  update || result=$?
  case "$scenario" in
    success|booting|standby)
      [[ "$result" == 0 && "$(cat recreates)" == v1.1.0 && ! -e state/update-failed ]]
      cmp expected v1.1.0.env
      cmp expected deploy/orchestrator-go.env
      ;;
    disconnected|stale)
      [[ "$result" == 1 && "$(cat state/update-failed)" == v1.1.0 ]]
      cmp expected v1.1.0.env
      cmp original v1.0.0.env
      cmp original deploy/orchestrator-go.env
      grep -q 'host went back to v1.0.0' state/update-reported
      update
      [[ "$(cat recreates)" == $'v1.1.0\nv1.0.0' ]]
      ;;
    rollback-failed)
      [[ "$result" == 1 && "$(cat state/update-failed)" == v1.1.0 ]]
      [[ "$(cat recreates)" == $'v1.1.0\nv1.0.0' ]]
      grep -q 'going back to v1.0.0 did not work' state/update-reported
      cmp original deploy/orchestrator-go.env
      ;;
    missing-image)
      [[ "$result" == 0 && ! -e recreates ]]
      grep -qF "$missing" state/update-reported
      cmp original deploy/orchestrator-go.env
      ;;
    unauthorized)
      [[ "$result" == 0 && ! -e recreates ]]
      grep -q 'podman login ghcr.io --authfile' state/update-reported
      reported="$(cat state/update-reported)"
      update
      # The next run does not report it again.
      [[ "$(wc -l <pulls)" == 2 && "$(cat state/update-reported)" == "$reported" ]]
      ;;
    unpublished|offline)
      [[ "$result" == 0 && ! -e recreates && ! -e state/update-reported ]]
      ;;
    unfetchable)
      [[ "$result" == 0 && ! -e recreates ]]
      grep -q 'read-only deploy key' state/update-reported
      reported="$(cat state/update-reported)"
      touch -d '1 hour ago' state/update-reported
      update
      # The next run does not report it again.
      [[ "$(stat -c %Y state/update-reported)" -lt "$(date -d '1 minute ago' +%s)" && "$(cat state/update-reported)" == "$reported" ]]
      ;;
  esac
  [[ "$(git rev-parse HEAD)" == "$(git rev-parse "$(cat running)")" ]]
  [[ "$(git branch --show-current)" == main ]]
done
