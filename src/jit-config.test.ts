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
    "iumalabs",
    "example-bot",
    ["self-hosted", "general"],
    "shared-runner-example-bot-42",
    1,
  );
  assertEquals(result, "base64-blob");
  assertEquals(
    calledUrl,
    "https://api.github.com/repos/iumalabs/example-bot/actions/runners/generate-jitconfig",
  );
  assertEquals(calledAuth, "Bearer ghs_token");
  assertEquals(calledBody, {
    name: "shared-runner-example-bot-42",
    runner_group_id: 1,
    labels: ["self-hosted", "general"],
    work_folder: "_work",
  });
});

Deno.test("generateJitConfig sends a custom work_folder when given one", async () => {
  let calledBody: unknown;
  const fetchImpl = (_url: string | URL, init?: RequestInit) => {
    calledBody = JSON.parse(init!.body as string);
    return Promise.resolve(
      new Response(JSON.stringify({ encoded_jit_config: "blob" }), {
        status: 201,
      }),
    );
  };
  await generateJitConfig(
    { fetchImpl },
    "ghs_token",
    "iumalabs",
    "example-web",
    ["self-hosted", "docker"],
    "shared-runner-example-web-7",
    1,
    "/tmp/github-runners-work/shared-runner-example-web-7",
  );
  assertEquals(
    (calledBody as { work_folder: string }).work_folder,
    "/tmp/github-runners-work/shared-runner-example-web-7",
  );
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
