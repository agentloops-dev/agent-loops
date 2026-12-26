// A machine's set-up in words (#5354, epic #5353), as the window's MachineSetupWords: the header chip, the sidebar's
// grey line and each step's line, from the control plane's record of the eight steps (`ControlMachine.setup`).
import type { MachineSetup, MachineSetupState, MachineSetupStep, MachineWarmPool } from "../protocol/generated";
import { fromWireDate } from "../protocol/dates";

export interface MachineShownStatus {
  text: string;
  kind: "offline" | "failed" | "stuck" | "settingUp" | "online" | "pooled";
}

/** A machine a warm pool holds (#10625), as MachineSetupWords.status(pool): how it stands in its pool, never the
 *  claim's steps (#7110). A ready one is `pooled`, not online: only a claim gives it to the person. */
export function poolShownStatus(pool: MachineWarmPool): MachineShownStatus {
  switch (pool.state) {
    case "making": return { text: `Being made for warm pool ${pool.name}`, kind: "settingUp" };
    case "setting-up": return { text: `Setting up in warm pool ${pool.name}`, kind: "settingUp" };
    case "ready": return { text: `Ready in warm pool ${pool.name}`, kind: "pooled" };
    default: return { text: `Set-up failed in warm pool ${pool.name}`, kind: "failed" };
  }
}

/** The same status as MachineSetupWords.status. Use the client's live reachability. */
export function machineShownStatus(setup: MachineSetup | undefined, online: boolean, warmPool?: MachineWarmPool): MachineShownStatus {
  if (warmPool) return poolShownStatus(warmPool);
  if (!online) return { text: "Offline", kind: "offline" };
  if (setup) {
    if (failedStep(setup)) return { text: setupChip(setup), kind: "failed" };
    if (stuckStep(setup)) return { text: setupChip(setup), kind: "stuck" };
    if (!isReady(setup)) return { text: setupChip(setup), kind: "settingUp" };
  }
  return { text: "Online", kind: "online" };
}

/** The steps' names, as the page lists them, by the wire's id. */
export const setupStepNames: Record<string, string> = {
  create: "Create machine", join: "Join machine", install: "Install Agents", compare: "Compare digits",
  root: "Root set-up", runtimes: "Install runtimes", user: "Your set-up", projects: "Pull projects", signIn: "Sign in to runtimes", smoke: "Smoke session",
};

/** A waiting step shows Re-run once it has started or has another attempt due, as the window's showsRetry. */
export function showsRetry(step: MachineSetupStep): boolean {
  return step.state !== "waiting" || step.startedAt !== undefined || step.nextAttemptAt !== undefined;
}

export function stepName(step: MachineSetupStep): string {
  return setupStepNames[step.id] ?? step.id;
}

/** How many steps are done. */
export function doneCount(setup: MachineSetup): number {
  return setup.steps.filter((s) => s.state === "done").length;
}

/** Every step done: the machine is ready, and New Session turns on. */
export function isReady(setup: MachineSetup): boolean {
  return setup.readyAt !== undefined || (setup.steps.length > 0 && setup.steps.every((s) => s.state === "done"));
}

/** A step done with a warning (#7154): a provider that can't run root set-up says *Put it in the image.* */
export function isWarned(step: MachineSetupStep): boolean {
  return step.state === "done" && step.warning === true;
}

/** Under a failed Root set-up (#7154): root.sh runs once, on the first boot, so a fixed one needs a new machine. */
export function rootFailedAdvice(machine: string): string {
  return `Fix root.sh, then make a new machine: ${machine} can’t run it again by itself. `
    + "Or copy a command that you run as root there, then press Re-run. You can start sessions here.";
}

/** The root command sheet's lead (#7159): for a machine that no provider made, or one whose root.sh failed. */
export function rootCommandLead(machine: string, failed: boolean): string {
  return failed ? `Run this as root, or with sudo, on ${machine}:`
    : `No provider makes ${machine}, so Agent Loops can’t be root there. Run this as root, or with sudo, on ${machine}:`;
}

/** Under the command (#7159). */
export const rootCommandAfter = "It runs the root.sh that you approved, once. Then press Check.";

/** Sudo on the machine is root for its agents (#7151, section 8). */
export function rootSudoWarning(machine: string): string {
  return `Where your user on ${machine} has sudo, agents there can become root too.`;
}

/** The step that stopped the run, if one failed. */
export function failedStep(setup: MachineSetup): MachineSetupStep | undefined {
  return setup.steps.find((s) => s.state === "failed");
}

/** The step that said nothing for 30 minutes (#9034), if one is stuck: it still runs, so it is not an end, and Re-run
 * runs it again. */
export function stuckStep(setup: MachineSetup): MachineSetupStep | undefined {
  return setup.steps.find((s) => s.state === "running" && s.stuckSince !== undefined);
}

/** Whether it still sets itself up or stopped on a failure; false once it is ready. */
export function isSettingUp(setup: MachineSetup | undefined): boolean {
  return !!setup && !isReady(setup);
}

/** 7 of 8: the number of the first step not done. */
export function position(setup: MachineSetup): number {
  return Math.min(doneCount(setup) + 1, Math.max(setup.steps.length, 1));
}

/** The step the run is at: the failed one, else the one that needs the person, else the first running. */
export function currentStep(setup: MachineSetup): MachineSetupStep | undefined {
  return failedStep(setup) ?? setup.steps.find((s) => s.state === "needs-you") ?? setup.steps.find((s) => s.state === "running");
}

/** *42 s*, *3 min 42 s*, *1 h 5 min*. */
export function duration(seconds: number): string {
  const total = Math.max(0, Math.round(seconds));
  if (total < 60) return `${total} s`;
  if (total < 3600) {
    const rest = total % 60;
    return rest === 0 ? `${Math.floor(total / 60)} min` : `${Math.floor(total / 60)} min ${rest} s`;
  }
  const minutes = Math.floor((total % 3600) / 60);
  return minutes === 0 ? `${Math.floor(total / 3600)} h` : `${Math.floor(total / 3600)} h ${minutes} min`;
}

const seconds = (from: Date, to: Date) => (to.getTime() - from.getTime()) / 1000;

/** The chip in the page's header: *Setting up · 7 of 8*, *Ready · 3 min 42 s*, *Set-up failed · step 6 of 8*,
 * *Set-up stuck · step 5 of 8*. */
export function setupChip(setup: MachineSetup, now = new Date()): string {
  const total = setup.steps.length;
  // A failed step first: Re-run of Your set-up can fail on a machine that was ready (#7155).
  const failed = failedStep(setup);
  if (failed) return `Set-up failed · step ${setup.steps.indexOf(failed) + 1} of ${total}`;
  const stuck = stuckStep(setup);
  if (stuck) return `Set-up stuck · step ${setup.steps.indexOf(stuck) + 1} of ${total}`;
  if (isReady(setup)) {
    const ends = setup.steps.flatMap((s) => (s.endedAt === undefined ? [] : [s.endedAt]));
    const end = setup.readyAt !== undefined ? fromWireDate(setup.readyAt)
      : ends.length ? fromWireDate(Math.max(...ends) as typeof ends[number]) : now;
    return `Ready · ${duration(seconds(fromWireDate(setup.startedAt), end))}`;
  }
  return `Setting up · ${position(setup)} of ${total}`;
}

/** A step's name in the sidebar's one line, where room is short. */
function shortName(step: MachineSetupStep): string {
  return step.id === "signIn" ? "Sign in" : stepName(step);
}

/** The sidebar row's grey line: *Setting up · 7 of 8 · Sign in*; *Set-up failed · Install Agents*;
 * *Set-up stuck · Install runtimes*. */
export function setupSidebarLine(setup: MachineSetup): string {
  const failed = failedStep(setup);
  if (failed) return `Set-up failed · ${stepName(failed)}`;
  const stuck = stuckStep(setup);
  if (stuck) return `Set-up stuck · ${stepName(stuck)}`;
  const line = `Setting up · ${position(setup)} of ${setup.steps.length}`;
  const step = currentStep(setup) ?? setup.steps.find((s) => s.state === "waiting");
  return step ? `${line} · ${shortName(step)}` : line;
}

/** *14:05*, or *12 Nov, 14:05* on another day. */
function clockOrDay(date: Date, now: Date): string {
  const time = date.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
  return date.toDateString() === now.toDateString() ? time
    : `${date.toLocaleDateString(undefined, { day: "numeric", month: "short", year: "numeric" })}, ${time}`;
}

/** The one line under a step's name: what it is doing, why it failed or why it waits. A step done in a warm pool says
 * so (board 4): step 1 says since when. */
export function stepLine(step: MachineSetupStep, now = new Date(), machineOnline = true, waitingForUserSetup = false): string {
  switch (step.state) {
    case "failed": return step.error ?? step.detail ?? "Failed";
    case "waiting":
      if (step.retryQueued) return machineOnline ? "Re-run queued." : "Re-run queued until the machine reconnects.";
      if (step.nextAttemptAt !== undefined) {
        const left = Math.max(0, Math.ceil(seconds(now, fromWireDate(step.nextAttemptAt))));
        const words = left > 0 ? `Trying again in ${duration(left)}` : "Trying again…";
        const reason = step.error ?? step.detail;
        const detail = step.detail ?? "";
        const sep = detail.indexOf(": ");
        if (detail.startsWith("Trying again in ") && sep >= 0) return `${words}: ${detail.slice(sep + 2)}`;
        return reason ? `${words}: ${reason}` : words;
      }
      if (step.id === "projects" && waitingForUserSetup) return "Waiting for Your set-up.";
      return step.detail ?? "Not yet";
    case "needs-you": return step.detail ?? "Waiting for you";
    case "running": {
      if (step.stuckSince !== undefined) return stuckLine(fromWireDate(step.stuckSince), now);
      const words = step.detail ?? "Working…";
      return step.slower ? `${words} · Slower than usual` : words;
    }
    case "done": {
      if (step.id === "projects" && step.detail === "No projects to prepare") return "No projects to pull.";
      if (!step.fromPool) return step.detail ?? "Done";
      const at = step.endedAt ?? step.startedAt;
      if (step.id === "create" && at !== undefined) {
        const made = fromWireDate(at);
        return `In the pool since ${clockOrDay(made, now)} (${duration(seconds(made, now))} ago)`;
      }
      return step.detail ?? "In the pool";
    }
  }
}

/** A stuck step's line (#9034): *Stuck: no word from the machine since 14:05. Re-run runs it again.* */
export function stuckLine(since: Date, now = new Date()): string {
  return `Stuck: no word from the machine since ${clockOrDay(since, now)}. Re-run runs it again.`;
}

/** The time a step took, or has taken so far; null before it began; *pool* for one a warm pool did. */
export function stepTime(step: MachineSetupStep, now = new Date()): string | null {
  if (step.fromPool && step.state === "done") return "pool";
  // A step done with a warning ran nothing (#7154): no time.
  if (isWarned(step) || step.startedAt === undefined) return null;
  return duration(seconds(fromWireDate(step.startedAt), step.endedAt !== undefined ? fromWireDate(step.endedAt) : now));
}

/** After 24 hours ready the steps fold into one line: *Set up in 3 min 42 s*; null before that. */
export function foldedLine(setup: MachineSetup, now = new Date()): string | null {
  if (!isReady(setup) || setup.readyAt === undefined) return null;
  const ready = fromWireDate(setup.readyAt);
  if (seconds(ready, now) < 24 * 3600) return null;
  return `Set up in ${duration(seconds(fromWireDate(setup.startedAt), ready))}`;
}

/** Each state's words, for a screen reader, and its mark's tone. */
export const stepStateWords: Record<MachineSetupState, string> = {
  done: "Done", running: "Running", "needs-you": "Needs you", failed: "Failed", waiting: "Not yet",
};
