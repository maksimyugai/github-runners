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
    toolcache: "toolcache-cache",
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
  assertEquals(
    args.includes("toolcache-cache:/opt/hostedtoolcache"),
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

Deno.test("buildDockerRunArgs adds --group-add for the host socket gid when one is given", () => {
  const args = buildDockerRunArgs({
    ...BASE_SPEC,
    useDockerSocket: true,
    dockerSocketGid: "988",
  });
  assertEquals(
    args.includes("/var/run/docker.sock:/var/run/docker.sock"),
    true,
  );
  assertEquals(args[args.indexOf("--group-add") + 1], "988");
});

Deno.test("buildDockerRunArgs omits --group-add when no socket gid is known", () => {
  const withSocket = buildDockerRunArgs({
    ...BASE_SPEC,
    useDockerSocket: true,
  });
  assertEquals(withSocket.includes("--group-add"), false);

  const withoutSocket = buildDockerRunArgs({
    ...BASE_SPEC,
    useDockerSocket: false,
    dockerSocketGid: "988",
  });
  assertEquals(withoutSocket.includes("--group-add"), false);
});
