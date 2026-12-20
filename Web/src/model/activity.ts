// The time in a session row's corner (#341) and the line at an idle chat's foot (#1564, #9981):
// ActivityWords (Model/ActivityWords.swift), ported by hand and held to Fixtures/web/activity/.
import type { Agent } from "../protocol/generated";
import { fromWireDate } from "../protocol/dates";

/**
 * When a session last did anything: the one moment its row's corner (shortAgo) and its chat's
 * foot (quietLine) both say, so the two never disagree (#8545). The agent's own record, not the
 * last entry of a transcript page, which only the open chat has. ActivityWords.lastActivity.
 */
export function lastActivity(agent: Pick<Agent, "lastActivityAt">): Date {
  return fromWireDate(agent.lastActivityAt);
}

/** "5m", "3h", "2d": when it last did anything, in the corner of the row. */
export function shortAgo(date: Date, now = new Date()): string {
  const minutes = Math.max(0, Math.floor((now.getTime() - date.getTime()) / 60_000));
  if (minutes < 1) return "now";
  if (minutes < 60) return `${minutes}m`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h`;
  return `${Math.floor(hours / 24)}d`;
}

export const months = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

/** One format per time zone ("" for the reader's), made once (#1850). */
const partFormats = new Map<string, Intl.DateTimeFormat>();

/** The year, month, day, hour and minute of `date` where the reader is (or in `timeZone`). */
export function parts(date: Date, timeZone?: string): { year: number; month: number; day: number; hour: number; minute: number } {
  const made: Record<string, number> = {};
  let format = partFormats.get(timeZone ?? "");
  if (!format) {
    format = new Intl.DateTimeFormat("en-GB", {
      timeZone, year: "numeric", month: "numeric", day: "numeric", hour: "numeric", minute: "numeric", hourCycle: "h23",
    });
    partFormats.set(timeZone ?? "", format);
  }
  for (const part of format.formatToParts(date)) {
    if (part.type !== "literal") made[part.type] = Number(part.value);
  }
  return { year: made.year!, month: made.month!, day: made.day!, hour: made.hour!, minute: made.minute! };
}

/** Whole minutes as a time ago, in the largest unit: "5 minutes ago", "1 hour ago", "3 days ago". */
function ago(minutes: number): string {
  const hours = Math.floor(minutes / 60);
  const [count, unit] = hours < 1 ? [minutes, "minute"] : hours < 24 ? [hours, "hour"] : [Math.floor(hours / 24), "day"];
  return count === 1 ? `1 ${unit} ago` : `${count} ${unit}s ago`;
}

/** "12 minutes ago", "just now" under a minute: a time ago in the largest unit (#8447). */
export function agoWords(date: Date, now = new Date()): string {
  const minutes = Math.max(0, Math.floor((now.getTime() - date.getTime()) / 60_000));
  return minutes < 1 ? "just now" : ago(minutes);
}

/**
 * When a session last did anything, and how old it is, at the foot of a chat whose turn ended
 * (#1564, #9981): "Last activity 12 minutes ago, started 3 hours ago"; "just now" under a minute.
 * ActivityWords.quiet, held to Fixtures/web/activity/quiet.json.
 */
export function quietLine(date: Date, startedAt: Date, now = new Date()): string {
  const minutes = Math.max(0, Math.floor((now.getTime() - date.getTime()) / 60_000));
  // Never younger than its last activity: a host's clock can put the start a little late.
  const age = Math.max(minutes, Math.floor((now.getTime() - startedAt.getTime()) / 60_000));
  const words = (m: number) => (m < 1 ? "just now" : ago(m));
  return `Last activity ${words(minutes)}, started ${words(age)}`;
}
