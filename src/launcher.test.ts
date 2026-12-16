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
  skipRepos: [],
  runnerGroupId: 1,
  cacheVolumes: {
    deno: "deno-cache",
    npm: "npm-cache",
    playwright: "playwright-cache",
    toolcache: "toolcache-cache",
  },
  publicCacheVolumes: {
    deno: "deno-cache-public",
    npm: "npm-cache-public",
    playwright: "playwright-cache-public",
    toolcache: "toolcache-cache-public",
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

Deno.test("launch threads hostSocketPath into the RunSpec for docker-tier launches", async () => {
  const dockerTier: TierConfig = {
    name: "docker",
    image: "runner-docker:latest",
    labels: ["self-hosted", "docker"],
    maxConcurrent: 1,
    useDockerSocket: true,
  };
  let capturedArgs: string[] = [];
  const launcher = createLauncher(CONFIG, AUTH, {
    generateJitConfig: () => Promise.resolve("blob"),
    runDocker: (args) => {
      capturedArgs = args;
      return Promise.resolve(0);
    },
    hostSocketPath: "/run/user/1000/podman/podman.sock",
  });
  await launcher.launch(event(9), dockerTier);
  assertEquals(
    capturedArgs.includes(
      "/run/user/1000/podman/podman.sock:/run/user/1000/podman/podman.sock",
    ),
    true,
  );
});

Deno.test("a second launch for a job already in flight is a no-op, not a queued launch", async () => {
  let jitCalls = 0;
  let dockerCalls = 0;
  let releaseFirst!: () => void;
  const firstDone = new Promise<void>((resolve) => (releaseFirst = resolve));
  const launcher = createLauncher(CONFIG, AUTH, {
    generateJitConfig: () => {
      jitCalls++;
      return Promise.resolve("blob");
    },
    runDocker: async () => {
      dockerCalls++;
      await firstDone;
      return 0;
    },
  });
  // Same job id, launched twice without awaiting the first — as would happen
  // if the backstop poller saw a job whose webhook dedup entry had expired
  // while it sat queued waiting for a concurrency slot.
  const first = launcher.launch(event(7), GENERAL_TIER);
  const second = launcher.launch(event(7), GENERAL_TIER);
  // The duplicate must resolve immediately without holding a slot, while the
  // first is still mid-flight.
  await second;
  await new Promise((r) => setTimeout(r, 10)); // let the first reach runDocker
  assertEquals(jitCalls, 1);
  assertEquals(dockerCalls, 1);
  releaseFirst();
  await first;
  assertEquals(jitCalls, 1);
  assertEquals(dockerCalls, 1);

  // Once the first finished, the id is released and a relaunch is allowed.
  await launcher.launch(event(7), GENERAL_TIER);
  assertEquals(jitCalls, 2);
  assertEquals(dockerCalls, 2);
});

Deno.test("launch passes a hostWorkDir bind mount and matching jitconfig work_folder for docker-tier launches, but not for other tiers", async () => {
  const dockerTier: TierConfig = {
    name: "docker",
    image: "runner-docker:latest",
    labels: ["self-hosted", "docker"],
    maxConcurrent: 1,
    useDockerSocket: true,
  };
  let capturedWorkFolder: string | undefined;
  let capturedArgs: string[] = [];
  const launcher = createLauncher(CONFIG, AUTH, {
    generateJitConfig: (
      _deps,
      _token,
      _owner,
      _repo,
      _labels,
      _name,
      _gid,
      workFolder,
    ) => {
      capturedWorkFolder = workFolder;
      return Promise.resolve("blob");
    },
    runDocker: (args) => {
      capturedArgs = args;
      return Promise.resolve(0);
    },
    hostSocketPath: "/run/user/1000/podman/podman.sock",
  });
  await launcher.launch(event(10), dockerTier);
  const expectedWorkDir = "/tmp/github-runners-work/shared-runner-example-bot-10";
  assertEquals(capturedWorkFolder, expectedWorkDir);
  assertEquals(
    capturedArgs.includes(`${expectedWorkDir}:${expectedWorkDir}`),
    true,
  );
  assertEquals(
    capturedArgs.includes(`HOST_WORK_DIR=${expectedWorkDir}`),
    true,
  );

  let capturedGeneralWorkFolder: string | undefined;
  let capturedGeneralArgs: string[] = [];
  const generalLauncher = createLauncher(CONFIG, AUTH, {
    generateJitConfig: (
      _deps,
      _token,
      _owner,
      _repo,
      _labels,
      _name,
      _gid,
      workFolder,
    ) => {
      capturedGeneralWorkFolder = workFolder;
      return Promise.resolve("blob");
    },
    runDocker: (args) => {
      capturedGeneralArgs = args;
      return Promise.resolve(0);
    },
  });
  await generalLauncher.launch(event(11), GENERAL_TIER);
  assertEquals(capturedGeneralWorkFolder, "_work");
  assertEquals(
    capturedGeneralArgs.some((a) => a.includes("github-runners-work")),
    false,
  );
});

Deno.test("launch uses the private cache pool for a private repo", async () => {
  let capturedArgs: string[] = [];
  const launcher = createLauncher(CONFIG, AUTH, {
    generateJitConfig: () => Promise.resolve("blob"),
    runDocker: (args) => {
      capturedArgs = args;
      return Promise.resolve(0);
    },
  });
  const privateEvent: WorkflowJobEvent = {
    ...event(20),
    repository: {
      name: "example-game",
      owner: { login: "iumalabs" },
      private: true,
    },
  };
  await launcher.launch(privateEvent, GENERAL_TIER);
  assertEquals(
    capturedArgs.includes("deno-cache:/home/runner/.cache/deno"),
    true,
  );
  assertEquals(
    capturedArgs.includes("deno-cache-public:/home/runner/.cache/deno"),
    false,
  );
});

Deno.test("launch uses the public cache pool for a public (or unknown-visibility) repo", async () => {
  let capturedArgs: string[] = [];
  const launcher = createLauncher(CONFIG, AUTH, {
    generateJitConfig: () => Promise.resolve("blob"),
    runDocker: (args) => {
      capturedArgs = args;
      return Promise.resolve(0);
    },
  });
  await launcher.launch(event(21), GENERAL_TIER); // no `private` field at all
  assertEquals(
    capturedArgs.includes("deno-cache-public:/home/runner/.cache/deno"),
    true,
  );
  assertEquals(
    capturedArgs.includes("deno-cache:/home/runner/.cache/deno"),
    false,
  );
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

Deno.test("launch ignores a repository listed in skipRepos", async () => {
  const repos: string[] = [];
  const launcher = createLauncher(
    { ...CONFIG, skipRepos: ["iumalabs/example-bot"] },
    AUTH,
    {
      generateJitConfig: (_deps, _token, owner, repo) => {
        repos.push(`${owner}/${repo}`);
        return Promise.resolve("blob");
      },
      runDocker: () => Promise.resolve(0),
    },
  );
  const skipped = event(1);
  skipped.repository.owner.login = "IumaLabs";
  await launcher.launch(skipped, GENERAL_TIER);
  const kept = event(2);
  kept.repository.name = "example-api";
  await launcher.launch(kept, GENERAL_TIER);
  assertEquals(repos, ["iumalabs/example-api"]);
});
