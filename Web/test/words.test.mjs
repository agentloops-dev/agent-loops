// Background words and labels, as Swift has them (research R7).
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";
import { cases } from "./fixtures.mjs";

const background = await load("src/model/background.ts");
const labels = await load("src/model/labels.ts");

test("background transcript lines include starts, subagents and failure tint wording", () => {
  const item = { id: "work", kind: "task", name: "Build", state: "running", canStop: true, isStopping: false, startedAt: 0 };
  assert.equal(background.backgroundEntryLine(item), "Started “Build” in the background");
  assert.equal(background.backgroundEntryLine({ ...item, kind: "subagent", state: "paused" }), "Started subagent “Build” in the background");
  assert.equal(background.backgroundEntryLine({ ...item, state: "failed" }), "Task “Build” failed");
});

test("a subagent's steps say how it runs or ended, and why none are shown (#544)", () => {
  const item = { id: "sub", kind: "subagent", name: "Explore", state: "running", canStop: false, isStopping: false, startedAt: 0 };
  assert.equal(background.subagentStatus(item, 65), "Subagent · running 1:05 · stops with the agent");
  assert.equal(background.subagentStatus({ ...item, state: "completed", endedAt: 7 }, 65), "Subagent “Explore” finished · 0:07");
  assert.match(background.subagentNoSteps(item), /Nothing yet/);
  assert.match(background.subagentNoSteps({ ...item, state: "failed" }), /further back/);
});

const sandboxWords = await load("src/model/sandboxWords.ts");

test("sandbox failure card explains the recovery and preserves the two choices", () => {
  const record = { runtimeID: "codex", detail: "sandbox unavailable", hang: false, recoveryOffered: true, completedToolCalls: 2 };
  const card = sandboxWords.sandboxCard(record);
  assert.equal(card.title, "Codex’s sandbox could not start");
  assert.match(card.body, /could not isolate commands/);
  assert.match(card.offer, /Full access/);
  assert.match(card.offer, /asks it to carry on/);
  assert.equal(sandboxWords.keepStopped, "Keep stopped");
  assert.equal(sandboxWords.continueWithout, "Continue without sandbox");
});

const sessionSearch = await load("src/model/sessionSearch.ts");

test("issue search uses refs and Lineage, and label syntax matches as text", () => {
  const agent = { id: "a", title: "Fix the parser", labels: [{ value: "#12" }, { value: "bug" }] };
  const issue = sessionSearch.parseQuery("issue:#12 parser");
  assert.deepEqual(issue, { issue: 12, text: "parser" });
  assert.equal(sessionSearch.queryMatches(issue, agent), false);
  assert.equal(sessionSearch.queryMatches(issue, {
    ...agent,
    worksOn: [{ ref: { key: { itemKind: "issue", itemID: "12" } } }],
  }), true);
  assert.equal(sessionSearch.queryMatches({ ...issue, onIssue: { a: {} } }, agent), true);

  const words = sessionSearch.parseQuery("label:bug");
  assert.deepEqual(words, { issue: null, text: "label:bug" });
  assert.equal(sessionSearch.queryMatches(words, agent), false);
  assert.equal(sessionSearch.queryMatches(words, { ...agent, title: "Explain label:bug" }), true);
});

for (const { name, input, expected } of cases("labels/kind.json")) {
  test(`label kind: ${name}`, () => {
    assert.equal(labels.labelKind(input), expected);
  });
}

// Who is asking at the head of a card (#121), as AgentsModel.askerLine says it.
const asker = await load("src/model/asker.ts");

for (const { name, input, expected } of cases("asker/line.json")) {
  test(`asker: ${name}`, () => {
    assert.equal(asker.askerFor(input.agents, input.agentID, (id) => input.runtimes[id], input.subagent ?? undefined), expected);
  });
}

for (const { name, input, expected } of cases("asker/from.json")) {
  test(`from: ${name}`, () => {
    assert.equal(asker.fromLine(input.agents, input.sender ?? undefined), expected);
  });
}

const disk = await load("src/model/disk.ts");

for (const { name, input, expected } of cases("disk/lines.json")) {
  test(`disk: ${name}`, () => {
    assert.equal(disk.diskLine(input), expected);
  });
}
