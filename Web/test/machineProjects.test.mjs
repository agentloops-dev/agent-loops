// The New Machine project picker (#7625), as the window's MachineProjectsSection.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const m = await load("src/model/machineProjects.ts");
const many = Array.from({ length: 20 }, (_, i) => ({ id: `p${i}`, name: i === 3 ? "Alpha" : `proj-${i}`, repository: i === 5 ? undefined : { url: `https://github.com/o/r${i}.git`, branch: "main" } }));

test("the filter ignores case and keeps all for empty text", () => {
  assert.equal(m.matchProjects(many, "ALPHA").length, 1);
  assert.equal(m.matchProjects(many, "  ").length, 20);
});
test("pages hold eight and clamp", () => {
  const p = m.pageOf(many, 2);
  assert.deepEqual([p.items.length, p.from, p.to, p.last], [4, 17, 20, 2]);
  assert.equal(m.pageOf(many, 9).page, 2);
});
test("Return acts on one pullable match only", () => {
  assert.equal(m.returnChoice(m.matchProjects(many, "alpha"), "alpha")?.id, "p3");
  assert.equal(m.returnChoice(m.matchProjects(many, "proj-5"), "proj-5"), undefined);
  assert.equal(m.returnChoice(many, ""), undefined);
});
test("the line says where, or why not", () => {
  assert.equal(m.repositoryLine(many[0]), "github.com/o/r0 · main");
  assert.equal(m.repositoryLine(many[5]), "proj-5 has no Git URL.");
});


test("only selected projects with a repository can be sent", () => {
  assert.deepEqual(m.pullableProjectIds(many, new Set(["p3", "p8"])), ["p3", "p8"]);
  assert.deepEqual(m.pullableProjectIds(many, new Set(["p5", "missing"])), []);
  assert.deepEqual(m.pullableProjectIds(many, new Set()), []);
});

test("a refused make restores both selected projects", async () => {
  const { Store } = await load("test/store-call.ts");
  const calls = [];
  const store = new Store({
    onNotification: () => {},
    onState: () => {},
    call: async (method, params) => {
      calls.push({ method, params });
      return { workspace: { state: "failed", reason: "Provider refused" } };
    },
  });
  const draft = { provider: "do", name: "machine-1", options: {}, projects: ["p3", "p8"] };
  await store.makeMachine(draft);
  assert.deepEqual(calls, [{
    method: "providers/create",
    params: { id: "do", name: "machine-1", options: {}, projects: ["p3", "p8"] },
  }]);
  assert.deepEqual(store.newMachineAsk.value, { provider: "do", again: draft, problem: "Provider refused" });
});

test("the recent projects are the newest three that can be pulled", () => {
  const ps = many.map((p) => ({ ...p, folders: [{ folder: `/w/${p.id}/` }] }));
  const at = (n) => new Date(2026, 0, n).toISOString();
  const sessions = [{ cwd: "/w/p1", createdAt: at(1) }, { cwd: "/w/p2", createdAt: at(5) }, { cwd: "/w/p1", createdAt: at(9) },
    { cwd: "/w/p5", createdAt: at(20) }, { cwd: "/w/p7", createdAt: at(3) }, { cwd: "/w/p8", createdAt: at(2) }, { cwd: "/x", createdAt: at(30) }];
  assert.deepEqual(m.recentProjects(ps, sessions).map((p) => p.id), ["p1", "p2", "p7"]);
  assert.deepEqual(m.recentProjects(ps, []), []);
});
