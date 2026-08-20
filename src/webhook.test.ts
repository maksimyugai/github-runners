import { assertEquals } from "@std/assert";
import {
  isPrivateRepo,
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
    repository: { name: "example-bot", owner: { login: "iumalabs" } },
  });
  const event = parseWorkflowJobEvent(raw);
  assertEquals(event?.workflow_job.id, 99);
  assertEquals(event?.repository.owner.login, "iumalabs");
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

Deno.test("isPrivateRepo returns true only for an explicit private: true", () => {
  const base = eventWithLabels([]);
  assertEquals(
    isPrivateRepo({
      ...base,
      repository: { ...base.repository, private: true },
    }),
    true,
  );
});

Deno.test("isPrivateRepo defaults to false (safer: public-pool caches) when private is false, missing, or any other value", () => {
  const base = eventWithLabels([]);
  assertEquals(
    isPrivateRepo({
      ...base,
      repository: { ...base.repository, private: false },
    }),
    false,
  );
  assertEquals(isPrivateRepo(base), false); // repository.private is absent
});
