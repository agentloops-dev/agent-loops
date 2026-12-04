// This page's own store sizes (#7204): each cache's bytes and count, sent when the page reaches the control plane, and
// again only after the cadence while it stays connected.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const { measureCaches, startStoreReport } = await load("src/model/clientStoreReport.ts");

const cache = (stats) => ({ sweep: async () => {}, forget: () => {}, stats: async () => {
  if (!stats) throw new Error("closed");
  return stats;
} });

test("each cache is its bytes and count, or why not", async () => {
  assert.deepEqual(await measureCaches({ "client.web-work-cache": cache({ count: 3, bytes: 4096 }), "client.web-local-copy": cache() }), [
    { id: "client.web-work-cache", bytes: 4096, records: 3 },
    { id: "client.web-local-copy", why: "It could not be read in this browser." },
  ]);
});

test("sent once on connecting, again on the cadence, and a refusal is no fault", async () => {
  const sent = [];
  const report = startStoreReport({ "client.web-work-cache": cache({ count: 1, bytes: 10 }) }, async (stores) => {
    sent.push(stores);
    throw new Error("an old control plane");
  }, 30);
  report.connected(true);
  report.connected(true);
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(sent.length, 1);
  await new Promise((r) => setTimeout(r, 45));
  assert.equal(sent.length, 2);
  report.connected(false);
  await new Promise((r) => setTimeout(r, 45));
  assert.equal(sent.length, 2);
  report.stop();
});
