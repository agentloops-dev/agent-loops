// The sidebar row's time and the chat's "Last activity" read one moment (#8545).
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { load } from "./load.mjs";

const { lastActivity, shortAgo } = await load("src/model/activity.ts");

test("lastActivity is the agent's own last activity", () => {
  // Wire dates are seconds since 2001-01-01.
  assert.equal(lastActivity({ lastActivityAt: 0 }).toISOString(), "2001-01-01T00:00:00.000Z");
  assert.equal(shortAgo(lastActivity({ lastActivityAt: 0 }), new Date("2001-01-01T00:12:00Z")), "12m");
});

test("the row and the chat's quiet line both read lastActivity (#8545)", () => {
  const row = readFileSync(new URL("../src/views/SessionRow.tsx", import.meta.url), "utf8");
  const chat = readFileSync(new URL("../src/views/Chat.tsx", import.meta.url), "utf8");
  assert.match(row, /const activity = lastActivity\(agent\);/);
  assert.match(chat, /<QuietLine since=\{lastActivity\(agent\)\}/);
});
