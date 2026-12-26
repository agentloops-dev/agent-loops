// The list page pattern (#10252): Find, the empty words, and the rows of Connectors, Workflows, Machines and Artifacts.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const list = await load("src/model/listPage.ts");
const mcp = await load("src/model/hostedMCP.ts");
const wf = await load("src/model/workflows.ts");
const ml = await load("src/model/machineList.ts");
const art = await load("src/model/artifactsList.ts");

test("Find matches name, kind or state without case or accents", () => {
  const rows = [{ id: "1", name: "Café", kind: "http", state: "Works" }, { id: "2", name: "git", kind: "stdio", state: "Sign in again" }];
  assert.deepEqual(list.findRows(rows, "cafe").map((r) => r.id), ["1"]);
  assert.deepEqual(list.findRows(rows, " SIGN ").map((r) => r.id), ["2"]);
  assert.equal(list.findRows(rows, "").length, 2);
  assert.equal(list.findRows(rows, "zzz").length, 0);
});

test("the empty words name the project, and say when Find leaves nothing", () => {
  assert.equal(list.listEmptyWords("connectors", "Agents", false), "No connectors in Agents.");
  assert.equal(list.listEmptyWords("connectors", "Agents", true), "No connectors match in Agents.");
  assert.equal(list.listEmptyWords("machines", undefined, false), "No machines.");
});

test("rows go by name as a person counts", () => {
  assert.deepEqual(list.byName([{ id: "a", name: "m10" }, { id: "b", name: "m2" }]).map((r) => r.name), ["m2", "m10"]);
});

test("a connector says Sign in again, Needs you, or how it does", () => {
  const server = (check, extra = {}) => ({ name: "n", transport: "http", check, hosted: false, ...extra });
  assert.equal(mcp.connectorState(server("signIn")), "Sign in again");
  assert.equal(mcp.connectorState(server("waiting")), "Needs you");
  assert.equal(mcp.connectorState(server("answered")), "Works");
  assert.equal(mcp.connectorState(server("failed")), "Not working");
  assert.equal(mcp.connectorState(server("unchecked")), "Not started");
  assert.equal(mcp.connectorRows([server("answered", { name: "b" }), server("failed", { name: "a" })])[0].id, "a");
});

test("a workflow's kind is what fires it, each once, and its state is On or Off", () => {
  const byHand = { triggers: [] };
  assert.equal(wf.workflowKind(byHand), "By hand");
  const events = { triggers: [{ unrecognised: { name: "ci.finished", keys: {} } }, { unrecognised: { name: "ci.finished", keys: {} } }] };
  assert.equal(wf.workflowKind(events), "ci.finished");
  assert.equal(wf.workflowState({ isEnabled: false }), "Off");
  assert.equal(wf.workflowState({}), "On");
});

test("Machines lists every machine: one with no folder in the shown project, and one that only runs the control plane (#10619)", () => {
  const host = (id, extra = {}) => ({ id, name: id, platform: "Linux", version: "1", state: "online", reach: "local", ...extra });
  const rows = ml.machinePageRows(
    [host("mac", { platform: "macOS" }), host("box", { workspace: { providerName: "DigitalOcean" } }), host("plane", { roles: ["control"] }), host("other")],
    "mac", (h) => h.state);
  assert.deepEqual(rows.map((r) => [r.name, r.kind]),
    [["box", "Linux · DigitalOcean"], ["This Mac", "macOS"], ["other", "Linux"], ["plane", "Linux · Runs the control plane, no agents"]]);
});

test("Artifacts list by name, with competing versions said, and a deleted one left out", () => {
  const a = (name, extra = {}) => ({ id: name, topic: "p", ref: `agents:artifact:p#${name}`, name, kind: "document", head: "h", versions: 2, created: "", updated: "", ...extra });
  const rows = art.artifactRows([a("b"), a("a", { heads: ["x", "y"] }), a("c", { deleted: true })]);
  assert.deepEqual(rows.map((r) => [r.name, r.kind, r.state]), [["a", "Document", "Competing versions"], ["b", "Document", "Published"]]);
  assert.equal(art.artifactLine({ versions: 1, updated: "today" }), "1 version, updated today");
});

test("artifacts are read a page at a time, to a bound", async () => {
  let calls = 0;
  const all = await art.readArtifacts("p", async (ask) => { calls++; return { artifacts: [{ id: String(calls) }], next: "more", ...ask.cursor ? {} : {} }; });
  assert.equal(calls, art.mostPages);
  assert.equal(all.length, art.mostPages);
});

test("artifact rows are newest first, ties by name then ref (#10444)", () => {
  const a = (ref, name, updated) => ({ ref, name, updated, kind: "document", versions: 1 });
  const rows = art.artifactRows([a("r3", "b", "2026-01-01T00:00:00Z"), a("r2", "a10", "2026-02-01T00:00:00Z"),
    a("r1", "a2", "2026-02-01T00:00:00Z"), a("r0", "a2", "2026-02-01T00:00:00Z"), a("r4", "z", "2026-03-01T00:00:00.5Z")]);
  assert.deepEqual(rows.map((r) => r.id), ["r4", "r0", "r1", "r2", "r3"]);
});

test("workflows are the last run first, the never-run after them by name (#10462)", () => {
  const w = (id, name, lastFiredAt) => ({ id, name, lastFiredAt });
  const rows = wf.workflowsNewestFirst([w("1", "zed"), w("2", "older", 100), w("3", "abe"), w("4", "recent", 200), w("0", "abe")]);
  assert.deepEqual(rows.map((r) => r.id), ["4", "2", "0", "3", "1"]);
});
