import { test } from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { load } from "./load.mjs";

const fixture = JSON.parse(await readFile(new URL("./machine-status.json", import.meta.url), "utf8"));
const { machineShownStatus } = await load("src/model/machineSetup.ts");
const { shownStatusDot } = await load("src/model/machineRow.ts");
const { hostAnswers } = await load("src/model/capabilities.ts");
const { Store } = await load("src/model/store.ts");
const { mergeHostRows } = await load("src/model/hostNotes.ts");

test("machine status matches the model cases", () => {
  const cases = fixture.stepCases.map(([join, runtimes, signIn, kind, text]) => {
    const states = [join, runtimes, signIn];
    const steps = fixture.stepIDs.map((id, index) => ({ id, state: states[index] }));
    return { name: states.join(", "), setup: { steps, startedAt: 10 }, kind, text };
  }).concat(fixture.extraCases);
  for (const { name, setup, kind, text } of cases) {
    for (const [power, state] of fixture.powerRows) {
      for (const connected of [false, true]) {
        const online = connected && hostAnswers(state);
        const shown = machineShownStatus(setup, online);
        assert.deepEqual(shown,
          online ? { kind, text } : { kind: "offline", text: "Offline" }, `${power}: ${name}`);
        assert.equal(shownStatusDot(shown, "online"), online ? fixture.dots[kind] : "offline");
      }
    }
  }
});

test("late lists and notes do not restore an older status", () => {
  let stateChanged;
  const store = new Store({
    state: { kind: "open" },
    onNotification() {},
    onState(callback) { stateChanged = callback; },
  });
  store.load = async () => {};
  store.sealWaiting = async () => {};
  for (const { source, seq, connected, state, setup, text } of fixture.updates) {
    if (source === "list") {
      const row = { id: "box", name: "Box", platform: "linux", version: "1", state, reach: "direct",
        seq, seqFrom: "run", setup };
      store.takeHosts(mergeHostRows([row], store.hosts.value, store.hostNotes, store.hostNoteGeneration));
      store.acceptMachineStatusRows();
    } else if (source === "note") {
      store.hostChanged({ host: "box", state, seq, seqFrom: "run", setup });
      clearTimeout(store.settling.get("box"));
    } else {
      stateChanged({ kind: connected ? "open" : "connecting" });
    }
    const row = store.hosts.value[0];
    assert.equal(machineShownStatus(row.setup, store.machineStatusOnline("box")).text, text);
  }
});
