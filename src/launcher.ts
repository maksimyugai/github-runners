import type { Config, TierConfig } from "./config.ts";
import type { WorkflowJobEvent } from "./webhook.ts";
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
  },
): Launcher {
  const generateJitConfig = deps.generateJitConfig ?? defaultGenerateJitConfig;
  const globalSemaphore = new Semaphore(config.maxConcurrentTotal);
  const tierSemaphores = new Map<string, Semaphore>();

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
      const perTier = tierSemaphore(tier);
      await perTier.acquire();
      await globalSemaphore.acquire();
      try {
        const owner = event.repository.owner.login;
        const repo = event.repository.name;
        const token = await auth.getInstallationToken(owner);
        const runnerName = `shared-runner-${repo}-${event.workflow_job.id}`;
        const jitConfig = await generateJitConfig(
          {},
          token,
          owner,
          repo,
          tier.labels,
          runnerName,
          config.runnerGroupId,
        );
        const args = buildDockerRunArgs({
          image: tier.image,
          containerName: runnerName,
          jitConfig,
          useDockerSocket: tier.useDockerSocket,
          cacheVolumes: config.cacheVolumes,
        });
        await deps.runDocker(args);
      } finally {
        globalSemaphore.release();
        perTier.release();
      }
    },
  };
}
