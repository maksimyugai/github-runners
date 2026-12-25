#!/usr/bin/env bash
# Moves the jobs of every repository a GitHub App installation can reach to
# GitHub-hosted runners, or back to the self-hosted ones.
#
#   GH_TOKEN=<installation token> scripts/switch-runners.sh hosted|self-hosted
#
# Workflows read the RUNNER_MODE variable in runs-on (deploy/RUNBOOK.md, "Both
# hosts are off"). One repository that cannot be changed does not stop the
# others; the exit status is 1 if any failed or the installation reaches
# no repositories.
set -euo pipefail

mode="${1:-}"
case "${mode}" in
  hosted | self-hosted) ;;
  *)
    echo "Usage: $0 hosted|self-hosted" >&2
    exit 2
    ;;
esac

repos="$(gh api --paginate /installation/repositories --jq '.repositories[].full_name')"
# An empty selection would otherwise look like a successful switch.
if [[ -z "${repos//[[:space:]]/}" ]]; then
  echo "The installation reaches no repositories, nothing was switched." >&2
  exit 1
fi
failed=0
while IFS= read -r repo; do
  [[ -n "${repo}" ]] || continue
  ok=1
  if [[ "${mode}" == hosted ]]; then
    gh variable set RUNNER_MODE --body hosted --repo "${repo}" || ok=0
  elif ! error="$(gh variable delete RUNNER_MODE --repo "${repo}" 2>&1)"; then
    # A repository that was never switched has no variable to delete.
    if [[ "${error}" != *"HTTP 404"* ]]; then
      echo "${error}" >&2
      ok=0
    fi
  fi
  if ((ok)); then
    echo "${repo}: ${mode}"
  else
    echo "${repo}: FAILED"
    failed=1
  fi
done <<<"${repos}"
exit "${failed}"
