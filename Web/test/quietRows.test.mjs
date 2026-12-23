// #9839: quiet rows on the web page: each state's dot, as the Mac's RowDot, and a session's open
// pull requests, read again only when its refs or its state change.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";
import { fromWords } from "./workrefs.mjs";

const dots = await load("src/model/rowDot.ts");
const pulls = await load("src/model/sessionPulls.ts");

const agent = (fields = {}) => ({ id: "A1", runtimeID: "claude", cwd: "file:///tmp/shop/", state: "finished", createdAt: 0,
  lastActivityAt: 0, startOptions: {}, advertisedOptions: {}, availableCommands: [], ...fields });

test("quiet rows: a session's dot says its state", () => {
  assert.equal(dots.sessionDot(agent({ state: "running" })), "working");
  assert.equal(dots.sessionDot(agent({ state: "waitingOnUser" })), "attention");
  assert.equal(dots.sessionDot(agent({ state: "queued" })), "idle");
  assert.equal(dots.sessionDot(agent({ state: "archived" })), "gone");
  assert.equal(dots.sessionDot(agent({ state: "running" }), { offline: true }), "gone");
  assert.equal(dots.sessionDot(agent({ state: "stopped", endedReason: "processDied" })), "failed");
  assert.equal(dots.sessionDot(agent({ state: "stopped", endedReason: "cancelled" })), "idle");
  assert.equal(dots.sessionDot(agent({ archiveRequest: { requested: {} } })), "attention");
});

test("quiet rows: a workflow's and a machine's dot", async () => {
  const summary = (fields = {}) => ({ workflow: { name: "Nightly" }, isArchived: false, isRunning: false,
    isEnabled: true, ...fields });
  assert.equal(dots.workflowDot(summary()), "idle");
  assert.equal(dots.workflowDot(summary({ isEnabled: undefined })), "idle");
  assert.equal(dots.workflowDot(summary({ isEnabled: false })), "disabled");
  assert.equal(dots.quietHelp(dots.workflowDot(summary({ isEnabled: false }))), "Disabled");
  assert.equal(dots.workflowDot(summary({ isRunning: true })), "working");
  assert.equal(dots.workflowDot(summary({ awaitingApproval: {} })), "attention");
  assert.equal(dots.workflowDot(summary({ overLimit: "folder" })), "attention");
  assert.equal(dots.workflowDot(summary({ workflow: { name: "Nightly", problem: { unreadable: {} } } })), "failed");
  assert.equal(dots.workflowDot(summary({ isEnabled: false, awaitingApproval: {} })), "disabled");
  assert.equal(dots.workflowDot(summary({ isArchived: true, isEnabled: false })), "gone");
  // A missed run (#10034): yellow with its reason, also on an alarm that archived itself; not when turned off.
  const missed = (repeats = 1) => ({ refused: { _0: { missedWhileClosed: {} }, at: 0, repeats } });
  assert.equal(dots.workflowDot(summary({ lastOutcome: missed() })), "attention");
  assert.equal(dots.workflowDotWords(summary({ lastOutcome: missed() })), "Missed run: the app was closed");
  assert.equal(dots.workflowDotWords(summary({ lastOutcome: missed(3) })), "Missed run, 3 times: the app was closed");
  assert.equal(dots.workflowDot(summary({ isArchived: true, lastOutcome: missed() })), "attention");
  assert.equal(dots.workflowDotWords(summary({ isArchived: true, lastOutcome: missed() })), "Missed run: the app was closed · Archived");
  assert.equal(dots.workflowDot(summary({ isEnabled: false, lastOutcome: missed() })), "disabled");
  assert.equal(dots.workflowDotWords(summary({ isEnabled: false, lastOutcome: missed() })), "Disabled");
  assert.equal(dots.workflowDot(summary({ isArchived: true, isEnabled: false, lastOutcome: missed() })), "gone");
  assert.equal(dots.workflowDot(summary({ lastOutcome: { ran: { agentID: "a", at: 0 } } })), "idle");
  assert.equal(dots.workflowDot(summary({ isRunning: true, lastOutcome: { refused: { _0: { queued: {} }, at: 0, repeats: 1 } } })), "working");
  assert.equal(dots.workflowDot(summary({ lastOutcome: { refused: { _0: { coolingDown: {} }, at: 0, repeats: 1 } } })), "idle");
  assert.equal(dots.workflowDotWords(summary({ isArchived: true })), "Archived");
  const flows = await load("src/model/workflows.ts");
  assert.equal(flows.workflowListedLive(summary({ isArchived: true, lastOutcome: missed() })), true);
  assert.equal(flows.workflowListedLive(summary({ isArchived: true })), false);
  assert.equal(flows.workflowListedLive(summary()), true);
  assert.equal(dots.machineRowDot("online", false, false), "done");
  assert.equal(dots.machineRowDot("online", false, true), "attention");
  assert.equal(dots.machineRowDot("offline", false, false), "gone");
  assert.equal(dots.machineRowDot("busy", false, false), "working");
  assert.equal(dots.machineRowDot("stopped", false, false), "idle");
  assert.equal(dots.machineRowDot("online", true, false), "failed");
});

test("quiet rows: the help says the dot first, each part once", () => {
  assert.equal(dots.quietHelp("working", "Working", "Reading files", null, "", "shop"), "Working · Reading files · shop");
  assert.equal(dots.quietHelp(undefined, "Runtimes"), "Runtimes");
});

test("quiet rows: a pull request ref's node", () => {
  const { worksOn } = fromWords(["#3", "P#12", "P#14"]);
  const a = agent({ worksOn });
  assert.equal(pulls.pullRefs(a).length, 2);
  assert.deepEqual(pulls.pullNode(pulls.pullRefs(a)[0]), { kind: "pr", ref: "github:pr:alexec/agents#12" });
  assert.equal(pulls.pullsTurn(agent()), null);
  const gitlab = { key: { provider: "gitlab", instance: "gitlab.com", scopeKind: "project", scopeID: "Group/App", itemKind: "pullRequest", itemID: "4" } };
  assert.deepEqual(pulls.pullNode(gitlab), { kind: "pr", ref: "gitlab:mr:group/app#4" });
});

test("quiet rows: open, draft and merged marks use the existing reads", async () => {
  pulls.forgetPulls();
  const { worksOn } = fromWords(["P#12", "P#14", "P#16"]);
  const states = {
    "github:pr:alexec/agents#12": { state: "open" },
    "github:pr:alexec/agents#14": { state: "merged" },
    "github:pr:alexec/agents#16": { state: "open", draft: true },
  };
  const asked = [];
  const read = async (node) => { asked.push(node.ref); return { node, ...states[node.ref] }; };
  const a = agent({ worksOn, state: "running" });
  await pulls.loadSessionPulls(a, read);
  assert.deepEqual(pulls.sessionPullMarks.value.A1, {
    state: "open", words: "Open pull request P#12. Draft pull request P#16. Merged pull request P#14",
  });
  await pulls.loadSessionPulls(a, read);
  assert.equal(asked.length, 3);

  states["github:pr:alexec/agents#12"] = { state: "closed" };
  await pulls.loadSessionPulls({ ...a, state: "finished" }, read);
  assert.deepEqual(asked.slice(3), ["github:pr:alexec/agents#12", "github:pr:alexec/agents#16"]);
  assert.deepEqual(pulls.sessionPullMarks.value.A1, {
    state: "draft", words: "Draft pull request P#16. Merged pull request P#14",
  });

  states["github:pr:alexec/agents#16"] = { state: "closed", draft: true };
  await pulls.loadSessionPulls(a, read);
  assert.deepEqual(asked.slice(5), ["github:pr:alexec/agents#16"]);
  assert.deepEqual(pulls.sessionPullMarks.value.A1, { state: "merged", words: "Merged pull request P#14" });

  await pulls.loadSessionPulls({ ...a, worksOn: worksOn.slice(0, 1) }, read);
  assert.equal(asked.length, 6);
  assert.equal(pulls.sessionPullMarks.value.A1, undefined);
});

test("quiet rows: a failed lookup can retry on the same turn", async () => {
  pulls.forgetPulls();
  const { worksOn } = fromWords(["P#12"]);
  const a = agent({ worksOn });
  assert.equal(await pulls.loadSessionPulls(a, async () => { throw new Error("down"); }), false);
  assert.equal(pulls.sessionPullMarks.value.A1, undefined);
  assert.deepEqual([0, 1, 2, 3, 4, 9].map(pulls.pullsRetryDelay), [5_000, 10_000, 20_000, 40_000, 60_000, 60_000]);
  assert.equal(await pulls.loadSessionPulls(a, async (node) => ({ node, state: "open" })), true);
  assert.deepEqual(pulls.sessionPullMarks.value.A1, { state: "open", words: "Open pull request P#12" });
});

test("quiet rows: green only for a pull request that can merge now (#10249)", async () => {
  const ok = { mergeable: "mergeable" };
  assert.equal(pulls.canMerge(ok), true);
  assert.equal(pulls.canMerge({ ...ok, checks: "passing", review: "approved" }), true);
  assert.equal(pulls.canMerge({ ...ok, checks: "none" }), true);
  for (const not of [{ checks: "running" }, { checks: "failing" }, { review: "review_required" }, { review: "changes_requested" },
    { mergeable: "conflicting" }, { mergeable: "unknown" }, { mergeable: undefined }]) {
    assert.equal(pulls.canMerge({ ...ok, ...not }), false, JSON.stringify(not));
  }
  pulls.forgetPulls();
  const a = agent({ worksOn: [12, 13].map((n) => ({ ref: { key: { provider: "github", instance: "github.com", scopeKind: "repository",
    scopeID: "alexec/agents", itemKind: "pullRequest", itemID: String(n) } }, owner: "agent", addedAt: 0 })) });
  const read = async (node) => node.ref.endsWith("#12") ? { node, state: "open", checks: "running", mergeable: "mergeable" }
    : { node, state: "open", checks: "passing", mergeable: "mergeable" };
  await pulls.loadSessionPulls(a, read);
  assert.deepEqual(pulls.sessionPullMarks.value.A1, { state: "ready", words: "Ready to merge pull request P#13. Open pull request P#12" });
});

test("a selected row shows one pull request icon before its status dot", async () => {
  const { QuietRow, PullMark, RowDotMark } = await load("src/views/QuietRow.tsx");
  const words = "Merged pull request P#12";
  const row = QuietRow({ title: "Review", help: "Working", chosen: true, pull: { state: "merged", words }, dot: "working" });
  assert.equal(row.props["aria-current"], true);
  assert.match(row.props.class, /\bchosen\b/);
  const [, icon, dot] = row.props.children.filter(Boolean);
  assert.equal(icon.type, PullMark);
  const mark = PullMark(icon.props);
  assert.equal(mark.props.class, "row-pull merged");
  assert.equal(mark.props.children.props.name, "git-merge");
  assert.match(row.props.title, /Merged pull request P#12/);
  assert.match(row.props["aria-description"], /Merged pull request P#12/);
  assert.equal(dot.type, RowDotMark);
  assert.equal(RowDotMark(dot.props).props.class, "row-dot working");
});
