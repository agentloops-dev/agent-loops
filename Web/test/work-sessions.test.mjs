// The sessions on Work's items (#5453), as WorkSessionsTests has it on the window.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";
import { fromWords } from "./workrefs.mjs";

const s = await load("src/model/workSessions.ts");
const nav = await load("test/nav-entry.ts");

const node = (n) => ({ kind: "issue", ref: `github:alexec/Agents#${n}` });
const agent = (id, words, state, at = 0) => ({ id, state, createdAt: at, ...fromWords(words) });

// #5453: a row in Work ▸ Issues shows the session that works on its item now.
test("a row's session is a live one on the item, one that needs you first", () => {
  const stopped = agent("stopped", ["#5453"], "stopped", 900);
  const old = agent("old", ["#5453"], "running", 100);
  const newer = agent("newer", ["#5453", "lane"], "starting", 200);
  const asks = agent("asks", ["#5453"], "waitingOnUser", 50);
  const other = agent("other", ["#5454"], "running", 300);
  const pr = agent("pr", ["P#5453"], "running", 400);
  assert.equal(s.workingSession(node(5453), [stopped, old, newer, other, pr])?.id, "newer");
  assert.equal(s.workingSession(node(5453), [old, asks, newer])?.id, "asks");
  assert.equal(s.workingSession(node(5453), [stopped, other, pr]), undefined);
  assert.equal(s.workingSession({ kind: "pr", ref: "github:alexec/Agents#5453" }, [old, pr])?.id, "pr");
  assert.equal(s.workingSession({ kind: "issue", ref: "linear:ENG-5" }, [agent("l", ["ENG-5"], "running")])?.id, "l");
  assert.equal(s.itemLabel({ kind: "pr", ref: "gitlab:a/b!7" }), "P!7");
  assert.equal(s.workingWords("running"), "Working");
  assert.equal(s.workingWords("waitingOnUser"), "Needs you");
});

test("starting work matches the full issue identity", () => {
  const running = agent("running", ["#42"], "running");
  const [work] = running.worksOn;
  const target = work.ref;
  const withKey = (patch) => ({ key: { ...target.key, ...patch } });
  assert.equal(s.hasActiveSession([target], [running]), true);
  assert.equal(s.hasActiveSession([withKey({ scopeID: "another/repo" })], [running]), false);
  assert.equal(s.hasActiveSession([withKey({ instance: "github.example" })], [running]), false);
  assert.equal(s.hasActiveSession([withKey({ itemKind: "pullRequest" })], [running]), false);
  assert.equal(s.hasActiveSession([target], [{ ...running, state: "stopped" }]), false);
});

test("Work lists Releases after Pull requests", () => {
  // Docs and Messages are in Work since #5267.
  assert.deepEqual(nav.navPages.work.map((p) => p.title), ["Docs", "Artifacts", "Messages", "Issues", "Autopilot", "Pull requests", "Releases", "Deploys"]);
  // Work ▸ Timeline was removed (#10003): its page is gone from the list.
  assert.equal(nav.openPage("work", "timeline", true).id, "next");
  // Work has no Milestones list now (#3878): an old #/work/milestone opens the Work default.
  assert.equal(nav.openPage("work", "milestone", true).id, "next");
});
