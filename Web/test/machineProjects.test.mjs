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
