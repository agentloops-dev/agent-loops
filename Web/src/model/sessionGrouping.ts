// How a list of sessions is grouped (#10375): None, Project, Machine or State, as `SessionGrouping`
// (AgentsKitCore/Sidebar, #10374) works it out on the Mac. Worked out from the row data the page already
// has: no wire change. The choice and the folded groups are kept in localStorage, as the window keeps
// them in defaults.
import { signal } from "@preact/signals";
import type { Agent } from "../protocol/generated";
import { boundedNames, namesBytes, putEntry } from "./keyValue";
import { foldBytes, foldsKept } from "./folds";

export type SessionGrouping = "none" | "project" | "machine" | "state";

export const sessionGroupings: readonly SessionGrouping[] = ["none", "project", "machine", "state"];

/** The menu's words. */
export const groupingTitles: Record<SessionGrouping, string> = {
  none: "None", project: "Project", machine: "Machine", state: "State",
};

export const groupMenuTitle = "Group by";

/** The groups of State, in this order. */
export const stateGroups = ["Needs you", "Working", "Waiting", "Done", "Failed"] as const;
export type StateGroup = (typeof stateGroups)[number];

const failureEndings: readonly (Agent["endedReason"])[] = ["processDied", "daemonGone", "allowanceSpent", "costLimit"];

/** A session waiting for its place is Waiting; one that ended for a crash or a limit is Failed (#8618); any other that ended is Done. */
export function stateGroup(agent: Pick<Agent, "state" | "endedReason">): StateGroup {
  switch (agent.state) {
    case "waitingOnUser": return "Needs you";
    case "starting": case "running": return "Working";
    case "queued": return "Waiting";
    case "stopped": return failureEndings.includes(agent.endedReason) ? "Failed" : "Done";
    default: return "Done";
  }
}

/** A row of a tree: a top (depth 0) with the rows nested under it. */
export interface GroupedRow { agent: Agent; depth: number }

export interface RowGroup<R extends GroupedRow> { id: string; title: string; rows: R[] }

/**
 * `rows` (tops with their trees, in the list's order) in groups. A top and its tree stay together, in
 * the group of the top. With "none" there is no group. Groups are sorted by name, State in its fixed
 * order; the rows keep their order. One pass over the rows, so it does not slow a long list.
 */
export function groupRows<R extends GroupedRow>(rows: readonly R[], by: SessionGrouping,
  names: { project: (agent: Agent) => string; machine: (agent: Agent) => string }): RowGroup<R>[] {
  if (by === "none") return [];
  const held = new Map<string, R[]>();
  let current: R[] | undefined;
  for (const row of rows) {
    if (row.depth === 0) {
      const id = by === "project" ? names.project(row.agent) : by === "machine" ? names.machine(row.agent) : stateGroup(row.agent);
      current = held.get(id);
      if (!current) held.set(id, current = []);
    }
    current?.push(row);
  }
  const ids = [...held.keys()];
  ids.sort(by === "state"
    ? (a, b) => stateGroups.indexOf(a as StateGroup) - stateGroups.indexOf(b as StateGroup)
    : (a, b) => a.localeCompare(b, undefined, { numeric: true, sensitivity: "base" }));
  return ids.map((id) => ({ id, title: id, rows: held.get(id) ?? [] }));
}

const groupingKey = "agents.sessions.groupBy";
const foldedKey = "agents.sessions.groupFolded";

/** The grouping the sidebar keeps, and the groups folded, across visits. */
export class SessionGroupingStore {
  readonly grouping = signal<SessionGrouping>("none");
  /** Folded groups, as `grouping/section/name`: kept apart per grouping, so a fold of a project is not a fold of a machine of the same name. */
  readonly folded = signal<ReadonlySet<string>>(new Set());

  constructor(private readonly storage: Storage | undefined) {
    try {
      const said = storage?.getItem(groupingKey);
      if (said && (sessionGroupings as readonly string[]).includes(said)) this.grouping.value = said as SessionGrouping;
      const names = JSON.parse(storage?.getItem(foldedKey) ?? "[]") as unknown;
      if (Array.isArray(names)) this.folded.value = new Set(boundedNames(names.filter((n) => typeof n === "string"), foldsKept, foldBytes));
    } catch {
      // Nothing kept that can be read: the defaults.
    }
  }

  setGrouping(by: SessionGrouping): void {
    this.grouping.value = by;
    // store-bounds: kind=key-value; count=1; age=until-deleted; action=replace; record=8B; applied=on write
    putEntry(this.storage, groupingKey, by, 8);
  }

  private name(section: string, group: string): string { return `${this.grouping.value}/${section}/${group}`; }

  /** Groups start open: one is folded only when the person folds it. */
  isOpen(section: string, group: string): boolean { return !this.folded.value.has(this.name(section, group)); }

  setOpen(section: string, group: string, open: boolean): void {
    const name = this.name(section, group);
    const next = new Set(this.folded.value);
    if (open) next.delete(name);
    else if (next.size < foldsKept && foldBytes >= name.length) next.add(name);
    else return;
    this.folded.value = next;
    // store-bounds: kind=key-value; count=1000; age=until-deleted; action=refuse; record=2KiB; applied=on write
    putEntry(this.storage, foldedKey, JSON.stringify([...next].sort()), namesBytes(foldsKept, foldBytes));
  }
}

export const sessionGrouping = new SessionGroupingStore(globalThis.window?.localStorage);
