// Reports ▸ Cost ▸ Statement (#5526): the months, the cost centre choices, the query and the words.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const s = await load("src/model/statement.ts");

const statement = (over = {}) => ({ month: "2026-11", scope: { kind: "org" }, closed: false, closesOn: "2026-12-05", tables: [],
  csv: "", count: 0, focusVersion: "1.3", ...over });

test("a statement can be of this month and the 12 before it, newest first; last month is asked first", () => {
  const months = s.statementMonths(new Date("2026-12-05T10:00:00Z"));
  assert.equal(months.length, 13);
  assert.deepEqual(months[0], { value: "2026-12", title: "December 2026" });
  assert.equal(months[12].value, "2025-12");
  assert.equal(s.lastMonth(new Date("2026-01-03T00:00:00Z")), "2025-12");
});

test("an admin picks all, a centre or no cost centre; a holder their centres only", () => {
  const centres = [{ id: "platform", name: "Platform" }];
  assert.deepEqual(s.centreChoices(true, centres, []), [["*", "All"], ["platform", "Platform"], ["", "No cost centre"]]);
  assert.deepEqual(s.centreChoices(false, [], ["platform"]), [["*", "All my cost centres"], ["platform", "platform"]]);
  assert.deepEqual(s.statementQuery({ kind: "org" }, "2026-11", "platform"), { month: "2026-11", scope: { kind: "org" }, centre: "platform" });
  assert.deepEqual(s.statementQuery({ kind: "org" }, "2026-11", "*"), { month: "2026-11", scope: { kind: "org" } });
  assert.deepEqual(s.statementQuery({ kind: "me" }, "2026-11", "platform"), { month: "2026-11", scope: { kind: "me" } });
});

test("the header says what it is of, whether it is final, and only a centre's has a Shared column", () => {
  const open = statement({ centre: "platform", centreName: "Platform", centreCode: "P-1042" });
  assert.equal(s.statementHeading(open, "Acme", "USD"), "Statement: Platform (P-1042) · November 2026 · USD");
  assert.equal(s.statusWords(open), "Open until 5 Dec 2026. Figures can still change.");
  assert.equal(s.statusWords(statement({ closed: true })), "Closed 5 Dec 2026. Final.");
  assert.equal(s.statementOf(statement({ centre: "" }), "Acme"), "No cost centre");
  assert.equal(s.statementOf(statement(), "Acme"), "Acme");
  assert.ok(s.showsShared(open));
  assert.ok(!s.showsShared(statement({ centre: "" })));
  assert.equal(s.statementFile(open), "statement-2026-11-platform.csv");
  assert.equal(s.statementFile(statement({ centre: "" })), "statement-2026-11-no-cost-centre.csv");
});

test("a seat line is final only at the close; an estimate says so", () => {
  const line = { key: "seat:claude", kind: "seat", name: "Seats", direct: 40, shared: 0, total: 40, seatSpread: true };
  assert.equal(s.lineCaption(line, false), "Seat spread, final at the close");
  assert.equal(s.lineCaption(line, true), "Seat spread");
  assert.equal(s.lineCaption({ ...line, seatSpread: undefined, estimated: true }, false), "Estimated");
  assert.equal(s.lineCaption({ ...line, seatSpread: undefined }, false), null);
  assert.equal(s.amountOrDash(0, "USD"), "–");
});
