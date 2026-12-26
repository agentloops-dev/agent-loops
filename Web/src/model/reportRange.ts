// One range for every report (#10522), as ReportRangeChoice in Packages/AgentsKit keeps it for the window and the Remote:
// a range chosen on any report is the range of all of them, and it stays after a reload. With none kept, the last 30 days.
// A `?range=` in a page's address wins for that page and is kept too.
import { signal } from "@preact/signals";
import type { ReportRange } from "../protocol/generated";
import { putEntry } from "./keyValue";
import { ranges } from "./reports";

export const rangeKey = "agents.reports.range";
/** The range a report opens on when none was chosen. */
export const defaultRange: ReportRange = "month";

type Readable = Pick<Storage, "getItem">;
type Writable = Pick<Storage, "setItem">;

/** The range kept in storage, or month for none or one that is not a range. */
export function readRange(storage: Readable | undefined): ReportRange {
  try {
    const kept = storage?.getItem(rangeKey);
    return ranges.find((r) => r === kept) ?? defaultRange;
  } catch {
    return defaultRange;
  }
}

/** The kept range when the page offers it, else month: Delivery and Adoption have no day. */
export function rangeOffered(kept: ReportRange, offered: readonly ReportRange[]): ReportRange {
  return offered.includes(kept) ? kept : defaultRange;
}

const storage = globalThis.window?.localStorage;

/** The range every report opens on. */
export const reportRange = signal<ReportRange>(readRange(storage));

/** Keep the range for every report. */
export function chooseRange(range: ReportRange, into: Writable | undefined = storage): void {
  reportRange.value = range;
  // store-bounds: kind=key-value; count=1; age=until-deleted; action=refuse; record=16B; applied=on write
  putEntry(into, rangeKey, range, 16);
}
