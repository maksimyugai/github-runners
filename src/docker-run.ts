export interface RunSpec {
  image: string;
  containerName: string;
  jitConfig: string;
  useDockerSocket: boolean;
  cacheVolumes: { deno: string; npm: string; playwright: string };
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
  ];
  if (spec.useDockerSocket) {
    args.push("-v", "/var/run/docker.sock:/var/run/docker.sock");
  }
  args.push(spec.image);
  return args;
}
