import type { Config } from "./config.ts";
import type { DedupTracker } from "./dedup.ts";
import type { InstallationTokenProvider } from "./github-app.ts";
import type { Launcher } from "./launcher.ts";
import { matchTier, type WorkflowJobEvent } from "./webhook.ts";

export interface RepoRef {
  owner: string;
  repo: string;
}

interface QueuedRun {
  id: number;
}

interface QueuedJob {
  id: number;
  status: string;
  labels: string[];
}

export async function pollOnce(
  config: Config,
  auth: InstallationTokenProvider,
  dedup: DedupTracker,
  launcher: Launcher,
  repos: RepoRef[],
  deps: { fetchImpl?: typeof fetch } = {},
): Promise<number> {
  const fetchImpl = deps.fetchImpl ?? fetch;
  let launchedCount = 0;

  for (const { owner, repo } of repos) {
    const token = await auth.getInstallationToken(owner);
    const authHeaders = {
      Authorization: `Bearer ${token}`,
      Accept: "application/vnd.github+json",
    };

    const runsResponse = await fetchImpl(
      `https://api.github.com/repos/${owner}/${repo}/actions/runs?status=queued`,
      { headers: authHeaders },
    );
    if (!runsResponse.ok) continue;
    const runsBody = await runsResponse.json();
    const runs: QueuedRun[] = runsBody.workflow_runs ?? [];

    for (const run of runs) {
      const jobsResponse = await fetchImpl(
        `https://api.github.com/repos/${owner}/${repo}/actions/runs/${run.id}/jobs?filter=latest`,
        { headers: authHeaders },
      );
      if (!jobsResponse.ok) continue;
      const jobsBody = await jobsResponse.json();
      const jobs: QueuedJob[] = jobsBody.jobs ?? [];

      for (const job of jobs) {
        if (job.status !== "queued") continue;
        if (dedup.seen(job.id)) continue;
        const event: WorkflowJobEvent = {
          action: "queued",
          workflow_job: { id: job.id, labels: job.labels, run_id: run.id },
          repository: { name: repo, owner: { login: owner } },
        };
        const tier = matchTier(event, config.tiers);
        if (!tier) continue;
        await launcher.launch(event, tier);
        launchedCount++;
      }
    }
  }
  return launchedCount;
}
