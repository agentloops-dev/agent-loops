// The guided Coder set-up on the web (#7805), as the window's CoderSetupWords (#7801): the
// words and refusals, the quota box, which providers New Machine opens at Choose a machine, and
// the model's calls against a fake control plane, the token passed once to the carrier.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const w = await load("test/coderSetup.ts");

test("a deployment's host, the provider's name and a workspace's page", () => {
  assert.equal(w.coderHost("https://coder.acme.dev"), "coder.acme.dev");
  assert.equal(w.coderHost(" coder.acme.dev:8443 "), "coder.acme.dev:8443");
  assert.equal(w.coderProviderName("https://coder.acme.dev"), "Coder coder.acme.dev");
  assert.equal(w.workspacePage("https://coder.acme.dev", "alex", "dev"), "https://coder.acme.dev/@alex/dev");
  assert.equal(w.workspacePage("https://coder.acme.dev", undefined, "dev"), "https://coder.acme.dev/workspaces");
});

test("a refusal says one fix, by the control plane's reason (#9829)", () => {
  assert.deepEqual(w.coderRefusal("denied", "", "https://coder.acme.dev"), { text: "Coder did not connect: you chose Deny on coder.acme.dev.", fix: "signIn" });
  assert.equal(w.coderRefusal("unreachable", "Coder did not answer.", "x").fix, "checkAgain");
  assert.equal(w.coderRefusal("scope_missing", "", "x").fix, "token");
  assert.equal(w.coderRefusal(undefined, "Something else.", "x").text, "Something else.");
});

test("the token command asks for the least scopes, or the ones to make workspaces", () => {
  assert.match(w.tokenCommand(undefined, "https://c.dev", false), /--scope coder:workspaces\.operate --scope workspace:ssh --scope user:read$/);
  assert.match(w.tokenCommand(undefined, "https://c.dev", true), /--scope coder:workspaces\.create/);
  // Coder lets an owner make a token of at most 168h by default (#10557).
  assert.match(w.tokenCommand(undefined, "https://c.dev", false), /coder tokens create --name dragon-rider --lifetime 168h /);
  assert.equal(w.tokenCommand({ method: "token", available: true, command: "coder tokens create x" }, "https://c.dev", false), "coder tokens create x");
  assert.match(w.adminSteps(undefined, "https://c.dev"), /^1\. Start Coder at https:\/\/c\.dev with --oauth2-provider-enable\./);
});

test("the quota box gives credits, never a price, and turns Make Workspace off when over", () => {
  assert.equal(w.quota({ allowed: true }).over, false);
  assert.deepEqual(w.quota({ allowed: true, quotaConsumed: 2, quotaBudget: 10 }).over, false);
  assert.equal(w.quota({ allowed: false, reason: "quota", quotaConsumed: 10, quotaBudget: 10 }).over, true);
  assert.equal(w.noCreate({ allowed: false, reason: "quota" }), undefined);
  assert.match(w.noCreate({ allowed: false, reason: "no_permission" }), /coder:workspaces\.create/);
});

test("a template New Machine cannot fill is made in Coder", () => {
  const plain = { templateId: "t", versionId: "v", parameters: [{ name: "region", type: "string", required: true, supported: true }] };
  assert.equal(w.inCoderOnly(plain, "Docker"), undefined);
  assert.match(w.inCoderOnly({ ...plain, externalAuth: [{ id: "github", displayName: "GitHub", authenticated: false }] }, "Docker"), /needs your GitHub sign-in/);
  assert.match(w.inCoderOnly({ ...plain, parameters: [{ name: "x", type: "list(string)", required: true, supported: false }] }, "Docker"), /cannot fill/);
});

test("an operation looks for its workspace, or says why it stopped", () => {
  assert.ok(w.isLooking({ state: "unknown" }));
  assert.ok(!w.isLooking({ state: "created" }));
  assert.equal(w.stoppedLine({ state: "cancelled", name: "dev" }), "Set-up was cancelled. dev is kept in Coder.");
  assert.equal(w.stoppedLine({ state: "failed", name: "dev", reason: "Coder said no." }), "Coder said no.");
  assert.equal(w.stoppedLine({ state: "selected", name: "dev" }), undefined);
  assert.match(w.newOperation(), /^op-[0-9a-f-]{36}$/);
});

test("the card says the connection's state and its account", () => {
  const coder = { deployment: "https://coder.acme.dev", userId: "u", username: "alex", method: "token", state: "connected" };
  assert.equal(w.coderChip(coder, false), "Connected");
  assert.equal(w.coderChip(coder, true), "Offline");
  assert.equal(w.coderChip({ ...coder, state: "expired" }, false), "Disconnected");
  assert.equal(w.coderAccountLine(coder), "coder.acme.dev · alex · scoped token");
  assert.equal(w.coderNote(coder, "mac", false), undefined);
  assert.match(w.coderNote({ ...coder, state: "disconnected" }, "mac", false), /Reconnect as alex/);
  assert.match(w.coderRemoveNote(coder, "mac"), /deletes no workspace/);
});

const guided = { id: "c1", name: "Coder", capabilities: ["list", "start", "stop"], preset: "coder-api", workspaces: [], current: true, secrets: {}, kind: "commands", contract: 1,
  coder: { deployment: "https://c.dev", userId: "u", method: "oauth", state: "connected" } };
const droplets = { id: "do", name: "DO", capabilities: ["list", "create"], preset: "digitalocean-api", workspaces: [], current: true, secrets: {}, kind: "commands", contract: 1 };

test("New Machine opens a guided Coder provider at Choose a machine (#7805)", () => {
  assert.deepEqual(w.coderMakers([guided, droplets]).map((p) => p.id), ["c1"]);
  assert.deepEqual(w.coderMakers([{ ...guided, machineOffline: true }]), []);
  assert.equal(w.guidedCoderAsk([guided, droplets], "c1"), "c1");
  assert.equal(w.guidedCoderAsk([guided, droplets], "do"), undefined);
  // With none asked: the default, else a plain maker first, else the guided one.
  assert.equal(w.guidedCoderAsk([guided, droplets], undefined), undefined);
  assert.equal(w.guidedCoderAsk([{ ...guided, default: true }, droplets], undefined), "c1");
  assert.equal(w.guidedCoderAsk([guided], undefined), "c1");
});

test("Connect with Token stages the token on the carrier, then adds the provider naming it (#9829)", async () => {
  const asked = [];
  const p = new w.Providers({
    call: async (method, params) => {
      asked.push({ method, params });
      if (method === "providers/stage") return { staged: "st-1", machine: "m1", coder: { deployment: "https://c.dev", userId: "u", method: "token", state: "checking" } };
      if (method === "providers/add") return { ...guided, id: "c2" };
      throw new Error(method);
    },
  });
  p.list.value = [];
  const answer = await p.coderConnect({ preset: "coder-api", deployment: "https://c.dev", method: "token", token: "secret", machine: "m1" }, "Coder c.dev");
  assert.deepEqual(answer, { id: "c2" });
  assert.deepEqual(asked.map((a) => a.method), ["providers/stage", "providers/add"]);
  // The add names the staged token, never the token.
  assert.deepEqual(asked[1].params, { name: "Coder c.dev", kind: "commands", machine: "m1", staged: "st-1" });
  assert.deepEqual(p.list.value.map((x) => x.id), ["c2"]);
});

test("a refused call answers the words and the reason; the first page of choices is cached", async () => {
  const p = new w.Providers({
    call: async (method, params) => {
      if (method === "providers/discover") throw new w.CallFailed(-32001, "Coder did not answer.", { reason: "unreachable" });
      if (method === "providers/options") return { schema: {}, coder: { workspaces: [{ id: "w", name: "dev" }], create: { allowed: false }, fetchedAt: 0 }, ...(params.cursor ? { page: 2 } : {}) };
      throw new Error(method);
    },
  });
  assert.deepEqual(await p.coderDiscover({ preset: "coder-api", deployment: "https://c.dev" }), { refused: "Coder did not answer.", reason: "unreachable" });
  await p.coderOptions({ id: "c1" });
  assert.equal(p.coderOptionsCache.get("c1").coder.workspaces[0].name, "dev");
  p.coderOptionsCache.clear();
  await p.coderOptions({ id: "c1", cursor: "next" });
  assert.equal(p.coderOptionsCache.size, 0);
});

test("a disabled Use says it waits for a project (#10561)", () => {
  assert.equal(w.coderWords.chooseProject(true), "Choose a project to pull");
  assert.equal(w.coderWords.chooseProject(false), "Add a project with a Git address");
});
