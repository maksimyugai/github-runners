export interface RunSpec {
  image: string;
  containerName: string;
  jitConfig: string;
  useDockerSocket: boolean;
  /**
   * The real path to the host's container-engine socket (e.g.
   * "/var/run/docker.sock" for dockerd, or a rootless Podman user socket like
   * "/run/user/1000/podman/podman.sock"). This is the *host* filesystem path,
   * and it's mounted at that *same* path inside the spawned container — not
   * remapped to a fixed "/var/run/docker.sock" — because GitHub Actions'
   * container-job feature (used e.g. by a `container: image: ...` job) does
   * its own nested `docker create -v <path>:<path>` to inject the socket into
   * the job's container, reusing whatever path string it itself sees the
   * socket at. If that string doesn't match a real path on the *host*
   * filesystem (true whenever the internal mount point is a fixed path that
   * differs from the real rootless Podman socket location), the host daemon
   * fails trying to create the mountpoint — reproduced live as "mkdir
   * /var/run/docker.sock: permission denied" on a container-job (Semgrep SAST)
   * run under rootless Podman, where the real socket lives under
   * /run/user/<uid>/podman/, not /var/run/. Mounting source==target sidesteps
   * this the same way hostWorkDir does below. DOCKER_HOST is set to match so
   * plain `docker` CLI calls (which default to assuming
   * /var/run/docker.sock) find it too. Required when useDockerSocket is true.
   */
  hostSocketPath?: string;
  /**
   * GID owning the host's Docker/Podman socket. Added via `--group-add` so the
   * non-root `runner` user inside the container can actually reach the mounted
   * socket — the image's own `docker` group GID won't match the host's.
   */
  dockerSocketGid?: string;
  /**
   * Host filesystem path to bind-mount as this job's actions-runner work
   * folder, at the *same* path inside the container (source == target). Only
   * meaningful when useDockerSocket is true: a job that runs `docker run -v
   * $PWD:/x` from inside this container is really talking to the *host*
   * daemon over the mounted socket (Docker-outside-of-Docker), so $PWD only
   * resolves correctly if it's a real path on the host, not merely a path
   * inside this container's own (otherwise host-invisible) filesystem —
   * reproduced live as "mkdir /home/runner: permission denied" from the host
   * daemon trying to create a mountpoint for a container-only path. Paired
   * with generateJitConfig's workFolder so the runner's actual `_work`
   * checkout lives under this same path. Not needed for tiers that never
   * shell out to `docker`/`podman` themselves.
   */
  hostWorkDir?: string;
  cacheVolumes: {
    deno: string;
    npm: string;
    playwright: string;
    toolcache: string;
  };
}

export function buildDockerRunArgs(spec: RunSpec): string[] {
  const args = [
    "run",
    "--rm",
    "--name",
    spec.containerName,
    "-e",
    `JIT_CONFIG=${spec.jitConfig}`,
    "-v",
    `${spec.cacheVolumes.deno}:/home/runner/.cache/deno`,
    "-v",
    `${spec.cacheVolumes.npm}:/home/runner/.npm`,
    "-v",
    `${spec.cacheVolumes.playwright}:/home/runner/.cache/ms-playwright`,
    "-v",
    `${spec.cacheVolumes.toolcache}:/opt/hostedtoolcache`,
  ];
  if (spec.useDockerSocket) {
    if (!spec.hostSocketPath) {
      throw new Error(
        "hostSocketPath is required when useDockerSocket is true",
      );
    }
    args.push(
      "-v",
      `${spec.hostSocketPath}:${spec.hostSocketPath}`,
      "-e",
      `DOCKER_HOST=unix://${spec.hostSocketPath}`,
    );
    if (spec.dockerSocketGid) {
      args.push("--group-add", spec.dockerSocketGid);
    }
    if (spec.hostWorkDir) {
      args.push(
        "-v",
        `${spec.hostWorkDir}:${spec.hostWorkDir}`,
        "-e",
        `HOST_WORK_DIR=${spec.hostWorkDir}`,
      );
    }
  }
  args.push(spec.image);
  return args;
}
