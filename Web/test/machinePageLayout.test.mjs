// The machine page's one layout (#8547, #8550): the web's table is the shared list in design/machine-page-layout.json,
// so the web, the Mac and the Remote cannot drift.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { load } from "./load.mjs";

const m = await load("src/model/machinePageLayout.ts");
const shared = JSON.parse(readFileSync(new URL("../../design/machine-page-layout.json", import.meta.url), "utf8"));

test("the groups and their sections are the shared list, in its order", () => {
  assert.deepEqual(m.machinePageGroups.map((g) => ({ id: g.id, sections: [...g.sections] })),
    shared.groups.map((g) => ({ id: g.id, sections: g.sections })));
});

test("Now is always open; Software and Identity & links fold when there is nothing to act on (gate 2)", () => {
  assert.deepEqual(m.machinePageGroups.map((g) => g.id), ["now", "capacity", "software", "identityLinks", "controlPlane"]);
  assert.equal(m.machinePageGroup("now").fold, "never");
  assert.equal(m.machinePageGroup("software").fold, "whenQuiet");
  assert.equal(m.machinePageGroup("identityLinks").fold, "whenQuiet");
  assert.equal(m.machinePageGroup("controlPlane").adminOnly, true);
});

test("one notice under the header: offline first, then an old Dragon Rider", () => {
  assert.equal(m.machineNotice("box", false, false), "box is offline, so it can’t say how it is doing now.");
  assert.equal(m.machineNotice("box", true, false), "Update Dragon Rider on box to see its CPU, memory and disks here.");
  assert.equal(m.machineNotice("box", true, true), null);
});

test("the folded groups' summary lines", () => {
  assert.equal(m.softwareLine(2, 14), "2 runtimes · 14 worktrees");
  assert.equal(m.softwareLine(1, null), "1 runtime");
  assert.equal(m.softwareLine(null, null), "Dragon Rider, runtimes and worktrees");
  assert.equal(m.identityLine(["linux", "gpu"], "Codespaces: my-space"), "linux, gpu · Codespaces: my-space");
  assert.equal(m.identityLine([], null), "No labels");
});
