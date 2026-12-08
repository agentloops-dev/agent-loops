// Cost ▸ Reports' totals and words (#1811), as ReportTotalsTests has them on the window and the Remote.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const r = await load("src/model/reports.ts");

const row = (over = {}) => ({
  at: "2026-10-21", person: "bea", personName: "Bea", host: "H1", hostName: "Bea's Mac", folder: "shop", runtime: "claude",
  cost: {}, inputTokens: 0, outputTokens: 0, thoughtTokens: 0, cachedReadTokens: 0, cachedWriteTokens: 0, turns: 0,
  unpricedTurns: 0, workingSeconds: 0, waitingSeconds: 0, ...over,
});

// #2670: the same project on two machines adds up as one; a folder in no project is "No project".
test("rows add up by project across machines", () => {
  const rows = [
    row({ project: "p-agents", projectName: "Agents", cost: { USD: 1 } }),
    row({ host: "H2", hostName: "Box", folder: "agents", project: "p-agents", projectName: "Agents", cost: { USD: 2 } }),
    row({ folder: "tmp", cost: { USD: 4 } }),
  ];
  const t = r.reportTotals(rows, "project");
  assert.deepEqual(t.groups.map((g) => g.name), [r.noProject, "Agents"]);
  assert.equal(t.groups[1].cost.USD, 3);
});

test("rows add up by each dimension, largest first", () => {
  const rows = [
    row({ cost: { USD: 1 }, inputTokens: 100, turns: 1, workingSeconds: 60 }),
    row({ person: "", personName: "", host: "H9", hostName: "Old box", folder: "", cost: { USD: 3 }, turns: 2 }),
    row({ person: "al", personName: "Al", host: "H2", hostName: "Al's Mac", runtime: "codex", cost: { USD: 2 }, cachedReadTokens: 999 }),
    row({ at: "2026-10-20", cost: { USD: 0.5 }, outputTokens: 50, thoughtTokens: 5, cachedWriteTokens: 5 }),
  ];
  const people = r.reportTotals(rows, "person");
  assert.deepEqual(people.groups.map((g) => g.name), [r.removedOwner, "Al", "Bea"]);
  assert.equal(people.total.cost.USD, 6.5);
  assert.equal(people.groups[2].tokens, 160);
  assert.equal(people.groups[2].turns, 1);
  assert.deepEqual(r.reportTotals(rows, "folder").groups.map((g) => g.name), ["shop", r.noFolder]);
  assert.deepEqual(r.reportTotals(rows, "machine").groups.map((g) => g.name), ["Old box", "Al's Mac", "Bea's Mac"]);
  const runtimes = r.reportTotals(rows, "runtime", (id) => id === "claude" ? "Claude" : "Codex");
  assert.deepEqual(runtimes.groups.map((g) => g.name), ["Claude", "Codex"]);
  assert.equal(r.share(people, people.groups[0]), 1);
  assert.equal(r.share(people, people.groups[2]), 0.5);
});

test("nothing priced is shared out by tokens", () => {
  const t = r.reportTotals([row({ inputTokens: 10 }), row({ folder: "b", inputTokens: 40 })], "folder");
  assert.deepEqual(t.currencies, []);
  assert.equal(r.share(t, t.groups[1]), 0.25);
  assert.equal(r.line(t.groups[0]), "40 tokens · 0 turns · 0s working");
});

test("an export is named by its range and day", () => {
  assert.equal(r.exportName("week", "csv", new Date(2026, 9, 21, 9)), "report-week-2026-10-21.csv");
  assert.equal(r.exportName("threeMonths", "jsonl", new Date(2026, 0, 2)), "report-threeMonths-2026-01-02.jsonl");
});

test("scopes (#1804): the ways to add up, a budget's words, a group view (#5278)", () => {
  assert.equal(r.scopeKey({ kind: "org" }), "org");
  assert.equal(r.isGroupView({ scope: { kind: "group", group: "g1" } }), true);
  assert.equal(r.isGroupView({ scope: { kind: "me" } }), false);
  const rows = [row({ cost: { USD: 2 } }), row({ person: "al", personName: "Al", cost: { USD: 1 } })];
  const t = r.reportTotals(rows, "person");
  assert.equal(t.total.cost.USD, 3, "the total counts each row once");
  const now = new Date(Date.UTC(2026, 9, 11, 0, 0, 0));
  assert.equal(r.forecastUSD(100, now), 310);
  assert.match(r.budgetWords(100, 250, now), /of .*250.* this month · forecast .*310.*, over budget$/);
});

test("Spend: a budget of the lens, Warn only or Stop (#5522)", () => {
  const now = new Date(Date.UTC(2026, 9, 11, 0, 0, 0));
  const until = (Date.UTC(2026, 10, 1) - Date.UTC(2001, 0, 1)) / 1000;
  const budget = { id: "centre:plat:month", scope: "centre", of: "plat", amount: 4000, currency: "USD", period: "month", mode: "warn" };
  const under = { budget, name: "Platform", spent: 1000, state: "under", until, stopped: false };
  assert.match(r.budgetStatusWords(under, now), /^Platform · .*1,000.* of .*4,000.* this month · forecast .*3,100.* · Warn only$/);
  assert.equal(r.budgetModeWords({ ...under, spent: 3300, state: "warning" }), "Warn only · 82% used");
  const stopped = { ...under, budget: { ...budget, mode: "stop" }, spent: 4100, state: "reached", stopped: true };
  assert.equal(r.budgetModeWords(stopped), "Stop · New turns stopped until 1 November");
  assert.doesNotMatch(r.budgetStatusWords(stopped, now), /forecast/);
  const day = { ...stopped, budget: { ...stopped.budget, period: "day" } };
  assert.match(r.budgetStatusWords(day, now), / today · Stop · New turns stopped until 00:00 UTC$/);
});

test("each scope is named on the pane (#2071)", () => {
  assert.equal(r.scopeNote({ kind: "me" }), "Your machines.");
  assert.equal(r.scopeNote({ kind: "org" }), "Everyone’s machines.");
  assert.match(r.meNote(true), /^Your machines\. .*Reports ▸ Spend/);
  // Only an admin is sent to Reports ▸ Spend (#2200).
  assert.equal(r.meNote(false), "Your machines. An admin sees more.");
  assert.doesNotMatch(r.meNote(false), /Reports ▸ Spend/);
});

test("a late answer to another scope is not taken for this one (#2201)", () => {
  assert.equal(r.sameScope(undefined, { kind: "me" }), true);
  assert.equal(r.sameScope({ kind: "me" }, { kind: "org" }), false);
  assert.equal(r.sameScope({ kind: "org" }, { kind: "org" }), true);
});

// Outcomes and Time (#2019): the counts each machine adds to its rows.
const counts = (over) => ({ sessions: 0, failedSessions: 0, prsOpened: 0, prsMerged: 0, prsReverted: 0, mergeSeconds: 0, waits: 0,
  waitBuckets: [0, 0, 0, 0, 0, 0], workflowRuns: 0, workflowFailures: 0, ...over });
test("outcomes add up by person, merged first, with the cost of each merged pull request", () => {
  const rows = [
    row({ cost: { USD: 8 }, counts: counts({ sessions: 3, prsOpened: 2, prsMerged: 2, prsReverted: 1, mergeSeconds: 7200 }) }),
    row({ person: "al", personName: "Al", cost: { USD: 1 }, workingSeconds: 60, waitingSeconds: 180,
      counts: counts({ sessions: 1, waits: 3, waitBuckets: [1, 0, 2, 0, 0, 0] }) }),
    // A machine before #2019 sends no counts.
    row({ person: "cy", personName: "Cy", cost: { USD: 2 }, workingSeconds: 100 }),
  ];
  const out = r.outcomeTotals(rows, "person", "merged");
  assert.deepEqual(out.groups.map((g) => g.name), ["Bea", "Al", "Cy"]);
  assert.equal(out.total.merged, 2);
  assert.equal(out.total.sessions, 4);
  assert.equal(r.outcomeLine(out.groups[0]), `2 merged of 2 opened · 1 revert · ${new Intl.NumberFormat(undefined, { style: "currency", currency: "USD" }).format(4)} a merged pull request · 1h from start to merge · 3 sessions`);
  assert.equal(r.outcomeLine(out.groups[2]), "0 merged of 0 opened · 0 sessions");

  const time = r.outcomeTotals(rows, "person", "waiting");
  assert.equal(time.groups[0].name, "Al");
  assert.equal(r.waitingShare(time.groups[0]), 0.75);
  assert.equal(r.medianWait(time.groups[0].buckets), "5 to 15 minutes");
  assert.equal(r.medianWait([0, 0, 0, 0, 0, 0]), null);
  assert.equal(r.timeLine(time.groups[0]), "Waiting for a person 75% of the time · 3 waits, the middle one 5 to 15 minutes · 1m working");
  assert.equal(r.timeLine(time.groups[2]), "Waiting for a person 0% of the time · no waits · 2m working");
});

// Runtimes, Adoption and Workflows (#2019).
test("runtimes by cost, workflows failing first, adoption by the week", () => {
  const usd = (n) => new Intl.NumberFormat(undefined, { style: "currency", currency: "USD" }).format(n);
  const rows = [
    row({ at: "2026-10-21", cost: { USD: 6 }, turns: 4, unpricedTurns: 1, counts: counts({ sessions: 4, failedSessions: 1, prsMerged: 3 }) }),
    row({ at: "2026-10-20", person: "al", personName: "Al", runtime: "codex", cost: { USD: 1 }, turns: 2, workingSeconds: 600,
      workflow: "nightly", counts: counts({ sessions: 2, workflowRuns: 2, workflowFailures: 1, failedSessions: 1 }) }),
    row({ at: "2026-10-18", person: "al", personName: "Al", runtime: "codex", turns: 1, workflow: "review", workingSeconds: 60,
      counts: counts({ workflowRuns: 3 }) }),
  ];
  const runtimes = r.outcomeTotals(rows, "runtime", "cost");
  assert.deepEqual(runtimes.groups.map((g) => g.name), ["claude", "codex"]);
  assert.equal(r.runtimeLine(runtimes.groups[0]), `${usd(6)} · 3 merged · ${usd(2)} a merged pull request · 1 of 4 sessions failed (25%) · 1 turn not priced`);

  const flows = r.outcomeTotals(r.workflowRows(rows), "workflow", "failing");
  assert.deepEqual(flows.groups.map((g) => g.name), ["nightly", "review"]);
  assert.equal(r.workflowLine(flows.groups[0]), `1 of 2 runs failed · ${usd(0.5)} a run · 5m working a run`);
  assert.equal(r.workflowLine(r.outcomeTotals([], "workflow", "failing").total), "0 of 0 runs failed");

  assert.equal(r.weekOf("2026-10-21T15"), "2026-10-19");
  assert.equal(r.weekOf("2026-10-18"), "2026-10-12");
  const weeks = r.adoption(rows);
  assert.deepEqual(weeks.map((w) => [w.week, w.people, w.sessions, w.runtimes, w.workflows]), [["2026-10-19", 2, 6, 2, 1], ["2026-10-12", 1, 0, 1, 1]]);
  assert.equal(r.adoptionLine(weeks[0]), "2 active people · 3 sessions a person · 2 runtimes · 1 workflow");
  assert.equal(r.adoptionLine(r.adoption(rows, true)[0]), "6 sessions · 2 runtimes · 1 workflow");
  assert.equal(r.weekTitle("2026-10-19"), "The week of 19 Oct");
});

// Saved views and digests (#2019).
test("a saved view's words and its digest", () => {
  const usd = (n) => new Intl.NumberFormat(undefined, { style: "currency", currency: "USD" }).format(n);
  const view = { id: "v1", name: "Monday digest", page: "outcomes", scope: { kind: "org" }, range: "week", by: "folder" };
  assert.equal(r.viewWords(view, "Acme"), "Outcomes · Acme · The last 7 days · By Folder");
  assert.equal(r.viewWords({ ...view, by: "colour" }, "Acme"), "Outcomes · Acme · The last 7 days");
  const rows = [
    row({ cost: { USD: 10 }, counts: counts({ sessions: 4, prsMerged: 2, failedSessions: 1, waits: 1, waitBuckets: [0, 1, 0, 0, 0, 0] }) }),
    row({ workflow: "nightly", cost: { USD: 2 }, counts: counts({ workflowRuns: 3, workflowFailures: 2 }) }),
  ];
  assert.equal(r.digestText(view, "Acme", { range: "week", rows, admin: true }), [
    "Monday digest: Acme, the last 7 days",
    `${usd(12)} spent · 2 pull requests merged · ${usd(6)} a merged pull request · 4 sessions`,
    "Workflow nightly failed 2 of 3 runs.",
    "The middle wait for a person was 1 to 5 minutes.",
    "1 session ended in an error.",
  ].join("\n"));
});

test("Delete… names the view, and a refused copy is not the control plane (#2262, #2263)", () => {
  assert.match(r.deleteViewWords("Monday digest"), /^Delete Monday digest\?/);
  assert.doesNotMatch(r.noCopy, /control plane/);
});

test("each range has a spoken name and each page says what its bars measure, as ReportWords has them (#2440)", () => {
  assert.deepEqual(r.ranges.map((x) => r.rangeSpoken[x]), ["Day", "Week", "Month", "3 months"]);
  const captions = [r.spendBarCaption, ...Object.values(r.barCaption)];
  assert.equal(new Set(captions).size, 5);
  for (const c of captions) assert.match(c, /^Each bar is/);
});

// #4938: Cost's Open Reports on the Mac names the range in the address.
test("the address's range opens the page on it, and an unknown one is left out", () => {
  assert.equal(r.rangeAsked("range=month"), "month");
  assert.equal(r.rangeAsked("range=threeMonths"), "threeMonths");
  assert.equal(r.rangeAsked("range=year"), undefined);
  assert.equal(r.rangeAsked(""), undefined);
  assert.equal(r.rangeAsked(undefined), undefined);
});

test("the lens is in the address, and Me leaves it out (#5279)", () => {
  assert.deepEqual(r.lensAsked(undefined), { kind: "me" });
  assert.deepEqual(r.lensAsked("range=week"), { kind: "me" });
  assert.deepEqual(r.lensAsked("lens=org"), { kind: "org" });
  assert.deepEqual(r.lensAsked("lens=project:p1&range=week"), { kind: "project", project: "p1" });
  assert.deepEqual(r.lensAsked("lens=project:"), { kind: "me" });
  assert.equal(r.lensQuery("range=week", { kind: "project", project: "p1" }), "range=week&lens=project:p1");
  assert.equal(r.lensQuery("lens=org&range=week", { kind: "me" }), "range=week");
  assert.equal(r.lensQuery(undefined, { kind: "me" }), "");
});

test("the title names the lens, and By leaves out its dimension (#5279)", () => {
  assert.equal(r.lensTitle("Spend", { kind: "me" }, undefined), "Spend");
  assert.equal(r.lensTitle("Spend", { kind: "project", project: "p1" }, "Agents"), "Spend · Project Agents");
  assert.equal(r.lensTitle("Spend", { kind: "org" }, undefined), "Spend · Organisation");
  assert.ok(!r.dimensionsFor({ kind: "project", project: "p1" }).includes("project"));
  assert.ok(r.dimensionsFor({ kind: "me" }).includes("project"));
});

test("Cost's Tokens tab orders and says tokens, not cost (#6884)", async () => {
  const r = await load("src/model/reports.ts");
  const row = (person, inputTokens, usd) => ({ person, personName: person, cost: { USD: usd }, inputTokens, outputTokens: 0, thoughtTokens: 0,
    cachedWriteTokens: 0, turns: 1, unpricedTurns: 0, workingSeconds: 0, waitingSeconds: 0 });
  const rows = [row("a", 10, 9), row("b", 1000, 1)];
  assert.deepEqual(r.reportTotals(rows, "person").groups.map((g) => g.id), ["a", "b"]);
  const t = r.reportTotals(rows, "person", undefined, "tokens");
  assert.deepEqual(t.groups.map((g) => g.id), ["b", "a"]);
  assert.equal(r.share(t, t.groups[0]), 1);
  assert.equal(r.share(t, t.groups[1]), 0.01);
  assert.ok(!r.line(t.groups[0], "tokens").includes("$"));
});

// #5524: a priced figure says its basis; "At least" only when some turns still have no price.
test("a group's line marks Estimated, Seat spread and Not priced", () => {
  const rows = [
    row({ runtime: "codex", cost: { USD: 2 }, estimatedCost: { USD: 2 }, estimatedTurns: 3, turns: 3 }),
    row({ runtime: "cursor", cost: { USD: 1 }, seatCost: { USD: 1 }, turns: 2, unpricedTurns: 2 }),
    row({ runtime: "claude", cost: { USD: 4 }, turns: 1 }),
  ];
  const t = r.reportTotals(rows, "runtime");
  const by = Object.fromEntries(t.groups.map((g) => [g.id, g]));
  assert.match(r.line(by.codex), /Estimated$/);
  assert.doesNotMatch(r.line(by.codex), /At least/);
  assert.match(r.line(by.cursor), /^At least .*Seat spread · Not priced \(2 turns\)$/);
  assert.deepEqual(r.basisMarks(by.claude), []);
  assert.doesNotMatch(r.line(by.claude, "tokens"), /Estimated|Seat/);
  const note = r.basisNote(t.total);
  assert.match(note, /^Estimated is from a model price table/);
  assert.match(note, /Seat spread/);
  assert.match(note, /Not priced/);
  assert.equal(r.basisNote(r.reportTotals([row({ cost: { USD: 1 } })], "runtime").total), "");
});

// #5525: total spend is AI plus Compute, a machine's hours at its provider's list price.
test("a group's line splits its cost into AI and Compute", () => {
  const compute = (usd, method = "direct") => row({ runtime: "", cost: { USD: usd }, charge: { project: "p", method, kind: "compute" } });
  const t = r.reportTotals([row({ cost: { USD: 3 } }), compute(1.5), compute(0.5, "idle")], "person");
  assert.equal(t.total.compute.USD, 2);
  assert.match(r.line(t.total), /^\$5\.00 · AI \$3\.00 · Compute \$2\.00 · /);
  assert.doesNotMatch(r.line(t.total, "tokens"), /Compute/);
  assert.match(r.basisNote(t.total), /provider’s list price/);
  const byRuntime = r.reportTotals([row({ cost: { USD: 3 } }), compute(1.5)], "runtime");
  assert.deepEqual(byRuntime.groups.map((g) => g.name), ["claude", "Compute"]);
  // With no machine priced, the line is as before.
  const none = r.reportTotals([row({ cost: { USD: 3 } })], "person");
  assert.deepEqual(r.kindParts(none.total), []);
  assert.equal(r.basisNote(none.total), "");
});
