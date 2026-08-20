import { assertEquals, assertThrows } from "@std/assert";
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

Deno.test("buildDockerRunArgs mounts the given host socket path at the fixed internal path when useDockerSocket is true", () => {
  const args = buildDockerRunArgs({
    ...BASE_SPEC,
    useDockerSocket: true,
    hostSocketPath: "/var/run/docker.sock",
  });
  assertEquals(
    args.includes("/var/run/docker.sock:/var/run/docker.sock"),
    true,
  );
});

Deno.test("buildDockerRunArgs uses the real host socket path, not a hardcoded one — e.g. a rootless Podman user socket", () => {
  const args = buildDockerRunArgs({
    ...BASE_SPEC,
    useDockerSocket: true,
    hostSocketPath: "/run/user/1000/podman/podman.sock",
  });
  assertEquals(
    args.includes("/run/user/1000/podman/podman.sock:/var/run/docker.sock"),
    true,
  );
  assertEquals(
    args.includes("/var/run/docker.sock:/var/run/docker.sock"),
    false,
  );
});

Deno.test("buildDockerRunArgs throws when useDockerSocket is true but hostSocketPath is missing", () => {
  assertThrows(
    () => buildDockerRunArgs({ ...BASE_SPEC, useDockerSocket: true }),
    Error,
    "hostSocketPath is required",
  );
});

Deno.test("buildDockerRunArgs adds --group-add for the host socket gid when one is given", () => {
  const args = buildDockerRunArgs({
    ...BASE_SPEC,
    useDockerSocket: true,
    hostSocketPath: "/var/run/docker.sock",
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
    hostSocketPath: "/var/run/docker.sock",
  });
  assertEquals(withSocket.includes("--group-add"), false);

  const withoutSocket = buildDockerRunArgs({
    ...BASE_SPEC,
    useDockerSocket: false,
    dockerSocketGid: "988",
  });
  assertEquals(withoutSocket.includes("--group-add"), false);
});

Deno.test("buildDockerRunArgs bind-mounts hostWorkDir at the identical path and sets HOST_WORK_DIR, only when useDockerSocket is true", () => {
  const withWorkDir = buildDockerRunArgs({
    ...BASE_SPEC,
    useDockerSocket: true,
    hostSocketPath: "/var/run/docker.sock",
    hostWorkDir: "/tmp/github-runners-work/shared-runner-example-web-7",
  });
  assertEquals(
    withWorkDir.includes(
      "/tmp/github-runners-work/shared-runner-example-web-7:/tmp/github-runners-work/shared-runner-example-web-7",
    ),
    true,
  );
  assertEquals(
    withWorkDir.includes(
      "HOST_WORK_DIR=/tmp/github-runners-work/shared-runner-example-web-7",
    ),
    true,
  );

  // hostWorkDir is meaningless without the docker socket mount (nothing
  // inside the container would ever run `docker run` to need it) — must be
  // ignored rather than silently bind-mounted anyway.
  const withoutSocket = buildDockerRunArgs({
    ...BASE_SPEC,
    useDockerSocket: false,
    hostWorkDir: "/tmp/github-runners-work/shared-runner-example-web-7",
  });
  assertEquals(
    withoutSocket.some((a) =>
      a.includes("/tmp/github-runners-work/shared-runner-example-web-7")
    ),
    false,
  );
});
