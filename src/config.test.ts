import { assertEquals, assertThrows } from "@std/assert";
import { loadConfig } from "./config.ts";

const BASE_ENV = {
  GITHUB_APP_ID: "123456",
  GITHUB_APP_PRIVATE_KEY:
    "-----BEGIN RSA PRIVATE KEY-----\nfake\n-----END RSA PRIVATE KEY-----",
  WEBHOOK_SECRET: "s3cret",
  GITHUB_INSTALLATIONS: JSON.stringify([
    { owner: "iumalabs", installationId: 111 },
    { owner: "maksimyugai", installationId: 222 },
  ]),
  MAX_CONCURRENT_TOTAL: "4",
  TIER_GENERAL_MAX_CONCURRENT: "3",
  TIER_DOCKER_MAX_CONCURRENT: "2",
  TIER_DEPLOY_MAX_CONCURRENT: "1",
  IMAGE_RUNNER_BASE: "runner-base:latest",
  IMAGE_RUNNER_DOCKER: "runner-docker:latest",
};

Deno.test("loadConfig parses a complete environment", () => {
  const config = loadConfig(BASE_ENV);
  assertEquals(config.githubAppId, "123456");
  assertEquals(config.installations.length, 2);
  assertEquals(config.installations[0], {
    owner: "iumalabs",
    installationId: 111,
  });
  assertEquals(config.maxConcurrentTotal, 4);
  assertEquals(config.tiers.find((t) => t.name === "deploy")?.maxConcurrent, 1);
  assertEquals(
    config.tiers.find((t) => t.name === "docker")?.useDockerSocket,
    true,
  );
  assertEquals(
    config.tiers.find((t) => t.name === "general")?.useDockerSocket,
    false,
  );
  assertEquals(config.runnerGroupId, 1);
});

Deno.test("loadConfig throws naming the missing field", () => {
  const { GITHUB_APP_ID: _drop, ...rest } = BASE_ENV;
  assertThrows(() => loadConfig(rest), Error, "GITHUB_APP_ID");
});

Deno.test("loadConfig unescapes literal \\n sequences in the private key into real newlines", () => {
  const config = loadConfig({
    ...BASE_ENV,
    GITHUB_APP_PRIVATE_KEY:
      "-----BEGIN RSA PRIVATE KEY-----\\nfake\\n-----END RSA PRIVATE KEY-----",
  });
  assertEquals(
    config.githubAppPrivateKeyPem,
    "-----BEGIN RSA PRIVATE KEY-----\nfake\n-----END RSA PRIVATE KEY-----",
  );
});

Deno.test("loadConfig parses SKIP_REPOS, defaulting to none", () => {
  assertEquals(loadConfig(BASE_ENV).skipRepos, []);
  assertEquals(
    loadConfig({ ...BASE_ENV, SKIP_REPOS: " iumalabs/Example-bot, a/b ," })
      .skipRepos,
    ["iumalabs/example-bot", "a/b"],
  );
});

Deno.test("loadConfig rejects a SKIP_REPOS entry without an owner", () => {
  assertThrows(
    () => loadConfig({ ...BASE_ENV, SKIP_REPOS: "example-bot" }),
    Error,
    "SKIP_REPOS",
  );
});
