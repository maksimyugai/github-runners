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
import { resolveContainerRuntime } from "./container-runtime.ts";

function makeRunDocker(bin: string): (args: string[]) => Promise<number> {
  return async (args: string[]): Promise<number> => {
    const command = new Deno.Command(bin, {
      args,
      stdout: "piped",
      stderr: "piped",
    });
    const { code, stdout, stderr } = await command.output();
    if (code !== 0) {
      console.error(
        `${bin} ${args[0]} failed (exit ${code}):`,
        new TextDecoder().decode(stderr),
      );
    } else {
      console.log(new TextDecoder().decode(stdout));
    }
    return code;
  };
}

// GitHub's workflow_job payloads are well under 1MB; anything larger is not a
// webhook we care about, and reading it would be free work for an attacker.
const MAX_BODY_BYTES = 1_000_000;

/**
 * GID owning the host's Docker socket, so the `docker` tier can `--group-add`
 * it and let the container's non-root `runner` user reach the mounted socket.
 * Best-effort: a missing socket or a platform without gids must not stop the
 * orchestrator from starting.
 */
function hostDockerSocketGid(): string | undefined {
  try {
    const gid = Deno.statSync("/var/run/docker.sock").gid;
    return gid === null ? undefined : String(gid);
  } catch {
    return undefined;
  }
}

export async function main(
  env: Record<string, string | undefined> = Deno.env.toObject(),
): Promise<void> {
  const config = loadConfig(env);
  const auth = createAppAuth(config);
  const containerRuntimeBin = await resolveContainerRuntime(env);
  console.log(`Using container runtime: ${containerRuntimeBin}`);
  const launcher = createLauncher(config, auth, {
    runDocker: makeRunDocker(containerRuntimeBin),
    hostSocketPath: env.HOST_DOCKER_SOCKET_PATH ?? "/var/run/docker.sock",
    dockerSocketGid: hostDockerSocketGid(),
  });
  const dedup = new DedupTracker(10 * 60 * 1000);

  Deno.serve({ port: Number(env.PORT ?? "8787") }, async (request) => {
    if (
      request.method !== "POST" || new URL(request.url).pathname !== "/webhook"
    ) {
      return new Response("not found", { status: 404 });
    }
    const declaredLength = Number(request.headers.get("content-length"));
    if (Number.isFinite(declaredLength) && declaredLength > MAX_BODY_BYTES) {
      return new Response("payload too large", { status: 413 });
    }
    const payload = await request.text();
    if (payload.length > MAX_BODY_BYTES) {
      return new Response("payload too large", { status: 413 });
    }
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
      console.error("launch failed:", {
        jobId: event.workflow_job.id,
        owner: event.repository.owner.login,
        repo: event.repository.name,
        tier: tier.name,
        err,
      })
    );
    return new Response("accepted", { status: 202 });
  });

  const repos = JSON.parse(env.GITHUB_REPOS ?? "[]") as {
    owner: string;
    repo: string;
  }[];
  const BACKSTOP_INTERVAL_MS = 5 * 60 * 1000;
  setInterval(() => {
    pollOnce(config, auth, dedup, launcher, repos).catch((err) =>
      console.error("backstop poll failed:", err)
    );
  }, BACKSTOP_INTERVAL_MS);
}

if (import.meta.main) {
  main().catch((err) => {
    console.error("Fatal startup error:", err);
    Deno.exit(1);
  });
}
