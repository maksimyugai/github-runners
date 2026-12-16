import { assertEquals, assertRejects } from "@std/assert";
import { importPKCS8 } from "jose";
import { createAppAuth, toPkcs8Pem } from "./github-app.ts";
import type { Config } from "./config.ts";

// A throwaway RSA key generated locally for this test only (`openssl genrsa
// -traditional`), not connected to any real account or service. GitHub's
// "Generate a private key" button for a GitHub App produces exactly this
// PKCS#1 format ("BEGIN RSA PRIVATE KEY") — jose's importPKCS8 rejects it
// directly with `"pkcs8" must be PKCS#8 formatted string`, reproduced live
// against the real orchestrator before this fix.
const TEST_PKCS1_PEM = `-----BEGIN RSA PRIVATE KEY-----
MIIEpAIBAAKCAQEAu7xW0GblayGePvXWEmGf84G+nAXT6xNOr8MKzmdkJvH6oead
R5I7Ev1Ci2BBlGsEiNJFx9+/XMQlD8VGe9lriECQTPxvHW87yNvYCyGP0XMPUjah
hPNZxupmffos7NYTEzkYkn5peplnRVMT8Tin2jC8yzLmjY83/wVvzn70vWb8iEyJ
tO8Ftvn1oY8YEFBD/c8bC2sApSMk+0tMKuYRo6ccaRgwU7Xp/jLZxH2PK+vXD7Tx
awfV4V7J5uf6AjdD32zjDvBW6HDGRcSSxiLBW7xse9AIq2PwIb8iivNxomiLJn8H
Ut9lH7jaUnwaDhmhixOc9kIZgJtRP9K5ZkEhDQIDAQABAoIBABxzkc6aAYPdFO/4
GYjbSGlC4lcf9PrH3XbP/tfCyJAJv9EAiRkwhV5pM8gOqZxWJFpIpRsCWFc1Qg6j
+FIgZGZtA9F/DPyaKnvULDzySasASTP4TpM+aX6MG0X//7Cm+D4YuutyArH6BLIi
F0AetNA27wMhRC/zor9gnLi1TzRS4EKPxzq+d1wAj+/AAmzA21pHsXEoeH+7DXj3
RhwqaGDzzRK6ueZ85AmKoGOTr2S9dCXcV6qiq/D+WFHlLLxvrPF6xla2ksAoheF0
FT7122gIoKGazXyxhdY1dJqd8OV2DWz6HCEGM9L76cUCoWE0iB68GDI2waVLY6vC
txt8uVsCgYEA5r1/op16Czo9oR48jRiB83QZtZETY6UjK0zTPjt9nIuIz/TT/Esf
Ee1uxJmMwXYZm7YnI2KxCSus3gO8M1w2Vdd4IaIwgzEGagBVVtyj6h3IWyQa9jHj
guti4/SlASiBLD6PAmUvFbN4flPkc4WPGVMp2m0AJBC9jz2KhH0nDCsCgYEA0Emj
LKCVJ9snvEdat7GGB9c726aZkkON7wBtNbl5RjsGluU5vD5nZWu2aTJyovBWnUKl
BvlcBXhkCOC9XbZArarUi8ZYTaWfsATB/e1BhYaT0ftoyO0cM0trX/WaeYwSc7W3
+2WcSX+ZD6xB2mwfU39pSpJ14sHrZvfjnpYjE6cCgYEAkcNacycaZydWsYbBZ7z4
swxABYRthEBZNExnEmRQmOlI915J4JKwQQoGNKpv0fNCgCyVEvSQtCNkJCil5qg1
JwtkN5MXJHl+/M3TG3ltD0PbQ0BOzAJ+IEGFCk6NQmsNFx86BqBXG1VyJBPpONVB
rhTsVrEPKrlslqWg8MuDNFsCgYBd+Nslx02ELdw/lfHX7sAJyZG4B/JBizj+G7Mq
CgQtK3RNoB3sUDtWBsLFs30FBmoNiYPrIZXi4e5AEyVcol2L/QboCRTN82uYfo0H
g4OMOqt2kXc1L8UJX32STbzkGc45ZkMbqTxZ7Leh2pXbdeysP0/B1VJafCM40Z5g
blxlAQKBgQDkubWoHYcB6+/uOstIeCoa9wWwd3D5RXGBPxivk89FvmN81Vc8LTKd
RMIE2T2arLQCdvQckjGNNSaCZPkRpVWio8lESMqLyKT/aYTESmfaWfRMD/VmoNAs
DsEb+UirD75ZHMTYjXqkmx3dIylkcyyg9ctMnheCwsyri1+82t2pog==
-----END RSA PRIVATE KEY-----
`;

const CONFIG: Config = {
  githubAppId: "123",
  githubAppPrivateKeyPem: "fake-pem",
  webhookSecret: "s",
  installations: [{ owner: "iumalabs", installationId: 111 }],
  tiers: [],
  maxConcurrentTotal: 1,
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

Deno.test("toPkcs8Pem converts a PKCS#1 GitHub App key into a PEM jose's importPKCS8 accepts", async () => {
  const converted = toPkcs8Pem(TEST_PKCS1_PEM);
  assertEquals(converted.includes("BEGIN PRIVATE KEY"), true);
  assertEquals(converted.includes("BEGIN RSA PRIVATE KEY"), false);
  // The real regression: this used to throw
  // `TypeError: "pkcs8" must be PKCS#8 formatted string` when handed the
  // untouched PKCS#1 PEM.
  await importPKCS8(converted, "RS256");
});

Deno.test("toPkcs8Pem passes an already-PKCS#8 PEM through unchanged", () => {
  const alreadyPkcs8 =
    "-----BEGIN PRIVATE KEY-----\nfake\n-----END PRIVATE KEY-----";
  assertEquals(toPkcs8Pem(alreadyPkcs8), alreadyPkcs8);
});

Deno.test("createAppAuth signs a real JWT end-to-end with a PKCS#1 GitHub App key (no signJwt override)", async () => {
  let calledAuth = "";
  const fetchImpl: typeof fetch = (_url, init) => {
    calledAuth = (init?.headers as Record<string, string>)["Authorization"];
    return Promise.resolve(
      new Response(
        JSON.stringify({
          token: "ghs_real",
          expires_at: "2026-08-19T13:00:00Z",
        }),
        { status: 201 },
      ),
    );
  };
  const auth = createAppAuth(
    { ...CONFIG, githubAppPrivateKeyPem: TEST_PKCS1_PEM },
    { fetchImpl, now: () => Date.parse("2026-08-19T12:00:00Z") },
  );
  const token = await auth.getInstallationToken("iumalabs");
  assertEquals(token, "ghs_real");
  // Three base64url segments separated by dots — a real signed JWT, not the
  // placeholder string the other tests inject via signJwt.
  assertEquals(calledAuth.startsWith("Bearer "), true);
  assertEquals(calledAuth.slice("Bearer ".length).split(".").length, 3);
});
