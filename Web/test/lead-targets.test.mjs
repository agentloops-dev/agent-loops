// Lane and issue leads on the web page (#8106, the approved UX of #7948): the card's states and words, a member's
// issue lead, and the members that left a lane.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const m = await load("src/model/leadTargets.ts");
const lead = (state, ref = "github:lane:acme/app#delivery", kind = "lane") =>
  ({ target: { kind, ref }, session: "A1", machine: "m1", state, version: 1, updatedAt: 0 });

test("a card shows no lead, a lead, or an ended lead as none", () => {
  assert.deepEqual(m.readState(undefined), { kind: "none" });
  assert.deepEqual(m.readState(lead("ended")), { kind: "none" });
  assert.equal(m.readState(lead("active")).kind, "lead");
  assert.equal(m.startWords("lane"), "Start lane lead");
  assert.equal(m.openWords("issue"), "Open issue lead");
  assert.equal(m.noLeadWords("lane"), "No lane lead");
});

test("a start gives the lead, or puts the old state back with the reason", () => {
  const queued = lead("queued");
  assert.deepEqual(m.startAnswered({ lead: queued, started: true }, undefined), { kind: "lead", lead: queued });
  const failed = m.startAnswered({ refusal: { code: "unavailable", message: "Mac Studio is offline." } }, undefined);
  assert.equal(failed.kind, "failed");
  assert.equal(m.failedWords(failed.problem), "Could not start the lead. Mac Studio is offline.");
  const before = lead("active");
  assert.equal(m.startFailed("The link closed.", before).before, before);
});

test("a queued lead waits for a place; an active one says its machine and state", () => {
  assert.equal(m.leadLine(lead("pending"), "Mac Studio", undefined), "Queued · Waiting for a place");
  assert.equal(m.leadLine(lead("active"), "Mac Studio", "running"), "Session on Mac Studio · working");
  assert.equal(m.leadLine(lead("active"), undefined, undefined), "Session on another machine");
  assert.equal(m.memberLeadWords(undefined), "No issue lead");
  assert.equal(m.memberLeadWords(lead("queued")), "Queued · Waiting for a place");
});

test("Last update, and Refreshing while a read is out", () => {
  const now = Date.UTC(2026, 11, 3, 12);
  assert.equal(m.updateWords(false, now - 10_000, now), "Last update just now");
  assert.equal(m.updateWords(true, now - 120_000, now), "Refreshing · Last update 2 min ago");
  assert.equal(m.updateWords(true, undefined, now), "Refreshing");
  assert.equal(m.updateWords(false, undefined, now), undefined);
});

test("a member that left with an issue lead is named; one with none, or still a member, is not", () => {
  const issueLead = lead("active", "github:issue:acme/app#2", "issue");
  const before = [{ ref: "github:issue:acme/app#1", title: "One" }, { ref: "github:issue:acme/app#2", title: "Find the issue behind a session", lead: issueLead },
    { ref: "github:issue:acme/app#3", title: "Three", lead: lead("ended", "github:issue:acme/app#3", "issue") }];
  const left = m.leftMembers(before, [{ ref: "github:issue:acme/app#4", title: "Four", blockers: [] }]);
  assert.deepEqual(left.map((member) => member.ref), ["github:issue:acme/app#2"]);
  assert.equal(m.leftWords(left[0]), "“Find the issue behind a session” left this lane.");
});

test("a request ID is an upper-case UUID", () => {
  assert.match(m.newRequestId(), /^[0-9A-F]{8}-[0-9A-F]{4}-4[0-9A-F]{3}-[89AB][0-9A-F]{3}-[0-9A-F]{12}$/);
});
