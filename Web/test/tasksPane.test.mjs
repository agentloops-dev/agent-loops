// The Tasks tab (#9095, the window's Tasks pane #9094): the plan in force leaves the Now card for
// the files pane, and the tab's badge says the steps left of a plan not seen there yet.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { load } from "./load.mjs";

const read = (path) => readFileSync(new URL(`../../${path}`, import.meta.url), "utf8");
const p = await load("src/model/currentPlan.ts");
const step = (content, status = "pending") => ({ content, status, priority: "medium" });
const plan = (entries, state = "current") => ({ entries, state, at: "2026-12-10T00:00:00Z" });

test("a plan not seen shows the steps left; seen, no badge", () => {
  const shown = plan([step("a", "completed"), step("b", "in_progress"), step("c")]);
  assert.equal(p.tasksBadge({ plans: [shown] }, null), "2");
  assert.equal(p.tasksBadge({ plans: [shown] }, p.planKey(shown)), null);
  assert.equal(p.planDoneWords(shown), "1 of 3 done");
});

test("a changed plan shows again, and a done plan has a check", () => {
  const before = plan([step("a", "in_progress")]);
  const after = plan([step("a", "completed")]);
  assert.equal(p.tasksBadge({ plans: [after] }, p.planKey(before)), "✓");
});

test("no plan, no badge", () => {
  assert.equal(p.tasksBadge({ plans: [] }, null), null);
  assert.equal(p.tasksBadge({ plans: [plan([step("a")], "withdrawn")] }, null), null);
});

test("the plan leaves the Now card; the pane says the window's words", () => {
  assert.doesNotMatch(read("Web/src/views/Now.tsx"), /PlanRow|planInForce/);
  const mac = read("App/Sources/Sidebar/InspectorParts.swift");
  const web = read("Web/src/views/TasksPane.tsx");
  for (const words of ["No plan", "When the agent makes a plan, its steps are listed here."]) {
    assert.ok(mac.includes(`"${words}"`) && web.includes(`"${words}"`), words);
  }
  assert.match(read("Web/src/views/FilesPane.tsx"), /\{ tab: "tasks", label: "Tasks" \}/);
});
