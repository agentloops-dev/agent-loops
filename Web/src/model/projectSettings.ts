// Project Settings and Folder Settings (#3280, specs/3273-project-unit), as the window's
// App/Sources/Folders/ProjectSettingsSheet.swift and FolderSettingsSheet.swift: what every folder
// of a project shares (it is in the repository's .agents and travels with Git), and what is one
// folder's alone. The defaults are HelperLimit's and DiskThresholds' in Packages/AgentsKit.
import { markTitle } from "./orgPolicy";
import type { DiskThresholds, FolderSummary, HelperLimits } from "../protocol/generated";

/** Remove from Project…'s question (#3448): the folder gets a project of its own. */
export function removeQuestion(path: string): string {
  return `Remove ${path} from this project?\n\nIt gets a project of its own, named after it. Its sessions stay with it. `
    + "To put it back, choose this project in its Folder Settings.";
}

/** The name of that project: the folder's, or with " 2", " 3", … when a project has it, as the control plane names one it adopts. */
export function freeProjectName(name: string, projects: readonly { name: string }[]): string {
  const taken = new Set(projects.map((p) => p.name.toLowerCase()));
  const base = name.trim() || "Project";
  let free = base;
  for (let n = 2; taken.has(free.toLowerCase()); n++) free = `${base} ${n}`;
  return free;
}

/** The panes of Project Settings, in the window's order. Agent Configuration's files open in their own dialog. */
export const projectPanes = [
  { id: "general", title: "General" },
  { id: "tools", title: "Tools" },
  { id: "workAtOnce", title: "Work at Once" },
  { id: "sessions", title: "Sessions" },
  { id: "policy", title: "Policy" },
  { id: "agentConfiguration", title: "Agent Configuration" },
] as const;

/** The panes of Folder Settings. */
export const folderPanes = [
  { id: "general", title: "General" },
  { id: "diskSpace", title: "Disk Space" },
  { id: "notCommitted", title: "Not Committed" },
] as const;

/** Under each Project Settings pane: which folder keeps them, and what to do so the other folders get them. */
export function writtenIn(path: string, machine: string): string {
  return `Written in ${path} on ${machine}. Commit .agents so that the project's other folders get it.`;
}

export const helperDefaults = { notArchived: 5, agentsMayArchive: true, archiveWhenMerged: true } as const;

export function sessionLimit(summary: FolderSummary): number | undefined {
  if (summary.projectLimits) return summary.projectLimits.total;
  if (summary.effectiveHelperTotal !== undefined) return summary.effectiveHelperTotal;
  // Older hosts sent the saved folder rule and a cap marker, but no numeric cap.
  if (summary.helperLimitsSetBy) return undefined;
  return summary.folder.helperLimits?.notArchived ?? helperDefaults.notArchived;
}

export function helpersNow(summary: FolderSummary): string {
  const total = sessionLimit(summary);
  return total === undefined ? "Total unavailable" : `${total} in total`;
}

export function sessionLimitSource(summary: FolderSummary): string {
  if (summary.projectLimits) return "Set by the project.";
  if (summary.helperLimitsSetBy) return `${markTitle(summary.helperLimitsSetBy)}.`;
  return summary.folder.helperLimits?.notArchived === undefined ? "Default limit." : "Set by this folder.";
}

/** A disk line's percents, with one set by hand. */
export function diskChoices(choices: readonly number[], current: number): number[] {
  return [...new Set([...choices, current])].sort((a, b) => a - b);
}

/** The limits with one value changed, the default kept as no value, as the window keeps them. */
export function withLimit<K extends keyof HelperLimits>(kept: HelperLimits | undefined, key: K,
  value: HelperLimits[K], standard: HelperLimits[K]): HelperLimits {
  const next: HelperLimits = { ...(kept ?? {}) };
  if (value === standard || value === undefined) delete next[key];
  else next[key] = value;
  return next;
}

/** The disk lines with one changed, the default kept as no value. */
export function withDiskLine(kept: DiskThresholds | undefined, key: "lowPercent" | "criticalPercent", value: number,
  standard: number): DiskThresholds {
  const next: DiskThresholds = { ...(kept ?? {}) };
  if (value === standard) delete next[key];
  else next[key] = value;
  return next;
}

/** A folder as a person reads it: its path from the wire's file URL. */
export function folderPathOf(folder: string): string {
  try {
    return decodeURIComponent(new URL(folder).pathname).replace(/\/$/, "");
  } catch {
    return folder;
  }
}
