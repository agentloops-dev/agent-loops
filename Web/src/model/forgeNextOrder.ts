// The one order of forge/next on the Work pages (#5689, epic #6086), as ForgeNextOrder.swift, and the On hold chip's
// words (#6090), as WorkPlan.onHoldWords: the same on every client.
import type { ForgeItem, ForgeItemDetail, ForgeLabel } from "../protocol/generated";

const ranks: Record<string, number> = { urgent: 0, high: 1, medium: 2, low: 4, lowest: 5 };

export const priorityRank = (priority: string | undefined): number => ranks[priority?.toLowerCase() ?? ""] ?? 3;

/** Items on hold follow the six priority levels. */
export function nextRank(item: { priority?: ForgeItem["priority"] | undefined; onHold?: boolean | undefined }): number {
  return (item.onHold ? 6 : 0) + priorityRank(item.priority);
}

/** The On hold chip's words and its tooltip (#6090). */
export const onHoldWords = "On hold";
export const onHoldHelp = "On hold: not picked up next";

/** The label on hold, as the forges spell it: on hold, on-hold, on_hold, in any case. */
export function isHoldLabel(name: string): boolean {
  return name.toLowerCase().replace(/[-_]/g, " ").trim() === "on hold";
}

/** The label chips of a row: one with the On hold chip does not draw the on hold label again (#6090), and one with a
 * priority chip does not draw its priority:<p> label again (#9486), as WorkPlan.labels on the Mac (#9473). */
export function shownLabels(labels: readonly ForgeLabel[], onHold: boolean | undefined,
  priority?: ForgeItem["priority"] | undefined): readonly ForgeLabel[] {
  const chip = priority ? `priority:${priority}` : undefined;
  if (!onHold && !chip) return labels;
  return labels.filter((l) => !(onHold && isHoldLabel(l.name)) && l.name.trim().toLowerCase() !== chip);
}

// The item page's Priority section (#6092, #6093), as WorkList's on the window.

/** The Priority menu's choices, in its order: forge/priority's values, undefined for none. */
export const priorityChoices: readonly (ForgeItem["priority"] | undefined)[] = ["high", "medium", undefined, "low"];

/** The two values shown under an issue title in Work. */
export function issueValues(item: { labels: readonly ForgeLabel[]; priority?: ForgeItem["priority"]; priorityName?: string | undefined }): string {
  const size = item.labels.map((label) => label.name).find((name) => /^size:/i.test(name));
  return [size?.slice("size:".length).toUpperCase(), priorityWords(item.priority, item.priorityName)].filter(Boolean).join(" · ");
}

/** An item's priority in words, using the forge's name when available. */
export function priorityWords(priority: ForgeItem["priority"], name?: string): string | undefined {
  if (name) return name;
  switch (priority) {
    case "urgent": return "Urgent";
    case "high": return "High";
    case "medium": return "Medium";
    case "low": return "Low";
    case "lowest": return "Lowest";
    default: return undefined;
  }
}

/** A priority in the menu's words: High, Medium, Low, or None. */
export function priorityChoiceWords(priority: ForgeItem["priority"] | undefined): string {
  return priorityWords(priority) ?? "None";
}

/** Writable choices from the forge, with the four legacy choices for older daemons. */
export function itemPriorityOptions(detail: ForgeItemDetail): NonNullable<ForgeItemDetail["priorityOptions"]> {
  return detail.priorityOptions ?? priorityChoices.map((level) => ({
    level: level ?? "", name: priorityChoiceWords(level),
  }));
}

const priorityLabels = new Set(Object.keys(ranks).map((level) => `priority:${level}`));

/** Labels the item page displays separately from its Priority section. */
export function sideLabels(labels: readonly ForgeLabel[]): ForgeLabel[] {
  return labels.filter((l) => {
    const name = l.name.toLowerCase();
    return !priorityLabels.has(name.trim()) && !isHoldLabel(name);
  });
}

/** What the page offers on an item's priority and on hold: where its actions say the forge sets it (#6091) and a
 * machine of the person's writes. */
export function setsPriority(actions: readonly string[] | undefined, writes: boolean): { priority: boolean; hold: boolean } {
  return { priority: writes && (actions ?? []).includes("priority"), hold: writes && (actions ?? []).includes("hold") };
}

/** What a forge says it sets, from a list's ForgeCapabilities (#6091). */
export interface PriorityCaps { forge: string; priority?: boolean | undefined; hold?: boolean | undefined }

/** What a Work ▸ Issues row's right-click menu offers (epic #6086), as WorkList.rowSetsPriority on the window: an issue's
 * priority and on hold where the forge its ref names sets them (its list's capabilities, the same rule as the item page's
 * actions), and its machine writes. */
export function rowSetsPriority(row: { node: { kind: string; ref: string } }, forges: readonly PriorityCaps[] | undefined,
  writes: boolean): { priority: boolean; hold: boolean } {
  const forge = row.node.ref.slice(0, Math.max(0, row.node.ref.indexOf(":")));
  const caps = writes && row.node.kind === "issue" ? forges?.find((f) => f.forge === forge) : undefined;
  return { priority: caps?.priority === true, hold: caps?.hold === true };
}

/** Each forge's capabilities of a list and its next page, once each (the earlier page's first): a page can name a forge the
 * first did not; undefined when neither says any (an earlier daemon). */
export function joinForges<T extends PriorityCaps>(had: readonly T[] | undefined, page: readonly T[] | undefined): T[] | undefined {
  if (!had && !page) return undefined;
  const out = [...had ?? []];
  for (const caps of page ?? []) if (!out.some((f) => f.forge === caps.forge)) out.push(caps);
  return out;
}

/** The title of the alert when a row menu's Priority or On hold write failed (epic #6086). */
export const couldNotSetPriority = "Could not change the priority";

/** The Priority section's words. */
export const priorityTitle = "Priority";
export const priorityHelp = "Set the priority";
export const holdToggleWords = "On hold";
export const holdToggleHelp = "An item on hold is not picked up next: it waits for a person";
export const holdLine = "Not picked up next";
