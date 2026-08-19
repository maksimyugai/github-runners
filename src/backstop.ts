import type { Config } from "./config.ts";
import type { DedupTracker } from "./dedup.ts";
import type { InstallationTokenProvider } from "./github-app.ts";
import type { Launcher } from "./launcher.ts";
import type { WorkflowJobEvent } from "./webhook.ts";

interface QueuedRun {
  id: number;
  repository: { name: string; owner: { login: string } };
}

export async function pollOnce(
  config: Config,
  auth: InstallationTokenProvider,
  dedup: DedupTracker,
  launcher: Launcher,
  deps: { fetchImpl?: typeof fetch } = {},
): Promise<number> {
  const fetchImpl = deps.fetchImpl ?? fetch;
  let launchedCount = 0;

  for (const installation of config.installations) {
    const token = await auth.getInstallationToken(installation.owner);
    for (const tier of config.tiers) {
      const labelQuery = tier.labels.join(",");
      const response = await fetchImpl(
        `https://api.github.com/orgs/${installation.owner}/actions/runners?labels=${labelQuery}`,
        {
          headers: {
            Authorization: `Bearer ${token}`,
            Accept: "application/vnd.github+json",
          },
        },
      );
      if (!response.ok) continue;
      const body = await response.json();
      const runs: QueuedRun[] = body.workflow_runs ?? [];
      for (const run of runs) {
        if (dedup.seen(run.id)) continue;
        const event: WorkflowJobEvent = {
          action: "queued",
          workflow_job: { id: run.id, labels: tier.labels, run_id: run.id },
          repository: run.repository,
        };
        await launcher.launch(event, tier);
        launchedCount++;
      }
    }
  }
  return launchedCount;
}
