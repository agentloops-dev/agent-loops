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

test("projectPick: the picked project while it has a folder, else the first in order", () => {
  const choices = p.pickChoices([placed("mac", "a", "p-a"), placed("mac", "b", "p-b"), placed("srv", "a2", "p-a"), placed("mac", "lone")]);
  assert.deepEqual(choices.map((c) => c.id), ["p-a", "p-b", "folder:mac|/lone"]);
  assert.equal(choices[0].folders.length, 2);
  assert.equal(p.shownProject(choices, "p-b"), "p-b");
  assert.equal(p.shownProject(choices, "p-gone"), "p-a");
  assert.equal(p.shownProject(choices, undefined), "p-a");
  assert.equal(p.shownProject([], "p-b"), undefined);
});

test("projectPick: a folder is shown only in its own project", () => {
  assert.equal(p.inProject("mac", placed("mac", "a", "p-a").folder, "p-a"), true);
  assert.equal(p.inProject("mac", placed("mac", "b", "p-b").folder, "p-a"), false);
  assert.equal(p.inProject("mac", placed("mac", "lone").folder, "folder:mac|/lone"), true);
  assert.equal(p.inProject("mac", placed("mac", "b", "p-b").folder, undefined), true);
});
