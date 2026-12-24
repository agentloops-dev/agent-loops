// A Work row as a Mail row (#10471), as the Mac's MainWindowWorkMail.row.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const m = await load("src/model/workMail.ts");
const now = Date.parse("2026-12-24T12:00:00Z");
const row = (patch) => ({ node: { kind: "pr", ref: "github:alexec/Agents#12" }, title: "Fix `x`", state: "open", labels: [{ name: "bug" }],
  repo: "github:alexec/Agents", assignees: [], updated: (now - 3 * 3600_000) / 1000, author: "alexec", ...patch });

test("a pull request row: title, age, number · repo · labels, review and checks, orange when checks fail", () => {
  const r = m.workMailRow(row({ checks: "failing", comments: 2 }), now);
  assert.equal(r.id, "github:alexec/Agents#12");
  assert.equal(r.name, "Fix x");
  assert.match(r.trailing, /3/);
  assert.equal(r.line2, "#12 · alexec/Agents · bug");
  assert.equal(r.preview, "Checks failing · alexec · 2 comments");
  assert.equal(r.dot, "needs");
});

test("a closed row says its state, and has no dot", () => {
  const r = m.workMailRow(row({ state: "merged", checks: "passing" }), now);
  assert.equal(r.trailing, "Merged");
  assert.equal(r.dot, undefined);
});
