// A machine's page follows an install to its end without being opened again (#8012).
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const { Store } = await load("test/kept-entry.ts");

const row = (id) => ({ id, name: id, platform: "linux", version: "1", state: "online", reach: "direct" });
const codex = (availability) => ({
  runtime: { id: "codex", name: "Codex", executable: "codex-acp", arguments: [] },
  availability, checkedAt: "2026-12-04T00:00:00Z", outdated: false,
});
const installing = codex({ installing: {} });
const installed = codex({ available: { path: "/tools/codex" } });

function fakeLink() {
  let notify = () => {};
  const lists = [];
  return {
    lists,
    notify: (method, params, host) => notify(method, params, host),
    onNotification: (f) => { notify = f; },
    onState: () => {},
    call: (method) => {
      if (method === "runtimes/list") return new Promise((resolve) => lists.push(resolve));
      if (method === "machines/list" || method === "agents/list" || method === "folders/list" || method === "pins/list") {
        return Promise.resolve([]);
      }
      return Promise.reject(new Error(`no ${method}`));
    },
  };
}

const codexOn = (store, host) => store.runtimes.value[host]?.find((r) => r.runtime.id === "codex");

test("runtime/changed moves a machine's runtime from Installing to installed", () => {
  const link = fakeLink();
  const store = new Store(link);
  store.takeHosts([row("server")]);
  store.runtimes.value = { server: [installing] };
  link.notify("runtime/changed", installed, "server");
  assert.ok("available" in codexOn(store, "server").availability);
});

test("a list asked while installing, answered after the install's end was heard, does not put Installing back", async () => {
  const link = fakeLink();
  const store = new Store(link);
  store.takeHosts([row("server")]);
  store.runtimes.value = { server: [installing] };
  const reading = store.reloadRuntimeList("server");
  link.notify("runtime/changed", installed, "server");
  link.lists.shift()([installing]);
  await reading;
  assert.ok("available" in codexOn(store, "server").availability, "the older list was kept over the end of the install");
});

test("a list asked after the last runtime/changed is taken as it is", async () => {
  const link = fakeLink();
  const store = new Store(link);
  store.takeHosts([row("server")]);
  store.runtimes.value = { server: [installing] };
  link.notify("runtime/changed", installing, "server");
  const reading = store.reloadRuntimeList("server");
  link.lists.shift()([installed]);
  await reading;
  assert.ok("available" in codexOn(store, "server").availability);
});
