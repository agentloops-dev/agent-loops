// Marking a region of an attached picture (#8797): the region, the caption and the sizes, by
// the Mac's rules (App/Tests/PictureMarkTests.swift).
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const m = await load("src/model/pictureMark.ts");

test("a drag gives a region in the picture's unit space, whichever way it went", () => {
  const down = m.dragRegion({ x: 20, y: 10 }, { x: 120, y: 60 }, 200, 100);
  assert.deepEqual(down, { x: 0.1, y: 0.1, width: 0.5, height: 0.5 });
  assert.deepEqual(m.dragRegion({ x: 120, y: 60 }, { x: 20, y: 10 }, 200, 100), down);
});

test("a region stays inside the picture, and a click is not a region", () => {
  assert.deepEqual(m.dragRegion({ x: 100, y: 50 }, { x: 400, y: -30 }, 200, 100), { x: 0.5, y: 0, width: 0.5, height: 0.5 });
  assert.equal(m.dragRegion({ x: 50, y: 50 }, { x: 51, y: 50 }, 200, 100), null);
  assert.equal(m.dragRegion({ x: 0, y: 0 }, { x: 10, y: 10 }, 0, 0), null);
});

test("the caption says the note in one line, and an empty note has none", () => {
  assert.equal(m.caption("  the button\n is cut "), "Marked region: the button is cut");
  assert.equal(m.caption(" \n"), null);
});

test("the marks follow the picture's size, within limits", () => {
  assert.deepEqual(m.metrics(200, 100), { stroke: 3, font: 14, padding: 8 });
  assert.deepEqual(m.metrics(1500, 1000), { stroke: 6, font: 30, padding: 18 });
  assert.deepEqual(m.metrics(4000, 3000), { stroke: 16, font: 36, padding: 22 });
});

test("a caption wraps at the picture's width, and a long word has its own line", () => {
  const measure = (line) => line.length * 10;
  assert.deepEqual(m.wrap("Marked region: the button is cut", 150, measure), ["Marked region:", "the button is", "cut"]);
  assert.deepEqual(m.wrap("a supercalifragilistic b", 100, measure), ["a", "supercalifragilistic", "b"]);
  assert.deepEqual(m.wrap("short", 100, measure), ["short"]);
});

test("something that is not a picture is not marked", async () => {
  const text = { id: "A", displayName: "x.txt", block: { type: "resource", resource: { uri: "browser:x.txt", text: "x" } } };
  assert.equal(await m.marked(text, { region: { x: 0, y: 0, width: 1, height: 1 }, note: "" }, {}), null);
});
