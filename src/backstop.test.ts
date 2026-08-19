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
  runnerGroupId: 1,
  cacheVolumes: { deno: "d", npm: "n", playwright: "p" },
};

const AUTH: InstallationTokenProvider = {
  getInstallationToken: () => Promise.resolve("ghs_token"),
};

Deno.test("pollOnce launches queued jobs it hasn't seen and skips ones it has", async () => {
  const fetchImpl = () =>
    Promise.resolve(
      new Response(
        JSON.stringify({
          total_count: 1,
          workflow_runs: [
            {
              id: 1,
              repository: { name: "example-bot", owner: { login: "iumalabs" } },
            },
          ],
        }),
        { status: 200 },
      ),
    );
  const dedup = new DedupTracker(60_000);
  const launched: number[] = [];
  const launcher: Launcher = {
    launch: (event) => {
      launched.push(event.workflow_job.id);
      return Promise.resolve();
    },
  };
  const count = await pollOnce(CONFIG, AUTH, dedup, launcher, { fetchImpl });
  assertEquals(count, 1);
  assertEquals(launched, [1]);
});
