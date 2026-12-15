// The mode controls on Work ▸ Autopilot.
import type { AutopilotMode, AutopilotStatus } from "../protocol/generated";
import { lastUpdateAge } from "./lastUpdate";

/** The minimum priority slider's steps (#8978), from the least work to all work, with their words. */
interface AutopilotLevel { mode: Exclude<AutopilotMode, "off">; title: string; starts: string }

/** The last step: all work, which the switch turns Autopilot on at. */
const allWork: AutopilotLevel = { mode: "lowest", title: "Lowest", starts: "Starts all work" };

export const autopilotLevels: readonly AutopilotLevel[] = [
  { mode: "urgent", title: "Urgent", starts: "Starts Urgent work" },
  { mode: "high", title: "High", starts: "Starts High and Urgent work" },
  { mode: "medium", title: "Medium", starts: "Starts Medium, High and Urgent work" },
  { mode: "none", title: "None", starts: "Starts all work except Low and Lowest" },
  { mode: "low", title: "Low", starts: "Starts all work except Lowest" },
  allWork,
];

/** The step at an index; out of range is all work. */
export function levelAt(index: number): AutopilotLevel {
  return autopilotLevels[index] ?? allWork;
}

/** The slider's step for a mode; an older machine's `on` is all work, as the daemon reads it. */
export function levelIndex(mode: AutopilotMode | "on"): number {
  const at = autopilotLevels.findIndex((l) => l.mode === mode);
  return at < 0 ? autopilotLevels.length - 1 : at;
}

/** "Off", "On, all work", "On, High and above". */
export function modeTitle(mode: AutopilotMode | "on"): string {
  if (mode === "off") return "Off";
  const level = levelAt(levelIndex(mode));
  return level.mode === "lowest" ? "On, all work" : `On, ${level.title} and above`;
}

/** The line under the slider: what Autopilot starts at this minimum. */
export function startsLine(mode: AutopilotMode | "on"): string {
  return mode === "off" ? "Starts nothing" : levelAt(levelIndex(mode)).starts;
}

export const autopilotWords = {
  title: "Autopilot",
  minimum: "Minimum priority",
  switchHelp: "Whether Autopilot starts work in this project. It changes at once.",
  minimumHelp: "The lowest priority Autopilot starts. It changes when you let go.",
  /** Enabling Autopilot from off asks once. */
  askTitle: "Turn on Autopilot?",
  askDetail: "Autopilot starts paid agent work within the project session limit and available machine capacity.",
  changeLimits: "Change limits",
  seeWhatWaits: "See what waits",
  never: "Autopilot has not run in this folder yet.",
  off: "Autopilot is off: it starts nothing.",
} as const;

/** Whether choosing `to` from `from` asks first: only a step from off to something that starts work. */
export function needsConfirm(from: AutopilotMode, to: AutopilotMode): boolean {
  return from === "off" && to !== "off";
}

/** WireDate (seconds since 2001) as ms since 1970. */
export function wireMillis(date: number): number {
  return (date + 978_307_200) * 1000;
}

/** "Last run 2 min ago · 1 started, 4 waiting"; with nothing started or waiting, only when it ran. */
export function lastRunLine(status: AutopilotStatus, now: number = Date.now()): string {
  if (status.lastRunAt === undefined) return autopilotWords.never;
  const started = status.rows.filter((r) => r.state === "started").length;
  const waiting = status.rows.filter((r) => r.state === "waiting").length;
  const paused = status.rows.filter((r) => r.state === "paused").length;
  const parts = [`${started} started`, `${waiting} waiting`, ...paused > 0 ? [`${paused} paused`] : []];
  return `Last run ${lastUpdateAge(wireMillis(status.lastRunAt), now)} · ${parts.join(", ")}`;
}
