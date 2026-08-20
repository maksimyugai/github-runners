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

    // Queued-jobs listing has no `repository.private` field of its own (see
    // module comment), so fetch it once per repo per poll tick — cheap
    // relative to the runs/jobs calls below, and needed to route this
    // repo's jobs to the right cache pool (see webhook.ts's isPrivateRepo).
    // A failed lookup leaves `private` unset, which isPrivateRepo() treats
    // as the safer default (public/isolated pool).
    let repoIsPrivate: boolean | undefined;
    const repoResponse = await fetchImpl(
      `https://api.github.com/repos/${owner}/${repo}`,
      { headers: authHeaders },
    );
    if (repoResponse.ok) {
      const repoBody = await repoResponse.json();
      repoIsPrivate = repoBody.private === true;
    }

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
          repository: {
            name: repo,
            owner: { login: owner },
            private: repoIsPrivate,
          },
        };
        const tier = matchTier(event, config.tiers);
        if (!tier) continue;
        // Fire-and-forget: launch() only resolves once the container exits
        // (i.e. the whole CI job finished), so awaiting here would serialize
        // every missed job and let the next poll tick overlap this one. The
        // launcher's own semaphores already gate concurrency.
        launcher.launch(event, tier).catch((err) =>
          console.error("backstop launch failed:", {
            jobId: job.id,
            owner,
            repo,
            tierName: tier.name,
            err,
          })
        );
        launchedCount++;
      }
    }
  }
  return launchedCount;
}
