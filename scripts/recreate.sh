# Sourced by the scripts that recreate the orchestrator. Expects repo_dir and
# ENV_FILE.

PROJECT="${PROJECT:-github-runners-scaleset}"

# The container outlives the calling script, and so must conmon, which
# supervises it:
# - With INVOCATION_ID set, Podman leaves conmon in the cgroup of the systemd
#   unit, where systemd kills it when the script ends. The container then looks
#   alive, but its output goes nowhere and nothing restarts it.
# - conmon would inherit the lock on descriptor 9 and block every later update.
recreate() {
  local files=(-f docker-compose.scaleset.yml) METRICS_PORT
  METRICS_PORT="$(sed -n 's/^METRICS_PORT=//p' "${ENV_FILE}" | tail -1)"
  if [[ -n "${METRICS_PORT}" ]]; then
    export METRICS_PORT
    files+=(-f docker-compose.metrics.yml)
  fi
  (cd "${repo_dir}/deploy" &&
    env -u INVOCATION_ID timeout 300 podman-compose -p "${PROJECT}" "${files[@]}" \
      up -d --no-build --force-recreate) 9>&-
}
