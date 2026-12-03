// Work ▸ Next (#5691, #8276): the address, the project's folders, and each epic's state in words.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const n = await load("src/model/workNext.ts");
const nav = await load("src/model/nav.ts");

const projects = [
  { id: "alexec/agents", name: "Agents", folders: new Set(["mac|/Users/a/Agents", "box|/home/a/Agents"]) },
  { id: "folder:mac|/Users/a/Notes", name: "Notes", folders: new Set(["mac|/Users/a/Notes"]) },
];

function row(number, place, { onHold = false, reasons = ["priority high"], title = `Item ${number}`, ready, waitsFor } = {}) {
  return {
    item: { node: { kind: "issue", ref: `github:issue:alexec/agents#${number}` }, title, state: "open", labels: [], assignees: [], updatedAt: 0, comments: 0 },
    place, reasons, onHold, ...ready === undefined ? {} : { ready }, ...waitsFor ? { waitsFor } : {},
  };
}

test("Next is a page of Work, after Issues, Lanes and Timeline (#8027)", () => {
  const ids = nav.navPages.work.map((p) => p.id);
  assert.equal(ids[ids.indexOf("timeline") + 1], "next");
  assert.equal(ids[ids.indexOf("next") + 1], "autopilot");
  assert.deepEqual(nav.navPages.work.find((p) => p.id === "next").draw, { kind: "next" });
});

test("the address says the project; the Mac's link names a folder by its path; an older epic or level is not read (#8276)", () => {
  assert.deepEqual(n.parseNextQuery("", projects), { project: "" });
  assert.deepEqual(n.parseNextQuery("folder=%2Fhome%2Fa%2FAgents%2F", projects), { project: "alexec/agents" });
  assert.deepEqual(n.parseNextQuery("folder=/nowhere", projects), { project: "" });
  const c = { project: "alexec/agents" };
  assert.deepEqual(n.parseNextQuery(n.nextQuery(c), projects), c);
  assert.deepEqual(n.parseNextQuery("level=epic&epic=x", projects), { project: "" });
  assert.equal(n.nextQuery({ project: "" }), "");
});

test("forge/next is asked on the project's folders, the machines' order first", () => {
  assert.deepEqual(n.nextFolders(projects[0], ["box", "mac"]), [{ host: "box", folder: "/home/a/Agents" }, { host: "mac", folder: "/Users/a/Agents" }]);
  assert.deepEqual(n.nextFolders(projects[0], ["mac"]), [{ host: "mac", folder: "/Users/a/Agents" }]);
  assert.deepEqual(n.nextFolders(undefined, ["mac"]), []);
});

test("an epic's ref is the node forge/next takes", () => {
  assert.deepEqual(n.epicNode("github:issue:alexec/agents#5687"), { kind: "issue", ref: "github:issue:alexec/agents#5687" });
  assert.equal(n.epicNode(""), undefined);
});

test("an epic's number and the reasons for its place", () => {
  assert.equal(n.reasonsWords(row(3, 3, { reasons: ["on hold", "no priority"] })), "on hold · no priority");
  assert.equal(n.itemNumber("github:issue:alexec/agents#5687"), "#5687");
  assert.equal(n.itemNumber("linear:issue:ENG-4"), "ENG-4");
});

test("an empty page and an older machine say why", () => {
  assert.equal(n.emptyTitle, "No open epics");
  assert.match(n.nextProblem("Method not found: forge/next"), /older/);
  assert.equal(n.nextProblem("GitHub refused the token"), "GitHub refused the token");
});

test("Autopilot: the strip, each epic's state and the epic that starts next (#5905, #8276)", () => {
  const at = (ms) => (ms - Date.UTC(2001, 0, 1)) / 1000;
  const now = Date.parse("2026-11-26T12:00:00Z");
  const status = (mode, rows = [], lastRunAt) => ({ mode, rows, ...lastRunAt ? { lastRunAt: at(lastRunAt) } : {} });
  assert.equal(n.autopilotStrip(null, now), null);
  assert.equal(n.autopilotStrip(status("off"), now).text, "Autopilot: Off · nothing starts on its own");
  assert.equal(n.autopilotStrip(status("on", [], now - 120_000), now).text, "Autopilot: On · last run 2 min ago");
  const paused = { ref: "#9", kind: "lead", state: "paused", reason: "paused: main red", since: at(now - 72 * 60_000) };
  assert.deepEqual(n.autopilotStrip(status("on", [paused], now), now), { text: "Paused: main red for 1 h", paused: true });

  const blocker = { ref: "github:issue:alexec/agents#7", title: "Seven", why: "open", workedOn: [] };
  const rows = [row(1, 1), row(2, 2), row(3, 3), row(9, 4), row(5, 5, { ready: false, waitsFor: [blocker] }), row(4, 6, { onHold: true })];
  const lead = "11111111-1111-1111-1111-111111111111";
  const st = status("on", [
    { ref: "#1", kind: "lead", state: "started", reason: "", since: at(now) },
    { ref: "#2", kind: "lead", state: "waiting", reason: "limit open-prs", since: at(now) }, paused,
    { ref: "github:issue:alexec/agents#8", kind: "lead", state: "started", reason: "", session: lead, since: at(now) },
    { ref: "github:issue:alexec/agents#8", kind: "lead", state: "started", reason: "", session: lead, since: at(now - 1000) },
    { ref: "#6", kind: "lane", state: "started", reason: "", session: lead, since: at(now) },
  ]);
  // The first epic that is ready and that Autopilot has no row for; a blocked one is never next.
  assert.equal(n.startsNext(st, rows), "github:issue:alexec/agents#3");
  assert.equal(n.startsNext(st, [rows[4], rows[2]]), "github:issue:alexec/agents#3");
  const words = (r, starts = false) => { const s = n.rowState(st, r, starts); return s && n.stateWords(s); };
  // A started row for an epic in the list is a lead that ended: it waits its turn.
  assert.equal(words(rows[0]), "Waits: its turn");
  assert.equal(words(rows[1]), "Waits: limit open-prs");
  assert.equal(words(rows[2], true), "Starts next");
  assert.deepEqual(n.rowState(st, rows[3], false), { kind: "waits", why: "main red", resume: "#9" });
  assert.equal(words(rows[4]), "Waits: blocked by #7");
  assert.equal(words(rows[5]), "Waits: on hold");
  // Autopilot off: only what the forge says.
  assert.equal(n.rowState(status("off"), rows[2], true), null);
  assert.equal(n.stateWords(n.rowState(null, rows[4], false)), "Waits: blocked by #7");
  assert.equal(n.blockedWords(row(5, 5, { ready: false })), "blocked");
  // Running: the epics whose lead Autopilot started, that forge/next leaves out; once each; no lane.
  assert.deepEqual(n.runningLeads(st, rows).map((r) => r.ref), ["github:issue:alexec/agents#8"]);
  assert.deepEqual(n.runningLeads(st, [...rows, row(8, 7)]), []);
  assert.equal(n.stateWords({ kind: "running", lead }), "Running");
  // An opened epic's children.
  assert.equal(n.childWords(row(10, 1)), "Ready");
  assert.equal(n.childWords(row(10, 1), true), "Ready: next for the lead");
  assert.equal(n.firstReady([row(11, 1, { ready: false }), row(10, 2)]), "github:issue:alexec/agents#10");
  assert.equal(n.childWords(row(11, 2, { ready: false, waitsFor: [blocker] })), "Waits: blocked by #7");
  assert.deepEqual(n.visibleChildren([rows[0], rows[4]], false), [rows[0]]);
  assert.deepEqual(n.visibleChildren([rows[0], rows[4]], true), [rows[0], rows[4]]);
  assert.equal(n.childWords(row(12, 3, { onHold: true })), "Waits: on hold");
});

test("Autopilot activity says what a run decided (#8185)", () => {
  const at = (ms) => (ms - Date.UTC(2001, 0, 1)) / 1000;
  const now = Date.parse("2026-11-26T12:00:00Z");
  const entry = (kind, extra = {}) => ({ at: at(now), kind, reason: "", run: at(now), ...extra });
  const lead = entry("startedLead", { ref: "github:issue:alexec/agents#123", role: "lead", reason: "top of forge/next", place: 1 });
  assert.equal(n.activityPhrase(lead), "started a lead for epic #123 (top of forge/next)");
  assert.equal(n.activityPhrase(entry("startedLead", { ref: "github:issue:alexec/agents#4", role: "lead", reason: "place 4 in forge/next", place: 4 })),
    "started a lead for epic #4 (place 4 in forge/next)");
  assert.equal(n.activityPhrase(entry("startedLane", { ref: "github:issue:alexec/agents#789", role: "lane", reason: "top of forge/next", place: 1, machine: "box" })),
    "started a lane for #789 on box (top of forge/next)");
  assert.equal(n.activityPhrase(entry("skipped", { reason: "limit open-prs (7/7)" })), "started nothing: limit open-prs (7/7)");
  assert.equal(n.activityPhrase(entry("paused", { ref: "main", role: "lead", reason: "main red" })), "paused main: main red");
  assert.equal(n.activityPhrase(entry("paused", { ref: "github:issue:alexec/agents#456", role: "lead", reason: "main red" })), "paused epic #456: main red");
  assert.equal(n.activityPhrase(entry("resumed", { ref: "github:issue:alexec/agents#456", role: "lead" })), "resumed epic #456");
  assert.equal(n.activityPhrase(entry("resumed", { ref: "github:issue:alexec/agents#456", role: "lead", reason: "main is green" })),
    "resumed epic #456: main is green");
  assert.equal(n.latestDecision(entry("skipped", { reason: "capacity near" }), at(now - 180_000), now),
    "Last run 3 min ago: started nothing: capacity near");
  assert.match(n.activityClock(now, now), /^\d{2}:\d{2}$/);
  assert.match(n.activityClock(now - 86_400_000, now), /^\d{1,2} [A-Z][a-z]{2} \d{2}:\d{2}$/);
});

test("Next's summary, a state's detail line and a row's line (wireframes v2, #8276)", () => {
  const at = (ms) => (ms - Date.UTC(2001, 0, 1)) / 1000;
  const now = Date.parse("2026-11-26T12:00:00Z");
  const status = (mode, rows = [], lastRunAt) => ({ mode, rows, ...lastRunAt ? { lastRunAt: at(lastRunAt) } : {} });
  const r = row(812, 3, { title: "Calendar import" });
  const log = { entries: [{ at: at(now - 120_000), kind: "skipped", reason: "limit running", run: at(now - 120_000) }] };
  assert.deepEqual(n.nextSummary(status("on", [], now - 120_000), r, log, now),
    { head: "Autopilot: On", paused: false, starts: "Starts next: #812 Calendar import", lastRun: "Last run 2 min ago: started nothing: limit running" });
  assert.equal(n.nextSummary(status("on"), undefined, null, now).lastRun, "Not run yet");
  assert.deepEqual(n.nextSummary(status("off"), undefined, null, now), { head: "Autopilot: Off · nothing starts on its own", paused: false });
  assert.equal(n.nextSummary(null, r, log, now), null);
  const blocker = { ref: "github:issue:alexec/agents#790", title: "Offline sync", why: "open", workedOn: [] };
  const blocked = row(701, 2, { ready: false, waitsFor: [blocker] });
  const rows = [row(790, 1), blocked];
  assert.equal(n.stateDetail(n.rowState(null, blocked, false), blocked, rows, 1), "Offline sync, row 2");
  assert.equal(n.stateDetail({ kind: "startsNext" }, r, rows), "when a place is free");
  assert.equal(n.stateDetail({ kind: "waits", why: "on hold" }, r, rows), undefined);
  const withProgress = row(790, 1, { reasons: ["priority high"] });
  withProgress.item.progress = { done: 3, total: 7 };
  assert.equal(n.rowLine(withProgress), "#790 · priority high · 3 of 7 children closed");
});

test("Autopilot activity: filters by kind and by epic, and the cells (#8276)", () => {
  const e = (kind, extra = {}) => ({ at: 1, kind, reason: "", run: 1, ...extra });
  const epic = "github:issue:alexec/agents#790";
  const entries = [
    e("skipped", { reason: "limit running (5 of 5)" }),
    e("startedLead", { ref: epic, role: "lead", reason: "top of forge/next" }),
    e("resumed", { ref: epic, role: "lead", reason: "its blocker #702 closed" }),
    e("paused", { ref: "main", role: "lead", reason: "main red" }),
    e("startedLane", { ref: "github:issue:alexec/agents#8102", role: "lane", reason: "top ready bug", machine: "box" }),
    e("skipped", { ref: "github:issue:alexec/agents#733", role: "lead", reason: "on hold" }),
  ];
  assert.equal(n.filteredActivity(entries, "all", "").length, 6);
  assert.deepEqual(n.filteredActivity(entries, "started", "").map((x) => x.kind), ["startedLead", "startedLane"]);
  assert.equal(n.filteredActivity(entries, "skipped", "").length, 2);
  assert.equal(n.filteredActivity(entries, "all", epic).length, 2);
  assert.deepEqual(n.activityEpics(entries), [epic, "github:issue:alexec/agents#733"]);
  assert.deepEqual(entries.map(n.activityWhat), ["Started nothing", "Started lead", "Resumed", "Paused", "Started lane", "Skipped"]);
  assert.deepEqual(entries.map(n.activityItem), ["", "#790", "#790", "main", "#8102", "#733"]);
  assert.equal(n.activityWhy(entries[4]), "top ready bug · on box");
});
