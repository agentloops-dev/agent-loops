// The card's status and the sidebar's group agree on every state (#8228). Swift wrote the table
// (StatusAgreementTests): every combination of what StatusShape and AgentGroup read, with the shape,
// group and smart group Swift gives. The web's shapeOf, groupOf and home must give the same, and
// where shape and group differ, the table must say why (byDesign or knownBugs).
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";
import { cases } from "./fixtures.mjs";

const groups = await load("src/model/groups.ts");
const status = await load("src/model/status.ts");
const sidebar = await load("src/model/sidebar.ts");

const table = cases("status/agreement.json");
const rows = table.rows.map((cells) => Object.fromEntries(table.columns.map((c, i) => [c, cells[i]])));

/** The row's agent, made from the parts as the table's `about` says. */
function agentOf(row) {
  const agent = { ...table.parts.base, state: row.state, outcomeAsked: row.outcomeAsked };
  const report = table.parts.report[row.report];
  if (report !== null) agent.report = report;
  const wait = table.parts.eventWait[row.eventWait];
  if (wait !== null) agent.eventWait = wait;
  if (row.endedReason !== null) agent.endedReason = row.endedReason;
  if (row.allowance) agent.continueWhenBack = table.parts.continueWhenBack;
  return agent;
}

const label = (row) => table.columns.slice(0, 7).map((c) => `${c}=${row[c]}`).join(" ");

test("the table holds every combination once", () => {
  const seen = new Set(rows.map(label));
  assert.equal(seen.size, rows.length);
  const counts = ["state", "report", "outcomeAsked", "eventWait", "endedReason", "allowance", "isComingBack"]
    .map((c) => new Set(rows.map((r) => r[c])).size);
  assert.equal(rows.length, counts.reduce((a, b) => a * b, 1));
});

test("the web gives the shape, group and smart group Swift gives, on every row", () => {
  const wrong = [];
  for (const row of rows) {
    const agent = agentOf(row);
    const got = { shape: status.shapeOf(agent, row.isComingBack), group: groups.groupOf(agent), smart: sidebar.home(agent, false) };
    const want = { shape: row.shape, group: row.group, smart: row.smart };
    if (JSON.stringify(got) !== JSON.stringify(want)) wrong.push(`${label(row)}: web ${JSON.stringify(got)}, Swift ${JSON.stringify(want)}`);
  }
  assert.deepEqual(wrong.slice(0, 20), [], `${wrong.length} rows differ`);
});

test("the card and the sidebar agree, or the table says why", () => {
  const reasons = new Set([...Object.keys(table.byDesign), ...Object.keys(table.knownBugs)]);
  const wrong = [];
  for (const row of rows) {
    const agrees = table.agree[row.shape].includes(row.group);
    if (agrees ? row.why !== null : !reasons.has(row.why)) wrong.push(`${label(row)}: ${row.shape} / ${row.group}, why ${row.why}`);
    // Needs You lists exactly what is under the Needs you heading.
    if ((row.smart === "needsYou") !== (row.group === "needsAttention")) wrong.push(`${label(row)}: smart ${row.smart}, group ${row.group}`);
  }
  assert.deepEqual(wrong.slice(0, 20), [], `${wrong.length} rows`);
});
