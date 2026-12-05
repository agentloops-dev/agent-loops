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
});

test("a member's lead opens where this page has its chat, else says where it runs and has no button (#8448)", () => {
  const issue = (state) => lead(state, "github:issue:acme/app#1", "issue");
  assert.deepEqual(m.memberLead(undefined, false, undefined), { open: false, words: "No issue lead" });
  assert.deepEqual(m.memberLead(issue("ended"), true, "Mac Studio"), { open: false, words: "No issue lead" });
  assert.deepEqual(m.memberLead(issue("active"), true, "Mac Studio"), { open: true });
  assert.deepEqual(m.memberLead(issue("active"), false, "Mac Studio"), { open: false, words: "Session on Mac Studio" });
  assert.deepEqual(m.memberLead(issue("active"), false, undefined), { open: false, words: "Session on another machine" });
  assert.deepEqual(m.memberLead(issue("queued"), true, undefined), { open: true, words: "Queued · Waiting for a place" });
  assert.deepEqual(m.memberLead(issue("queued"), false, undefined), { open: false, words: "Queued · Waiting for a place" });
});

test("a lead card names the machines that have yet to import their leads", () => {
  const name = (id) => ({ "m1": "Build Mac", "m2": "Test Mac" })[id];
  assert.equal(m.leadImportWait(undefined, name), undefined);
  assert.equal(m.leadImportWait({ cutover: true }, name), undefined);
  assert.equal(m.leadImportWait({ waitingFor: ["m1"] }, name), "Waiting for Build Mac to bring its leads in");
  assert.equal(m.leadImportWait({ cutover: false, waitingFor: ["m1", "m2"] }, name),
    "Waiting for Build Mac and Test Mac to bring their leads in");
  assert.equal(m.leadImportWait({ waitingFor: ["m3"] }, name), "Waiting for m3 to bring its leads in");
  assert.equal(m.leadImportWait({}, name), "Waiting for the project's machines to bring their leads in");
  const refused = m.startAnswered({ refusal: { code: "deferred", message: "The start waits." } }, undefined);
  assert.equal(refused.deferred, true);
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

test("Autopilot's choice and a failed change say so (#8107)", () => {
  assert.equal(m.autopilotWords, "Let Autopilot start or restart the lead");
  assert.equal(m.autopilotFailedWords("The link closed."), "Could not change Autopilot. The link closed.");
});

test("two sessions claim an issue until one is confirmed (#8107)", () => {
  assert.deepEqual(m.claimsOf(undefined), []);
  assert.deepEqual(m.claimsOf({ lead: lead("active") }), []);
  const second = { ...lead("queued"), session: "A2", machine: "m2" };
  assert.deepEqual(m.claimsOf({ lead: lead("active"), conflicts: [second] }),
    [{ session: "A1", machine: "m1", state: "active" }, { session: "A2", machine: "m2", state: "queued" }]);
  assert.deepEqual(m.claimsOf({ lead: lead("ended"), conflicts: [second] }), []);
  assert.equal(m.conflictNoticeWords, "Two existing sessions claim this issue. Starting a new lead is paused.");
  assert.equal(m.conflictChooseWords, "Choose the current lead after checking both sessions.");
  assert.equal(m.conflictReviewWords, "Review existing leads");
  assert.equal(m.confirmTitle, "Confirm the current issue lead");
  assert.equal(m.confirmNote, "The other session stays open.");
  assert.equal(m.confirmFailedWords("It ended."), "Could not confirm the lead. It ended.");
});

test("a claim says its machine and state (#8107)", () => {
  assert.equal(m.claimLine(lead("active"), "Mac Studio", "running"), "Mac Studio · working");
  assert.equal(m.claimLine(lead("queued"), "Build Mac", undefined), "Build Mac · queued");
  assert.equal(m.claimLine(lead("ended"), undefined, undefined), "Another machine · ended");
  assert.equal(m.claimLine(lead("active"), "Mac Studio", "running", " Fix the build "), "“Fix the build” · Mac Studio · working");
  assert.equal(m.openClaimWords("Mac Studio"), "Open session on Mac Studio");
  assert.equal(m.openClaimWords("Mac Studio", " Fix the build "), "Open “Fix the build” on Mac Studio");
  assert.equal(m.openClaimWords("Mac Studio", " "), "Open session on Mac Studio");
});

test("two claims with one title on one machine say when each started and last did anything (#8447)", () => {
  const now = new Date(Date.UTC(2026, 11, 4, 12));
  const times = { startedAt: new Date(now.getTime() - 3 * 3_600_000), activeAt: new Date(now.getTime() - 12 * 60_000) };
  assert.equal(m.claimTimesWords(times, now), "started 3 hours ago · last activity 12 minutes ago");
  assert.equal(m.claimLine(lead("active"), "Mac Studio", "running", "Legacy lead", times, now),
    "“Legacy lead” · Mac Studio · working · started 3 hours ago · last activity 12 minutes ago");
  const fresh = { startedAt: new Date(now.getTime() - 61 * 60_000), activeAt: new Date(now.getTime() - 10_000) };
  assert.equal(m.openClaimWords("Mac Studio", "Legacy lead", fresh, now),
    "Open “Legacy lead” on Mac Studio, started 1 hour ago · last activity just now");
  assert.notEqual(m.openClaimWords("Mac Studio", "Legacy lead", times, now), m.openClaimWords("Mac Studio", "Legacy lead", fresh, now));
});

test("a lead target's name and the Work place it opens (#8107)", () => {
  assert.equal(m.leadTargetName({ kind: "issue", ref: "github:issue:acme/app#12" }), "#12");
  assert.equal(m.leadTargetName({ kind: "lane", ref: "github:lane:acme/app#session-coordination" }), "session-coordination");
  const issue = m.leadTargetHref({ kind: "issue", ref: "github:issue:acme/app#12" });
  const lane = m.leadTargetHref({ kind: "lane", ref: "github:lane:acme/app#session-coordination" });
  assert.equal(decodeURIComponent(issue), "#/work/issue/github:issue:acme/app#12");
  assert.equal(decodeURIComponent(lane), "#/work/lanes/github:lane:acme/app#session-coordination");
});
