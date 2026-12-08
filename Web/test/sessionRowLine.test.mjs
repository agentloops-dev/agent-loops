// A session row in the sidebar always has two lines (#8914), as SessionRowLine says on the Mac.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { load } from "./load.mjs";

const w = await load("src/model/fileToSeeWords.ts");

test("the placeholder is an en dash, as on the Mac", () => {
  assert.equal(w.sessionRowPlaceholder, "–");
});

test("a sidebar row with no line from the agent draws the placeholder, hidden from a screen reader", () => {
  const row = readFileSync(new URL("../src/views/SessionRow.tsx", import.meta.url), "utf8");
  assert.match(row, /inSidebar && !folderIsMissing\(agent\) && <span class="subtitle placeholder" aria-hidden="true">\{sessionRowPlaceholder\}<\/span>/);
});
