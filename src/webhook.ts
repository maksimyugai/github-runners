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
