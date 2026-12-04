// Machine groups' words and cache (#7973), the same words as the window's MachineGroupWords and the same cache as its
// MachineGroupCache (MachineGroupCacheTests).
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const g = await load("src/model/machineGroups.ts");

const fields = (more = {}) => ({ id: "g1", name: "ledger-staging", provider: "do", providerGroup: "p", environment: "staging", owner: "me", rev: 1, ...more });
const summary = (more = {}) => ({ ...fields(more), memberCount: 8, machineCount: 4 });
const member = (id, more = {}) => ({ providerId: id, name: `m-${id}`, state: "running", seenAt: 0, ...more });

test("a group's row says its environment, members and installs", () => {
  assert.equal(g.groupLine(fields({ install: { newMembers: true } }), { memberCount: 8, machineCount: 4 }), "Staging · 8 members · 4 installed");
  assert.equal(g.groupLine(fields(), { memberCount: 1, machineCount: 0 }), "Staging · 1 member · Install approval required");
  assert.equal(g.registeredLine(1), "1 registered group");
  assert.equal(g.registeredLine(3), "3 registered groups");
  assert.equal(g.sessionsLine("test"), "Sessions allowed");
  assert.equal(g.sessionsLine("production"), "Sessions blocked by policy · agentsd reports its version");
  assert.equal(g.membersLine(fields({ desired: 8, min: 4, max: 12 }), 8), "8 listed · Desired 8 · Min 4 · Max 12");
});

test("a member's row says what it waits for", () => {
  assert.equal(g.memberState(member("a", { machine: "m", install: { state: "installed" } }), true, false), "installed");
  assert.equal(g.memberState(member("a", { machine: "m" }), true, false), "linked");
  assert.equal(g.memberState(member("a", { install: { state: "failed" } }), true, false), "failed");
  assert.equal(g.memberState(member("a", { install: { state: "waiting" }, state: "off" }), true, false), "notRunning");
  assert.equal(g.memberState(member("a"), false, true), "possibleMatch");
  assert.equal(g.memberState(member("a"), false, false), "awaitingApproval");
  assert.equal(g.memberState(member("a"), true, false), "noAddress");
  assert.equal(g.memberState(member("a", { address: "192.0.2.1" }), true, false), "queued");
  assert.equal(g.memberStateWords.failed, "Install failed");
});

test("a possible match is never a machine in a group or linked to a provider", () => {
  const hosts = [{ id: "h1", name: "m-a" }, { id: "h2", name: "m-a", group: "x" }, { id: "h3", name: "m-a", workspace: {} }, { id: "h4", name: "other" }];
  assert.deepEqual(g.possibleMatches(member("a"), hosts).map((h) => h.id), ["h1"]);
  assert.deepEqual(g.possibleMatches(member("a", { machine: "m" }), hosts), []);
});

test("an ssh user and port are checked", () => {
  assert.equal(g.sshProblem("", ""), "Type the SSH user.");
  assert.equal(g.sshProblem("a b", ""), "Type only the user name, with no spaces or @.");
  assert.equal(g.sshProblem("loops", "70000"), "Type a port from 1 to 65535.");
  assert.equal(g.sshProblem("loops", "22"), undefined);
  assert.equal(g.sshProblem("loops", ""), undefined);
});

test("the sheets' words", () => {
  assert.equal(g.runningStop(1), "1 running session will stop.");
  assert.equal(g.allowedLine(), "The effective policy allows Development and Test.");
  assert.equal(g.removeNote(0, "staging"), "Agent Loops stops listing this group.");
  assert.equal(g.removeNote(4, "staging"), "Agent Loops stops listing this group. The 4 linked machines keep their Staging environment.");
  assert.equal(g.poolChoice({ name: "p", registered: true }), "p (registered)");
  assert.equal(g.poolChoice({ name: "p", registered: false, desired: 12 }), "p (desired 12)");
  assert.equal(g.nameProblem("x".repeat(65)), "Use 64 characters or fewer.");
  assert.equal(g.copyPublicKey, "Copy Public Key");
  assert.equal(g.keyMissingNote("box"),
    "box has no SSH public key to show. Make one on it with ssh-keygen -t ed25519 and update or restart agentsd there. Then add the key to the pool template.");
});

test("the list replaces the groups, and a notice updates one by id", () => {
  let c = g.replaceList(g.emptyCache(), [summary(), summary({ id: "g2", name: "b" })], 10);
  assert.equal(c.readAt, 10);
  assert.deepEqual(g.groupsOf(c, "do").map((x) => x.id), ["g2", "g1"].sort((a, b) => (a === "g1" ? "ledger-staging" : "b").localeCompare(b === "g1" ? "ledger-staging" : "b")));
  c = g.replaceList(c, [summary()], 20);
  assert.deepEqual(Object.keys(c.groups), ["g1"]);
  // An older revision is let go; a forgotten group goes.
  c = g.applySummary(c, summary({ rev: 0, environment: "test" }));
  assert.equal(c.groups.g1.environment, "staging");
  c = g.applySummary(c, summary({ rev: 2, forgotten: true }));
  assert.deepEqual(c.groups, {});
});

test("members are kept once by key, as id lists, and pages append", () => {
  const page = (ids, next) => ({ ...fields(), members: ids.map((i) => member(i)), ...(next ? { next } : {}) });
  let c = g.applyGroup(g.emptyCache(), page(["a", "b"], "c1"), 5);
  assert.deepEqual(g.membersOf(c, "g1").map((m) => m.providerId), ["a", "b"]);
  assert.equal(c.next.g1, "c1");
  c = g.applyGroup(c, page(["b", "c"]), 6, true);
  assert.deepEqual(g.membersOf(c, "g1").map((m) => m.providerId), ["a", "b", "c"]);
  assert.equal(c.next.g1, undefined);
  assert.equal(c.groupReadAt.g1, 6);
  c = g.applyGroup(c, page(["z"]), 7);
  assert.deepEqual(g.membersOf(c, "g1").map((m) => m.providerId), ["z"]);
  assert.equal(c.members["g1/a"], undefined);
  c = g.dropGroup(c, "g1");
  assert.deepEqual(c.members, {});
});

test("a page of hundreds counts its installs and says how many failed (#8128)", () => {
  const installs = { installed: 312, installing: 4, queued: 180, failed: 4, waiting: 0 };
  assert.equal(g.membersLine(fields({ desired: 500 }), 500, installs), "500 listed · 312 installed · 4 installing · 180 queued · 4 failed · Desired 500");
  assert.equal(g.failedCountLine(4, member("a")), "Install failed on 4 members after 3 attempts.");
  assert.equal(g.failedCountLine(1, member("a")), "Install failed on m-a after 3 attempts.");
  assert.equal(g.failedCountLine(1), "Install failed on 1 member after 3 attempts.");
  assert.equal(g.matchedLine(4, 500), "4 of 500 members match");
  assert.equal(g.filterTitle(), "All members");
  assert.equal(g.filterTitle("failed"), "Install failed");
  assert.ok(g.filterIsEmpty({ search: "  " }) && !g.filterIsEmpty({ install: "queued", search: "" }));
  let c = g.applyGroup(g.emptyCache(), { ...fields(), members: [member("a")], installCounts: installs, matched: 4 }, 5);
  assert.deepEqual(c.installCounts.g1, installs);
  assert.equal(c.matched.g1, 4);
  assert.equal(c.groups.g1.installCounts, undefined);
  c = g.dropGroup(c, "g1");
  assert.equal(c.installCounts.g1, undefined);
});

test("a filter goes to the control plane, and an older read does not replace the page (#8128)", async () => {
  const asked = [];
  const answers = [];
  const caller = { call: (_method, params) => new Promise((resolve) => { asked.push(params); answers.push(resolve); }) };
  const groups = new g.MachineGroups(caller);
  const opening = groups.open("g1");
  const filtering = groups.filter("g1", { install: "failed", search: " web " });
  assert.deepEqual(asked, [{ id: "g1" }, { id: "g1", install: "failed", search: "web" }]);
  answers[1]({ ...fields(), members: [member("f")], matched: 1 });
  await filtering;
  answers[0]({ ...fields(), members: [member("a"), member("b")] });
  await opening;
  assert.deepEqual(g.membersOf(groups.cache.value, "g1").map((m) => m.providerId), ["f"]);
});
