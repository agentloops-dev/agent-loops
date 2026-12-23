// One project at a time (#8961): the picked project's ID on each project-scoped call, as ProjectPick in AgentsKit.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const p = await load("src/model/projectPick.ts");

const placed = (host, folder, project) => ({ host: { id: host }, folder: { name: folder, folder: { folder: `/${folder}` }, ...(project ? { project } : {}) } });

test("projectPick: a project-scoped call gets the project, others and named ones keep theirs", () => {
  assert.deepEqual(p.withProject("agents/list", { lean: true }, "p-a"), { lean: true, project: "p-a" });
  assert.deepEqual(p.withProject("agents/prompt", { agentID: "x", project: "p-b" }, "p-a"), { agentID: "x", project: "p-b" });
  assert.deepEqual(p.withProject("machines/list", {}, "p-a"), {});
  assert.deepEqual(p.withProject("agents/list", { lean: true }, undefined), { lean: true });
});

test("projectPick: a folder's own project and the whole folder list are never filled", () => {
  assert.deepEqual(p.withProject("folders/add", { folder: "/x" }, "p-a"), { folder: "/x" });
  assert.deepEqual(p.withProject("folders/setProject", { folder: "/x", project: "p-b" }, "p-a"), { folder: "/x", project: "p-b" });
  assert.deepEqual(p.withProject("folders/list", { includeArchived: true }, "p-a"), { includeArchived: true });
});

test("projectPick: a folder in no project is never sent as a project", () => {
  assert.equal(p.wireProject("folder:mac|/x"), undefined);
  assert.equal(p.wireProject("p-a"), "p-a");
  assert.equal(p.wireProject(undefined), undefined);
});

test("projectPick: settled once: the pick, else the one named, else the newest session's project, else the first", () => {
  const ids = ["p-a", "p-b", "folder:mac|/lone"];
  const never = () => { throw new Error("newest is read only when no project is named"); };
  assert.equal(p.settleProject(ids, "p-b", "p-a", never), "p-b");
  assert.equal(p.settleProject(ids, "p-gone", "p-a", never), "p-a");
  assert.equal(p.settleProject(ids, undefined, "p-b", never), "p-b");
  assert.equal(p.settleProject(ids, undefined, undefined, () => "p-b"), "p-b");
  assert.equal(p.settleProject(ids, undefined, "p-gone", () => "p-gone"), "p-a");
  assert.equal(p.settleProject([], "p-b", undefined, () => undefined), undefined);
});

test("projectPick: the newest project is that of the folder with the newest activity", () => {
  const row = (name, project, at) => ({ ...placed("mac", name, project), folder: { ...placed("mac", name, project).folder, lastActivityAt: at } });
  assert.equal(p.newestProject([row("a", "p-a", 1), row("b", "p-b", 3), row("c", "p-a", 2)]), "p-b");
  assert.equal(p.newestProject([]), undefined);
});

test("projectPick: a folder is shown only in its own project", () => {
  assert.equal(p.inProject("mac", placed("mac", "a", "p-a").folder, "p-a"), true);
  assert.equal(p.inProject("mac", placed("mac", "b", "p-b").folder, "p-a"), false);
  assert.equal(p.inProject("mac", placed("mac", "lone").folder, "folder:mac|/lone"), true);
  assert.equal(p.inProject("mac", placed("mac", "b", "p-b").folder, undefined), true);
});
