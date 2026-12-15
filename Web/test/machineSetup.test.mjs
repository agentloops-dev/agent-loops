// A machine's set-up as steps (#5354, epic #5353): the chip, the sidebar's grey line and each step's line, the same
// words as the window's MachineSetupWords (MachineSetupWordsTests), and the sidebar's need.
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

const w = await load("src/model/machineSetup.ts");
const { machineNeed, machineNeedLine } = await load("src/views/OfflineStrip.tsx");

const start = 800_000_000; // a wire date: seconds since 2001
const at = (s) => new Date((Date.UTC(2001, 0, 1) / 1000 + start + s) * 1000);
const ids = ["create", "join", "install", "compare", "runtimes", "projects", "signIn", "smoke"];
function setup(done, { running = true, failed = false, readyAfter } = {}) {
  const steps = ids.map((id, i) => {
    if (i < done) return { id, state: "done", startedAt: start, endedAt: start + 10 };
    if (i === done && failed) return { id, state: "failed", startedAt: start, error: "No quota" };
    if (i === done && running) return { id, state: "running", startedAt: start };
    return { id, state: "waiting" };
  });
  return { steps, startedAt: start, ...(readyAfter !== undefined ? { readyAt: start + readyAfter } : {}) };
}

test("the chip says where the run is", () => {
  assert.equal(w.setupChip(setup(6)), "Setting up · 7 of 8");
  assert.equal(w.setupChip(setup(8, { readyAfter: 222 })), "Ready · 3 min 42 s");
  assert.equal(w.setupChip(setup(2, { failed: true })), "Set-up failed · step 3 of 8");
});

test("the sidebar line names the step", () => {
  assert.equal(w.setupSidebarLine(setup(6)), "Setting up · 7 of 8 · Sign in");
  assert.equal(w.setupSidebarLine(setup(2, { failed: true })), "Set-up failed · Install Agents");
});

// #9034: a step that said nothing for 30 minutes is stuck, not failed.
test("a stuck step says so and since when", () => {
  const stuck = setup(4);
  stuck.steps[4] = { ...stuck.steps[4], stuckSince: start + 60 };
  assert.equal(w.stuckStep(stuck).id, "runtimes");
  assert.equal(w.failedStep(stuck), undefined);
  assert.equal(w.stuckStep(setup(4)), undefined);
  assert.equal(w.setupChip(stuck), "Set-up stuck · step 5 of 8");
  assert.equal(w.setupSidebarLine(stuck), "Set-up stuck · Install runtimes");
  const clock = at(60).toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
  assert.equal(w.stepLine(stuck.steps[4], at(60)), `Stuck: no word from the machine since ${clock}. Re-run runs it again.`);
});

test("a ready machine is not setting up, and the sidebar says a set-up first", () => {
  assert.equal(w.isSettingUp(setup(7)), true);
  assert.equal(w.isSettingUp(setup(8, { readyAfter: 5 })), false);
  assert.equal(w.isSettingUp(undefined), false);
  const row = { id: "dev", name: "dev", platform: "linux", version: "1", state: "online", reach: "direct" };
  assert.equal(machineNeed(row, true, []), null);
  const need = machineNeed({ ...row, setup: setup(3) }, false, []);
  assert.equal(need.kind, "settingUp");
  assert.equal(machineNeedLine(need, row), "Setting up · 4 of 8 · Compare digits");
});

test("a requested retry replaces the automatic countdown until the attempt starts", () => {
  const waiting = { id: "projects", state: "waiting", detail: "Trying again in 30 s" };
  assert.equal(w.stepLine(waiting, at(0), false), "Trying again in 30 s");
  const queued = { ...waiting, retryQueued: true };
  assert.equal(w.stepLine(queued, at(0), false), "Re-run queued until the machine reconnects.");
  assert.equal(w.stepLine(queued, at(0), true), "Re-run queued.");
  assert.equal(w.stepLine({ id: "projects", state: "running" }, at(0), true), "Working…");
});

test("a step says what it does", () => {
  assert.equal(w.stepLine({ id: "install", state: "running", detail: "Agents: 62 of 140 MB", slower: true }),
    "Agents: 62 of 140 MB · Slower than usual");
  assert.equal(w.stepLine({ id: "create", state: "failed", error: "Size not in region" }), "Size not in region");
  assert.equal(w.stepLine({ id: "smoke", state: "waiting" }), "Not yet");
  assert.equal(w.stepLine({ id: "signIn", state: "needs-you" }), "Waiting for you");
  assert.equal(w.stepName({ id: "signIn", state: "waiting" }), "Sign in to runtimes");
});

test("a step a warm pool did says pool, and step 1 since when", () => {
  const made = { id: "create", state: "done", startedAt: start, endedAt: start + 30, fromPool: true };
  assert.equal(w.stepTime(made, at(3600)), "pool");
  assert.match(w.stepLine(made, at(30 + 2 * 3600)), /^In the pool since .+ \(2 h ago\)$/);
  assert.equal(w.stepLine({ id: "runtimes", state: "done", fromPool: true }), "In the pool");
});

test("a step's time is how long it took, or has taken", () => {
  assert.equal(w.stepTime({ id: "join", state: "waiting" }), null);
  assert.equal(w.stepTime({ id: "join", state: "done", startedAt: start, endedAt: start + 42 }), "42 s");
  assert.equal(w.stepTime({ id: "join", state: "running", startedAt: start }, at(125)), "2 min 5 s");
});

test("times are short", () => {
  assert.equal(w.duration(42), "42 s");
  assert.equal(w.duration(120), "2 min");
  assert.equal(w.duration(3900), "1 h 5 min");
  assert.equal(w.duration(7200), "2 h");
});

test("the steps fold after a day", () => {
  const ready = setup(8, { readyAfter: 222 });
  assert.equal(w.foldedLine(ready, at(3600)), null);
  assert.equal(w.foldedLine(ready, at(222 + 86400)), "Set up in 3 min 42 s");
  assert.equal(w.foldedLine(setup(6), at(222 + 86400)), null);
});

test("the projects step says Pull projects and Retry follows the Mac's rule (#7625)", () => {
  assert.equal(w.setupStepNames.projects, "Pull projects");
  assert.equal(w.showsRetry({ id: "smoke", state: "waiting" }), false);
  assert.equal(w.showsRetry({ id: "smoke", state: "waiting", nextAttemptAt: start + 30 }), true);
  assert.equal(w.showsRetry({ id: "smoke", state: "failed" }), true);
  assert.equal(w.stepLine({ id: "projects", state: "waiting", nextAttemptAt: start + 30, detail: "No route" }, at(0)), "Trying again in 30 s: No route");
  assert.equal(w.stepLine({ id: "projects", state: "done", detail: "No projects to prepare" }), "No projects to pull.");
});

test("Your set-up has its own name and holds Pull projects while it waits", () => {
  const root = { id: "root", state: "done" };
  const user = { id: "user", state: "needs-you", detail: "Waiting for this machine to be in your lock." };
  const projects = { id: "projects", state: "waiting" };
  assert.equal(w.stepName(root), "Root set-up");
  assert.equal(w.stepName(user), "Your set-up");
  assert.equal(w.stepName(projects), "Pull projects");
  assert.equal(w.stepLine(user), user.detail);
  assert.equal(w.stepLine(projects, at(0), true, true), "Waiting for Your set-up.");
  assert.equal(w.stepLine(projects), "Not yet");
});

test("Root set-up done with a warning says Not run, with no time (#7154, #7159, #7161)", () => {
  const notRun = { id: "root", state: "done", startedAt: start, endedAt: start + 1, warning: true,
    detail: "Codespaces can’t run root set-up. Put it in the image." };
  assert.equal(w.isWarned(notRun), true);
  assert.equal(w.isWarned({ ...notRun, warning: false }), false);
  assert.equal(w.stepLine(notRun), "Codespaces can’t run root set-up. Put it in the image.");
  assert.equal(w.stepTime(notRun), null);
});

test("Your set-up's wait for a secret shows the machine's words (#7156, #7161)", () => {
  const waits = { id: "user", state: "needs-you", detail: "Open Dragon Rider to send GH_TOKEN to this machine." };
  assert.equal(w.stepLine(waits), "Open Dragon Rider to send GH_TOKEN to this machine.");
  const steps = [{ id: "create", state: "done" }, waits, { id: "projects", state: "waiting" }];
  assert.equal(w.setupSidebarLine({ steps, startedAt: start }), "Setting up · 2 of 3 · Your set-up");
});

test("a failed Your set-up on a ready machine says Set-up failed (#7155, #7161)", () => {
  const ready = setup(8, { readyAfter: 222 });
  ready.steps[5] = { id: "user", state: "failed", startedAt: start, error: "setup.sh ended with exit 1" };
  assert.equal(w.setupChip(ready), "Set-up failed · step 6 of 8");
});

test("Root set-up's words are the Mac's (#7154, #7159, #7161)", () => {
  assert.equal(w.rootFailedAdvice("dev"), "Fix root.sh, then make a new machine: dev can’t run it again by itself. "
    + "Or copy a command that you run as root there, then press Re-run. You can start sessions here.");
  assert.equal(w.rootCommandLead("dev", true), "Run this as root, or with sudo, on dev:");
  assert.equal(w.rootCommandLead("box", false),
    "No provider makes box, so Agent Loops can’t be root there. Run this as root, or with sudo, on box:");
  assert.equal(w.rootCommandAfter, "It runs the root.sh that you approved, once. Then press Check.");
  assert.equal(w.rootSudoWarning("box"), "Where your user on box has sudo, agents there can become root too.");
});

test("Root set-up and Your set-up link to root.sh and setup.sh (#7929)", async () => {
  const { stepScript } = await load("src/views/MachineScripts.tsx");
  assert.equal(stepScript({ id: "root", state: "done" }), "root");
  assert.equal(stepScript({ id: "user", state: "waiting" }), "setup");
  assert.equal(stepScript({ id: "install", state: "done" }), undefined);
});
