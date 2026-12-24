// Group sessions by None, Project, Machine or State (#10375), as the Mac's SessionGrouping (#10374).
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

class Memory {
  items = new Map();
  getItem(key) { return this.items.get(key) ?? null; }
  setItem(key, value) { this.items.set(key, String(value)); }
}

const agent = (id, state, extra = {}) => ({ id, state, ...extra });
const names = { project: (a) => a.project ?? "", machine: (a) => a.machine ?? "" };

test("None gives no group; State is in its fixed order, with queued Waiting and crashes Failed", async () => {
  const { groupRows, stateGroup } = await load("src/model/sessionGrouping.ts");
  const rows = [
    agent("a", "stopped", { endedReason: "processDied" }), agent("b", "finished"), agent("c", "queued"),
    agent("d", "running"), agent("e", "waitingOnUser"), agent("f", "stopped", { endedReason: "cancelled" }),
  ].map((a) => ({ agent: a, depth: 0 }));
  assert.deepEqual(groupRows(rows, "none", names), []);
  const groups = groupRows(rows, "state", names);
  assert.deepEqual(groups.map((g) => g.title), ["Needs you", "Working", "Waiting", "Done", "Failed"]);
  assert.deepEqual(groups[3].rows.map((r) => r.agent.id), ["b", "f"], "rows keep their order");
  assert.equal(stateGroup(agent("x", "archived")), "Done");
});

test("Project groups sort by name and a top keeps its tree", async () => {
  const { groupRows } = await load("src/model/sessionGrouping.ts");
  const rows = [
    { agent: agent("1", "running", { project: "b" }), depth: 0 }, { agent: agent("2", "running", { project: "a" }), depth: 1 },
    { agent: agent("3", "running", { project: "a" }), depth: 0 },
  ];
  const groups = groupRows(rows, "project", names);
  assert.deepEqual(groups.map((g) => [g.title, g.rows.map((r) => r.agent.id)]), [["a", ["3"]], ["b", ["1", "2"]]]);
});

test("the choice and the folds are kept, per grouping", async () => {
  const { SessionGroupingStore } = await load("src/model/sessionGrouping.ts");
  const storage = new Memory();
  const first = new SessionGroupingStore(storage);
  assert.equal(first.grouping.value, "none");
  first.setGrouping("project");
  first.setOpen("recent", "Agents", false);
  const next = new SessionGroupingStore(storage);
  assert.equal(next.grouping.value, "project");
  assert.equal(next.isOpen("recent", "Agents"), false);
  assert.equal(next.isOpen("pinned", "Agents"), true);
  next.setGrouping("machine");
  assert.equal(next.isOpen("recent", "Agents"), true, "a fold of a project is not a fold of a machine");
});
