// Work ▸ Goals and Work ▸ Lanes (#8027): what each record's row and detail say.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const { goalRecord } = await load("src/views/WorkGoalStrip.tsx");
const { laneRecord, readLaneItem, rememberLeads } = await load("src/views/WorkLaneBoard.tsx");
const { planningLinks } = await load("src/views/WorkPlanningSplit.tsx");

test("a goal shows its outcome, document and open issues in the order the host gave", () => {
  const issues = [{ ref: "github:issue:o/r#2", title: "Second", blockers: [] }, { ref: "github:issue:o/r#1", title: "First", blockers: [] }];
  const record = goalRecord({ ref: "g", title: "Ship", done: 1, total: 4, open: 2, blocked: 0, unresolved: 1, status: "inProgress",
    description: "People ship.", document: "## Success criteria\n\n- One.", issues });
  assert.equal(record.line, undefined);
  assert.equal(goalRecord({ ...record, readyCount: 2 }).line, "2 issues ready");
  assert.equal(record.description, "People ship.");
  assert.equal(record.document, "## Success criteria\n\n- One.");
  assert.deepEqual(record.issues.map((i) => i.title), ["Second", "First"]);
  assert.equal(record.note, "1 issue not yet read");
});

test("a goal from an older host has no issues, and the page says so", () => {
  const record = goalRecord({ ref: "g", title: "Ship", done: 0, total: 0, open: 0, blocked: 0, unresolved: 0, status: "noIssues" });
  assert.equal(record.line, undefined);
  assert.deepEqual(record.issues, []);
  assert.equal(record.note, undefined);
});

test("a lane shows its rationale and counts its matches", () => {
  const one = laneRecord({ ref: "l", title: "Bugs", incomplete: true, description: "Fix bugs.",
    issues: [{ ref: "github:issue:o/r#3", title: "Crash", blockers: [] }] });
  assert.equal(one.line, undefined);
  assert.equal(one.description, "Fix bugs.");
  assert.equal(one.note, "Results incomplete");
  assert.equal(laneRecord({ ref: "l", title: "Bugs", incomplete: false, readyCount: 1, issues: one.issues }).line, "1 issue ready");
  assert.equal(laneRecord({ ref: "l", title: "None", incomplete: false, readyCount: 0, issues: [] }).line, "0 issues ready");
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

test("a paged lane names departed issues with leads and clears the note when they return", () => {
  const issue = { ref: "github:issue:o/r#1", title: "First", lead: { state: "active" } };
  const later = { ref: "github:issue:o/r#51", title: "Later", lead: { state: "queued" } };
  const noLead = { ref: "github:issue:o/r#52", title: "No lead" };
  const lane = { ref: "l", issues: [issue], page: { total: 100 } };
  const first = readLaneItem(lane, "host");
  rememberLeads(first.tracked, [later, noLead]);
  assert.deepEqual([...first.tracked.keys()], [issue.ref, later.ref]);

  const moved = readLaneItem({ ...lane, issues: [], missingMembers: [] }, "host", false, first);
  assert.deepEqual(moved.left, []);
  const departed = readLaneItem({ ...lane, issues: [], missingMembers: [issue.ref, later.ref] }, "host", false, moved);
  assert.deepEqual(departed.left.map((member) => member.title), ["First", "Later"]);
  const returned = readLaneItem({ ...lane, issues: [], missingMembers: [issue.ref] }, "host", false, departed);
  assert.deepEqual(returned.left.map((member) => member.ref), [issue.ref]);
});

test("New goal or New lane starts in the project's folder on the first machine that has one (#9101)", async () => {
  const { planningFolder, planningStartPrompt } = await load("src/model/work.ts");
  const project = { id: "project:1", name: "Shop", folders: new Set(["mac|/Users/alex/Shop", "studio|/Users/alex/Builds/Shop"]) };
  assert.deepEqual(planningFolder(project, [{ id: "mac" }, { id: "studio" }]), { host: "mac", folder: "/Users/alex/Shop" });
  assert.deepEqual(planningFolder(project, [{ id: "studio" }]), { host: "studio", folder: "/Users/alex/Builds/Shop" });
  assert.deepEqual(planningFolder(project, [{ id: "studio" }, { id: "mac" }]), { host: "studio", folder: "/Users/alex/Builds/Shop" });
  assert.equal(planningFolder(project, [{ id: "laptop" }]), undefined);
  assert.equal(planningFolder({ ...project, folders: new Set(["/Users/alex/Shop"]) }, [{ id: "mac" }]), undefined);

  const goal = planningStartPrompt("goals");
  assert.match(goal, /docs\/goals\//);
  assert.match(goal, /type: goal/);
  assert.match(goal, /## Intended outcome/);
  assert.match(goal, /## Success criteria/);
  assert.doesNotMatch(goal, /forge: github/);
  const lane = planningStartPrompt("lanes");
  assert.match(lane, /docs\/lanes\//);
  assert.match(lane, /type: lane/);
  assert.match(lane, /forge: github/);
  assert.match(lane, /order: forge-next/);
  assert.match(lane, /## Rationale/);
});

test("the Mac's lane link opens the lane in the Mac window's project (#7949)", async () => {
  const { askedProject } = await load("src/views/WorkPlanningPage.tsx");
  const { parseRoute } = await load("src/route.ts");
  const r = parseRoute("#/work/lanes/github%3Alane%3Aexample%2Fshop%23checkout?project=folder%3Amac%7C%2Ftmp%2Fshop");
  assert.equal(r.item, "github:lane:example/shop#checkout");
  assert.equal(askedProject(r, "lanes"), "folder:mac|/tmp/shop");
  assert.equal(askedProject(r, "goals"), undefined);
  assert.equal(askedProject(parseRoute("#/work/lanes/x"), "lanes"), undefined);
  assert.deepEqual(parseRoute("#/work/issue/github%3Aexample%2Fshop%2312"), { nav: "work", section: "issue", item: "github:example/shop#12" });
});
