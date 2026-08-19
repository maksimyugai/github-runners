import { assertEquals, assertRejects } from "@std/assert";
import {
  detectContainerRuntime,
  resolveContainerRuntime,
} from "./container-runtime.ts";

Deno.test("detectContainerRuntime prefers podman by default", async () => {
  const tried: string[] = [];
  const bin = await detectContainerRuntime({
    probe: (bin) => {
      tried.push(bin);
      return Promise.resolve(bin === "podman");
    },
  });
  assertEquals(bin, "podman");
  assertEquals(tried, ["podman"]);
});

Deno.test("detectContainerRuntime falls back to docker when podman isn't found", async () => {
  const tried: string[] = [];
  const bin = await detectContainerRuntime({
    probe: (bin) => {
      tried.push(bin);
      return Promise.resolve(bin === "docker");
    },
  });
  assertEquals(bin, "docker");
  assertEquals(tried, ["podman", "docker"]);
});

Deno.test("detectContainerRuntime throws naming both candidates when neither is found", async () => {
  await assertRejects(
    () => detectContainerRuntime({ probe: () => Promise.resolve(false) }),
    Error,
    "podman, docker",
  );
});

Deno.test("resolveContainerRuntime uses CONTAINER_RUNTIME when set, skipping detection", async () => {
  let probeCalled = false;
  const bin = await resolveContainerRuntime({ CONTAINER_RUNTIME: "docker" }, {
    probe: () => {
      probeCalled = true;
      return Promise.resolve(true);
    },
  });
  assertEquals(bin, "docker");
  assertEquals(probeCalled, false);
});

Deno.test("resolveContainerRuntime falls back to detection when CONTAINER_RUNTIME is unset", async () => {
  const bin = await resolveContainerRuntime({}, {
    probe: (bin) => Promise.resolve(bin === "podman"),
  });
  assertEquals(bin, "podman");
});
