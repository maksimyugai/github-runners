import { assertEquals } from "@std/assert";
import { pollOnce } from "./backstop.ts";
import type { Config, TierConfig } from "./config.ts";
import { DedupTracker } from "./dedup.ts";
import type { InstallationTokenProvider } from "./github-app.ts";
import type { Launcher } from "./launcher.ts";

const GENERAL: TierConfig = {
  name: "general",
  image: "img",
  labels: ["self-hosted", "general"],
  maxConcurrent: 1,
  useDockerSocket: false,
};

const CONFIG: Config = {
  githubAppId: "1",
  githubAppPrivateKeyPem: "pem",
  webhookSecret: "s",
  installations: [{ owner: "iumalabs", installationId: 111 }],
  tiers: [GENERAL],
  maxConcurrentTotal: 2,
  skipRepos: [],
  runnerGroupId: 1,
  cacheVolumes: { deno: "d", npm: "n", playwright: "p", toolcache: "t" },
  publicCacheVolumes: {
    deno: "dp",
    npm: "np",
    playwright: "pp",
    toolcache: "tp",
  },
};

const AUTH: InstallationTokenProvider = {
  getInstallationToken: () => Promise.resolve("ghs_token"),
};

Deno.test("pollOnce launches a queued job it hasn't seen, then skips it on a repeat poll", async () => {
  const fetchImpl = (url: string | URL | Request) => {
    const urlStr = url.toString();
    if (
      urlStr.endsWith("/repos/iumalabs/example-bot") &&
      !urlStr.includes("/actions/")
    ) {
      return Promise.resolve(
        new Response(JSON.stringify({ private: true }), { status: 200 }),
      );
    }
    if (
      urlStr.endsWith("/repos/iumalabs/example-bot/actions/runs?status=queued")
    ) {
      return Promise.resolve(
        new Response(
          JSON.stringify({ total_count: 1, workflow_runs: [{ id: 500 }] }),
          { status: 200 },
        ),
      );
    }
    if (
      urlStr.endsWith(
        "/repos/iumalabs/example-bot/actions/runs/500/jobs?filter=latest",
      )
    ) {
      return Promise.resolve(
        new Response(
          JSON.stringify({
            total_count: 1,
            jobs: [{
              id: 99,
              status: "queued",
              labels: ["self-hosted", "general"],
            }],
          }),
          { status: 200 },
        ),
      );
    }
    throw new Error(`unexpected fetch: ${urlStr}`);
  };
  const dedup = new DedupTracker(60_000);
  const launched: number[] = [];
  const launcher: Launcher = {
    launch: (event) => {
      launched.push(event.workflow_job.id);
      return Promise.resolve();
    },
  };
  const repos = [{ owner: "iumalabs", repo: "example-bot" }];

  const count = await pollOnce(CONFIG, AUTH, dedup, launcher, repos, {
    fetchImpl,
  });
  assertEquals(count, 1);
  assertEquals(launched, [99]);

  const count2 = await pollOnce(CONFIG, AUTH, dedup, launcher, repos, {
    fetchImpl,
  });
  assertEquals(count2, 0);
  assertEquals(launched, [99]);
});

Deno.test("pollOnce sets repository.private from the repo API, and defaults to unset on a failed lookup", async () => {
  const fetchImpl = (url: string | URL | Request) => {
    const urlStr = url.toString();
    if (
      urlStr.endsWith("/repos/iumalabs/example-bot") &&
      !urlStr.includes("/actions/")
    ) {
      return Promise.resolve(
        new Response(JSON.stringify({ private: true }), { status: 200 }),
      );
    }
    if (
      urlStr.endsWith("/repos/iumalabs/oss-repo") &&
      !urlStr.includes("/actions/")
    ) {
      // Simulate a failed repo-visibility lookup.
      return Promise.resolve(new Response("nope", { status: 500 }));
    }
    if (urlStr.includes("/actions/runs?status=queued")) {
      return Promise.resolve(
        new Response(
          JSON.stringify({ total_count: 1, workflow_runs: [{ id: 1 }] }),
          { status: 200 },
        ),
      );
    }
    if (urlStr.includes("/actions/runs/1/jobs?filter=latest")) {
      return Promise.resolve(
        new Response(
          JSON.stringify({
            total_count: 1,
            jobs: [{
              id: urlStr.includes("example-bot") ? 201 : 202,
              status: "queued",
              labels: ["self-hosted", "general"],
            }],
          }),
          { status: 200 },
        ),
      );
    }
    throw new Error(`unexpected fetch: ${urlStr}`);
  };
  const dedup = new DedupTracker(60_000);
  const launchedEvents: { id: number; private: boolean | undefined }[] = [];
  const launcher: Launcher = {
    launch: (event) => {
      launchedEvents.push({
        id: event.workflow_job.id,
        private: event.repository.private,
      });
      return Promise.resolve();
    },
  };
  const repos = [
    { owner: "iumalabs", repo: "example-bot" },
    { owner: "iumalabs", repo: "oss-repo" },
  ];

  await pollOnce(CONFIG, AUTH, dedup, launcher, repos, { fetchImpl });
  const example-bot = launchedEvents.find((e) => e.id === 201);
  const ossRepo = launchedEvents.find((e) => e.id === 202);
  assertEquals(example-bot?.private, true);
  assertEquals(ossRepo?.private, undefined);
});
