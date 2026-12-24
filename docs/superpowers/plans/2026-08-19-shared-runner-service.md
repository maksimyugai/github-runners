# Shared Self-Hosted Runner Service Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use
> superpowers:subagent-driven-development (recommended) or
> superpowers:executing-plans to implement this plan task-by-task. Steps use
> checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build the orchestrator that turns GitHub `workflow_job` webhooks into
ephemeral, self-hosted Docker runner containers for six projects, plus the
runner container images those containers run.

**Architecture:** One Deno process (webhook receiver + launcher) behind a
Cloudflare Tunnel, authenticated to GitHub as a single GitHub App installed on
both `example-org` (org) and `example-user` (personal account). On a matching
`workflow_job: queued` event it calls GitHub's `generate-jitconfig` API and
spawns a `docker run` of a tier-appropriate image; the container self-registers,
runs exactly one job, and is removed.

**Tech Stack:** Deno 2.x (TypeScript), `npm:jose` for JWT signing, Docker (host
daemon, invoked via `Deno.Command`), Cloudflare Tunnel (`cloudflared`),
`actions/runner` (official GitHub binary) inside the container images.

**Spec:** `docs/superpowers/specs/2026-08-19-shared-runner-service-design.md`

## Global Constraints

- Single Docker-capable Linux host; no Kubernetes, no multi-node orchestration
  (spec §8).
- Three tiers only: `general`, `docker`, `deploy` — labels
  `[self-hosted, <tier>]` (spec §3).
- `runner-docker` is `runner-base` + Docker CLI talking to a mounted host socket
  (Docker-outside-of-Docker, no nested DinD) (spec §3).
- wrangler is never baked into an image — each project resolves its own version
  at job time (spec §3).
- Three shared cache volumes (`deno-cache`, `npm-cache`, `playwright-cache`),
  same volumes across all tiers and all six projects (spec §4).
- Ephemeral runners register via the official `generate-jitconfig` API — no
  registration-token flow, no third-party runner image (spec §2, chosen approach
  B).
- No web dashboard, no automatic retry-on-launch-failure loop in v1 (spec §8).
- Global + per-tier concurrency caps are config values, not constants (spec §5).
- Rollout order: example-bot (`general`) first, then remaining repos' `general`,
  then `docker` tier on example-web, then `deploy` tier last (spec §7) — out of
  scope for this plan (ops runbook, Task 13).

---

## File Structure

```
github-runners/
  deno.json                         # Task 1
  src/
    config.ts                       # Task 1  — env parsing, TierConfig/Config types
    config.test.ts                  # Task 1
    dedup.ts                        # Task 2  — job-id dedup tracker
    dedup.test.ts                   # Task 2
    webhook.ts                      # Task 3  — signature verify, event parse, tier match
    webhook.test.ts                 # Task 3
    github-app.ts                   # Task 4  — JWT + installation token provider
    github-app.test.ts              # Task 4
    jit-config.ts                   # Task 5  — generate-jitconfig client
    jit-config.test.ts              # Task 5
    docker-run.ts                   # Task 6  — pure docker-run argv builder
    docker-run.test.ts              # Task 6
    launcher.ts                     # Task 7  — concurrency gating + orchestration
    launcher.test.ts                # Task 7
    backstop.ts                     # Task 8  — periodic missed-webhook poll
    backstop.test.ts                # Task 8
    server.ts                       # Task 9  — HTTP wiring, main entrypoint
  docker/
    runner-base/
      Dockerfile                    # Task 10
      entrypoint.sh                 # Task 10
    runner-docker/
      Dockerfile                    # Task 11
  scripts/
    prune-caches.sh                 # Task 12
  deploy/
    docker-compose.yml              # Task 13
    orchestrator.env.example        # Task 13
    cloudflared-config.yml.example  # Task 13
    RUNBOOK.md                      # Task 13
```

Each `src/*.ts` file has one responsibility and is testable in isolation via
injected dependencies (fetch implementation, clock, docker-spawn function) — no
module reaches out to a real network/process/clock directly except `server.ts`,
which only wires the tested pieces together.

---

### Task 1: Project scaffolding + config module

**Files:**

- Create: `deno.json`
- Create: `src/config.ts`
- Test: `src/config.test.ts`

**Interfaces:**

- Produces: `TierName = "general" | "docker" | "deploy"`;
  `TierConfig { name: TierName; image: string; labels: string[]; maxConcurrent: boolean; useDockerSocket: boolean }`;
  `InstallationConfig { owner: string; installationId: number }`;
  `Config { githubAppId: string; githubAppPrivateKeyPem: string; webhookSecret: string; installations: InstallationConfig[]; tiers: TierConfig[]; maxConcurrentTotal: number; runnerGroupId: number; cacheVolumes: { deno: string; npm: string; playwright: string } }`;
  `loadConfig(env: Record<string, string | undefined>): Config` (throws `Error`
  with a field name on any missing required var).

- [ ] **Step 1: Create `deno.json`**

```json
{
  "tasks": {
    "test": "deno test -A",
    "check": "deno fmt --check && deno lint && deno check src/*.ts"
  },
  "imports": {
    "jose": "npm:jose@^5.9.6",
    "@std/assert": "jsr:@std/assert@^1.0.9"
  }
}
```

- [ ] **Step 2: Write the failing test**

```typescript
// src/config.test.ts
import { assertEquals, assertThrows } from "@std/assert";
import { loadConfig } from "./config.ts";

const BASE_ENV = {
  GITHUB_APP_ID: "123456",
  GITHUB_APP_PRIVATE_KEY:
    "-----BEGIN RSA PRIVATE KEY-----\nfake\n-----END RSA PRIVATE KEY-----",
  WEBHOOK_SECRET: "s3cret",
  GITHUB_INSTALLATIONS: JSON.stringify([
    { owner: "example-org", installationId: 111 },
    { owner: "example-user", installationId: 222 },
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
    owner: "example-org",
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
```

- [ ] **Step 3: Run test to verify it fails**

Run: `deno test -A src/config.test.ts` Expected: FAIL —
`Module not found "./config.ts"`.

- [ ] **Step 4: Write minimal implementation**

```typescript
// src/config.ts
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
  runnerGroupId: number;
  cacheVolumes: { deno: string; npm: string; playwright: string };
}

function required(
  env: Record<string, string | undefined>,
  key: string,
): string {
  const value = env[key];
  if (!value) throw new Error(`Missing required env var: ${key}`);
  return value;
}

export function loadConfig(env: Record<string, string | undefined>): Config {
  const githubAppId = required(env, "GITHUB_APP_ID");
  const githubAppPrivateKeyPem = required(env, "GITHUB_APP_PRIVATE_KEY");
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
    runnerGroupId: 1,
    cacheVolumes: {
      deno: "deno-cache",
      npm: "npm-cache",
      playwright: "playwright-cache",
    },
  };
}
```

- [ ] **Step 5: Run test to verify it passes**

Run: `deno test -A src/config.test.ts` Expected: PASS (2 tests).

- [ ] **Step 6: Commit**

```bash
git add deno.json src/config.ts src/config.test.ts
git commit -m "Add orchestrator config loading"
```

---

### Task 2: Dedup tracker

**Files:**

- Create: `src/dedup.ts`
- Test: `src/dedup.test.ts`

**Interfaces:**

- Consumes: nothing (pure module).
- Produces:
  `class DedupTracker { constructor(ttlMs: number, now?: () => number); seen(jobId: number): boolean }`
  — `seen` returns `true` if `jobId` was already recorded within `ttlMs` (and
  does not re-record it); returns `false` and records it otherwise. Used by Task
  3's server wiring to ignore GitHub's retried webhook deliveries.

- [ ] **Step 1: Write the failing test**

```typescript
// src/dedup.test.ts
import { assertEquals } from "@std/assert";
import { DedupTracker } from "./dedup.ts";

Deno.test("seen() returns false the first time, true on repeat within ttl", () => {
  const tracker = new DedupTracker(1000);
  assertEquals(tracker.seen(42), false);
  assertEquals(tracker.seen(42), true);
});

Deno.test("seen() returns false again after the ttl expires", () => {
  let clock = 0;
  const tracker = new DedupTracker(1000, () => clock);
  assertEquals(tracker.seen(42), false);
  clock = 1500;
  assertEquals(tracker.seen(42), false);
});

Deno.test("different job ids are tracked independently", () => {
  const tracker = new DedupTracker(1000);
  assertEquals(tracker.seen(1), false);
  assertEquals(tracker.seen(2), false);
  assertEquals(tracker.seen(1), true);
});
```

- [ ] **Step 2: Run test to verify it fails**

Run: `deno test -A src/dedup.test.ts` Expected: FAIL —
`Module not found "./dedup.ts"`.

- [ ] **Step 3: Write minimal implementation**

```typescript
// src/dedup.ts
export class DedupTracker {
  #ttlMs: number;
  #now: () => number;
  #seenAt = new Map<number, number>();

  constructor(ttlMs: number, now: () => number = Date.now) {
    this.#ttlMs = ttlMs;
    this.#now = now;
  }

  seen(jobId: number): boolean {
    const nowMs = this.#now();
    for (const [id, expiresAt] of this.#seenAt) {
      if (expiresAt <= nowMs) this.#seenAt.delete(id);
    }
    const expiresAt = this.#seenAt.get(jobId);
    if (expiresAt !== undefined && expiresAt > nowMs) return true;
    this.#seenAt.set(jobId, nowMs + this.#ttlMs);
    return false;
  }
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `deno test -A src/dedup.test.ts` Expected: PASS (3 tests).

- [ ] **Step 5: Commit**

```bash
git add src/dedup.ts src/dedup.test.ts
git commit -m "Add webhook dedup tracker"
```

---

### Task 3: Webhook signature verification, event parsing, tier matching

**Files:**

- Create: `src/webhook.ts`
- Test: `src/webhook.test.ts`

**Interfaces:**

- Consumes: `TierConfig` from `./config.ts`.
- Produces:
  `interface WorkflowJobEvent { action: string; workflow_job: { id: number; labels: string[]; run_id: number }; repository: { name: string; owner: { login: string } } }`;
  `verifySignature(payload: string, signatureHeader: string | null, secret: string): Promise<boolean>`;
  `parseWorkflowJobEvent(payload: string): WorkflowJobEvent | null`;
  `matchTier(event: WorkflowJobEvent, tiers: TierConfig[]): TierConfig | null`.

- [ ] **Step 1: Write the failing test**

```typescript
// src/webhook.test.ts
import { assertEquals } from "@std/assert";
import {
  matchTier,
  parseWorkflowJobEvent,
  verifySignature,
  type WorkflowJobEvent,
} from "./webhook.ts";
import type { TierConfig } from "./config.ts";

async function sign(payload: string, secret: string): Promise<string> {
  const key = await crypto.subtle.importKey(
    "raw",
    new TextEncoder().encode(secret),
    { name: "HMAC", hash: "SHA-256" },
    false,
    ["sign"],
  );
  const mac = await crypto.subtle.sign(
    "HMAC",
    key,
    new TextEncoder().encode(payload),
  );
  const hex = [...new Uint8Array(mac)].map((b) =>
    b.toString(16).padStart(2, "0")
  ).join("");
  return `sha256=${hex}`;
}

Deno.test("verifySignature accepts a correctly signed payload", async () => {
  const payload = '{"hello":"world"}';
  const header = await sign(payload, "s3cret");
  assertEquals(await verifySignature(payload, header, "s3cret"), true);
});

Deno.test("verifySignature rejects a tampered payload", async () => {
  const header = await sign('{"hello":"world"}', "s3cret");
  assertEquals(
    await verifySignature('{"hello":"tampered"}', header, "s3cret"),
    false,
  );
});

Deno.test("verifySignature rejects a missing header", async () => {
  assertEquals(await verifySignature("{}", null, "s3cret"), false);
});

Deno.test("parseWorkflowJobEvent extracts the fields we need", () => {
  const raw = JSON.stringify({
    action: "queued",
    workflow_job: { id: 99, labels: ["self-hosted", "general"], run_id: 500 },
    repository: { name: "example-bot", owner: { login: "example-org" } },
  });
  const event = parseWorkflowJobEvent(raw);
  assertEquals(event?.workflow_job.id, 99);
  assertEquals(event?.repository.owner.login, "example-org");
});

Deno.test("parseWorkflowJobEvent returns null for malformed JSON", () => {
  assertEquals(parseWorkflowJobEvent("not json"), null);
});

const TIERS: TierConfig[] = [
  {
    name: "general",
    image: "a",
    labels: ["self-hosted", "general"],
    maxConcurrent: 1,
    useDockerSocket: false,
  },
  {
    name: "docker",
    image: "b",
    labels: ["self-hosted", "docker"],
    maxConcurrent: 1,
    useDockerSocket: true,
  },
];

function eventWithLabels(labels: string[]): WorkflowJobEvent {
  return {
    action: "queued",
    workflow_job: { id: 1, labels, run_id: 1 },
    repository: { name: "r", owner: { login: "o" } },
  };
}

Deno.test("matchTier finds the tier whose labels are all present", () => {
  const tier = matchTier(eventWithLabels(["self-hosted", "docker"]), TIERS);
  assertEquals(tier?.name, "docker");
});

Deno.test("matchTier returns null when no configured tier matches", () => {
  assertEquals(matchTier(eventWithLabels(["ubuntu-latest"]), TIERS), null);
});
```

- [ ] **Step 2: Run test to verify it fails**

Run: `deno test -A src/webhook.test.ts` Expected: FAIL —
`Module not found "./webhook.ts"`.

- [ ] **Step 3: Write minimal implementation**

```typescript
// src/webhook.ts
import type { TierConfig } from "./config.ts";

export interface WorkflowJobEvent {
  action: string;
  workflow_job: { id: number; labels: string[]; run_id: number };
  repository: { name: string; owner: { login: string } };
}

export async function verifySignature(
  payload: string,
  signatureHeader: string | null,
  secret: string,
): Promise<boolean> {
  if (!signatureHeader?.startsWith("sha256=")) return false;
  const key = await crypto.subtle.importKey(
    "raw",
    new TextEncoder().encode(secret),
    { name: "HMAC", hash: "SHA-256" },
    false,
    ["sign"],
  );
  const mac = await crypto.subtle.sign(
    "HMAC",
    key,
    new TextEncoder().encode(payload),
  );
  const expectedHex = [...new Uint8Array(mac)].map((b) =>
    b.toString(16).padStart(2, "0")
  ).join("");
  const expected = `sha256=${expectedHex}`;
  if (expected.length !== signatureHeader.length) return false;
  let diff = 0;
  for (let i = 0; i < expected.length; i++) {
    diff |= expected.charCodeAt(i) ^ signatureHeader.charCodeAt(i);
  }
  return diff === 0;
}

export function parseWorkflowJobEvent(
  payload: string,
): WorkflowJobEvent | null {
  try {
    const parsed = JSON.parse(payload);
    if (!parsed?.workflow_job?.id || !parsed?.repository?.owner?.login) {
      return null;
    }
    return parsed as WorkflowJobEvent;
  } catch {
    return null;
  }
}

export function matchTier(
  event: WorkflowJobEvent,
  tiers: TierConfig[],
): TierConfig | null {
  const eventLabels = new Set(event.workflow_job.labels);
  for (const tier of tiers) {
    if (tier.labels.every((label) => eventLabels.has(label))) return tier;
  }
  return null;
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `deno test -A src/webhook.test.ts` Expected: PASS (7 tests).

- [ ] **Step 5: Commit**

```bash
git add src/webhook.ts src/webhook.test.ts
git commit -m "Add webhook signature verification and tier matching"
```

---

### Task 4: GitHub App JWT auth + installation token provider

**Files:**

- Create: `src/github-app.ts`
- Test: `src/github-app.test.ts`

**Interfaces:**

- Consumes: `Config` from `./config.ts` (`githubAppId`,
  `githubAppPrivateKeyPem`, `installations`).
- Produces:
  `interface InstallationTokenProvider { getInstallationToken(owner: string): Promise<string> }`;
  `createAppAuth(config: Config, deps?: { fetchImpl?: typeof fetch; now?: () => number; signJwt?: (appId: string, pem: string, now: number) => Promise<string> }): InstallationTokenProvider`.
  Task 5 (`jit-config.ts`) consumes
  `InstallationTokenProvider.getInstallationToken`.

- [ ] **Step 1: Write the failing test**

```typescript
// src/github-app.test.ts
import { assertEquals, assertRejects } from "@std/assert";
import { createAppAuth } from "./github-app.ts";
import type { Config } from "./config.ts";

const CONFIG: Config = {
  githubAppId: "123",
  githubAppPrivateKeyPem: "fake-pem",
  webhookSecret: "s",
  installations: [{ owner: "example-org", installationId: 111 }],
  tiers: [],
  maxConcurrentTotal: 1,
  runnerGroupId: 1,
  cacheVolumes: { deno: "d", npm: "n", playwright: "p" },
};

Deno.test("getInstallationToken calls the installation-access-tokens endpoint and returns the token", async () => {
  let calledUrl = "";
  let calledAuth = "";
  const fetchImpl = (url: string | URL, init?: RequestInit) => {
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
  const token = await auth.getInstallationToken("example-org");
  assertEquals(token, "ghs_abc");
  assertEquals(
    calledUrl,
    "https://api.github.com/app/installations/111/access_tokens",
  );
  assertEquals(calledAuth, "Bearer fake.jwt.token");
});

Deno.test("getInstallationToken caches the token until near expiry", async () => {
  let callCount = 0;
  const fetchImpl = () => {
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
  await auth.getInstallationToken("example-org");
  clock = Date.parse("2026-08-19T12:10:00Z"); // 50 min left, still cached
  await auth.getInstallationToken("example-org");
  assertEquals(callCount, 1);
  clock = Date.parse("2026-08-19T12:56:00Z"); // 4 min left, must refresh
  await auth.getInstallationToken("example-org");
  assertEquals(callCount, 2);
});

Deno.test("getInstallationToken throws for an unconfigured owner", async () => {
  const auth = createAppAuth(CONFIG, { signJwt: () => Promise.resolve("x") });
  await assertRejects(() => auth.getInstallationToken("unknown-owner"));
});
```

- [ ] **Step 2: Run test to verify it fails**

Run: `deno test -A src/github-app.test.ts` Expected: FAIL —
`Module not found "./github-app.ts"`.

- [ ] **Step 3: Write minimal implementation**

```typescript
// src/github-app.ts
import { importPKCS8, SignJWT } from "jose";
import type { Config } from "./config.ts";

export interface InstallationTokenProvider {
  getInstallationToken(owner: string): Promise<string>;
}

async function defaultSignJwt(
  appId: string,
  pem: string,
  nowMs: number,
): Promise<string> {
  const key = await importPKCS8(pem, "RS256");
  const nowSec = Math.floor(nowMs / 1000);
  return await new SignJWT({})
    .setProtectedHeader({ alg: "RS256" })
    .setIssuedAt(nowSec - 60)
    .setExpirationTime(nowSec + 9 * 60)
    .setIssuer(appId)
    .sign(key);
}

interface CachedToken {
  token: string;
  expiresAtMs: number;
}

export function createAppAuth(
  config: Config,
  deps: {
    fetchImpl?: typeof fetch;
    now?: () => number;
    signJwt?: (appId: string, pem: string, nowMs: number) => Promise<string>;
  } = {},
): InstallationTokenProvider {
  const fetchImpl = deps.fetchImpl ?? fetch;
  const now = deps.now ?? Date.now;
  const signJwt = deps.signJwt ?? defaultSignJwt;
  const cache = new Map<string, CachedToken>();
  const REFRESH_MARGIN_MS = 5 * 60 * 1000;

  return {
    async getInstallationToken(owner: string): Promise<string> {
      const installation = config.installations.find((i) => i.owner === owner);
      if (!installation) {
        throw new Error(
          `No GitHub App installation configured for owner: ${owner}`,
        );
      }

      const cached = cache.get(owner);
      if (cached && cached.expiresAtMs - now() > REFRESH_MARGIN_MS) {
        return cached.token;
      }

      const jwt = await signJwt(
        config.githubAppId,
        config.githubAppPrivateKeyPem,
        now(),
      );
      const response = await fetchImpl(
        `https://api.github.com/app/installations/${installation.installationId}/access_tokens`,
        {
          method: "POST",
          headers: {
            Authorization: `Bearer ${jwt}`,
            Accept: "application/vnd.github+json",
          },
        },
      );
      if (!response.ok) {
        throw new Error(
          `Failed to mint installation token for ${owner}: HTTP ${response.status}`,
        );
      }
      const body = await response.json();
      const token: CachedToken = {
        token: body.token,
        expiresAtMs: Date.parse(body.expires_at),
      };
      cache.set(owner, token);
      return token.token;
    },
  };
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `deno test -A src/github-app.test.ts` Expected: PASS (3 tests).

- [ ] **Step 5: Commit**

```bash
git add src/github-app.ts src/github-app.test.ts
git commit -m "Add GitHub App JWT auth and installation token cache"
```

---

### Task 5: generate-jitconfig client

**Files:**

- Create: `src/jit-config.ts`
- Test: `src/jit-config.test.ts`

**Interfaces:**

- Consumes: nothing from earlier tasks directly (takes a plain `token: string`,
  decoupling it from `InstallationTokenProvider` so it's independently
  testable); `Config.runnerGroupId`.
- Produces:
  `generateJitConfig(deps: { fetchImpl?: typeof fetch }, token: string, owner: string, repo: string, labels: string[], runnerName: string, runnerGroupId: number): Promise<string>`
  — returns the `encoded_jit_config` string. Task 7 (`launcher.ts`) consumes
  this.

- [ ] **Step 1: Write the failing test**

```typescript
// src/jit-config.test.ts
import { assertEquals } from "@std/assert";
import { generateJitConfig } from "./jit-config.ts";

Deno.test("generateJitConfig posts to the repo endpoint and returns the encoded config", async () => {
  let calledUrl = "";
  let calledBody: unknown;
  let calledAuth = "";
  const fetchImpl = (url: string | URL, init?: RequestInit) => {
    calledUrl = url.toString();
    calledBody = JSON.parse(init!.body as string);
    calledAuth = (init!.headers as Record<string, string>)["Authorization"];
    return Promise.resolve(
      new Response(JSON.stringify({ encoded_jit_config: "base64-blob" }), {
        status: 201,
      }),
    );
  };
  const result = await generateJitConfig(
    { fetchImpl },
    "ghs_token",
    "example-org",
    "example-bot",
    ["self-hosted", "general"],
    "shared-runner-example-bot-42",
    1,
  );
  assertEquals(result, "base64-blob");
  assertEquals(
    calledUrl,
    "https://api.github.com/repos/example-org/example-bot/actions/runners/generate-jitconfig",
  );
  assertEquals(calledAuth, "Bearer ghs_token");
  assertEquals(calledBody, {
    name: "shared-runner-example-bot-42",
    runner_group_id: 1,
    labels: ["self-hosted", "general"],
    work_folder: "_work",
  });
});

Deno.test("generateJitConfig throws with the response status on failure", async () => {
  const fetchImpl = () =>
    Promise.resolve(new Response("nope", { status: 422 }));
  let threw = false;
  try {
    await generateJitConfig({ fetchImpl }, "t", "o", "r", ["l"], "n", 1);
  } catch (e) {
    threw = true;
    assertEquals((e as Error).message.includes("422"), true);
  }
  assertEquals(threw, true);
});
```

- [ ] **Step 2: Run test to verify it fails**

Run: `deno test -A src/jit-config.test.ts` Expected: FAIL —
`Module not found "./jit-config.ts"`.

- [ ] **Step 3: Write minimal implementation**

```typescript
// src/jit-config.ts
export async function generateJitConfig(
  deps: { fetchImpl?: typeof fetch },
  token: string,
  owner: string,
  repo: string,
  labels: string[],
  runnerName: string,
  runnerGroupId: number,
): Promise<string> {
  const fetchImpl = deps.fetchImpl ?? fetch;
  const response = await fetchImpl(
    `https://api.github.com/repos/${owner}/${repo}/actions/runners/generate-jitconfig`,
    {
      method: "POST",
      headers: {
        Authorization: `Bearer ${token}`,
        Accept: "application/vnd.github+json",
        "Content-Type": "application/json",
      },
      body: JSON.stringify({
        name: runnerName,
        runner_group_id: runnerGroupId,
        labels,
        work_folder: "_work",
      }),
    },
  );
  if (!response.ok) {
    throw new Error(
      `generate-jitconfig failed for ${owner}/${repo}: HTTP ${response.status}`,
    );
  }
  const body = await response.json();
  return body.encoded_jit_config as string;
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `deno test -A src/jit-config.test.ts` Expected: PASS (2 tests).

- [ ] **Step 5: Commit**

```bash
git add src/jit-config.ts src/jit-config.test.ts
git commit -m "Add generate-jitconfig client"
```

---

### Task 6: docker run argv builder (pure function)

**Files:**

- Create: `src/docker-run.ts`
- Test: `src/docker-run.test.ts`

**Interfaces:**

- Consumes: `Config.cacheVolumes` shape from `./config.ts`.
- Produces:
  `interface RunSpec { image: string; containerName: string; jitConfig: string; useDockerSocket: boolean; cacheVolumes: { deno: string; npm: string; playwright: string } }`;
  `buildDockerRunArgs(spec: RunSpec): string[]`. Task 7 consumes this to build
  the `Deno.Command` argv.

- [ ] **Step 1: Write the failing test**

```typescript
// src/docker-run.test.ts
import { assertEquals } from "@std/assert";
import { buildDockerRunArgs, type RunSpec } from "./docker-run.ts";

const BASE_SPEC: RunSpec = {
  image: "runner-base:latest",
  containerName: "shared-runner-example-bot-42",
  jitConfig: "base64-blob",
  useDockerSocket: false,
  cacheVolumes: {
    deno: "deno-cache",
    npm: "npm-cache",
    playwright: "playwright-cache",
  },
};

Deno.test("buildDockerRunArgs includes --rm, name, cache mounts, and the JIT config env var", () => {
  const args = buildDockerRunArgs(BASE_SPEC);
  assertEquals(args[0], "run");
  assertEquals(args.includes("--rm"), true);
  assertEquals(args.includes("--name"), true);
  assertEquals(args.includes(BASE_SPEC.containerName), true);
  assertEquals(args.includes("-v"), true);
  assertEquals(args.includes("deno-cache:/home/runner/.cache/deno"), true);
  assertEquals(args.includes("npm-cache:/home/runner/.npm"), true);
  assertEquals(
    args.includes("playwright-cache:/home/runner/.cache/ms-playwright"),
    true,
  );
  assertEquals(args.includes("-e"), true);
  assertEquals(args.includes(`JIT_CONFIG=${BASE_SPEC.jitConfig}`), true);
  assertEquals(args.includes(BASE_SPEC.image), true);
  assertEquals(
    args.includes("/var/run/docker.sock:/var/run/docker.sock"),
    false,
  );
});

Deno.test("buildDockerRunArgs mounts the host docker socket when useDockerSocket is true", () => {
  const args = buildDockerRunArgs({ ...BASE_SPEC, useDockerSocket: true });
  assertEquals(
    args.includes("/var/run/docker.sock:/var/run/docker.sock"),
    true,
  );
});
```

- [ ] **Step 2: Run test to verify it fails**

Run: `deno test -A src/docker-run.test.ts` Expected: FAIL —
`Module not found "./docker-run.ts"`.

- [ ] **Step 3: Write minimal implementation**

```typescript
// src/docker-run.ts
export interface RunSpec {
  image: string;
  containerName: string;
  jitConfig: string;
  useDockerSocket: boolean;
  cacheVolumes: { deno: string; npm: string; playwright: string };
}

export function buildDockerRunArgs(spec: RunSpec): string[] {
  const args = [
    "run",
    "--rm",
    "--name",
    spec.containerName,
    "-e",
    `JIT_CONFIG=${spec.jitConfig}`,
    "-v",
    `${spec.cacheVolumes.deno}:/home/runner/.cache/deno`,
    "-v",
    `${spec.cacheVolumes.npm}:/home/runner/.npm`,
    "-v",
    `${spec.cacheVolumes.playwright}:/home/runner/.cache/ms-playwright`,
  ];
  if (spec.useDockerSocket) {
    args.push("-v", "/var/run/docker.sock:/var/run/docker.sock");
  }
  args.push(spec.image);
  return args;
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `deno test -A src/docker-run.test.ts` Expected: PASS (2 tests).

- [ ] **Step 5: Commit**

```bash
git add src/docker-run.ts src/docker-run.test.ts
git commit -m "Add docker run argv builder"
```

---

### Task 7: Launcher — concurrency gating + end-to-end orchestration

**Files:**

- Create: `src/launcher.ts`
- Test: `src/launcher.test.ts`

**Interfaces:**

- Consumes: `WorkflowJobEvent`, `TierConfig` (`./webhook.ts`, `./config.ts`);
  `InstallationTokenProvider` (`./github-app.ts`); `generateJitConfig`
  (`./jit-config.ts`); `buildDockerRunArgs` (`./docker-run.ts`);
  `Config.cacheVolumes`, `Config.runnerGroupId`, `Config.maxConcurrentTotal`.
- Produces:
  `interface Launcher { launch(event: WorkflowJobEvent, tier: TierConfig): Promise<void> }`;
  `createLauncher(config: Config, auth: InstallationTokenProvider, deps: { generateJitConfig: typeof generateJitConfigFn; runDocker: (args: string[]) => Promise<number> }): Launcher`.
  Task 9 (`server.ts`) consumes `Launcher.launch`.

- [ ] **Step 1: Write the failing test**

```typescript
// src/launcher.test.ts
import { assertEquals } from "@std/assert";
import { createLauncher } from "./launcher.ts";
import type { Config, TierConfig } from "./config.ts";
import type { WorkflowJobEvent } from "./webhook.ts";
import type { InstallationTokenProvider } from "./github-app.ts";

const CONFIG: Config = {
  githubAppId: "1",
  githubAppPrivateKeyPem: "pem",
  webhookSecret: "s",
  installations: [{ owner: "example-org", installationId: 111 }],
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
    repository: { name: "example-bot", owner: { login: "example-org" } },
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
  assertEquals(calls[0], "jitconfig:example-org/example-bot");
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
```

- [ ] **Step 2: Run test to verify it fails**

Run: `deno test -A src/launcher.test.ts` Expected: FAIL —
`Module not found "./launcher.ts"`.

- [ ] **Step 3: Write minimal implementation**

```typescript
// src/launcher.ts
import type { Config, TierConfig } from "./config.ts";
import type { WorkflowJobEvent } from "./webhook.ts";
import type { InstallationTokenProvider } from "./github-app.ts";
import { buildDockerRunArgs } from "./docker-run.ts";
import { generateJitConfig as defaultGenerateJitConfig } from "./jit-config.ts";

export interface Launcher {
  launch(event: WorkflowJobEvent, tier: TierConfig): Promise<void>;
}

type GenerateJitConfigFn = typeof defaultGenerateJitConfig;

class Semaphore {
  #available: number;
  #waiters: (() => void)[] = [];

  constructor(max: number) {
    this.#available = max;
  }

  acquire(): Promise<void> {
    if (this.#available > 0) {
      this.#available--;
      return Promise.resolve();
    }
    return new Promise((resolve) => this.#waiters.push(resolve));
  }

  release(): void {
    const next = this.#waiters.shift();
    if (next) {
      next();
    } else {
      this.#available++;
    }
  }
}

export function createLauncher(
  config: Config,
  auth: InstallationTokenProvider,
  deps: {
    generateJitConfig?: GenerateJitConfigFn;
    runDocker: (args: string[]) => Promise<number>;
  },
): Launcher {
  const generateJitConfig = deps.generateJitConfig ?? defaultGenerateJitConfig;
  const globalSemaphore = new Semaphore(config.maxConcurrentTotal);
  const tierSemaphores = new Map<string, Semaphore>();

  function tierSemaphore(tier: TierConfig): Semaphore {
    let sem = tierSemaphores.get(tier.name);
    if (!sem) {
      sem = new Semaphore(tier.maxConcurrent);
      tierSemaphores.set(tier.name, sem);
    }
    return sem;
  }

  return {
    async launch(event: WorkflowJobEvent, tier: TierConfig): Promise<void> {
      const perTier = tierSemaphore(tier);
      await perTier.acquire();
      await globalSemaphore.acquire();
      try {
        const owner = event.repository.owner.login;
        const repo = event.repository.name;
        const token = await auth.getInstallationToken(owner);
        const runnerName = `shared-runner-${repo}-${event.workflow_job.id}`;
        const jitConfig = await generateJitConfig(
          {},
          token,
          owner,
          repo,
          tier.labels,
          runnerName,
          config.runnerGroupId,
        );
        const args = buildDockerRunArgs({
          image: tier.image,
          containerName: runnerName,
          jitConfig,
          useDockerSocket: tier.useDockerSocket,
          cacheVolumes: config.cacheVolumes,
        });
        await deps.runDocker(args);
      } finally {
        globalSemaphore.release();
        perTier.release();
      }
    },
  };
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `deno test -A src/launcher.test.ts` Expected: PASS (2 tests).

- [ ] **Step 5: Commit**

```bash
git add src/launcher.ts src/launcher.test.ts
git commit -m "Add launcher with per-tier and global concurrency gating"
```

---

### Task 8: Missed-webhook backstop poller

**Files:**

- Create: `src/backstop.ts`
- Test: `src/backstop.test.ts`

**Interfaces:**

- Consumes: `Config.tiers`, `InstallationTokenProvider`, `DedupTracker.seen`,
  `Launcher.launch`, `matchTier`/`WorkflowJobEvent` (`./webhook.ts`).
- Produces: `interface RepoRef { owner: string; repo: string }`;
  `pollOnce(config: Config, auth: InstallationTokenProvider, dedup: DedupTracker, launcher: Launcher, repos: RepoRef[], deps: { fetchImpl?: typeof fetch }): Promise<number>`
  — returns count of jobs launched this poll. `repos` is supplied by the
  caller (Task 9), not read from `Config`, because GitHub has no org-wide
  "list queued jobs" endpoint — enumerating queued work requires a call
  per repository, so the poller needs an explicit repo list rather than
  deriving one from `Config.installations` (which only tracks
  owner→installation mappings, not which repos each installation covers).
  Task 9 wires this into a `setInterval`.

GitHub's REST API has no endpoint that lists queued jobs across an org or
installation directly. The correct shape is two calls per repo: list queued
*runs* (`GET /repos/{owner}/{repo}/actions/runs?status=queued`, response
`{ workflow_runs: [{ id, ... }] }`), then for each run list its *jobs*
(`GET /repos/{owner}/{repo}/actions/runs/{run_id}/jobs?filter=latest`,
response `{ jobs: [{ id, status, labels, ... }] }`) and filter to
`status === "queued"`. Tier matching reuses `matchTier` from Task 3 rather
than re-implementing label logic.

- [ ] **Step 1: Write the failing test**

```typescript
// src/backstop.test.ts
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
  installations: [{ owner: "example-org", installationId: 111 }],
  tiers: [GENERAL],
  maxConcurrentTotal: 2,
  runnerGroupId: 1,
  cacheVolumes: { deno: "d", npm: "n", playwright: "p" },
};

const AUTH: InstallationTokenProvider = {
  getInstallationToken: () => Promise.resolve("ghs_token"),
};

Deno.test("pollOnce launches a queued job it hasn't seen, then skips it on a repeat poll", async () => {
  const fetchImpl = (url: string | URL) => {
    const urlStr = url.toString();
    if (urlStr.endsWith("/repos/example-org/example-bot/actions/runs?status=queued")) {
      return Promise.resolve(
        new Response(JSON.stringify({ total_count: 1, workflow_runs: [{ id: 500 }] }), { status: 200 }),
      );
    }
    if (urlStr.endsWith("/repos/example-org/example-bot/actions/runs/500/jobs?filter=latest")) {
      return Promise.resolve(
        new Response(
          JSON.stringify({
            total_count: 1,
            jobs: [{ id: 99, status: "queued", labels: ["self-hosted", "general"] }],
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
  const repos = [{ owner: "example-org", repo: "example-bot" }];

  const count = await pollOnce(CONFIG, AUTH, dedup, launcher, repos, { fetchImpl });
  assertEquals(count, 1);
  assertEquals(launched, [99]);

  const count2 = await pollOnce(CONFIG, AUTH, dedup, launcher, repos, { fetchImpl });
  assertEquals(count2, 0);
  assertEquals(launched, [99]);
});
```

- [ ] **Step 2: Run test to verify it fails**

Run: `deno test -A src/backstop.test.ts` Expected: FAIL —
`Module not found "./backstop.ts"`.

- [ ] **Step 3: Write minimal implementation**

```typescript
// src/backstop.ts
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
    const authHeaders = { Authorization: `Bearer ${token}`, Accept: "application/vnd.github+json" };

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
```

- [ ] **Step 4: Run test to verify it passes**

Run: `deno test -A src/backstop.test.ts` Expected: PASS (1 test).

- [ ] **Step 5: Commit**

```bash
git add src/backstop.ts src/backstop.test.ts
git commit -m "Add missed-webhook backstop poller"
```

---

### Task 9: HTTP server wiring (main entrypoint)

**Files:**

- Create: `src/server.ts`

**Interfaces:**

- Consumes: everything from Tasks 1–8 (`loadConfig`, `verifySignature`,
  `parseWorkflowJobEvent`, `matchTier`, `DedupTracker`, `createAppAuth`,
  `createLauncher`, `pollOnce`).
- Produces: a `main()` function run when the module is executed directly; no
  other module depends on this one (it is the composition root).

This task is integration wiring, not new logic — no new unit tests (all the
logic it calls is already tested in Tasks 1–8). Verification is manual (Step 3
below), matching the spec's rollout approach of validating against a real repo
before relying on automated coverage alone.

- [ ] **Step 1: Write `src/server.ts`**

```typescript
// src/server.ts
import { loadConfig } from "./config.ts";
import {
  matchTier,
  parseWorkflowJobEvent,
  verifySignature,
} from "./webhook.ts";
import { DedupTracker } from "./dedup.ts";
import { createAppAuth } from "./github-app.ts";
import { createLauncher } from "./launcher.ts";
import { pollOnce } from "./backstop.ts";

async function runDocker(args: string[]): Promise<number> {
  const command = new Deno.Command("docker", {
    args,
    stdout: "piped",
    stderr: "piped",
  });
  const { code, stdout, stderr } = await command.output();
  if (code !== 0) {
    console.error(
      `docker ${args[0]} failed (exit ${code}):`,
      new TextDecoder().decode(stderr),
    );
  } else {
    console.log(new TextDecoder().decode(stdout));
  }
  return code;
}

export function main(
  env: Record<string, string | undefined> = Deno.env.toObject(),
): void {
  const config = loadConfig(env);
  const auth = createAppAuth(config);
  const launcher = createLauncher(config, auth, { runDocker });
  const dedup = new DedupTracker(10 * 60 * 1000);

  Deno.serve({ port: Number(env.PORT ?? "8787") }, async (request) => {
    if (
      request.method !== "POST" || new URL(request.url).pathname !== "/webhook"
    ) {
      return new Response("not found", { status: 404 });
    }
    const payload = await request.text();
    const valid = await verifySignature(
      payload,
      request.headers.get("x-hub-signature-256"),
      config.webhookSecret,
    );
    if (!valid) return new Response("invalid signature", { status: 401 });

    const event = parseWorkflowJobEvent(payload);
    if (!event || event.action !== "queued") {
      return new Response("ignored", { status: 202 });
    }

    const tier = matchTier(event, config.tiers);
    if (!tier) return new Response("no matching tier", { status: 202 });

    if (dedup.seen(event.workflow_job.id)) {
      return new Response("duplicate", { status: 202 });
    }

    launcher.launch(event, tier).catch((err) =>
      console.error("launch failed:", err)
    );
    return new Response("accepted", { status: 202 });
  });

  const repos = JSON.parse(env.GITHUB_REPOS ?? "[]") as { owner: string; repo: string }[];
  const BACKSTOP_INTERVAL_MS = 5 * 60 * 1000;
  setInterval(() => {
    pollOnce(config, auth, dedup, launcher, repos).catch((err) =>
      console.error("backstop poll failed:", err)
    );
  }, BACKSTOP_INTERVAL_MS);
}

if (import.meta.main) {
  main();
}
```

- [ ] **Step 2: Type-check**

Run: `deno check src/server.ts` Expected: no errors.

- [ ] **Step 3: Manual smoke test**

Run:
`PORT=8787 GITHUB_APP_ID=1 GITHUB_APP_PRIVATE_KEY=... WEBHOOK_SECRET=test GITHUB_INSTALLATIONS='[]' MAX_CONCURRENT_TOTAL=1 TIER_GENERAL_MAX_CONCURRENT=1 TIER_DOCKER_MAX_CONCURRENT=1 TIER_DEPLOY_MAX_CONCURRENT=1 IMAGE_RUNNER_BASE=x IMAGE_RUNNER_DOCKER=y deno run -A src/server.ts`
then `curl -X POST localhost:8787/webhook -d '{}'`. Expected: HTTP 401 (bad
signature) — confirms the server starts and the signature check runs before
touching GitHub.

- [ ] **Step 4: Commit**

```bash
git add src/server.ts
git commit -m "Wire orchestrator HTTP server and backstop poll loop"
```

---

### Task 10: `runner-base` Docker image

**Files:**

- Create: `docker/runner-base/Dockerfile`
- Create: `docker/runner-base/entrypoint.sh`

**Interfaces:**

- Consumes: `JIT_CONFIG` env var (set by Task 6/7's
  `docker run -e JIT_CONFIG=...`).
- Produces: an image tagged as `IMAGE_RUNNER_BASE` in `deploy/orchestrator.env`
  (Task 13); consumed as the base layer by Task 11's `runner-docker` image.

- [ ] **Step 1: Write `docker/runner-base/entrypoint.sh`**

```bash
#!/usr/bin/env bash
set -euo pipefail

if [[ -z "${JIT_CONFIG:-}" ]]; then
  echo "JIT_CONFIG env var is required" >&2
  exit 1
fi

# The official actions/runner binary accepts a base64 JIT config directly,
# self-registers, runs exactly one job, then exits — no config.sh/registration
# token flow needed (see spec §2 / GitHub's generate-jitconfig docs).
exec ./run.sh --jitconfig "${JIT_CONFIG}"
```

- [ ] **Step 2: Write `docker/runner-base/Dockerfile`**

```dockerfile
FROM ubuntu:24.04

ARG RUNNER_VERSION=2.321.0
ARG DENO_VERSION=2.1.4

RUN apt-get update && apt-get install -y --no-install-recommends \
      curl ca-certificates git jq sudo unzip gnupg2 \
    && rm -rf /var/lib/apt/lists/*

RUN useradd -m -s /bin/bash runner \
    && echo "runner ALL=(ALL) NOPASSWD:ALL" > /etc/sudoers.d/runner

RUN curl -fsSL https://deno.land/install.sh | DENO_INSTALL=/usr/local sh -s "v${DENO_VERSION}"

RUN curl -fsSL https://github.com/actions/runner/releases/download/v${RUNNER_VERSION}/actions-runner-linux-x64-${RUNNER_VERSION}.tar.gz \
      -o /tmp/runner.tar.gz \
    && mkdir -p /home/runner/actions-runner \
    && tar xzf /tmp/runner.tar.gz -C /home/runner/actions-runner \
    && rm /tmp/runner.tar.gz \
    && /home/runner/actions-runner/bin/installdependencies.sh

RUN curl -fsSL https://cli.github.com/packages/githubcli-archive-keyring.gpg -o /usr/share/keyrings/githubcli-archive-keyring.gpg \
    && echo "deb [arch=$(dpkg --print-architecture) signed-by=/usr/share/keyrings/githubcli-archive-keyring.gpg] https://cli.github.com/packages stable main" \
      > /etc/apt/sources.list.d/github-cli.list \
    && apt-get update && apt-get install -y --no-install-recommends gh \
    && rm -rf /var/lib/apt/lists/*

RUN mkdir -p /home/runner/.cache/deno /home/runner/.npm /home/runner/.cache/ms-playwright \
    && chown -R runner:runner /home/runner

COPY entrypoint.sh /home/runner/actions-runner/entrypoint.sh
RUN chmod +x /home/runner/actions-runner/entrypoint.sh

USER runner
WORKDIR /home/runner/actions-runner
ENTRYPOINT ["./entrypoint.sh"]
```

Node 22 and Node 24 are deliberately **not** installed system-wide here — every
one of the six projects' workflows installs its own Node version via
`actions/setup-node` as a workflow step, same as on `ubuntu-latest` today; the
runner image only needs to provide the OS + `actions/runner`

- Deno + `gh`, matching what each project's own workflow already assumes it has
  to set up itself.

* [ ] **Step 3: Build and smoke-test locally**

Run: `docker build -t runner-base:latest docker/runner-base` Expected: image
builds without error.

Run: `docker run --rm runner-base:latest 2>&1 | head -5` (no `JIT_CONFIG` set)
Expected: prints `JIT_CONFIG env var is required` and exits non-zero — confirms
the entrypoint guard works before wiring real GitHub credentials.

- [ ] **Step 4: Commit**

```bash
git add docker/runner-base/
git commit -m "Add runner-base Docker image"
```

---

### Task 11: `runner-docker` image

**Files:**

- Create: `docker/runner-docker/Dockerfile`

**Interfaces:**

- Consumes: `runner-base:latest` (Task 10) as its `FROM` base.
- Produces: an image tagged as `IMAGE_RUNNER_DOCKER` in
  `deploy/orchestrator.env` (Task 13).

- [ ] **Step 1: Write `docker/runner-docker/Dockerfile`**

```dockerfile
FROM runner-base:latest

USER root
RUN curl -fsSL https://download.docker.com/linux/ubuntu/gpg -o /usr/share/keyrings/docker-archive-keyring.asc \
    && echo "deb [arch=$(dpkg --print-architecture) signed-by=/usr/share/keyrings/docker-archive-keyring.asc] https://download.docker.com/linux/ubuntu $(. /etc/os-release && echo $VERSION_CODENAME) stable" \
      > /etc/apt/sources.list.d/docker.list \
    && apt-get update && apt-get install -y --no-install-recommends docker-ce-cli \
    && rm -rf /var/lib/apt/lists/* \
    && usermod -aG docker runner
USER runner
```

`docker-ce-cli` only — no `docker-ce` daemon package — this container talks to
the **host's** Docker daemon through the socket Task 6/7 mounts at
`/var/run/docker.sock` (Docker-outside-of- Docker per spec §3), it does not run
its own nested daemon.

- [ ] **Step 2: Build and smoke-test locally**

Run: `docker build -t runner-docker:latest docker/runner-docker` Expected: image
builds without error.

Run:
`docker run --rm -v /var/run/docker.sock:/var/run/docker.sock --entrypoint docker runner-docker:latest ps`
Expected: prints the host's running containers (proves the socket-mounted CLI
can reach the host daemon) — replace `--entrypoint docker ... ps` with the
image's real entrypoint once `JIT_CONFIG` wiring is tested end-to-end in Task
13's runbook.

- [ ] **Step 3: Commit**

```bash
git add docker/runner-docker/
git commit -m "Add runner-docker image with host Docker socket CLI"
```

---

### Task 12: Cache-volume prune script

**Files:**

- Create: `scripts/prune-caches.sh`

**Interfaces:**

- Consumes: the three named Docker volumes created by Task 13's compose file
  (`deno-cache`, `npm-cache`, `playwright-cache`).
- Produces: nothing consumed by other tasks — a standalone cron-invoked script
  (spec §4: "periodic prune job... exact cap and retention policy is a tuning
  detail").

- [ ] **Step 1: Write `scripts/prune-caches.sh`**

```bash
#!/usr/bin/env bash
set -euo pipefail

# Deletes files untouched for more than MAX_AGE_DAYS from each shared cache
# volume. Run via host cron (see deploy/RUNBOOK.md) — not invoked by the
# orchestrator itself. Starting retention of 14 days is a tuning default,
# not a hard requirement; adjust once real disk usage is observed.
MAX_AGE_DAYS="${MAX_AGE_DAYS:-14}"

for volume in deno-cache npm-cache playwright-cache; do
  echo "Pruning ${volume} (older than ${MAX_AGE_DAYS} days)..."
  docker run --rm \
    -v "${volume}:/data" \
    ubuntu:24.04 \
    find /data -type f -mtime "+${MAX_AGE_DAYS}" -delete
done
```

- [ ] **Step 2: Make executable and dry-run against a scratch volume**

Run:
`chmod +x scripts/prune-caches.sh && docker volume create deno-cache && MAX_AGE_DAYS=14 ./scripts/prune-caches.sh`
Expected: prints "Pruning deno-cache..." (and the other two) with no errors,
even against empty/fresh volumes.

- [ ] **Step 3: Commit**

```bash
git add scripts/prune-caches.sh
git commit -m "Add cache volume prune script"
```

---

### Task 13: Deployment config + operator runbook

**Files:**

- Create: `deploy/docker-compose.yml`
- Create: `deploy/orchestrator.env.example`
- Create: `deploy/cloudflared-config.yml.example`
- Create: `deploy/RUNBOOK.md`

**Interfaces:**

- Consumes: `src/server.ts` (Task 9) as the orchestrator container's entrypoint;
  `runner-base`/`runner-docker` images (Tasks 10–11) referenced by tag in
  `orchestrator.env.example`.
- Produces: nothing (terminal task — this is what an operator runs).

- [ ] **Step 1: Write `deploy/orchestrator.env.example`**

```bash
GITHUB_APP_ID=
GITHUB_APP_PRIVATE_KEY=
WEBHOOK_SECRET=
GITHUB_INSTALLATIONS=[{"owner":"example-org","installationId":0},{"owner":"example-user","installationId":0}]
GITHUB_REPOS=[{"owner":"example-org","repo":"example-web"},{"owner":"example-org","repo":"example-bot"},{"owner":"example-org","repo":"example-site"},{"owner":"example-user","repo":"example-game"},{"owner":"example-user","repo":"example-pdf"},{"owner":"example-user","repo":"example-api"}]
MAX_CONCURRENT_TOTAL=4
TIER_GENERAL_MAX_CONCURRENT=3
TIER_DOCKER_MAX_CONCURRENT=2
TIER_DEPLOY_MAX_CONCURRENT=1
IMAGE_RUNNER_BASE=runner-base:latest
IMAGE_RUNNER_DOCKER=runner-docker:latest
PORT=8787
```

- [ ] **Step 2: Write `deploy/docker-compose.yml`**

```yaml
services:
  orchestrator:
    build:
      context: ..
      dockerfile: deploy/orchestrator.Dockerfile
    env_file: orchestrator.env
    ports:
      - "8787:8787"
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
    restart: unless-stopped

  cloudflared:
    image: cloudflare/cloudflared:latest
    command: tunnel --config /etc/cloudflared/config.yml run
    volumes:
      - ./cloudflared-config.yml:/etc/cloudflared/config.yml:ro
      - ./cloudflared-credentials.json:/etc/cloudflared/credentials.json:ro
    restart: unless-stopped

volumes:
  deno-cache:
  npm-cache:
  playwright-cache:
```

Also create `deploy/orchestrator.Dockerfile` referenced above:

```dockerfile
FROM denoland/deno:2.1.4
WORKDIR /app
COPY deno.json .
COPY src/ src/
CMD ["run", "-A", "src/server.ts"]
```

- [ ] **Step 3: Write `deploy/cloudflared-config.yml.example`**

```yaml
tunnel: <TUNNEL_ID>
credentials-file: /etc/cloudflared/credentials.json
ingress:
  - hostname: runner-webhook.<your-domain>
    service: http://orchestrator:8787
  - service: http_status:404
```

- [ ] **Step 4: Write `deploy/RUNBOOK.md`**

```markdown
# Operator runbook

## One-time setup

1. Create a GitHub App ("shared-runner-orchestrator"):
   - Permissions: **Self-hosted runners: Read and write**, **Actions:
     Read-only**.
   - Subscribe to webhook event: **Workflow job**.
   - Webhook URL: `https://runner-webhook.<your-domain>/webhook` (matches the
     cloudflared ingress hostname below).
   - Generate a webhook secret; save it as `WEBHOOK_SECRET`.
   - Generate a private key (PEM); save its contents as
     `GITHUB_APP_PRIVATE_KEY`.
   - Note the App ID; save as `GITHUB_APP_ID`.
2. Install the App:
   - On the `example-org` org, selecting: example-web, example-bot, example-site. Note the
     installation ID from the URL after installing (or
     `gh api /orgs/example-org/installation`).
   - On the personal `example-user` account, selecting: example-game,
     example-pdf, example-api. Note that installation ID
     too.
   - Fill both into `GITHUB_INSTALLATIONS` in `orchestrator.env`.
3. Create a Cloudflare Tunnel (`cloudflared tunnel create shared-runner`), point
   `runner-webhook.<your-domain>` at it, fill the tunnel ID into
   `cloudflared-config.yml` (copied from `cloudflared-config.yml.example`).
4. Copy `orchestrator.env.example` to `orchestrator.env` and fill in every value
   from steps 1–2.
5. Build the runner images:
   `docker build -t runner-base:latest docker/runner-base` and
   `docker build -t runner-docker:latest docker/runner-docker`.
6. `docker compose -f deploy/docker-compose.yml up -d`.
7. Add `MAX_AGE_DAYS=14 0 3 * * * /path/to/scripts/prune-caches.sh` to host
   crontab.

## Rollout order (spec §7)

1. Add `runs-on: [self-hosted, general]` to **example-bot**'s `ci.yml` only — it
   has no deploy/migrate jobs in Actions at all, so this is the
   lowest-blast-radius first test. Push a PR, confirm the job picks up a
   self-hosted runner and completes.
2. Repeat for the remaining five repos' `general`-tier CI jobs once example-bot's
   has run cleanly for a few PRs.
3. Add `runs-on: [self-hosted, docker]` to example-web's `gitleaks` job. Confirm
   `docker run` inside the job succeeds (proves the socket mount works) before
   touching example-pdf's heavier `sast` container job.
4. Add `runs-on: [self-hosted, deploy]` to the D1-migration/deploy jobs
   (example-game, example-pdf, example-api, example-site) last, one repo at a time.

## Troubleshooting

- **Webhook returns 401**: `WEBHOOK_SECRET` mismatch between the GitHub App
  config and `orchestrator.env` — re-copy it from the App settings page.
- **`generate-jitconfig` returns 404**: the App isn't installed on that repo's
  owner, or `GITHUB_INSTALLATIONS` has the wrong `installationId`.
- **Container exits immediately with "JIT_CONFIG env var is required"**: the
  launcher failed before reaching `docker run` — check orchestrator logs for the
  `generate-jitconfig failed` or `Failed to mint installation token` error that
  precedes it.
```

- [ ] **Step 5: Commit**

```bash
git add deploy/
git commit -m "Add deployment config and operator runbook"
```
