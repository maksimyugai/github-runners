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
