FROM denoland/deno:2.1.4

# The orchestrator shells out to `docker run` (src/server.ts), so the image
# needs the Docker CLI. Installed from Docker's official apt repo, same
# pattern as docker/runner-docker/Dockerfile — $ID keeps it correct on this
# Debian-based image (the runner images are Ubuntu-based).
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl gnupg2 \
    && curl -fsSL "https://download.docker.com/linux/$(. /etc/os-release && echo $ID)/gpg" \
      -o /usr/share/keyrings/docker-archive-keyring.asc \
    && echo "deb [arch=$(dpkg --print-architecture) signed-by=/usr/share/keyrings/docker-archive-keyring.asc] https://download.docker.com/linux/$(. /etc/os-release && echo $ID) $(. /etc/os-release && echo $VERSION_CODENAME) stable" \
      > /etc/apt/sources.list.d/docker.list \
    && apt-get update && apt-get install -y --no-install-recommends docker-ce-cli \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app
COPY deno.json .
COPY deno.lock .
COPY src/ src/
# Resolve dependencies from the lockfile at build time so container start is
# reproducible and doesn't depend on the registry being reachable.
RUN deno cache src/server.ts
CMD ["run", "-A", "src/server.ts"]
