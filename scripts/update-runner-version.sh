#!/usr/bin/env bash
set -euo pipefail

repo_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
version_file="$repo_dir/docker/runner-base/runner-version.txt"
orchestrator_env="$repo_dir/deploy/orchestrator.env"

if [[ "${1:-}" == --help || $# -gt 1 ]]; then
  echo "Usage: $0 [VERSION]"
  echo "Omit VERSION to rebuild the version in ${version_file#"$repo_dir/"}."
  [[ $# -le 1 ]]
  exit
fi

version="${1:-$(<"$version_file")}"
version="${version#v}"
if [[ ! "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "Expected a runner version such as 2.339.0, got '$version'." >&2
  exit 1
fi
if [[ ! -f "$orchestrator_env" ]]; then
  echo "Missing $orchestrator_env. Set up the Compose deployment first." >&2
  exit 1
fi

exec 9<"$repo_dir"
if ! flock -n 9; then
  echo "Another runner version update is in progress." >&2
  exit 1
fi

compose=(podman compose)
if command -v podman-compose >/dev/null 2>&1; then
  compose=(podman-compose)
fi
compose+=(-p github-runners -f "$repo_dir/deploy/docker-compose.yml")

temp_dir="$(mktemp -d "$repo_dir/.runner-update.XXXXXX")"
trap 'rm -rf -- "$temp_dir"' EXIT
cp -R "$repo_dir/docker/runner-base" "$temp_dir/runner-base"
printf '%s\n' "$version" > "$temp_dir/runner-base/runner-version.txt"

base_image="localhost/runner-base:$version"
docker_image="localhost/runner-docker:$version"
podman build -t "$base_image" "$temp_dir/runner-base"
podman build --pull=never --build-arg "RUNNER_BASE_IMAGE=$base_image" \
  -t "$docker_image" "$repo_dir/docker/runner-docker"

for image in "$base_image" "$docker_image"; do
  installed_version="$(podman run --rm --pull=never --network=none \
    --entrypoint /home/runner/actions-runner/bin/Runner.Listener "$image" --version)"
  if [[ "$installed_version" != "$version" ]]; then
    echo "Expected Actions Runner $version in $image, got '$installed_version'." >&2
    exit 1
  fi
done

active_runners="$(podman ps --filter 'name=^shared-runner-' --format '{{.Names}}')"
if [[ -n "$active_runners" ]]; then
  echo "Waiting for active runners to finish before recreating the orchestrator."
  while [[ -n "$active_runners" ]]; do
    sleep 5
    active_runners="$(podman ps --filter 'name=^shared-runner-' --format '{{.Names}}')"
  done
fi

cp -p "$orchestrator_env" "$temp_dir/orchestrator.env.previous"
cp -p "$orchestrator_env" "$temp_dir/orchestrator.env"
awk -v base="$base_image" -v docker="$docker_image" '
  /^[[:space:]]*(export[[:space:]]+)?IMAGE_RUNNER_(BASE|DOCKER)[[:space:]]*=/ { next }
  { print }
  END {
    print "IMAGE_RUNNER_BASE=" base
    print "IMAGE_RUNNER_DOCKER=" docker
  }
' "$orchestrator_env" > "$temp_dir/orchestrator.env"
mv "$temp_dir/orchestrator.env" "$orchestrator_env"

if ! "${compose[@]}" up -d --no-build --force-recreate orchestrator ||
  [[ "$(podman inspect --format '{{.State.Running}}' github-runners-orchestrator)" != true ]]; then
  echo "The orchestrator failed to start. Restoring its previous image references." >&2
  mv "$temp_dir/orchestrator.env.previous" "$orchestrator_env"
  "${compose[@]}" up -d --no-build --force-recreate orchestrator
  exit 1
fi

mv "$temp_dir/runner-base/runner-version.txt" "$version_file"
echo "Actions Runner $version is ready for new jobs."
