export interface RunSpec {
  image: string;
  containerName: string;
  jitConfig: string;
  useDockerSocket: boolean;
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
    args.push("-v", "/var/run/docker.sock:/var/run/docker.sock");
    if (spec.dockerSocketGid) {
      args.push("--group-add", spec.dockerSocketGid);
    }
  }
  args.push(spec.image);
  return args;
}
