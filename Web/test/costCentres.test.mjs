// Settings ▸ Cost Centres and Spend ▸ By ▸ Cost centre (#5521): the page's words and the arithmetic.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const c = await load("src/model/costCentres.ts");
const r = await load("src/model/reports.ts");

const platform = { id: "platform", name: "Platform", code: "P-1042", holders: ["u-priya"], showPeople: false };
const mobile = { id: "mobile", name: "Mobile", holders: [], showPeople: true };
const rule = (from, value, centre, match = "project") => ({ from, match, value, centre });

test("a new centre's id comes from its name and is not taken", () => {
  assert.equal(c.centreID("Platform & Infra", []), "platform-infra");
  assert.equal(c.centreID("Platform", ["platform"]), "platform-2");
  assert.equal(c.centreID("££", []), "centre");
  assert.match(c.centreID("x".repeat(100), []), /^[a-z0-9_-]{1,64}$/);
});

test("a centre's rules are its own, oldest first", () => {
  const all = { centres: [platform, mobile], rules: [rule("2026-10-01", "docs", "platform"), rule("2026-01-01", "agents", "platform"), rule("2026-02-01", "app", "mobile")] };
  assert.deepEqual(c.rulesOf(all, "platform").map((x) => x.value), ["agents", "docs"]);
  assert.deepEqual(c.rulesOf(all, "").map((x) => x.value), []);
});

test("a later rule for the same project says which it replaces", () => {
  const first = rule("2026-01-01", "agents", "platform");
  const later = rule("2026-10-01", "agents", "mobile");
  const all = { centres: [platform, mobile], rules: [first, later] };
  assert.equal(c.replacesWords(all, later), "Replaces 1 Jan 2026 rule.");
  assert.equal(c.replacesWords(all, first), null);
});

test("a centre with rules is not removed; removing one takes its rules", () => {
  const all = { centres: [platform, mobile], rules: [rule("2026-01-01", "agents", "platform"), rule("2026-01-01", "docs", "platform")] };
  assert.equal(c.removeRefusal(all, platform), "Platform has 2 rules. Move or remove them first.");
  assert.equal(c.removeRefusal(all, mobile), null);
  assert.deepEqual(c.withoutCentre(all, "platform"), { centres: [mobile], rules: [] });
});

test("a rule before today warns that reports change", () => {
  assert.equal(c.pastWarning("2026-10-01", "Platform", "2026-12-05"),
    "Spend since 1 Oct 2026 moves to Platform in reports. Last month’s statement changes only if it is not closed.");
  assert.equal(c.pastWarning("2026-12-05", "Platform", "2026-12-05"), null);
});

test("edits change one centre or rule and keep the rest", () => {
  const all = { centres: [platform], rules: [] };
  const renamed = c.withCentre(all, { ...platform, name: "Infra" });
  assert.deepEqual(renamed.centres.map((x) => x.name), ["Infra"]);
  assert.deepEqual(c.withCentre(all, mobile).centres.map((x) => x.id), ["platform", "mobile"]);
  const a = rule("2026-01-01", "agents", "platform");
  const added = c.withRule(all, null, a);
  assert.equal(added.rules.length, 1);
  const moved = c.withRule(added, added.rules[0], { ...a, centre: "" });
  assert.equal(moved.rules[0].centre, "");
  assert.equal(c.withoutRule(moved, moved.rules[0]).rules.length, 0);
});

test("By ▸ Cost centre: direct plus shared, No cost centre last, the totals add up", () => {
  const rows = c.centreTotals([
    { key: "", cost: { USD: 50 }, shared: { USD: -20 } },
    { key: "mobile", cost: { USD: 10 }, shared: { USD: 5 } },
    { key: "platform", cost: { USD: 30 }, shared: { USD: 15 } },
    { key: "gone", cost: { USD: 1 } },
  ], [platform, mobile]);
  assert.deepEqual(rows.map((x) => x.name), ["Platform", "Mobile", "gone", "No cost centre"]);
  assert.deepEqual(rows.map((x) => x.total.USD), [45, 15, 1, 30]);
  assert.equal(rows.reduce((sum, x) => sum + x.total.USD, 0), 91);
  assert.deepEqual(c.centreTotals(undefined, []), []);
});

test("amounts: by currency, and a dash for none", () => {
  assert.equal(c.amountWords({}), "–");
  assert.equal(c.amountWords({ USD: 0.001 }), "–");
  assert.match(c.amountWords({ USD: 12.3 }), /12\.30/);
  assert.match(c.amountWords({ USD: 1, EUR: 2 }), / \+ /);
});

test("Spend's organisation lens adds up by cost centre first; other lenses and pages do not", () => {
  assert.equal(r.dimensionsFor({ kind: "org" }, undefined, true)[0], "costCentre");
  assert.ok(!r.dimensionsFor({ kind: "me" }, undefined, true).includes("costCentre"));
  assert.ok(!r.dimensionsFor({ kind: "org" }).includes("costCentre"));
  assert.equal(r.dimensionTitle.costCentre, "Cost centre");
  assert.equal(r.viewBy({ by: "costCentre" }), "costCentre");
});

test("the shared cost key is said on the page", () => {
  assert.match(c.sharedKey, /share of direct spend/);
  assert.match(c.sharedKey, /Unassigned spend is never spread/);
});

test("Charge to names the centre of the feature, else the project, from its day on (#8970)", () => {
  const centres = { centres: [platform, mobile], rules: [
    rule("2026-11-01", "shop", "platform"),
    rule("2026-11-01", "feature:cost", "mobile", "feature"),
    rule("2026-11-25", "feature:cost", "", "feature"),
  ] };
  assert.equal(c.centreOn(centres, "2026-11-10", "feature:cost", "shop")?.name, "Mobile");
  assert.equal(c.centreOn(centres, "2026-11-26", "feature:cost", "shop")?.name, "Platform");
  assert.equal(c.centreOn(centres, "2026-10-31", undefined, "shop"), null);
  assert.equal(c.chargeCentreName(centres, "shop", [], new Date("2026-12-08T12:00:00Z")), "Platform");
  assert.equal(c.chargeCentreName(null, "shop", []), null);
});

test("Charge to shows the chosen issue, else the centre, else Unassigned (#8970)", async () => {
  const s = await load("src/model/sessionCharge.ts");
  const ref = { key: { provider: "github", instance: "github.com", scopeKind: "repository", scopeID: "o/r", itemKind: "issue", itemID: "42" } };
  assert.equal(s.chargePreview([ref], [], "", "Platform"), "#42");
  assert.equal(s.chargePreview(undefined, [], "", "Platform"), "Platform");
  assert.equal(s.chargePreview(undefined, [], "", null), "Unassigned");
});
