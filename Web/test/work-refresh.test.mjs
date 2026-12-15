import assert from "node:assert/strict";
import { test } from "node:test";
import { load } from "./load.mjs";

const { Work } = await load("src/model/store.ts");
const { movesWork, watchWorkRefresh } = await load("src/model/workRefresh.ts");

test("only new issue, Autopilot and pull request lifecycle events refresh Work", () => {
  for (const name of ["issue.closed", "autopilot.started", "pr.opened", "pr.merged", "pr.closed", "pr.reopened"]) {
    assert.equal(movesWork(name), true, name);
  }
  for (const name of ["", "issue", "issuer.closed", "autopilot", "agent.finished", "checks.passed", "pr.commented", "pr.reviewed"]) {
    assert.equal(movesWork(name), false, name);
  }
  const work = new Work();
  function hear(position, name, host = "mac") {
    work.apply("events/changed", { event: { position, name }, waiting: [] }, host);
  }
  work.apply("events/changed", { waiting: [] }, "mac");
  hear(3, "issue.closed");
  hear(3, "issue.closed");
  hear(2, "pr.closed");
  hear(4, "checks.passed");
  assert.equal(work.workChanges.value, 1);
  hear(1, "autopilot.started", "box");
  assert.equal(work.workChanges.value, 2);
});

test("Next waits 61 seconds after its last read and reads once for a burst", ({ mock }) => {
  mock.timers.enable({ apis: ["Date", "setTimeout", "setInterval"] });
  const work = new Work();
  let lastRead = Date.now();
  const reads = [];
  const stop = watchWorkRefresh(work.workChanges, () => {
    lastRead = Date.now();
    reads.push(lastRead);
  }, () => lastRead);

  try {
    work.workChanges.value++;
    mock.timers.tick(40_000);
    work.workChanges.value++;
    mock.timers.tick(20_999);
    assert.deepEqual(reads, []);
    mock.timers.tick(1);
    assert.deepEqual(reads, [61_000]);
    mock.timers.tick(70_000);
    work.workChanges.value++;
    mock.timers.tick(1_999);
    assert.deepEqual(reads, [61_000]);
    mock.timers.tick(1);
    assert.deepEqual(reads, [61_000, 133_000]);
  } finally {
    stop();
  }
});

test("Autopilot settles for two seconds and both pages fall back to a five-minute tick", ({ mock }) => {
  mock.timers.enable({ apis: ["Date", "setTimeout", "setInterval"] });
  const work = new Work();
  work.workChanges.value++;
  const next = [];
  const autopilot = [];
  const stopNext = watchWorkRefresh(work.workChanges, () => next.push(Date.now()), () => 0);
  const stopAutopilot = watchWorkRefresh(work.workChanges, () => autopilot.push(Date.now()));
  try {
    mock.timers.tick(299_999);
    assert.deepEqual(next, []);
    assert.deepEqual(autopilot, []);
    mock.timers.tick(1);
    assert.deepEqual(next, [300_000]);
    assert.deepEqual(autopilot, [300_000]);

    work.workChanges.value++;
    mock.timers.tick(1_000);
    work.workChanges.value++;
    mock.timers.tick(1_999);
    assert.deepEqual(autopilot, [300_000]);
    mock.timers.tick(1);
    assert.deepEqual(autopilot, [300_000, 303_000]);

    work.workChanges.value++;
  } finally {
    stopNext();
    stopAutopilot();
  }
  mock.timers.tick(300_000);
  assert.deepEqual(next, [300_000, 303_000]);
  assert.deepEqual(autopilot, [300_000, 303_000]);
});
