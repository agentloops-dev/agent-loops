// The person's feature flags (#6254): kept on the Mac as flag:<name>, off when absent, one list from
// Packages/Wire, and the same words as the window's section.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { load } from "./load.mjs";

test("a flag is on only when the Mac says the person turned it on, and a change keeps only what differs (#6254)", async () => {
  const m = await load("test/preferences-entry.ts");
  const sent = [];
  m.sendPreferencesWith((changes) => sent.push(changes));
  m.preferencesSaid({});
  assert.equal(m.flagKey("session-summary"), "flag:session-summary");
  assert.equal(m.flagOn("session-summary"), false, "off when absent");
  m.preferencesSaid({ "flag:session-summary": true });
  assert.equal(m.flagOn("session-summary"), true);
  m.setFlag("session-summary", false);
  assert.equal(m.flagOn("session-summary"), false, "drawn at once");
  // A capability's toggle (#6052) is on by default: only an off is kept.
  assert.equal(m.flagOn("chat.branch", true), true);
  m.setFlag("chat.branch", false, true);
  m.setFlag("chat.branch", true, true);
  assert.deepEqual(sent, [{ "flag:session-summary": null }, { "flag:chat:branch": false }, { "flag:chat:branch": null }]);
  m.sendPreferencesWith(null);
});

test("the page's flags are Packages/Wire's (#6254); Features draws them (#6604)", async () => {
  const { featureFlags } = await load("src/protocol/flags.generated.ts");
  const wire = JSON.parse(readFileSync(new URL("../../Packages/Wire/feature-flags.json", import.meta.url), "utf8"));
  assert.deepEqual(featureFlags, wire.flags);
});

test("a flag is as this browser heard it last until the Mac says (#6572)", async () => {
  const kept = new Map([["featureFlags", JSON.stringify({ "flag:session-summary": true })]]);
  const before = globalThis.localStorage;
  Object.defineProperty(globalThis, "localStorage", { configurable: true, writable: true,
    value: { getItem: (k) => kept.get(k) ?? null, setItem: (k, v) => kept.set(k, v) } });
  try {
    const m = await load("test/flagcopy-entry.ts");
    assert.equal(m.flagOn("session-summary"), true, "the copy, before the Mac is heard");
    assert.equal(m.flagOn("machine-images"), false);
    m.preferencesSaid({ "flag:machine-images": true, startRuntimeID: "x" });
    assert.equal(m.flagOn("session-summary"), false, "what the Mac says wins");
    assert.deepEqual(JSON.parse(kept.get("featureFlags")), { "flag:machine-images": true });
  } finally {
    Object.defineProperty(globalThis, "localStorage", { configurable: true, writable: true, value: before });
  }
});
