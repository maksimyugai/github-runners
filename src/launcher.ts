import type { Config, TierConfig } from "./config.ts";
import { isPrivateRepo, type WorkflowJobEvent } from "./webhook.ts";
import type { InstallationTokenProvider } from "./github-app.ts";
import { buildDockerRunArgs } from "./docker-run.ts";
import { generateJitConfig as defaultGenerateJitConfig } from "./jit-config.ts";

export interface Launcher {
  launch(event: WorkflowJobEvent, tier: TierConfig): Promise<void>;
}

type GenerateJitConfigFn = typeof defaultGenerateJitConfig;

class Semaphore {
  #available: number;
  #waiters: (() => void)[] = [];

  constructor(max: number) {
    this.#available = max;
  }

  acquire(): Promise<void> {
    if (this.#available > 0) {
      this.#available--;
      return Promise.resolve();
    }
    return new Promise((resolve) => this.#waiters.push(resolve));
  }

  release(): void {
    const next = this.#waiters.shift();
    if (next) {
      next();
    } else {
      this.#available++;
    }
  }
}

export function createLauncher(
  config: Config,
  auth: InstallationTokenProvider,
  deps: {
    generateJitConfig?: GenerateJitConfigFn;
    runDocker: (args: string[]) => Promise<number>;
    hostSocketPath?: string;
    dockerSocketGid?: string;
  },
): Launcher {
  const generateJitConfig = deps.generateJitConfig ?? defaultGenerateJitConfig;
  const globalSemaphore = new Semaphore(config.maxConcurrentTotal);
  const tierSemaphores = new Map<string, Semaphore>();
  // Job ids with a launch in flight (queued for a slot, or running). Guards
  // against a second launch for the same job — e.g. from the backstop poller
  // after the webhook DedupTracker's TTL expired while the job sat queued
  // waiting for a concurrency slot. Leaking a slot that way is permanent,
  // since a runner just picks up whatever job the queue hands it.
  const inFlight = new Set<number>();

  function tierSemaphore(tier: TierConfig): Semaphore {
    let sem = tierSemaphores.get(tier.name);
    if (!sem) {
      sem = new Semaphore(tier.maxConcurrent);
      tierSemaphores.set(tier.name, sem);
    }
    return sem;
  }

  return {
    async launch(event: WorkflowJobEvent, tier: TierConfig): Promise<void> {
      const fullName =
        `${event.repository.owner.login}/${event.repository.name}`
          .toLowerCase();
      if (config.skipRepos.includes(fullName)) return;
      const jobId = event.workflow_job.id;
      if (inFlight.has(jobId)) return;
      inFlight.add(jobId);
      const perTier = tierSemaphore(tier);
      await perTier.acquire();
      await globalSemaphore.acquire();
      try {
        const owner = event.repository.owner.login;
        const repo = event.repository.name;
        const token = await auth.getInstallationToken(owner);
        const runnerName = `shared-runner-${repo}-${event.workflow_job.id}`;
        // Only the docker tier ever shells out to docker/podman itself
        // (Docker-outside-of-Docker), so only it needs its work folder to
        // live at a path that's real on the host, not just inside this
        // container — see docker-run.ts's hostWorkDir doc comment.
        const hostWorkDir = tier.useDockerSocket
          ? `/tmp/github-runners-work/${runnerName}`
          : undefined;
        const jitConfig = await generateJitConfig(
          {},
          token,
          owner,
          repo,
          tier.labels,
          runnerName,
          config.runnerGroupId,
          hostWorkDir ?? "_work",
        );
        const args = buildDockerRunArgs({
          image: tier.image,
          containerName: runnerName,
          jitConfig,
          useDockerSocket: tier.useDockerSocket,
          hostSocketPath: tier.useDockerSocket
            ? deps.hostSocketPath
            : undefined,
          dockerSocketGid: tier.useDockerSocket
            ? deps.dockerSocketGid
            : undefined,
          hostWorkDir,
          cacheVolumes: isPrivateRepo(event)
            ? config.cacheVolumes
            : config.publicCacheVolumes,
        });
        await deps.runDocker(args);
      } finally {
        globalSemaphore.release();
        perTier.release();
        inFlight.delete(jobId);
      }
    },
  };
}
