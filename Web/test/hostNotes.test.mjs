// A list asked before the latest host note keeps that note's state (#8205).
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const { noteHost, startReplaces, mergeHostRows, hostSeq, isOlder } = await load("src/model/hostNotes.ts");

const row = (id, state, name = id) => ({ id, state, name, workspace: state === "starting" ? { phase: "provider" } : undefined });

test("a list asked before the note keeps the newer state and the list's other fields", () => {
  const notes = new Map();
  const generation = noteHost(notes, 0, "box", "online");
  const current = [{ ...row("box", "online"), workspace: undefined }];
  const stale = { ...row("box", "starting", "renamed"), setup: { steps: [], startedAt: 10 } };
  const merged = mergeHostRows([stale], current, notes, 0);
  assert.equal(generation, 1);
  assert.deepEqual(merged, [{ id: "box", state: "online", name: "renamed", workspace: undefined }]);
});

test("a removed host is left out, and one the list omits stays when the note is newer", () => {
  const notes = new Map();
  noteHost(notes, 0, "box", "removed");
  noteHost(notes, 1, "other", "online");
  const merged = mergeHostRows([row("box", "starting")], [row("box", "online"), row("other", "online")], notes, 0);
  assert.deepEqual(merged.map((r) => r.id), ["other"]);
});

test("a start asked before the note does not replace the row", () => {
  const notes = new Map();
  assert.equal(startReplaces(notes, { id: "box" }, 0), true);
  const generation = noteHost(notes, 0, "box", "online");
  assert.equal(startReplaces(notes, { id: "box" }, 0), false);
  assert.equal(startReplaces(notes, { id: "box" }, generation), true);
});

// #9035: the trace MachineRowsNotes finds. The list served with version 2 comes before note 1,
// and note 1 must not put version 1 back; MachineRowsVersion checks the rule.
const counted = (id, state, seq, seqFrom = "run") => ({ ...row(id, state), seq, seqFrom });

test("a note older than the listed row changes nothing", () => {
  const notes = new Map();
  let shown = mergeHostRows([counted("box", "online", 2)], [counted("box", "starting", 0)], notes, 0);
  assert.deepEqual(shown.map((r) => r.state), ["online"]);
  const one = hostSeq({ seq: 1, seqFrom: "run" });
  assert.equal(isOlder(one, notes.get("box").seq), true);
  assert.equal(noteHost(notes, 5, "box", "starting", one), 5);
  assert.equal(noteHost(notes, 5, "box", "online", { count: 2, from: "run" }), 6);
  // An older list after the newer note keeps the note's row.
  shown = mergeHostRows([counted("box", "starting", 1)], shown, notes, 0);
  assert.deepEqual(shown.map((r) => r.state), ["online"]);
});

test("a newer list replaces an older note heard after the ask", () => {
  const notes = new Map();
  noteHost(notes, 0, "box", "starting", { count: 1, from: "run" });
  const shown = mergeHostRows([counted("box", "online", 2)], [counted("box", "starting", 1)], notes, 0);
  assert.deepEqual(shown.map((r) => r.state), ["online"]);
});

test("counts of two runs are not compared", () => {
  const notes = new Map();
  mergeHostRows([counted("box", "online", 9, "old")], [], notes, 0);
  assert.equal(noteHost(notes, 0, "box", "starting", { count: 1, from: "new" }), 1);
  assert.equal(isOlder({ count: 9, from: "old" }, notes.get("box").seq), false);
});

test("a start older than the row does not replace it", () => {
  const notes = new Map();
  const generation = noteHost(notes, 0, "box", "online", { count: 3, from: "run" });
  assert.equal(startReplaces(notes, counted("box", "starting", 2), generation), false);
  assert.equal(startReplaces(notes, counted("box", "online", 3), 0), true);
  assert.equal(hostSeq({ seq: 1 }), undefined);
});
