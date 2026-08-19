#!/usr/bin/env bash
set -euo pipefail

if [[ -z "${JIT_CONFIG:-}" ]]; then
  echo "JIT_CONFIG env var is required" >&2
  exit 1
fi

# The Dockerfile chowns these paths to runner:runner at build time, but a
# named volume mounted over them at container start doesn't reliably inherit
# that — Docker's "copy the image directory's content (and ownership) into a
# fresh volume on first mount" isn't consistently replicated by Podman,
# especially rootless, so the mount can land root-owned regardless of what
# the image set up. Re-assert ownership every start rather than assuming the
# engine got it right; reproduced live as "Permission denied" caching an npm
# package under /home/runner/.cache/deno on a real job run.
sudo chown -R runner:runner \
  /home/runner/.cache/deno \
  /home/runner/.npm \
  /home/runner/.cache/ms-playwright \
  /opt/hostedtoolcache

# The official actions/runner binary accepts a base64 JIT config directly,
# self-registers, runs exactly one job, then exits — no config.sh/registration
# token flow needed (see spec §2 / GitHub's generate-jitconfig docs).
exec ./run.sh --jitconfig "${JIT_CONFIG}"
