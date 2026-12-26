// A warm pool's machine under Machines (#10625): listed as its pool's, never with the claim's steps (#7110), with no
// start, stop or delete of its own, and left out of the pickers.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const row = await load("src/model/machineRow.ts");
const setup = await load("src/model/machineSetup.ts");
const picker = await load("src/model/machinePicker.ts");
const move = await load("src/model/moveToMachine.ts");

const workspace = { provider: "do", providerName: "DigitalOcean", workspace: "ws-1", workspaceName: "dev-1", workspaceState: "running",
  canStart: true, canStop: true, startWhenUsed: false, current: true };
const held = (state) => ({ id: "h1", name: "dev-1", state: "online", workspace, warmPool: { pool: "pool1", name: "dev", state } });
const mine = { id: "h2", name: "build-box", state: "online", workspace };

test("a pool's machine says its pool, never the claim's steps", () => {
  const steps = { startedAt: 0, steps: [{ id: "signIn", state: "waiting" }, { id: "smoke", state: "waiting" }] };
  assert.deepEqual(setup.machineShownStatus(steps, true, held("ready").warmPool), { text: "Ready in warm pool dev", kind: "pooled" });
  assert.equal(setup.machineShownStatus(undefined, true, held("setting-up").warmPool).text, "Setting up in warm pool dev");
  assert.equal(setup.machineShownStatus(undefined, false, held("making").warmPool).text, "Being made for warm pool dev");
  assert.equal(setup.machineShownStatus(undefined, true, held("failed").warmPool).kind, "failed");
  assert.equal(row.shownStatusDot(setup.machineShownStatus(undefined, true, held("ready").warmPool), "online"), "online");
});

test("the pool owns its machine: the row offers no start, stop or delete", () => {
  assert.deepEqual(row.machineActions(held("ready"), "mac"), { start: false, stop: false, delete: false, remove: false });
  assert.deepEqual(row.machineActions(mine, "mac"), { start: false, stop: true, delete: true, remove: false });
});

test("pickers and Move to leave a pool's machine out", () => {
  const shown = picker.sections([held("ready"), mine], [], []).flatMap((s) => s.machines.map((m) => m.id));
  assert.deepEqual(shown, ["h2"]);
  assert.deepEqual(move.moveTargets([held("ready"), mine], "h3").map((m) => m.id), ["h2"]);
});
