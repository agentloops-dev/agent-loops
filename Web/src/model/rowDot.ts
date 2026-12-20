// The coloured dot at the right of a quiet row (#9832, #9839, flag `dot-rows`), as the Mac's RowDot
// (Packages/AgentsKit/.../UI/RowDot.swift): states from the epic's table. A row with status shows
// its title and the dot; the `title` attribute and the screen reader say the rest. A row without status
// shows a grey icon and the title, with no count and no colour.
import type { Agent, EndedReason, WorkflowSummary } from "../protocol/generated";
import { flagOn } from "./featureFlags";
import { asksToArchive } from "./groups";
import { folderIsMissing } from "./missingFolder";
import { shapeOf } from "./status";
import { isOn, missedRunWords, workflowMissedRun, workflowNeedsAPerson } from "./workflows";
import type { MachineDot } from "./machineRow";

/** The flag that turns the quiet rows on (Packages/Wire/feature-flags.json). */
export const dotRowsFlag = "dot-rows";

/** Whether the person has the quiet rows on. Reads a signal, so a view that calls it draws again when it changes. */
export function dotRowsOn(): boolean {
  return flagOn(dotRowsFlag);
}

/**
 * attention: yellow with the same slow pulse as working (#10047), a question, a permission, a request, an approval, an ask to be archived.
 * working: blue with a slow pulse (still under Reduce Motion). idle: grey, a wait, queued, paused or stopped.
 * done: green. failed: red, a failed turn or workflow, a missing folder. gone: a grey ring, archived or offline. disabled: a grey ring for a workflow with its switch off.
 */
export type RowDot = "attention" | "working" | "idle" | "done" | "failed" | "gone" | "disabled";

/** What the dot says, first in the row's `title`. */
export const rowDotWords: Record<RowDot, string> = {
  attention: "Needs you", working: "Working", idle: "Idle", done: "Done", failed: "Failed", gone: "Not there", disabled: "Disabled",
};

/** The endings that are a failure, not a stop that a person or an agent chose (RowDot.failedEndings). */
const failedEndings: ReadonlySet<EndedReason> = new Set<EndedReason>([
  "processDied", "refusal", "unrecognised", "runtimeError", "signInRefused", "sandboxFailed",
]);

/** A session's dot (RowDot.session). */
export function sessionDot(agent: Agent, { comingBack = false, offline = false } = {}): RowDot {
  if (agent.state === "archived" || offline) return "gone";
  if (folderIsMissing(agent)) return "failed";
  if (agent.state === "stopped" && agent.endedReason !== undefined && failedEndings.has(agent.endedReason)) return "failed";
  if (asksToArchive(agent)) return "attention";
  switch (shapeOf(agent, comingBack)) {
    case "needsYou": return "attention";
    case "working": return "working";
    case "done": return "done";
    case "waiting": case "stopped": return "idle";
  }
}

/** A workflow's dot (RowDot.workflow): a grey ring when archived or disabled. For enabled workflows,
 *  red for a file problem, yellow for attention, blue for running and grey for idle. A missed run is
 *  yellow (#10034), also on a one-time alarm that archived itself as missed. */
export function workflowDot(summary: WorkflowSummary): RowDot {
  if (summary.isArchived) return workflowMissedRun(summary) ? "attention" : "gone";
  if (!isOn(summary)) return "disabled";
  if (summary.workflow.problem !== undefined) return "failed";
  if (workflowMissedRun(summary) || workflowNeedsAPerson(summary)) return "attention";
  if (summary.isRunning) return "working";
  return "idle";
}

/** RowDot.workflowWords (#10034): "Missed run" and its reason (then "Archived" for an alarm that archived
 *  itself), "Archived", else the dot's words. */
export function workflowDotWords(summary: WorkflowSummary): string {
  const missed = missedRunWords(summary);
  if (missed !== null) return summary.isArchived ? `${missed} · Archived` : missed;
  return summary.isArchived ? "Archived" : rowDotWords[workflowDot(summary)];
}

/** A machine's dot (RowDot.machine): its own state, never its sessions'. It takes the place of the machine's icon. */
export function machineRowDot(dot: MachineDot, failed: boolean, needsYou: boolean): RowDot {
  if (failed) return "failed";
  switch (dot) {
    case "offline": return "gone";
    case "stopped": return "idle";
    case "busy": return "working";
    case "attention": return "attention";
    case "online": return needsYou ? "attention" : "done";
  }
}

/** A quiet row's `title`: what the dot says, then the row's other words, each once. */
export function quietHelp(dot: RowDot | undefined, ...parts: (string | null | undefined | false)[]): string {
  const words = [dot ? rowDotWords[dot] : undefined, ...parts].filter((p): p is string => !!p && p.trim() !== "");
  return [...new Set(words)].join(" · ");
}
