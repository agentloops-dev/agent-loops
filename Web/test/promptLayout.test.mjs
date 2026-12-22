// The prompt's layout (#10126): one visible line keeps the actions in the row; a line break or
// words that wrap put them under the words, with hysteresis so the switch cannot loop.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const { promptStacks } = await load("src/model/promptWords.ts");

test("One line that fits stays in the row", () => {
  assert.equal(promptStacks("", 0, 400, false), false);
  assert.equal(promptStacks("Run the tests", 120, 400, false), false);
});

test("A line break stacks, wide or not", () => {
  assert.equal(promptStacks("one\ntwo", 40, 400, false), true);
  assert.equal(promptStacks("one\ntwo", 40, 400, true), true);
});

test("Words wider than the row's field stack", () => {
  assert.equal(promptStacks("long words", 401, 400, false), true);
});

test("Once stacked, back to the row only with room to spare", () => {
  assert.equal(promptStacks("long words", 395, 400, true), true);
  assert.equal(promptStacks("long words", 384, 400, true), false);
  // Not stacked, the same width stays in the row: the two answers differ only by the slack.
  assert.equal(promptStacks("long words", 395, 400, false), false);
});
