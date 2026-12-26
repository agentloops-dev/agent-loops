// The guided Google Compute Engine set-up on the web (#7803), as the window's GoogleSetupWords
// (#7800): the IDs and files it takes, the check's words and admin message, the options' titles
// and cost, which providers New Machine opens at Choose a machine, and the model's calls against a
// fake control plane, a key passed once to the carrier.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const w = await load("test/googleSetup.ts");

test("a project ID, a zone and a VM name as Google takes them", () => {
  assert.equal(w.projectID(" my-agents-1 "), "my-agents-1");
  assert.equal(w.projectID("short"), undefined);
  assert.equal(w.projectID("1project"), undefined);
  assert.equal(w.projectID("my-project-"), undefined);
  assert.equal(w.projectID("My-Project"), undefined);
  assert.equal(w.projectID("a".repeat(31)), undefined);
  assert.equal(w.zoneName("us-central1-a"), "us-central1-a");
  assert.equal(w.zoneName("US"), undefined);
  assert.equal(w.vmName("agents-1"), "agents-1");
  assert.equal(w.vmName("a"), "a");
  assert.equal(w.vmName("agents-"), undefined);
  assert.equal(w.vmName("1agents"), undefined);
  assert.equal(w.vmName("a".repeat(64)), undefined);
  assert.equal(w.nextName(["agents-1", "agents-2", "other"]), "agents-3");
});

test("a key file names its account and project; a configuration file names its pool", () => {
  const key = JSON.stringify({ type: "service_account", client_email: "sa@p.iam.gserviceaccount.com", private_key: "k", project_id: "my-project" });
  assert.deepEqual(w.keyFile(key), { account: "sa@p.iam.gserviceaccount.com", project: "my-project" });
  assert.equal(w.keyFile(JSON.stringify({ type: "external_account" })), undefined);
  assert.equal(w.keyFile("not json"), undefined);
  const config = { type: "external_account", audience: "//iam.googleapis.com/projects/1/locations/global/workloadIdentityPools/pool/providers/gh" };
  assert.equal(w.configFile(JSON.stringify(config)), "pool/providers/gh");
  assert.equal(w.configFile(JSON.stringify({ type: "external_account" })), "external_account");
  assert.equal(w.configFile(key), undefined);
});

test("the ways: attached first when the carrier found it, and chosen when it works", () => {
  const attached = { deployment: "x", methods: [{ method: "attached", available: true, account: "vm@p.iam", project: "p" }] };
  assert.deepEqual(w.ways(attached), ["attached", "oauth", "federation", "serviceAccountKey"]);
  assert.deepEqual(w.ways(undefined), ["oauth", "federation", "serviceAccountKey"]);
  assert.equal(w.firstWay(attached), "attached");
  assert.equal(w.firstWay({ ...attached, methods: [{ ...attached.methods[0], available: false }] }), "oauth");
  assert.equal(w.attachedLine(attached.methods[0], "gce-1"), "gce-1 is a Compute Engine VM: it uses its own service account (vm@p.iam), with no key.");
  assert.deepEqual(w.googleCommands("p1", "us-central1-a", "oauth"),
    { preset: "gcp-compute-api", project: "p1", zone: "us-central1-a", user: "agents", credential: "oauth" });
  assert.equal(w.googleRefusal("denied", "x"), "Google did not connect: you chose Cancel or Deny.");
  assert.equal(w.googleRefusal(undefined, "Something else."), "Something else.");
});

test("the check says what an admin does, with the page and the message to copy (W-G3)", () => {
  const ok = { project: "p1", state: "connected", createProven: false };
  assert.ok(w.usable(ok));
  assert.equal(w.checkLine(ok), "✓ Compute Engine is on · ✓ you can list VMs");
  assert.equal(w.checkLine({ ...ok, createProven: true }), "✓ Compute Engine is on · ✓ you can make VMs");
  const off = { project: "p1", state: "api_disabled", createProven: false };
  assert.ok(!w.usable(off));
  assert.equal(w.problem(off), "Compute Engine is not turned on in “p1”.");
  assert.equal(w.pageButton(off), "Turn It On in Google Cloud");
  assert.equal(w.adminMessage(off, "me@x"),
    "Please turn on the Compute Engine API in the Google Cloud project p1: https://console.cloud.google.com/apis/library/compute.googleapis.com?project=p1");
  const denied = { project: "p1", state: "permission_denied", createProven: false, permission: "compute.instances.create" };
  assert.match(w.problem(denied), /Google says it needs compute\.instances\.create\.$/);
  assert.match(w.adminMessage(denied, "me@x"), /^Please give me@x the role Compute Instance Admin \(v1\)/);
  assert.equal(w.adminMessage({ ...denied, message: "Given." }, "me@x"), "Given.");
  assert.ok(w.adminFixes("billing_disabled") && !w.adminFixes("scope_missing"));
  assert.ok(w.needsReconnect("scope_missing") && !w.needsReconnect("api_disabled"));
  // Only Google Cloud's console opens from the check.
  assert.equal(w.consolePage("https://console.cloud.google.com/iam-admin/iam?project=p1"), "https://console.cloud.google.com/iam-admin/iam?project=p1");
  assert.equal(w.consolePage("https://example.com/"), undefined);
  assert.equal(w.projectTitle({ id: "p1", name: "Agents" }), "Agents (p1)");
  assert.equal(w.projectTitle({ id: "p1", name: "p1" }), "p1");
});

test("the options' titles, costs and zones, and the firewall command to copy", () => {
  const schema = { properties: {
    zone: { enum: ["us-central1-a", "europe-west1-b"], "x-titles": { "us-central1-a": "Iowa (us-central1-a)" } },
    machineType: { enum: ["e2-small", "c3-standard-4"], "x-costs": { "e2-small": "about $12/month" }, "x-prices": "Prices of 2026-12.",
      "x-sizes": { "c3-standard-4": { zones: ["us-central1-a"] } } },
  } };
  const zone = w.optionField(schema, "zone");
  const type = w.optionField(schema, "machineType");
  assert.deepEqual(w.optionChoices(zone), ["us-central1-a", "europe-west1-b"]);
  assert.equal(w.optionTitle("us-central1-a", zone), "Iowa (us-central1-a)");
  assert.equal(w.optionTitle("europe-west1-b", zone), "europe-west1-b");
  assert.equal(w.machineTitle("e2-small", type), "e2-small · about $12/month");
  assert.ok(w.offered("c3-standard-4", "us-central1-a", type));
  assert.ok(!w.offered("c3-standard-4", "europe-west1-b", type));
  assert.ok(w.offered("e2-small", "europe-west1-b", type));
  assert.match(w.costLine("e2-small", type), /^Google charges about \$12\/month while the VM runs.*Prices of 2026-12\.$/);
  assert.match(w.costLine("c3-standard-4", type), /The build has no price for c3-standard-4/);
  assert.equal(w.firewallCommand("Port 22 is closed. Run `gcloud compute firewall-rules create allow-ssh --allow tcp:22`."),
    "gcloud compute firewall-rules create allow-ssh --allow tcp:22");
  assert.equal(w.firewallCommand("Port 22 is open."), undefined);
  assert.equal(w.vmPage("p1", "us-central1-a", "agents-1"),
    "https://console.cloud.google.com/compute/instancesDetail/zones/us-central1-a/instances/agents-1?project=p1");
});

const google = { id: "g1", name: "Google Cloud p1", capabilities: ["list", "start", "stop", "create"], preset: "gcp-compute-api", workspaces: [],
  current: true, secrets: {}, kind: "commands", contract: 1, credential: { method: "oauth", account: "me@x", state: "connected" } };
const droplets = { id: "do", name: "DO", capabilities: ["list", "create"], preset: "digitalocean-api", workspaces: [], current: true, secrets: {}, kind: "commands", contract: 1 };

test("the card says the connection's state, its account and a set-up after Close", () => {
  const c = google.credential;
  assert.ok(w.isGuidedGoogle(google));
  assert.ok(!w.isGuidedGoogle({ ...google, credential: undefined }));
  assert.equal(w.googleChip(c, false), "Connected");
  assert.equal(w.googleChip(c, true), "Offline");
  assert.equal(w.googleChip({ ...c, state: "api_disabled" }, false), "Needs you");
  assert.equal(w.googleAccountLine(c), "me@x · Google sign-in");
  assert.equal(w.googleAccountLine({ method: "attached", state: "connected" }), "the machine’s identity");
  assert.equal(w.googleNote(c, "mac", false), undefined);
  assert.match(w.googleNote(c, "mac", true), /^mac keeps the Google connection and is offline/);
  assert.match(w.googleRemoveNote(c, "mac"), /The Google sign-in is revoked/);
  assert.doesNotMatch(w.googleRemoveNote({ ...c, method: "serviceAccountKey" }, "mac"), /revoked/);
  assert.equal(w.vmsSettingUp({ ...google, workspaces: [{ id: "agents-1", name: "agents-1", state: "running", joining: true }] }), "1 VM setting up");
  assert.equal(w.connectedAs({ method: "serviceAccountKey", account: "sa@p", state: "connected" }), "✓ Connected as sa@p with a service account key");
});

test("New Machine opens a guided Google provider at Choose a machine, on a control plane with providers.google/3", () => {
  assert.deepEqual(w.googleMakers([google, droplets]).map((p) => p.id), ["g1"]);
  assert.deepEqual(w.guidedAsk([google, droplets], "g1", true), { kind: "google", provider: "g1" });
  assert.equal(w.guidedAsk([google, droplets], "g1", false), undefined);
  assert.equal(w.guidedAsk([google, droplets], "do", true), undefined);
  assert.deepEqual(w.guidedAsk([{ ...google, default: true }, droplets], undefined, true), { kind: "google", provider: "g1" });
  assert.equal(w.guidedAsk([google, { ...droplets, default: true }], undefined, true), undefined);
});

test("Connect with a key passes it once to the carrier; reads, options and Make VM name the provider", async () => {
  const asked = [];
  const p = new w.Providers({
    call: async (method, params) => {
      asked.push({ method, params });
      if (method === "providers/add") return { ...google, credential: { method: "serviceAccountKey", state: "connected" } };
      if (method === "providers/update") throw new w.CallFailed(-32001, "That project has a provider.", { reason: "exists" });
      if (method === "providers/discover") return params.read === "check"
        ? { deployment: "compute", methods: [], check: { project: "p1", state: "connected", createProven: false } }
        : params.provider ? { deployment: "compute", methods: [], projects: [{ id: "p1" }], nextCursor: "n" }
        : { deployment: "compute", methods: [{ method: "attached", available: false, reason: "Not a VM." }] };
      if (method === "providers/options") return { schema: { properties: {} } };
      if (method === "providers/create") return { workspace: { id: "agents-1", name: "agents-1", state: "creating" }, joining: true };
      if (method === "providers/list") return { providers: [google] };
      if (method === "groups/list") return { groups: [] };
      if (method === "pool/list") return { pools: [] };
      if (method === "providers/refresh") return {};
      throw new Error(method);
    },
  });
  const secrets = { GOOGLE_SERVICE_ACCOUNT_KEY: "{key}" };
  const added = await p.googleSave({ name: "Google Cloud p1", kind: "commands", commands: w.googleCommands("p1", "us-central1-a", "serviceAccountKey"), machine: "m1", secrets });
  assert.deepEqual(added, { id: "g1" });
  assert.deepEqual(asked.filter((a) => a.method === "providers/add").map((a) => a.params.secrets), [secrets]);
  assert.deepEqual(p.list.value.map((x) => x.id), ["g1"]);
  assert.deepEqual(await p.googleSave({ id: "g1", name: "Google Cloud p2", kind: "commands" }), { refused: "That project has a provider.", reason: "exists" });

  assert.equal((await p.googleDiscover("m1")).methods[0].method, "attached");
  assert.deepEqual(asked.at(-1).params, { preset: "gcp-compute-api", machine: "m1" });
  assert.equal((await p.googleRead("g1", "check")).check.state, "connected");
  await p.googleRead("g1", "projects", "n");
  assert.deepEqual(asked.at(-1).params, { preset: "gcp-compute-api", provider: "g1", read: "projects", cursor: "n" });

  await p.googleOptions("g1");
  assert.ok(p.googleOptionsCache.has("g1"));
  const made = await p.googleCreate({ id: "g1", name: "agents-1", options: { zone: "us-central1-a", machineType: "e2-small" } });
  assert.equal(made.workspace.name, "agents-1");
  assert.deepEqual(asked.find((a) => a.method === "providers/create").params,
    { id: "g1", name: "agents-1", options: { zone: "us-central1-a", machineType: "e2-small" } });
  // The page keeps no key: only the call that sent it held it.
  assert.ok(!JSON.stringify(p.list.value).includes("{key}"));
});
