#!/usr/bin/env bash
# Frees disk space on the runner host. Schedule it with the systemd timer in
# deploy/systemd (see deploy/RUNBOOK.md). Safe to run next to active jobs.
#
#   DRY_RUN=1        only print what would be deleted
#   MAX_CACHE_GB=5   empty a cache volume that is larger than this
#   KEEP_IMAGES=3    keep this many of the newest images per repository
#
# Only this project's volumes and images are touched.
set -euo pipefail

DRY_RUN="${DRY_RUN:-}"
MAX_CACHE_GB="${MAX_CACHE_GB:-5}"
KEEP_IMAGES="${KEEP_IMAGES:-3}"
HELPER_IMAGE="${HELPER_IMAGE:-docker.io/library/ubuntu:24.04}"
repo_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

for setting in MAX_CACHE_GB KEEP_IMAGES; do
  if ! [[ "${!setting}" =~ ^[1-9][0-9]*$ ]]; then
    echo "${setting} must be a positive number, got '${!setting}'." >&2
    exit 1
  fi
done

# A shell alias such as docker=podman does not exist here, so look for the
# real programs. Set CONTAINER_ENGINE to skip the search.
if [[ -z "${CONTAINER_ENGINE:-}" ]]; then
  CONTAINER_ENGINE="$(command -v podman || command -v docker)" || {
    echo "No container engine found on PATH (looked for podman, docker)." >&2
    exit 1
  }
fi

engine() { "${CONTAINER_ENGINE}" "$@"; }

# A cache is emptied as a whole. Deleting only its old entries would need to
# know when each was last used: modification times do not tell, and hosts often
# mount their disk with noatime. Deleting single files is worse still, because
# tools trust an entry that exists and fail later on the missing file.
prune_volume() {
  local volume="$1" size_mb
  engine volume inspect "${volume}" >/dev/null 2>&1 || return 0
  size_mb="$(engine run --rm --network none -v "${volume}:/data:ro" "${HELPER_IMAGE}" du -sm /data | cut -f1)"
  if ((size_mb <= MAX_CACHE_GB * 1024)); then
    echo "${volume}: ${size_mb} MB, within the limit"
    return 0
  fi
  if [[ -n "$(engine ps -q --filter "volume=${volume}")" ]]; then
    echo "${volume}: ${size_mb} MB, over the limit but in use, trying again next time"
    return 0
  fi
  echo "${volume}: ${size_mb} MB, over the limit, emptying"
  [[ -z "${DRY_RUN}" ]] || return 0
  # Moving is instant and deleting is not, so a job that starts now finds an
  # empty cache and not one that disappears while it runs.
  engine run --rm --network none -v "${volume}:/data" "${HELPER_IMAGE}" bash -euc '
    trash="/data/.prune-$$"
    mkdir -p "${trash}"
    find /data -mindepth 1 -maxdepth 1 ! -path "${trash}" -exec mv -t "${trash}" {} +
    rm -rf "${trash}"'
}

# Images that the next start needs, as configured on this host. They are kept
# even if they are old, because the host may be unable to pull them again.
configured_images() {
  local env_file="${repo_dir}/deploy/orchestrator-go.env"
  if [[ -f "${env_file}" ]]; then
    sed -nE 's/^IMAGE_[A-Z_]+=//p' "${env_file}"
  fi
}

prune_images() {
  local repository="$1" id name
  local -A keep=()
  while read -r name; do
    id="$(engine image inspect --format '{{.Id}}' "${name}" 2>/dev/null)" || continue
    id="${id#sha256:}"
    keep["${id:0:12}"]=1
  done < <(configured_images)

  # Several tags can name one image, so count images and not tags. Podman also
  # lists an image's names in other repositories, which awk drops.
  local -A seen=()
  while read -r _ _ _ _ id name; do
    if [[ -z "${seen[${id}]:-}" ]]; then
      seen["${id}"]=1
      if ((${#seen[@]} <= KEEP_IMAGES)); then
        keep["${id}"]=1
      fi
    fi
    [[ -z "${keep[${id}]:-}" ]] || continue
    echo "${name}: old image, removing"
    [[ -z "${DRY_RUN}" ]] || continue
    # Not forced, so the engine refuses to remove an image that is in use.
    engine image rm "${name}" >/dev/null || echo "${name}: kept, see the message above"
  done < <(engine images --filter "reference=${repository}" \
    --format '{{.CreatedAt}} {{.ID}} {{.Repository}}:{{.Tag}}' |
    awk -v prefix="${repository}:" 'index($6, prefix) == 1 && $6 !~ /<none>/' | sort -r)
}

for pool in "" -public -deploy -public-deploy; do
  for cache in deno npm playwright toolcache cargo rustup; do
    prune_volume "${cache}-cache${pool}"
  done
done

for repository in \
  ghcr.io/maksimyugai/github-runners-{orchestrator-go,runner-base,runner-docker} \
  localhost/{runner-base,runner-docker}; do
  prune_images "${repository}"
done

# Builds leave unnamed images behind. The Dockerfiles label ours.
if [[ -z "${DRY_RUN}" ]]; then
  engine image prune -f --filter label=github-runners.image=true
fi
