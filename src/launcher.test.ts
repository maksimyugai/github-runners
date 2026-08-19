import { assertEquals } from "@std/assert";
import { createLauncher } from "./launcher.ts";
import type { Config, TierConfig } from "./config.ts";
import type { WorkflowJobEvent } from "./webhook.ts";
import type { InstallationTokenProvider } from "./github-app.ts";

const CONFIG: Config = {
  githubAppId: "1",
  githubAppPrivateKeyPem: "pem",
  webhookSecret: "s",
  installations: [{ owner: "iumalabs", installationId: 111 }],
  tiers: [],
  maxConcurrentTotal: 2,
  runnerGroupId: 1,
  cacheVolumes: {
    deno: "deno-cache",
    npm: "npm-cache",
    playwright: "playwright-cache",
  },
};

const AUTH: InstallationTokenProvider = {
  getInstallationToken: (_owner: string) => Promise.resolve("ghs_token"),
};

function event(id: number): WorkflowJobEvent {
  return {
    action: "queued",
    workflow_job: { id, labels: ["self-hosted", "general"], run_id: id },
    repository: { name: "example-bot", owner: { login: "iumalabs" } },
  };
}

const GENERAL_TIER: TierConfig = {
  name: "general",
  image: "runner-base:latest",
  labels: ["self-hosted", "general"],
  maxConcurrent: 1,
  useDockerSocket: false,
};

Deno.test("launch calls generateJitConfig then runDocker with the resulting args", async () => {
  const calls: string[] = [];
  const launcher = createLauncher(CONFIG, AUTH, {
    generateJitConfig: (_deps, _token, owner, repo) => {
      calls.push(`jitconfig:${owner}/${repo}`);
      return Promise.resolve("blob");
    },
    runDocker: (args) => {
      calls.push(`docker:${args.join(",")}`);
      return Promise.resolve(0);
    },
  });
  await launcher.launch(event(1), GENERAL_TIER);
  assertEquals(calls[0], "jitconfig:iumalabs/example-bot");
  assertEquals(calls[1].startsWith("docker:run,--rm"), true);
  assertEquals(calls[1].includes("JIT_CONFIG=blob"), true);
});

Deno.test("per-tier concurrency cap queues a second launch until the first finishes", async () => {
  const order: string[] = [];
  let resolveFirst!: () => void;
  const firstDone = new Promise<void>((resolve) => (resolveFirst = resolve));
  let dockerCallCount = 0;
  const launcher = createLauncher(CONFIG, AUTH, {
    generateJitConfig: () => Promise.resolve("blob"),
    runDocker: async (_args) => {
      dockerCallCount++;
      if (dockerCallCount === 1) {
        order.push("first-start");
        await firstDone;
        order.push("first-end");
        return 0;
      }
      order.push("second-start");
      return 0;
    },
  });
  const tierMaxOne: TierConfig = { ...GENERAL_TIER, maxConcurrent: 1 };
  const first = launcher.launch(event(1), tierMaxOne);
  await new Promise((r) => setTimeout(r, 10)); // let first acquire the slot
  const second = launcher.launch(event(2), tierMaxOne);
  await new Promise((r) => setTimeout(r, 10)); // second should still be queued
  assertEquals(dockerCallCount, 1);
  resolveFirst();
  await Promise.all([first, second]);
  assertEquals(order, ["first-start", "first-end", "second-start"]);
});
