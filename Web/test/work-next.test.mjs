// Work ▸ Autopilot (#5691, #8276, #10154): the address, the project's folders, and each issue's state in words.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const n = await load("src/model/workNext.ts");
const nav = await load("src/model/nav.ts");
const settings = await load("src/model/autopilotSettings.ts");

const projects = [
  { id: "alexec/agents", name: "Agents", folders: new Set(["mac|/Users/a/Agents", "box|/home/a/Agents"]) },
  { id: "folder:mac|/Users/a/Notes", name: "Notes", folders: new Set(["mac|/Users/a/Notes"]) },
];

function row(number, place, { onHold = false, reasons = ["priority high"], title = `Item ${number}`, ready, waitsFor, labels = [] } = {}) {
  return {
    item: { node: { kind: "issue", ref: `github:issue:alexec/agents#${number}` }, title, state: "open", labels: labels.map((name) => ({ name })), assignees: [], updatedAt: 0, comments: 0 },
    place, reasons, onHold, ...ready === undefined ? {} : { ready }, ...waitsFor ? { waitsFor } : {},
  };
}

test("Next is a page of Work, after Issues", () => {
  const ids = nav.navPages.work.map((p) => p.id);
  assert.equal(ids[ids.indexOf("issue") + 1], "next");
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

test("an item's ref is its node", () => {
  assert.deepEqual(n.itemNode("github:issue:alexec/agents#5687"), { kind: "issue", ref: "github:issue:alexec/agents#5687" });
  assert.equal(n.itemNode(""), undefined);
});

test("an issue's number and the reasons for its place", () => {
  assert.equal(n.reasonsWords(row(3, 3, { reasons: ["on hold", "no priority"] })), "on hold · no priority");
  assert.equal(n.itemNumber("github:issue:alexec/agents#5687"), "#5687");
  assert.equal(n.itemNumber("linear:issue:ENG-4"), "ENG-4");
});

test("an empty page and an older machine say why", () => {
  assert.equal(n.emptyTitle, "No ready issues");
  assert.match(n.nextProblem("Method not found: forge/next"), /older/);
  assert.equal(n.nextProblem("GitHub refused the token"), "GitHub refused the token");
});

test("Autopilot: the strip, each issue's state and the issue that starts next (#5905, #8276, #10154)", () => {
  const at = (ms) => (ms - Date.UTC(2001, 0, 1)) / 1000;
  const now = Date.parse("2026-11-26T12:00:00Z");
  const status = (mode, rows = [], lastRunAt) => ({ mode, rows, ...lastRunAt ? { lastRunAt: at(lastRunAt) } : {} });
  assert.equal(n.autopilotStrip(null, now), null);
  assert.equal(n.autopilotStrip(status("off"), now).text, "Autopilot: Off · nothing starts on its own");
  assert.equal(n.autopilotStrip(status("on", [], now - 120_000), now).text, "Autopilot: On, all work · last run 2 min ago");
  const paused = { ref: "#9", kind: "lane", state: "paused", reason: "paused: main red", since: at(now - 72 * 60_000) };
  assert.deepEqual(n.autopilotStrip(status("on", [paused], now), now), { text: "Paused: main red for 1 h", paused: true });

  const blocker = { ref: "github:issue:alexec/agents#7", title: "Seven", why: "open", workedOn: [] };
  const rows = [row(1, 1), row(2, 2), row(3, 3), row(9, 4), row(5, 5, { ready: false, waitsFor: [blocker] }), row(4, 6, { onHold: true })];
  const lane = "11111111-1111-1111-1111-111111111111";
  const st = status("on", [
    { ref: "github:issue:alexec/agents#1", kind: "lane", state: "waiting", reason: "one lane a run", since: at(now) },
    { ref: "github:issue:alexec/agents#2", kind: "lane", state: "waiting", reason: "limit open-prs", since: at(now) },
    { ref: "github:issue:alexec/agents#3", kind: "lane", state: "waiting", reason: "mode high", since: at(now) }, paused,
    { ref: "github:issue:alexec/agents#8", kind: "lane", state: "started", reason: "", session: lane, since: at(now) },
    { ref: "github:issue:alexec/agents#8", kind: "lane", state: "started", reason: "", session: lane, since: at(now - 1000) },
    // An older machine's lead row is not drawn (#10154).
    { ref: "#6", kind: "lead", state: "started", reason: "", session: lane, since: at(now) },
  ]);
  // The first ready issue Autopilot did not pause and that is at or above the minimum; one lane a run is its turn.
  assert.equal(n.startsNext(st, rows), "github:issue:alexec/agents#1");
  assert.equal(n.startsNext(st, [rows[4], rows[2], rows[1]]), "github:issue:alexec/agents#2");
  assert.equal(n.startsNext(st, [rows[4], rows[2], rows[3]]), undefined);
  assert.equal(n.startsNext(status("on"), [rows[4], rows[2]]), "github:issue:alexec/agents#3");
  const words = (r, starts = false) => { const s = n.rowState(st, r, starts); return s && n.stateWords(s); };
  assert.equal(words(rows[0], true), "Starts next");
  assert.equal(words(rows[0]), "Waits: its turn");
  assert.equal(words(rows[1], true), "Waits: limit open-prs");
  assert.equal(words(rows[2]), "Waits: mode high");
  assert.deepEqual(n.rowState(st, rows[3], false), { kind: "waits", why: "main red", resume: "#9" });
  assert.equal(words(rows[4]), "Waits: blocked by #7");
  assert.equal(words(rows[5]), "Waits: on hold");
  // Autopilot off: only what the forge says.
  assert.equal(n.rowState(status("off"), rows[2], true), null);
  assert.equal(n.stateWords(n.rowState(null, rows[4], false)), "Waits: blocked by #7");
  assert.equal(n.blockedWords(row(5, 5, { ready: false })), "blocked");
  // Running: the issues whose lane Autopilot started, that forge/next leaves out; once each; no lead.
  assert.deepEqual(n.runningLanes(st, rows).map((r) => r.ref), ["github:issue:alexec/agents#8"]);
  assert.deepEqual(n.runningLanes(st, [...rows, row(8, 7)]), []);
  assert.equal(n.stateWords({ kind: "running", session: lane }), "Running");
});

test("the label filter keeps an issue with any one of its labels (#10152, #10154)", () => {
  const s = settings;
  const rows = [row(1, 1, { labels: ["bug"] }), row(2, 2, { labels: ["Polish", "ui"] }), row(3, 3)];
  assert.equal(n.labelled(rows, []).length, 3);
  assert.deepEqual(n.labelled(rows, ["polish"]).map((r) => r.place), [2]);
  assert.deepEqual(n.labelled(rows, ["BUG", "ui"]).map((r) => r.place), [1, 2]);
  assert.deepEqual(n.labelled(rows, ["docs"]), []);
  assert.deepEqual(s.parseLabels(" bug, Polish ,, bug ,polish"), ["bug", "Polish"]);
  assert.deepEqual(s.parseLabels("  "), []);
  assert.equal(s.parseLabels(Array.from({ length: 30 }, (_, i) => `l${i}`).join(",")).length, s.mostLabels);
  assert.equal(s.startsLabelledLine("high", []), "Starts High and Urgent work");
  assert.equal(s.startsLabelledLine("high", ["bug"]), "Starts High and Urgent work with the label bug");
  assert.equal(s.startsLabelledLine("lowest", ["bug", "polish"]), "Starts all work with any of the labels bug, polish");
  assert.equal(s.startsLabelledLine("off", ["bug"]), "Starts nothing");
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

test("a failed activity read keeps the last log and its own time, with why; an older machine is not a failure (#8274)", () => {
  const log = { entries: [{ at: 0, kind: "skipped", reason: "capacity near", run: 0 }] };
  const read = n.activityAfter({ log }, null, 1000);
  assert.deepEqual(read, { log, logRead: 1000 });
  assert.deepEqual(n.activityAfter({ failed: "bad JSON" }, read, 5000), { log, logRead: 1000, logProblem: "bad JSON" });
  assert.deepEqual(n.activityAfter({ failed: "bad JSON" }, null, 5000), { log: null, logProblem: "bad JSON" });
  assert.deepEqual(n.activityAfter({ missing: true }, read, 5000), { log: null, logMissing: true });
  assert.deepEqual(n.activityAfter({ log }, { log, logRead: 1000, logProblem: "bad JSON" }, 9000), { log, logRead: 9000 });
});

test("Next's summary, a state's detail line and a row's line (wireframes v2, #8276)", () => {
  const at = (ms) => (ms - Date.UTC(2001, 0, 1)) / 1000;
  const now = Date.parse("2026-11-26T12:00:00Z");
  const status = (mode, rows = [], lastRunAt) => ({ mode, rows, ...lastRunAt ? { lastRunAt: at(lastRunAt) } : {} });
  const r = row(812, 3, { title: "Calendar import" });
  const log = { entries: [{ at: at(now - 120_000), kind: "skipped", reason: "limit running", run: at(now - 120_000) }] };
  assert.deepEqual(n.nextSummary(status("on", [], now - 120_000), r, log, now),
    { head: "Autopilot: On, all work", paused: false, starts: "Starts next: #812 Calendar import", lastRun: "Last run 2 min ago: started nothing: limit running" });
  assert.equal(n.nextSummary(status("on"), undefined, null, now).lastRun, "Not run yet");
  assert.deepEqual(n.nextSummary(status("off"), undefined, null, now), { head: "Autopilot: Off · nothing starts on its own", paused: false, off: true });
  assert.equal(n.nextSummary(null, r, log, now), null);
  const blocker = { ref: "github:issue:alexec/agents#790", title: "Offline sync", why: "open", workedOn: [] };
  const blocked = row(701, 2, { ready: false, waitsFor: [blocker] });
  const rows = [row(790, 1), blocked];
  assert.equal(n.stateDetail(n.rowState(null, blocked, false), blocked, rows, 1), "Offline sync, row 2");
  assert.equal(n.stateDetail({ kind: "startsNext" }, r, rows), "when a place is free");
  assert.equal(n.stateDetail({ kind: "waits", why: "on hold" }, r, rows), undefined);
  // Sub-issues are only grouping in the forge (#10151): the line does not count them.
  const withProgress = row(790, 1, { reasons: ["priority high"] });
  withProgress.item.progress = { done: 3, total: 7 };
  assert.equal(n.rowLine(withProgress), "#790 · priority high");
  withProgress.item.priority = "high";
  withProgress.item.priorityName = "Critical";
  assert.equal(n.rowLine(withProgress), "#790 · priority Critical");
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

// The Fix column (#8278): the same words as WorkNextTests.swift.
test("each reason offers its fix", () => {
  const budget = { currency: "USD", spent: 48.1, estimate: 20, spentSeconds: 22800, estimateSeconds: 10800, pauseAt: 2 };
  const rows = [
    { ref: "#655", kind: "lead", state: "paused", reason: "over budget: $48.10 spent, 2.4× its estimate of $20.00. Raise the estimate to resume.", since: 0, budget },
    { ref: "#4208", kind: "lead", state: "waiting", reason: "limit running", since: 0 },
    { ref: "#11", kind: "lead", state: "waiting", reason: "limit open-prs", since: 0 },
    { ref: "#12", kind: "lead", state: "waiting", reason: "capacity near", since: 0 },
    { ref: "#13", kind: "lead", state: "waiting", reason: "mode high", since: 0 },
    { ref: "#14", kind: "lead", state: "paused", reason: "lead keeps stopping", session: "last", since: 0 },
    { ref: "#15", kind: "lead", state: "waiting", reason: "main red", since: 0 },
    { ref: "main", kind: "lead", state: "paused", reason: "main has been red since 10:42.", session: "fixmain", since: 0, url: "https://github.com/o/r/actions/runs/1" },
  ];
  const room = { working: 5, mostWorking: 5, places: ["s1"], openPRs: 3, mostOpenPRs: 7, capacity: "ok", total: 12, mostTotal: 50 };
  const st = { mode: "lowest", lastRunAt: 0, rows, room };
  const fixes = (number, opts = {}) => { const r = row(number, 1, opts); return n.rowFixes(n.rowState(st, r, false), r, st); };
  const over = row(655, 1);
  const overState = n.rowState(st, over, false);
  assert.deepEqual(overState, { kind: "waits", why: "over budget" });
  assert.equal(n.stateDetail(overState, over, [over], 0, st), "spent 2.4× its estimate");
  assert.deepEqual(fixes(655), [{ kind: "raiseEstimate", ref: "github:issue:alexec/agents#655" }]);
  const blocker = { ref: "github:issue:alexec/agents#790", title: "Offline sync", why: "open", workedOn: [] };
  assert.deepEqual(fixes(701, { ready: false, waitsFor: [blocker] }), [{ kind: "goTo", ref: blocker.ref }]);
  assert.deepEqual(fixes(733, { onHold: true }), [{ kind: "takeOffHold", ref: "github:issue:alexec/agents#733" }]);
  assert.deepEqual(fixes(4208), [{ kind: "showPlaces" }, { kind: "limits" }]);
  assert.equal(n.stateDetail({ kind: "waits", why: "limit running" }, row(4208, 1), [], 0, st), "12 of 50 sessions · 38 places available");
  assert.deepEqual(fixes(11), []);
  assert.equal(n.stateDetail({ kind: "waits", why: "limit open-prs" }, row(11, 1), [], 0, st), undefined);
  assert.deepEqual(fixes(12), [{ kind: "machineUse" }]);
  assert.deepEqual(fixes(13), [{ kind: "turnOn" }]);
  assert.deepEqual(fixes(14), [{ kind: "resume", ref: "#14" }, { kind: "lastLead", session: "last" }]);
  assert.deepEqual(fixes(15), [{ kind: "openFixMain", session: "fixmain" }]);
  const noSession = { ...st, rows: rows.map((r) => r.ref === "main" ? { ...r, session: undefined } : r) };
  const r15 = row(15, 1);
  assert.deepEqual(n.rowFixes(n.rowState(noSession, r15, false), r15, noSession), [{ kind: "openRun", url: "https://github.com/o/r/actions/runs/1" }]);
  assert.deepEqual(fixes(3), []);
  assert.equal(n.fixTitle({ kind: "goTo", ref: blocker.ref }), "Go to #790");
  assert.equal(n.fixFailed({ kind: "takeOffHold", ref: "x#733" }, "x#733", "no permission to edit labels"),
    "Take off hold failed for #733: no permission to edit labels. The row is back as it was.");
});

test("activity lines offer the same fix (#8278)", () => {
  const budget = { currency: "USD", spent: 41, estimate: 20, pauseAt: 2 };
  const st = { mode: "lowest", rows: [{ ref: "#655", kind: "lead", state: "paused", reason: "paused: over budget", since: 0, budget }] };
  const e = (kind, { ref, reason = "", session } = {}) => ({ at: 0, kind, reason, run: 0, role: "lead", ...ref ? { ref } : {}, ...session ? { session } : {} });
  assert.deepEqual(n.activityFix(e("skipped", { reason: "limit running (5 of 5)" }), st), { kind: "showPlaces" });
  assert.deepEqual(n.activityFix(e("startedLead", { ref: "#790", session: "lead" }), st), { kind: "openLead", session: "lead" });
  assert.deepEqual(n.activityFix(e("paused", { ref: "#655", reason: "over budget: $41 spent" }), st), { kind: "raiseEstimate", ref: "#655" });
  assert.equal(n.activityFix(e("paused", { ref: "#656", reason: "over budget: $41 spent" }), st), undefined);
  assert.deepEqual(n.activityFix(e("skipped", { reason: "capacity near" }), st), { kind: "machineUse" });
  assert.equal(n.activityFix(e("resumed", { ref: "#790" }), st), undefined);
  assert.equal(n.activityFix(e("skipped", { ref: "#733", reason: "on hold" }), st), undefined);
});

test("the summary says the room (#8278)", () => {
  const room = { working: 5, mostWorking: 5, places: [], openPRs: 3, mostOpenPRs: 7, capacity: "ok", total: 12, mostTotal: 50 };
  assert.equal(n.nextSummary({ mode: "lowest", lastRunAt: 0, rows: [], room }, undefined, null, 0).room,
    "12 of 50 sessions · 38 places available · capacity OK");
  assert.equal(n.roomWords({ ...room, openPRs: undefined, capacity: "full" }), "12 of 50 sessions · 38 places available · capacity full");
  const off = n.nextSummary({ mode: "off", rows: [] }, undefined, null, 0);
  assert.equal(off.off, true);
  assert.equal(off.room, undefined);
  assert.equal(n.nextSummary({ mode: "lowest", lastRunAt: 0, rows: [] }, undefined, null, 0).room, undefined);
  assert.equal(n.placesHead(room), "12 of 50 sessions · 38 places available");
  // An epic's own pause is on its row, not the strip.
  const over = { ref: "#655", kind: "lead", state: "paused", reason: "over budget: $48 spent", since: 0 };
  assert.equal(n.autopilotStrip({ mode: "lowest", lastRunAt: 0, rows: [over] }, 0).paused, false);
});

test("Raise estimate says if the new value resumes the epic (#8278)", () => {
  const b = { currency: "USD", spent: 48.1, estimate: 20, spentSeconds: 22800, estimateSeconds: 10800, pauseAt: 2 };
  assert.equal(n.raiseTitle("x#655", "Team billing"), "Raise the estimate of #655 Team billing");
  assert.equal(n.raiseSpent(b, { done: 5, total: 9 }), "Spent so far: $48.10, 6 h 20 min · 5 of 9 children closed");
  assert.equal(n.raiseNow(b), "Estimate now: $20.00, 3 h");
  assert.ok(n.raiseLine(b).startsWith("Autopilot paused it at 2× its estimate."));
  assert.equal(n.raiseResumes(b, 40), true);
  assert.equal(n.raiseVerdict(b, 40), "At $40 the epic resumes (spend is 1.2×).");
  assert.equal(n.raiseResumes(b, 22), false);
  assert.equal(n.raiseVerdict(b, 22), "At $22 the epic stays paused (spend is 2.2×). It resumes above $24.05.");
  assert.equal(n.raiseVerdict(b, 0), "Give an amount over $0.");
  assert.deepEqual(n.raiseSuggested(b), { dollars: 49, hours: 7 });
  assert.equal(n.workTime(2700), "45 min");
});
