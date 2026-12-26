// One range for every report (#10522): month with none kept, a choice on one report is another's, and it stays after a reload.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

function memory() {
  const kept = new Map();
  return { getItem: (k) => kept.get(k) ?? null, setItem: (k, v) => { kept.set(k, String(v)); }, kept };
}

/** The modules as a page loads them, on this storage. */
async function page(storage) {
  globalThis.window = { localStorage: storage };
  try {
    return {
      range: await load("src/model/reportRange.ts"),
      builds: await load("src/model/builds.ts"),
      deploys: await load("src/model/deploys.ts"),
    };
  } finally {
    delete globalThis.window;
  }
}

test("with nothing kept, every report opens on month", async () => {
  const { range, builds, deploys } = await page(memory());
  assert.equal(range.reportRange.value, "month");
  assert.equal(builds.parseBuildsQuery("", range.reportRange.value).range, "month");
  assert.equal(deploys.parseDeploysQuery("", range.reportRange.value).range, "month");
  assert.equal(range.readRange(undefined), "month");
  assert.equal(range.readRange({ getItem: () => "fortnight" }), "month");
});

test("a range chosen on one report is the range of another", async () => {
  const storage = memory();
  const { range, builds, deploys } = await page(storage);
  range.chooseRange("week", storage);
  assert.equal(range.reportRange.value, "week");
  assert.equal(builds.parseBuildsQuery("repo=github:alexec/agents", range.reportRange.value).range, "week");
  assert.equal(deploys.parseDeploysQuery("tier=all", range.reportRange.value).range, "week");
  // An address's range still wins for its page.
  assert.equal(builds.parseBuildsQuery("range=threeMonths", range.reportRange.value).range, "threeMonths");
});

test("the kept range stays after a reload", async () => {
  const storage = memory();
  const first = await page(storage);
  first.range.chooseRange("threeMonths", storage);
  assert.equal(storage.kept.get("agents.reports.range"), "threeMonths");
  const again = await page(storage);
  assert.equal(again.range.reportRange.value, "threeMonths");
});

test("a page with no day opens a kept day on month", async () => {
  const storage = memory();
  const { range, deploys } = await page(storage);
  range.chooseRange("day", storage);
  assert.equal(deploys.parseDeploysQuery("", range.reportRange.value).range, "month");
  assert.equal(range.rangeOffered("day", ["week", "month", "threeMonths"]), "month");
  assert.equal(range.rangeOffered("week", ["week", "month", "threeMonths"]), "week");
});
