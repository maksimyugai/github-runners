/**
 * Resolves which container-engine binary to invoke: `docker` or `podman`.
 * Deno.Command execs a binary directly via PATH lookup — it never goes
 * through a shell, so a `docker=podman` shell alias (common on machines that
 * only have Podman installed) is invisible to it and a hardcoded "docker"
 * would silently fail with "command not found" on such a host. Podman is
 * checked first by default, since that's this project's primary dev/deploy
 * target; pass `CONTAINER_RUNTIME=docker` (or any explicit value) to skip
 * detection and force a specific binary.
 */

export type Probe = (bin: string) => Promise<boolean>;

async function defaultProbe(bin: string): Promise<boolean> {
  try {
    const { code } = await new Deno.Command(bin, {
      args: ["--version"],
      stdout: "null",
      stderr: "null",
    }).output();
    return code === 0;
  } catch {
    return false;
  }
}

export async function detectContainerRuntime(
  deps: { probe?: Probe; preferred?: string[] } = {},
): Promise<string> {
  const preferred = deps.preferred ?? ["podman", "docker"];
  const probe = deps.probe ?? defaultProbe;
  for (const bin of preferred) {
    if (await probe(bin)) return bin;
  }
  throw new Error(
    `No container runtime found on PATH (tried: ${preferred.join(", ")})`,
  );
}

export async function resolveContainerRuntime(
  env: Record<string, string | undefined>,
  deps: { probe?: Probe; preferred?: string[] } = {},
): Promise<string> {
  const explicit = env.CONTAINER_RUNTIME;
  if (explicit) return explicit;
  return await detectContainerRuntime(deps);
}
