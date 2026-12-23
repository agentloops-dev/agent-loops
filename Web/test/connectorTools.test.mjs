import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const { byDefault, capped, defaultToolLevel, toolLevelOrder, toolLevelTitle, userGrantLine, userGrantRefusal, leaderChoices, grantEnd, grantEndHasPassed, callApprovalLine, userRefusalLine, memberMachineLine, fingerprintGroups, lockRootInput, lockPinRefusalLine } = await load("src/model/connectorTools.ts");

test("a tool's default is Ask when it writes and Allow when it reads, never under a cap (#4099)", () => {
  assert.equal(defaultToolLevel({ name: "a", writes: true, level: "ask" }, undefined), "ask");
  assert.equal(defaultToolLevel({ name: "a", writes: true, level: "off" }, "off"), "off");
  assert.equal(defaultToolLevel({ name: "a", writes: false, level: "allow" }, "off"), "allow");
  assert.equal(defaultToolLevel({ name: "a", writes: false, level: "ask", cap: "ask" }, undefined), "ask");
  assert.equal(byDefault("ask"), "Default (Ask)");
});

test("the levels go Allow, Ask, Off, and a looser own level is capped", () => {
  assert.deepEqual(["allow", "ask", "off"].map(toolLevelOrder), [0, 1, 2]);
  assert.equal(toolLevelTitle("off"), "Off");
  assert.equal(capped({ name: "a", writes: false, level: "ask", own: "allow", cap: "ask" }), true);
  assert.equal(capped({ name: "a", writes: false, level: "off", own: "off", cap: "ask" }), false);
});

test("a user connector grant says who may call and why it is refused now (#10233)", () => {
  const grant = { id: "g", connector: "notes", callers: ["ann"], operations: ["read", "write"], leader: { machine: "m1" } };
  assert.equal(userGrantLine(grant), "Callers: ann · Tools: read, write");
  const now = new Date("2026-12-22T00:00:00Z");
  assert.equal(userGrantRefusal(grant, { grants: [grant], leader: { machine: "m1" } }, now), undefined);
  assert.match(userGrantRefusal(grant, { grants: [grant] }, now), /no leader machine/);
  assert.match(userGrantRefusal(grant, { grants: [grant], leader: { machine: "m2" } }, now), /another machine leads/);
  const ended = { ...grant, expires: (Date.parse("2026-12-01T00:00:00Z") - Date.parse("2001-01-01T00:00:00Z")) / 1000 };
  assert.match(userGrantRefusal(ended, { grants: [ended], leader: { machine: "m1" } }, now), /has ended/);
});

test("a refused call says why in plain words (#10276)", () => {
  const at = (Date.parse("2026-12-01T12:00:00Z") - Date.parse("2001-01-01T00:00:00Z")) / 1000;
  assert.equal(userRefusalLine({ at, connector: "notes", tool: "read", reason: "ended" }), "2026-12-01 · notes · read · The grant had ended.");
  assert.match(userRefusalLine({ at, connector: "notes", reason: "wrong-leader" }), /^2026-12-01 · notes · This machine was not the project leader/);
  assert.match(userRefusalLine({ at, connector: "notes", reason: "other" }), /not from a chat session/);
  assert.match(userRefusalLine({ at, connector: "notes", reason: "no-leader" }), /no leader machine/);
  assert.match(userRefusalLine({ at, connector: "notes", reason: "leader-offline" }), /was offline/);
});

test("a call approval names the identity, the tool, the destination and where it stands (#10277)", () => {
  const base = { id: "a", connector: "mail", caller: "ann", operation: "send", status: "pending", requested: 1 };
  assert.equal(callApprovalLine(base), "ann · send · Waiting for your approval");
  assert.equal(callApprovalLine({ ...base, destination: "bob@example.com", status: "used" }), "ann · send · bob@example.com · Approved and used");
});

test("the leader choices are the person's machines with a folder in the project, this page's first (#10338)", () => {
  const machines = [{ id: "b", name: "Build box" }, { id: "a", name: "Air" }, { id: "c", name: "Cloud" }];
  assert.deepEqual(leaderChoices([{ machine: "a" }, { machine: "b" }, { machine: "x" }], machines, "b").map((m) => m.id), ["b", "a"]);
  assert.deepEqual(leaderChoices([], machines, "b"), []);
});

test("an end date is the last second of that day, and a past day is known (#10338)", () => {
  assert.equal(grantEnd(""), undefined);
  assert.equal(grantEnd("2026-02-31"), undefined);
  const end = grantEnd("2026-12-24");
  assert.equal(new Date(Date.UTC(2001, 0, 1) + end * 1000).getHours(), 23);
  assert.equal(grantEndHasPassed("2026-12-24", new Date(2026, 11, 24, 12)), false);
  assert.equal(grantEndHasPassed("2026-12-24", new Date(2026, 11, 25, 0, 0, 1)), true);
  assert.equal(grantEndHasPassed("", new Date()), false);
});

test("a member machine shows its name and key fingerprint in groups of four (#10308)", () => {
  assert.equal(memberMachineLine({ id: "h-2", name: "Sam's Mac", fingerprint: "0123456789abcdef0123456789abcdef" }), "Sam's Mac · 0123 4567 89ab cdef 0123 4567 89ab cdef");
  assert.equal(memberMachineLine({ id: "h-3", name: "", fingerprint: "abcd" }), "h-3 · abcd");
});

test("a pinned fingerprint reads in groups and only 64 hex digits are taken (#10336)", () => {
  const root = "ab12".repeat(16);
  assert.equal(fingerprintGroups(root).split(" ").length, 16);
  assert.equal(lockRootInput(fingerprintGroups(root).toUpperCase()), root);
  assert.equal(lockRootInput("ab:".repeat(32)), "ab".repeat(32));
  assert.equal(lockRootInput("abcd"), undefined);
  assert.equal(lockRootInput("zz".repeat(32)), undefined);
});

test("a call refused for the owner's pin says how to pin (#10345)", () => {
  const at = (Date.parse("2026-12-01T12:00:00Z") - Date.parse("2001-01-01T00:00:00Z")) / 1000;
  assert.equal(lockPinRefusalLine({ at, person: "ola", connector: "mail", reason: "no-pin" }, "Ola"),
    "2026-12-01 · mail · you have not pinned Ola's fingerprint. Ask Ola for it and pin it above.");
  assert.match(lockPinRefusalLine({ at, person: "ola", connector: "mail", reason: "wrong-pin" }, "Ola"), /has another fingerprint than the one you pinned/);
});
