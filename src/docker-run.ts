export interface RunSpec {
  image: string;
  containerName: string;
  jitConfig: string;
  useDockerSocket: boolean;
  /**
   * The real path to the host's container-engine socket (e.g.
   * "/var/run/docker.sock" for dockerd, or a rootless Podman user socket like
   * "/run/user/1000/podman/podman.sock"). This is the *host* filesystem path
   * — the spawned container's `docker`/`podman` CLI is always mounted at the
   * fixed internal path "/var/run/docker.sock" regardless of where the real
   * socket lives on the host. Required when useDockerSocket is true.
   */
  hostSocketPath?: string;
  /**
   * GID owning the host's Docker/Podman socket. Added via `--group-add` so the
   * non-root `runner` user inside the container can actually reach the mounted
   * socket — the image's own `docker` group GID won't match the host's.
   */
  dockerSocketGid?: string;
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
    args.push("-v", `${spec.hostSocketPath}:/var/run/docker.sock`);
    if (spec.dockerSocketGid) {
      args.push("--group-add", spec.dockerSocketGid);
    }
  }
  args.push(spec.image);
  return args;
}
