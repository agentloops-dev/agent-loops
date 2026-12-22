// Project Settings and Folder Settings (#3280): a default is kept as no value, as the window keeps it.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const p = await load("src/model/projectSettings.ts");

test("project settings: a limit at its default leaves .agents/folder.json", () => {
  assert.deepEqual(p.withLimit({ queued: 8, agentsMayArchive: false }, "queued", 5, 5), { agentsMayArchive: false });
  assert.deepEqual(p.withLimit(undefined, "queued", 8, 5), { queued: 8 });
  assert.deepEqual(p.withLimit({ continueWhenBack: true }, "continueWhenBack", undefined, undefined), {});
});

test("project settings shows the effective total and its policy source", () => {
  const folder = { helperLimits: { running: 10, queued: 5 } };
  const defaults = { folder };
  assert.equal(p.helpersNow(defaults), "5 in total");
  assert.equal(p.sessionLimitSource(defaults), "Default limit.");

  const capped = {
    folder: { helperLimits: { notArchived: 40 } },
    effectiveHelperTotal: 12,
    helperLimitsSetBy: { by: "you" },
  };
  assert.equal(p.helpersNow(capped), "12 in total");
  assert.equal(p.sessionLimitSource(capped), "Set by you.");
  assert.equal(p.helpersNow({ ...capped, effectiveHelperTotal: undefined }), "Total unavailable");

  const shared = { ...capped, projectLimits: { working: 3, total: 25, pending: 20 } };
  assert.equal(p.helpersNow(shared), "25 in total");
  assert.equal(p.sessionLimitSource(shared), "Set by the project.");
});

test("project settings: the disk menus offer a number set by hand", () => {
  assert.deepEqual(p.diskChoices([5, 10, 20], 15), [5, 10, 15, 20]);
  assert.deepEqual(p.withDiskLine({ lowPercent: 50 }, "lowPercent", 20, 20), {});
  assert.deepEqual(p.withDiskLine(undefined, "criticalPercent", 5, 1), { criticalPercent: 5 });
});

test("project settings: the folder that keeps them is named", () => {
  assert.equal(p.folderPathOf("file:///Users/a/My%20Repo/"), "/Users/a/My Repo");
  assert.match(p.writtenIn("/Users/a/Agents", "This Mac"), /^Written in \/Users\/a\/Agents on This Mac\. Commit \.agents/);
});

test("project settings: Folder Settings has Not Committed, and Remove from Project… says what happens", () => {
  assert.deepEqual(p.folderPanes.map((x) => x.id), ["general", "diskSpace", "notCommitted"]);
  assert.match(p.removeQuestion("/Users/a/Agents"), /^Remove \/Users\/a\/Agents from this project\?\n\nIt gets a project of its own, named after it\./);
});

test("project settings: the folder's own project takes a free name", () => {
  assert.equal(p.freeProjectName("shop", [{ name: "Agents" }]), "shop");
  assert.equal(p.freeProjectName("shop", [{ name: "Shop" }, { name: "shop 2" }]), "shop 3");
  assert.equal(p.freeProjectName("  ", []), "Project");
});

test("Autopilot starts from Work and asks once when turned on", async () => {
  assert.ok(p.projectPanes.every((x) => x.id !== "autopilot"));
  const a = await load("src/model/autopilotSettings.ts");
  assert.deepEqual(a.autopilotLevels.map((l) => l.title), ["Urgent", "High", "Medium", "None", "Low", "Lowest"]);
  assert.deepEqual(a.autopilotLevels.map((l) => a.startsLine(l.mode)), [
    "Starts Urgent work", "Starts High and Urgent work", "Starts Medium, High and Urgent work",
    "Starts Medium, High and Urgent work", "Starts all work with a priority except Lowest", "Starts all work with a priority",
  ]);
  assert.equal(a.startsLine("off"), "Starts nothing");
  assert.equal(a.modeTitle("off"), "Off");
  assert.equal(a.modeTitle("high"), "On, High and above");
  assert.equal(a.modeTitle("lowest"), "On, all work");
  assert.equal(a.modeTitle("on"), "On, all work");
  assert.equal(a.levelIndex("on"), 5);
  assert.equal(a.levelIndex("urgent"), 0);
  assert.equal(a.needsConfirm("off", "on"), true);
  assert.equal(a.needsConfirm("off", "high"), true);
  assert.equal(a.needsConfirm("high", "on"), false);
  assert.equal(a.needsConfirm("on", "off"), false);
  const row = (state) => ({ ref: "#1", kind: "lane", state, reason: "", since: 0 });
  const now = (100 + 978_307_200) * 1000 + 120_000;
  assert.equal(a.lastRunLine({ mode: "lowest", lastRunAt: 100, rows: [row("started"), row("waiting"), row("waiting")] }, now),
    "Last run 2 min ago · 1 started, 2 waiting");
  assert.equal(a.lastRunLine({ mode: "lowest", rows: [] }, now), a.autopilotWords.never);
});
