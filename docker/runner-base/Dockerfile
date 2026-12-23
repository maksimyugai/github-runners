FROM docker.io/library/ubuntu:26.04

# Lets scripts/prune.sh recognize unnamed leftovers of our builds.
LABEL github-runners.image=true

ARG DENO_VERSION=2.1.4

RUN apt-get update && apt-get install -y --no-install-recommends \
      curl ca-certificates git iproute2 jq sudo unzip gnupg2 gcc libc6-dev \
    && rm -rf /var/lib/apt/lists/*

RUN useradd -m -s /bin/bash runner \
    && echo "runner ALL=(ALL) NOPASSWD:ALL" > /etc/sudoers.d/runner

RUN curl -fsSL https://deno.land/install.sh | DENO_INSTALL=/usr/local sh -s "v${DENO_VERSION}"

# A baseline system Node, independent of any project's own actions/setup-node
# step (or lack of one). Some tooling needs Node transparently regardless of
# project stack — e.g. CodeQL's JavaScript/TypeScript extractor shells out to
# `node` internally to run its TS parser, which GitHub-hosted ubuntu-latest
# satisfies for free since Node is always preinstalled there, but our image
# doesn't bake in Node by design (see docs/requirements.md's Caching
# section — every project resolves its own version via setup-node). A
# Deno-only project with no setup-node step in its CodeQL workflow (e.g.
# example-bot) has no Node at all otherwise, and CodeQL's analyze step fails
# with "Could not start Node.js. It is required for TypeScript extraction" —
# reproduced live. A project's own setup-node step (if it has one) still
# takes priority on PATH, so this doesn't fight version-pinned projects.
RUN curl -fsSL https://deb.nodesource.com/setup_22.x | bash - \
    && apt-get install -y --no-install-recommends nodejs \
    && rm -rf /var/lib/apt/lists/*

# System libraries for headless Chromium, plus fonts-dejavu-core (needed by
# example-pdf's PDF fixtures). The browser binary is cached in the shared
# playwright-cache volume, but apt packages live in the container filesystem,
# so without this every E2E job reinstalls them. A project's own
# `playwright install --with-deps chromium` still runs and only fetches
# packages that are missing or outdated. Projects may use other Playwright
# versions: this pin only selects the package list.
ARG PLAYWRIGHT_VERSION=1.62.1
RUN npx -y "playwright@${PLAYWRIGHT_VERSION}" install-deps chromium \
    && apt-get install -y --no-install-recommends fonts-dejavu-core \
    && rm -rf /var/lib/apt/lists/* /root/.npm

# Both runner images use the version pinned in this file.
COPY runner-version.txt /tmp/runner-version.txt
RUN RUNNER_VERSION=$(cat /tmp/runner-version.txt) \
    && curl -fsSL "https://github.com/actions/runner/releases/download/v${RUNNER_VERSION}/actions-runner-linux-x64-${RUNNER_VERSION}.tar.gz" \
      -o /tmp/runner.tar.gz \
    && mkdir -p /home/runner/actions-runner \
    && tar xzf /tmp/runner.tar.gz -C /home/runner/actions-runner \
    && rm /tmp/runner.tar.gz /tmp/runner-version.txt \
    && /home/runner/actions-runner/bin/installdependencies.sh

RUN curl -fsSL https://cli.github.com/packages/githubcli-archive-keyring.gpg -o /usr/share/keyrings/githubcli-archive-keyring.gpg \
    && echo "deb [arch=$(dpkg --print-architecture) signed-by=/usr/share/keyrings/githubcli-archive-keyring.gpg] https://cli.github.com/packages stable main" \
      > /etc/apt/sources.list.d/github-cli.list \
    && apt-get update && apt-get install -y --no-install-recommends gh \
    && rm -rf /var/lib/apt/lists/*

RUN mkdir -p /home/runner/.cache/deno /home/runner/.npm /home/runner/.cache/ms-playwright \
      /home/runner/.cargo/bin /home/runner/.rustup \
    && chown -R runner:runner /home/runner
# Jobs install Rust with rustup into the cargo and rustup cache volumes. Last on
# PATH, so a binary that a job leaves in the volume cannot replace a system tool.
ENV PATH=$PATH:/home/runner/.cargo/bin

# actions/setup-node (and other setup-* actions) cache downloaded toolchains
# here. Outside /home/runner, so it needs its own chown.
RUN mkdir -p /opt/hostedtoolcache \
    && chown -R runner:runner /opt/hostedtoolcache
# Without this, actions/runner uses _work/_tool inside the ephemeral container,
# so the toolcache volume stays empty and every job downloads Node and the
# CodeQL bundle again.
ENV AGENT_TOOLSDIRECTORY=/opt/hostedtoolcache

# `playwright install` deletes browsers it considers unused. It tracks users by
# install path, and those paths vanish with each container, so jobs on
# different Playwright versions would delete each other's browsers from the
# shared volume. scripts/prune.sh handles cleanup instead.
ENV PLAYWRIGHT_SKIP_BROWSER_GC=1

COPY entrypoint.sh /home/runner/actions-runner/entrypoint.sh
RUN chmod +x /home/runner/actions-runner/entrypoint.sh

USER runner
WORKDIR /home/runner/actions-runner
ENTRYPOINT ["./entrypoint.sh"]
