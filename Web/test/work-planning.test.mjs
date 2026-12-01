// Work ▸ Goals and Work ▸ Lanes (#8027): what each record's row and detail say.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const { goalRecord } = await load("src/views/WorkGoalStrip.tsx");
const { laneRecord } = await load("src/views/WorkLaneBoard.tsx");
const { planningLinks } = await load("src/views/WorkPlanningSplit.tsx");

test("a goal shows its outcome, document and open issues in the order the host gave", () => {
  const issues = [{ ref: "github:issue:o/r#2", title: "Second", blockers: [] }, { ref: "github:issue:o/r#1", title: "First", blockers: [] }];
  const record = goalRecord({ ref: "g", title: "Ship", done: 1, total: 4, open: 2, blocked: 0, unresolved: 1, status: "inProgress",
    description: "People ship.", document: "## Success criteria\n\n- One.", issues });
  assert.equal(record.line, "1 of 4 done · In progress");
  assert.equal(record.description, "People ship.");
  assert.equal(record.document, "## Success criteria\n\n- One.");
  assert.deepEqual(record.issues.map((i) => i.title), ["Second", "First"]);
  assert.equal(record.note, "1 issue not yet read");
});

test("a goal from an older host has no issues, and the page says so", () => {
  const record = goalRecord({ ref: "g", title: "Ship", done: 0, total: 0, open: 0, blocked: 0, unresolved: 0, status: "noIssues" });
  assert.deepEqual(record.issues, []);
  assert.equal(record.note, undefined);
});

test("a lane shows its rationale and counts its matches", () => {
  const one = laneRecord({ ref: "l", title: "Bugs", incomplete: true, description: "Fix bugs.",
    issues: [{ ref: "github:issue:o/r#3", title: "Crash", blockers: [] }] });
  assert.equal(one.line, "1 open issue");
  assert.equal(one.description, "Fix bugs.");
  assert.equal(one.note, "Results incomplete");
  assert.equal(laneRecord({ ref: "l", title: "None", incomplete: false, issues: [] }).line, "0 open issues");
});

test("a relative link in a goal's or lane's document is read against its path (#8175)", () => {
  const links = planningLinks("github:doc:example/shop#docs/goals/ship.md");
  assert.equal(links.document, "docs/goals/ship.md");
  assert.equal(planningLinks(undefined), undefined);
  assert.equal(planningLinks("github:doc:example/shop#"), undefined);
  const record = goalRecord({ ref: "g", title: "Ship", done: 0, total: 0, open: 0, blocked: 0, unresolved: 0, status: "noIssues",
    docRef: "github:doc:example/shop#docs/goals/ship.md" });
  assert.equal(record.docRef, "github:doc:example/shop#docs/goals/ship.md");
});
