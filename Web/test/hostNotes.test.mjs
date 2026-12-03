// A list asked before the latest host note keeps that note's state (#8205).
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const { noteHost, startReplaces, mergeHostRows } = await load("src/model/hostNotes.ts");

const row = (id, state, name = id) => ({ id, state, name, workspace: state === "starting" ? { phase: "provider" } : undefined });

test("a list asked before the note keeps the newer state and the list's other fields", () => {
  const notes = new Map();
  const generation = noteHost(notes, 0, "box", "online");
  const current = [{ ...row("box", "online"), workspace: undefined }];
  const merged = mergeHostRows([row("box", "starting", "renamed")], current, notes, 0);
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
  assert.equal(startReplaces(notes, "box", 0), true);
  const generation = noteHost(notes, 0, "box", "online");
  assert.equal(startReplaces(notes, "box", 0), false);
  assert.equal(startReplaces(notes, "box", generation), true);
});
