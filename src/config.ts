export type TierName = "general" | "docker" | "deploy";

export interface TierConfig {
  name: TierName;
  image: string;
  labels: string[];
  maxConcurrent: number;
  useDockerSocket: boolean;
}

export interface InstallationConfig {
  owner: string;
  installationId: number;
}

export interface Config {
  githubAppId: string;
  githubAppPrivateKeyPem: string;
  webhookSecret: string;
  installations: InstallationConfig[];
  tiers: TierConfig[];
  maxConcurrentTotal: number;
  // Lowercase "owner/repo" names this orchestrator must not launch runners
  // for, because the Go scale set orchestrator already serves them. The App's
  // webhooks still arrive for every repository it is installed on.
  skipRepos: string[];
  runnerGroupId: number;
  cacheVolumes: {
    deno: string;
    npm: string;
    playwright: string;
    toolcache: string;
  };
  // A second, isolated cache pool for jobs from public repos (fork PRs can
  // execute code on these runners), so a poisoned cache entry can't cross
  // over and affect private-repo builds sharing the same host. See
  // docs/superpowers/specs/2026-08-19-shared-runner-service-design.md's
  // cache isolation note and webhook.ts's isPrivateRepo().
  publicCacheVolumes: {
    deno: string;
    npm: string;
    playwright: string;
    toolcache: string;
  };
}

function required(
  env: Record<string, string | undefined>,
  key: string,
): string {
  const value = env[key];
  if (!value) throw new Error(`Missing required env var: ${key}`);
  return value;
}

function parseSkipRepos(value = ""): string[] {
  const repos = value.split(",").map((r) => r.trim().toLowerCase())
    .filter((r) => r !== "");
  for (const repo of repos) {
    if (!/^[^/\s]+\/[^/\s]+$/.test(repo)) {
      throw new Error(`SKIP_REPOS entry must be owner/repo, got: ${repo}`);
    }
  }
  return repos;
}

export function loadConfig(env: Record<string, string | undefined>): Config {
  const githubAppId = required(env, "GITHUB_APP_ID");
  // Env files/docker-compose env_file don't reliably support real
  // multi-line values, so the operator stores the PEM as a single line
  // with literal "\n" sequences — unescape them back into real newlines.
  const githubAppPrivateKeyPem = required(env, "GITHUB_APP_PRIVATE_KEY")
    .replace(/\\n/g, "\n");
  const webhookSecret = required(env, "WEBHOOK_SECRET");
  const installations = JSON.parse(
    required(env, "GITHUB_INSTALLATIONS"),
  ) as InstallationConfig[];
  const runnerBaseImage = required(env, "IMAGE_RUNNER_BASE");
  const runnerDockerImage = required(env, "IMAGE_RUNNER_DOCKER");

  const tiers: TierConfig[] = [
    {
      name: "general",
      image: runnerBaseImage,
      labels: ["self-hosted", "general"],
      maxConcurrent: Number(required(env, "TIER_GENERAL_MAX_CONCURRENT")),
      useDockerSocket: false,
    },
    {
      name: "docker",
      image: runnerDockerImage,
      labels: ["self-hosted", "docker"],
      maxConcurrent: Number(required(env, "TIER_DOCKER_MAX_CONCURRENT")),
      useDockerSocket: true,
    },
    {
      name: "deploy",
      image: runnerBaseImage,
      labels: ["self-hosted", "deploy"],
      maxConcurrent: Number(required(env, "TIER_DEPLOY_MAX_CONCURRENT")),
      useDockerSocket: false,
    },
  ];

  return {
    githubAppId,
    githubAppPrivateKeyPem,
    webhookSecret,
    installations,
    tiers,
    maxConcurrentTotal: Number(required(env, "MAX_CONCURRENT_TOTAL")),
    skipRepos: parseSkipRepos(env.SKIP_REPOS),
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
}
