// The guided AWS EC2 set-up on the web (#7804), as the window's AWSSetupWords (#7802): the words
// and refusals, the instance rows and the cost box, which providers New Machine opens at Choose a
// machine, and the model's calls against a fake control plane, the IAM user's key passed once.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const w = await load("test/awsSetup.ts");

const instructions = { roleName: "AgentLoopsEC2-agents", trustPolicy: "{trust}", permissionsPolicy: "{perms}", sourcePolicy: "{source}",
  consoleUrl: "https://console.aws.amazon.com/iam/home" };
const attempt = { attempt: "a1", revision: 1, state: "awaiting_admin", expiresAt: 0, machine: "m1", machineName: "devbox", partition: "aws",
  account: "123456789012", region: "us-east-1", tagKey: "agents", sourceMode: "instance_profile", externalId: "ext", instructions };
const aws = { partition: "aws", account: "123456789012", roleArn: "arn:aws:iam::123456789012:role/AgentLoopsEC2-agents",
  sourceMode: "instance_profile", region: "us-east-1", tagKey: "agents", generation: 1, state: "connected", capabilities: ["list", "start", "stop"] };

test("an account ID is 12 digits, with spaces and dashes left out", () => {
  assert.equal(w.accountID("1234-5678-9012"), "123456789012");
  assert.equal(w.accountID(" 123456789012 "), "123456789012");
  assert.equal(w.accountID("12345678901"), undefined);
  assert.equal(w.accountID("12345678901a"), undefined);
});

test("the admin's steps name the role, and an IAM user's key comes first", () => {
  assert.equal(w.adminTitle(attempt), "An administrator of account 123456789012 makes the role AgentLoopsEC2-agents in IAM.");
  assert.match(w.sourceLine({ ...attempt, sourcePrincipal: "arn:role/carrier" }), /instance profile \(arn:role\/carrier\)\.$/);
  assert.match(w.adminSteps(attempt), /^In IAM for account 123456789012, make the role AgentLoopsEC2-agents:\n1\. /);
  const user = { ...attempt, sourceMode: "iam_user", instructions: { ...instructions, trustPolicy: undefined } };
  assert.ok(w.needsSourceKey(user));
  assert.ok(!w.needsSourceKey({ ...user, sourceKeyGiven: true }));
  assert.match(w.adminSteps(user), /\n0\. Make an IAM user/);
  assert.match(w.adminSteps(user), /the trust policy shows once the IAM user's key is given/);
  // A wire date counts seconds from 2001-01-01 (dates.ts).
  const at2001 = Date.UTC(2001, 0, 1);
  assert.equal(w.expiresLine({ ...attempt, expiresAt: 600 }, at2001), "These steps stay the same for 10 min. Close the sheet and come back to them.");
  assert.equal(w.expiresLine({ ...attempt, expiresAt: 0 }, at2001 + 1000), "These steps ended. Start again.");
});

test("a refusal says one fix, by the attempt's reason (#9950)", () => {
  assert.equal(w.awsRefusal("trust_denied", "", attempt).fix, "checkAgain");
  assert.match(w.awsRefusal("trust_denied", "", attempt).text, /^AWS did not let devbox take AgentLoopsEC2-agents\./);
  assert.equal(w.awsRefusal("expired", "", attempt).fix, "startAgain");
  assert.equal(w.awsRefusal("account_mismatch", "", attempt).fix, "startAgain");
  assert.equal(w.awsRefusal("duplicate", "", attempt).fix, "other");
  const failed = { ...attempt, checks: [{ name: "start_dry_run", state: "failed", action: "ec2:StartInstances" }] };
  assert.equal(w.awsRefusal("needs_permission", "", failed).text, "The role cannot do ec2:StartInstances. Add it to the permissions policy, then Check Again.");
  assert.equal(w.awsRefusal(undefined, "Something else.", attempt).text, "Something else.");
  assert.equal(w.checkName("assume_role"), "Take the role");
  assert.equal(w.checkLine({ name: "describe", state: "failed", detail: "denied", action: "ec2:DescribeInstances" }), "Failed · denied · needs ec2:DescribeInstances");
});

test("an instance row says why it cannot be set up, and the primary fits the chosen one", () => {
  const running = { instanceId: "i-1", name: "dev", state: "running", instanceType: "t3.small", publicIp: "1.2.3.4", eligibility: "eligible" };
  assert.equal(w.instanceLine(running), "i-1 · t3.small · running · 1.2.3.4");
  assert.equal(w.instanceLine({ ...running, eligibility: "instance_store" }), "i-1 · t3.small · running · instance store: Dragon Rider cannot stop and start it");
  assert.equal(w.unusable({ ...running, eligibility: "linked", machineName: "dev" }), "Added as dev");
  assert.equal(w.unusable({ ...running, eligibility: "enrolled" }), undefined);
  assert.equal(w.primary(running), "Set Up");
  assert.equal(w.primary({ ...running, state: "stopped" }), "Start and Set Up");
  assert.equal(w.primary({ ...running, eligibility: "enrolled" }), "Link");
  assert.equal(w.instanceTitle({ ...running, name: "" }), "i-1");
  assert.equal(w.stateWords("pending"), "starting");
});

test("the cost box says who pays, and the price when the type is known", () => {
  const stopped = { instanceId: "i-1", name: "dev", state: "stopped", instanceType: "t3.micro", eligibility: "eligible" };
  assert.match(w.cost(stopped, "123456789012"), /^t3\.micro costs about \$0\.0104 an hour on demand in US East/);
  assert.equal(w.cost({ ...stopped, instanceType: "x9.huge" }, "123456789012"),
    "AWS bills account 123456789012 while dev runs, and for its disks while it is stopped.");
});

test("a page AWS did not give says why, and Reconnect only when the role is gone", () => {
  const page = { provider: "p", instances: [], generation: 1, fetchedAt: 0 };
  assert.equal(w.pageProblem(page, "devbox"), undefined);
  assert.equal(w.pageProblem({ ...page, reason: "throttled", retryAfterSeconds: 12 }, "devbox"), "AWS asked Dragon Rider to slow down. The list reads again in 12 s.");
  assert.match(w.pageProblem({ ...page, reason: "carrier_offline" }, "devbox"), /^devbox keeps the AWS connection and is offline/);
  assert.ok(w.needsReconnect("disconnected"));
  assert.ok(!w.needsReconnect("throttled"));
});

test("the set-up's Start line and the EC2 Console's pages", () => {
  assert.equal(w.startLine(undefined), "Waiting");
  assert.equal(w.startLine({ state: "done" }), "Running");
  assert.equal(w.startLine({ state: "failed", error: "Insufficient capacity." }), "Insufficient capacity.");
  assert.equal(w.instancePage("eu-west-1", "i-1"), "https://eu-west-1.console.aws.amazon.com/ec2/home?region=eu-west-1#InstanceDetails:instanceId=i-1");
  assert.match(w.cancelMessage("dev", true), /AWS bills for it while it runs/);
  assert.doesNotMatch(w.cancelMessage("dev", false), /bills/);
});

test("the card says the connection's state, its account and role, and a set-up after Close", () => {
  assert.equal(w.awsChip(aws, false), "Connected");
  assert.equal(w.awsChip(aws, true), "Offline");
  assert.equal(w.awsChip({ ...aws, state: "needs_permission" }, false), "Needs you");
  assert.equal(w.awsAccountLine({ ...aws, tagValue: "dev" }), "Account 123456789012 · us-east-1 · tag agents=dev · role AgentLoopsEC2-agents");
  assert.equal(w.awsNote(aws, "devbox", false), undefined);
  assert.equal(w.awsNote({ ...aws, state: "needs_permission", capabilities: ["list"] }, "devbox", false),
    "The role cannot do ec2:StartInstances or ec2:StopInstances. The rest works: add it in IAM, then Reconnect.");
  assert.match(w.awsRemoveNote(aws, "devbox"), /delete the role AgentLoopsEC2-agents there/);
  assert.equal(w.rights(aws), "can list, start, stop; cannot make, terminate or change instances, keys or security groups");
  assert.equal(w.awsProviderName("123456789012", "us-east-1"), "AWS 123456789012 us-east-1");
  const provider = { workspaces: [{ id: "i-1", setupId: "op", joining: true }, { id: "i-2" }] };
  assert.equal(w.settingUpLine(provider), "1 instance setting up");
  assert.equal(w.settingUpLine({ workspaces: [] }), undefined);
});

const guidedAWS = { id: "a1", name: "AWS", capabilities: ["list", "start", "stop"], preset: "aws-ec2-api", workspaces: [], current: true, secrets: {}, kind: "commands", contract: 1, aws };
const manualAWS = { ...guidedAWS, id: "a2", aws: undefined };
const coder = { id: "c1", name: "Coder", capabilities: ["list", "start", "stop"], preset: "coder-api", workspaces: [], current: true, secrets: {}, kind: "commands", contract: 1,
  coder: { deployment: "https://c.dev", userId: "u", method: "oauth", state: "connected" } };
const droplets = { id: "do", name: "DO", capabilities: ["list", "create"], preset: "digitalocean-api", workspaces: [], current: true, secrets: {}, kind: "commands", contract: 1 };

test("New Machine opens a guided Coder or AWS provider at Choose a machine (#7805, #7804)", () => {
  assert.ok(w.isGuidedAWS(guidedAWS));
  assert.ok(w.isManualAWS(manualAWS));
  assert.deepEqual(w.awsMakers([guidedAWS, manualAWS, droplets]).map((p) => p.id), ["a1"]);
  assert.deepEqual(w.awsMakers([{ ...guidedAWS, machineOffline: true }]), []);
  assert.deepEqual(w.guidedAsk([guidedAWS, droplets], "a1"), { kind: "aws", provider: "a1" });
  assert.deepEqual(w.guidedAsk([coder, droplets], "c1"), { kind: "coder", provider: "c1" });
  assert.equal(w.guidedAsk([guidedAWS, droplets], "do"), undefined);
  // With none asked: the default, else a plain maker first, else the first guided one.
  assert.equal(w.guidedAsk([guidedAWS, droplets], undefined), undefined);
  assert.deepEqual(w.guidedAsk([{ ...guidedAWS, default: true }, droplets], undefined), { kind: "aws", provider: "a1" });
  assert.deepEqual(w.guidedAsk([coder, guidedAWS], undefined), { kind: "coder", provider: "c1" });
});

test("Give Key sends the IAM user's key once to the carrier; a pass lists the providers again (#9950)", async () => {
  const asked = [];
  const p = new w.Providers({
    call: async (method, params) => {
      asked.push({ method, params });
      if (method === "providers/awsConnectCheck") return { ...attempt, state: "validated", provider: guidedAWS };
      if (method === "providers/list") return { providers: [guidedAWS] };
      if (method === "groups/list") return { groups: [] };
      if (method === "pools/list") return { pools: [] };
      throw new Error(method);
    },
  });
  const sourceKey = { accessKeyId: "AKIA", secretAccessKey: "secret" };
  const answer = await p.awsConnectCheck({ attempt: "a1", expectedRevision: 1, sourceKey });
  assert.equal(answer.state, "validated");
  assert.deepEqual(asked[0], { method: "providers/awsConnectCheck", params: { attempt: "a1", expectedRevision: 1, sourceKey } });
  assert.equal(asked.filter((a) => a.method === "providers/awsConnectCheck").length, 1);
  assert.deepEqual(p.list.value.map((x) => x.id), ["a1"]);
});

test("a refused call answers the words and the reason; the first page of instances is cached, never an older one", async () => {
  let generation = 2;
  const p = new w.Providers({
    call: async (method, params) => {
      if (method === "providers/awsConnectStart") throw new w.CallFailed(-32001, "Another provider has it.", { reason: "duplicate" });
      if (method === "providers/awsInstances") {
        if (params.cursor) return { provider: "a1", instances: [{ instanceId: "i-2", state: "running", eligibility: "eligible" }], generation, fetchedAt: 0 };
        return { provider: "a1", instances: [{ instanceId: `i-g${generation}`, state: "running", eligibility: "eligible" }], generation, fetchedAt: 0 };
      }
      if (method === "providers/options") return { schema: {}, aws: { regions: ["us-east-1", "eu-west-1"] } };
      throw new Error(method);
    },
  });
  assert.deepEqual(await p.awsConnectStart({ account: "123456789012", region: "us-east-1" }), { refused: "Another provider has it.", reason: "duplicate" });
  assert.deepEqual(await p.awsRegions(), ["us-east-1", "eu-west-1"]);
  await p.awsInstances({ id: "a1" });
  assert.equal(p.awsInstancesCache.get("a1").instances[0].instanceId, "i-g2");
  generation = 1;
  await p.awsInstances({ id: "a1" });
  assert.equal(p.awsInstancesCache.get("a1").instances[0].instanceId, "i-g2");
  generation = 3;
  await p.awsInstances({ id: "a1", cursor: "next" });
  assert.equal(p.awsInstancesCache.get("a1").instances[0].instanceId, "i-g2");
});

test("Set Up, Re-run and Cancel Set-up name the instance and the connection's generation (#9952)", async () => {
  const asked = [];
  const p = new w.Providers({
    call: async (method, params) => {
      asked.push({ method, params });
      if (method === "machines/install") return { host: "op-1" };
      if (method === "machines/retrySetup" || method === "machines/cancelSetup") return { state: "running" };
      if (method === "providers/list") return { providers: [] };
      if (method === "groups/list") return { groups: [] };
      if (method === "pools/list") return { pools: [] };
      throw new Error(method);
    },
  });
  const aws = { provider: "a1", instanceId: "i-1", generation: 2, start: true };
  assert.deepEqual(await p.awsInstall({ destination: "i-1", aws }), { host: "op-1" });
  await p.awsRetry({ setupId: "op-1", aws, trust: "SHA256:abc" });
  await p.awsCancelSetup({ setupId: "op-1", aws: { ...aws, start: undefined } });
  const sent = asked.filter((a) => a.method.startsWith("machines/"));
  assert.deepEqual(sent.map((a) => a.method), ["machines/install", "machines/retrySetup", "machines/cancelSetup"]);
  assert.deepEqual(sent[1].params, { setupId: "op-1", aws, trust: "SHA256:abc" });
});
