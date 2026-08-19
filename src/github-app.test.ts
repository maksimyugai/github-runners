import { assertEquals, assertRejects } from "@std/assert";
import { createAppAuth } from "./github-app.ts";
import type { Config } from "./config.ts";

const CONFIG: Config = {
  githubAppId: "123",
  githubAppPrivateKeyPem: "fake-pem",
  webhookSecret: "s",
  installations: [{ owner: "iumalabs", installationId: 111 }],
  tiers: [],
  maxConcurrentTotal: 1,
  runnerGroupId: 1,
  cacheVolumes: { deno: "d", npm: "n", playwright: "p", toolcache: "t" },
};

Deno.test("getInstallationToken calls the installation-access-tokens endpoint and returns the token", async () => {
  let calledUrl = "";
  let calledAuth = "";
  const fetchImpl: typeof fetch = (url, init) => {
    calledUrl = url.toString();
    calledAuth = (init?.headers as Record<string, string>)["Authorization"];
    return Promise.resolve(
      new Response(
        JSON.stringify({
          token: "ghs_abc",
          expires_at: "2026-08-19T13:00:00Z",
        }),
        { status: 201 },
      ),
    );
  };
  const auth = createAppAuth(CONFIG, {
    fetchImpl,
    now: () => Date.parse("2026-08-19T12:00:00Z"),
    signJwt: (_appId, _pem, _now) => Promise.resolve("fake.jwt.token"),
  });
  const token = await auth.getInstallationToken("iumalabs");
  assertEquals(token, "ghs_abc");
  assertEquals(
    calledUrl,
    "https://api.github.com/app/installations/111/access_tokens",
  );
  assertEquals(calledAuth, "Bearer fake.jwt.token");
});

Deno.test("getInstallationToken caches the token until near expiry", async () => {
  let callCount = 0;
  const fetchImpl: typeof fetch = () => {
    callCount++;
    return Promise.resolve(
      new Response(
        JSON.stringify({
          token: "ghs_abc",
          expires_at: "2026-08-19T13:00:00Z",
        }),
        { status: 201 },
      ),
    );
  };
  let clock = Date.parse("2026-08-19T12:00:00Z");
  const auth = createAppAuth(CONFIG, {
    fetchImpl,
    now: () => clock,
    signJwt: () => Promise.resolve("fake.jwt.token"),
  });
  await auth.getInstallationToken("iumalabs");
  clock = Date.parse("2026-08-19T12:10:00Z"); // 50 min left, still cached
  await auth.getInstallationToken("iumalabs");
  assertEquals(callCount, 1);
  clock = Date.parse("2026-08-19T12:56:00Z"); // 4 min left, must refresh
  await auth.getInstallationToken("iumalabs");
  assertEquals(callCount, 2);
});

Deno.test("getInstallationToken throws for an unconfigured owner", async () => {
  const auth = createAppAuth(CONFIG, { signJwt: () => Promise.resolve("x") });
  await assertRejects(() => auth.getInstallationToken("unknown-owner"));
});
