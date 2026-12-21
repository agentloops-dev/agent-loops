import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const followon = await load("src/model/followon.ts");

const s = (commits, repo = "github:alexec/agents") => ({ commits, repo });

function history() {
  return {
    now: "2026-10-12T16",
    hours: { "2026-10-12T09": { samples: [s(0), s(3)] } },
    days: {
      "2026-10-12": { samples: [s(0), s(3)] },
      "2026-10-10": { samples: [s(1, "github:alexec/site"), s(0), s(5), s(2)] },
    },
  };
}

test("W takes the mean, P50, P85 and P95 and splits the PRs by commit count", () => {
  const chart = followon.followOnChart(history(), "W");
  assert.equal(chart.bars.length, 7);
  assert.equal(chart.bars[6].value, 1.5);
  assert.equal(chart.bars[6].count, 2);
  assert.equal(chart.bars[4].value, 2);
  assert.equal(chart.count, 6);
  assert.equal(chart.mean, 11 / 6);
  assert.equal(chart.p50, 1.5);
  assert.equal(chart.p85, 3.5);
  assert.deepEqual(chart.split.map((x) => x.count), [2, 1, 1, 1, 1]);
  assert.equal(followon.followOnHeadlineWords(chart, null), "1.83");
  assert.equal(followon.percentilesWords(chart), "P50 1.5 · P85 3.5 · P95 4.5");
});

test("a repository keeps only its own PRs", () => {
  const chart = followon.followOnChart(history(), "W", "github:alexec/site");
  assert.equal(chart.count, 1);
  assert.equal(chart.mean, 1);
  assert.deepEqual(followon.followOnRepositories(history()), ["github:alexec/agents", "github:alexec/site"].sort((a, b) => a.localeCompare(b)));
});

test("an empty range says —", () => {
  const chart = followon.followOnChart({ hours: {}, days: {}, now: "2026-10-12T16" }, "M");
  assert.equal(chart.count, 0);
  assert.equal(followon.followOnHeadlineWords(chart, null), "—");
  assert.equal(followon.followOnHeadlineWords(chart, { value: 2 }), "2");
  assert.equal(followon.percentilesWords(chart), "");
});

test("the split names read as words", () => {
  assert.deepEqual(followon.followOnChart(history(), "W").split.map(followon.splitName),
    ["No follow-on commits", "1 follow-on commit", "2 follow-on commits", "3 follow-on commits", "4 or more"]);
});
