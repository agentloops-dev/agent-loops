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

// The small stores (#8377): each by the keys it owns, a key's bytes and its value's as UTF-8, and a record a key or an item.
const storage = (pairs) => ({
  length: Object.keys(pairs).length,
  key: (i) => Object.keys(pairs)[i] ?? null,
  getItem: (name) => pairs[name] ?? null,
});

test("each small store is its keys' bytes and records", async () => {
  const { measureKeyValue, keyValueStores } = await load("src/model/clientStoreReport.ts");
  const local = storage({
    "agents.sidebar.folds": JSON.stringify(["a", "b"]),
    "agents.sidebar.folded": JSON.stringify(["c"]),
    "agents-lock-pin:me": "{}",
    "agents-lock-pin.recoveryDone:me": "1",
    "pageTextZoom": "1.25",
    "someone.else": "x".repeat(100),
  });
  const session = storage({ "tableSort.agents": "{}" });
  const sizes = Object.fromEntries(measureKeyValue(keyValueStores, { local, session }).map((s) => [s.id, s]));
  assert.deepEqual(sizes["client.web-folds"], { id: "client.web-folds", bytes: 20 + 9 + 21 + 5, records: 3 });
  assert.deepEqual(sizes["client.web-lock-pins"], { id: "client.web-lock-pins", bytes: 18 + 2 + 31 + 1, records: 2 });
  assert.deepEqual(sizes["client.web-page-zoom"], { id: "client.web-page-zoom", bytes: 12 + 4, records: 1 });
  assert.deepEqual(sizes["client.web-table-sort"], { id: "client.web-table-sort", bytes: 16 + 2, records: 1 });
  assert.deepEqual(sizes["client.web-thoughts"], { id: "client.web-thoughts", bytes: 0, records: 0 });
  assert.equal(Object.values(sizes).reduce((n, s) => n + (s.bytes ?? 0), 0), 55 + 52 + 16 + 18);
});

test("a storage that is off says why", async () => {
  const { measureKeyValue } = await load("src/model/clientStoreReport.ts");
  const off = { get length() { throw new Error("denied"); }, key: () => null, getItem: () => null };
  assert.deepEqual(measureKeyValue([{ id: "client.web-thoughts", storage: "local", owns: () => true }], { local: off }),
    [{ id: "client.web-thoughts", why: "It could not be read in this browser." }]);
  assert.deepEqual(measureKeyValue([{ id: "client.web-thoughts", storage: "session", owns: () => true }], {}),
    [{ id: "client.web-thoughts", why: "It could not be read in this browser." }]);
});

test("the small stores go with the caches", async () => {
  const sent = [];
  const report = startStoreReport({}, async (stores) => { sent.push(stores); }, 1000, () => [{ id: "client.web-thoughts", bytes: 16, records: 1 }]);
  report.connected(true);
  await new Promise((r) => setTimeout(r, 10));
  assert.deepEqual(sent, [[{ id: "client.web-thoughts", bytes: 16, records: 1 }]]);
  report.stop();
});

test("each small store is a client store of the catalogue", async () => {
  const { keyValueStores } = await load("src/model/clientStoreReport.ts");
  const { readFile } = await import("node:fs/promises");
  const catalogue = JSON.parse(await readFile(new URL("../../Go/internal/storesizes/catalogue.json", import.meta.url), "utf8"));
  const web = new Set(catalogue.filter((s) => s.owner === "client" && s.id.startsWith("client.web-")).map((s) => s.id));
  for (const store of keyValueStores) assert.ok(web.has(store.id), store.id);
});
