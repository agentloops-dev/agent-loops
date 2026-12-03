// A page's reads wait for the link (#7056, epic #8139): a new tab that read before its link was open, or before this
// browser was in its lock, read nothing and stayed empty. store.readsUp is null until the link opens, and changes each
// time it opens again or the lock changes, so a page reads then; a read again keeps what the page shows.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const { Store, keepsShown, readsKey } = await load("test/linkReads.ts");

test("the key is null while the link is not open, and new at each opening and each place in the lock", () => {
  assert.equal(readsKey(false, 0, "unknown"), null);
  assert.equal(readsKey(false, 3, "member"), null);
  const first = readsKey(true, 1, "unknown");
  assert.notEqual(first, null);
  assert.notEqual(readsKey(true, 1, "member"), first, "in the lock: read again");
  assert.notEqual(readsKey(true, 2, "unknown"), first, "opened again: read again");
});

test("a read again for the same ask keeps what is shown; another ask clears it", () => {
  assert.equal(keepsShown("mac|0", "mac|0"), true);
  assert.equal(keepsShown("mac|0", "mac,box|0"), false);
  assert.equal(keepsShown(null, "mac|0"), false, "a page's first read shows placeholders");
});

test("store.readsUp follows the link: null at first, then a key, a new one after a drop and a reopening", () => {
  const listeners = [];
  const link = {
    state: { kind: "connecting" },
    notify: () => {}, onNotification: () => {}, onState: (l) => { listeners.push(l); return () => {}; },
    call: async () => { throw new Error("down"); },
  };
  const store = new Store(link);
  const to = (kind) => { link.state = { kind }; for (const l of listeners) l(link.state); };
  assert.equal(store.readsUp.value, null, "a new tab: its link is not open yet");
  to("open");
  const first = store.readsUp.value;
  assert.notEqual(first, null);
  to("down");
  assert.equal(store.readsUp.value, null);
  to("connecting");
  to("open");
  assert.notEqual(store.readsUp.value, null);
  assert.notEqual(store.readsUp.value, first, "a page reads again after the link came back");
  store.machineLock.device.value = { kind: "member" };
  assert.notEqual(store.readsUp.value, readsKey(true, 2, "unknown"), "in the lock: a page reads again");
});
