FROM docker.io/library/ubuntu:24.04

ARG DENO_VERSION=2.1.4

RUN apt-get update && apt-get install -y --no-install-recommends \
      curl ca-certificates git jq sudo unzip gnupg2 \
    && rm -rf /var/lib/apt/lists/*

RUN useradd -m -s /bin/bash runner \
    && echo "runner ALL=(ALL) NOPASSWD:ALL" > /etc/sudoers.d/runner

RUN curl -fsSL https://deno.land/install.sh | DENO_INSTALL=/usr/local sh -s "v${DENO_VERSION}"

# Resolved fresh at every image build: ephemeral runners can't self-update, and
# GitHub rejects registrations from versions too far behind, so a hardcoded pin
# would go stale. Rebuild the image periodically to pick up new releases.
RUN RUNNER_VERSION=$(curl -fsSL https://api.github.com/repos/actions/runner/releases/latest \
      | grep -oP '"tag_name":\s*"v\K[^"]+') \
    && curl -fsSL "https://github.com/actions/runner/releases/download/v${RUNNER_VERSION}/actions-runner-linux-x64-${RUNNER_VERSION}.tar.gz" \
      -o /tmp/runner.tar.gz \
    && mkdir -p /home/runner/actions-runner \
    && tar xzf /tmp/runner.tar.gz -C /home/runner/actions-runner \
    && rm /tmp/runner.tar.gz \
    && /home/runner/actions-runner/bin/installdependencies.sh

RUN curl -fsSL https://cli.github.com/packages/githubcli-archive-keyring.gpg -o /usr/share/keyrings/githubcli-archive-keyring.gpg \
    && echo "deb [arch=$(dpkg --print-architecture) signed-by=/usr/share/keyrings/githubcli-archive-keyring.gpg] https://cli.github.com/packages stable main" \
      > /etc/apt/sources.list.d/github-cli.list \
    && apt-get update && apt-get install -y --no-install-recommends gh \
    && rm -rf /var/lib/apt/lists/*

RUN mkdir -p /home/runner/.cache/deno /home/runner/.npm /home/runner/.cache/ms-playwright \
    && chown -R runner:runner /home/runner

# actions/setup-node (and other setup-* actions) cache downloaded toolchains
# here. Outside /home/runner, so it needs its own chown.
RUN mkdir -p /opt/hostedtoolcache \
    && chown -R runner:runner /opt/hostedtoolcache

COPY entrypoint.sh /home/runner/actions-runner/entrypoint.sh
RUN chmod +x /home/runner/actions-runner/entrypoint.sh

USER runner
WORKDIR /home/runner/actions-runner
ENTRYPOINT ["./entrypoint.sh"]
