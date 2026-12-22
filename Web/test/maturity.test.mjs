// Features show the maturity of capabilities listed in Packages/Wire/maturity.json (#6052).
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { load } from "./load.mjs";

const list = [
  { capability: "chat.branch/1", level: "beta", title: "Branches", issue: 1 },
  { capability: "work.cache/1", level: "pilot", title: "Work cache", issue: 2, clients: ["mac"] },
];

test("a capability that is not listed is GA, and a pilot shows only on its clients (#6052)", async () => {
  const m = await load("src/model/maturity.ts");
  assert.equal(m.maturityOf("host.wire/1", list), "ga");
  assert.equal(m.maturityOf("chat.branch/1", list), "beta");
  assert.equal(m.showsFeature("work.cache/1", list), false);
  assert.equal(m.showsFeature("host.wire/1", list), true, "GA shows everywhere");
});

test("the page's list is Packages/Wire's, and its words are the window's (#6052)", async () => {
  const { earlyFeatures } = await load("src/protocol/maturity.generated.ts");
  const wire = JSON.parse(readFileSync(new URL("../../Packages/Wire/maturity.json", import.meta.url), "utf8"));
  assert.deepEqual(earlyFeatures, wire.capabilities);
  const { maturityWords } = await load("src/model/maturity.ts");
  const { MaturityBadge } = await load("src/views/MaturityBadge.tsx");
  const kit = readFileSync(new URL("../../Packages/AgentsKit/Sources/AgentsKitCore/Model/Maturity.swift", import.meta.url), "utf8");
  assert.equal(MaturityBadge({ level: "ga" }), null);
  for (const [level, { badge, help }] of Object.entries(maturityWords)) {
    const view = MaturityBadge({ level });
    assert.equal(view.props.children, badge);
    assert.equal(view.props.title, help);
    assert.ok(kit.includes(`case .${level}: ${JSON.stringify(badge)}`), `${level}'s badge is the window's`);
    assert.ok(kit.includes(`case .${level}: ${JSON.stringify(help)}`), `${level}'s help line is the window's`);
  }
});

test("a page older than its host shows the host's level, the lowest where no one part runs it (#6579)", async () => {
  const m = await load("src/model/maturity.ts");
  // A part that says none is older than #6579: the page's own list.
  assert.equal(m.saidMaturity("chat.branch/1", undefined, list), "beta");
  // One that says its levels: not named is GA there, named is its level, one the page does not know is its own.
  assert.equal(m.saidMaturity("chat.branch/1", {}, list), "ga");
  assert.equal(m.saidMaturity("host.wire/1", { "host.wire/1": "alpha" }, list), "alpha");
  assert.equal(m.saidMaturity("chat.branch/1", { "chat.branch/1": "later" }, list), "beta");
  assert.equal(m.lowestMaturity("chat.branch/1", [{}, { "chat.branch/1": "alpha" }], list), "alpha");
  assert.equal(m.lowestMaturity("chat.branch/1", [], list), "beta");
});
