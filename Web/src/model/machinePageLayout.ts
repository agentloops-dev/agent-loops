// The machine page's one layout (#8547, #8550): the header, then five groups in one order, the same on the Mac, the web
// and the Remote. design/machine-page-layout.json is the one list (group ids and section ids); machinePageLayout.test.mjs checks this table
// against it. Titles and folding are the web's words for that list. The header (state chip, Settings…, one notice) is not a group.
// A section that does not apply (offline, no capability, not an admin, not the Mac) is left out, never moved.

/** Always open, or folded to a summary line when there is nothing to act on (Alex, gate 2, 2026-12-05). */
export type GroupFold = "never" | "whenQuiet";

export interface MachinePageGroup {
  id: "now" | "capacity" | "software" | "identityLinks" | "controlPlane";
  title: string;
  fold: GroupFold;
  adminOnly?: boolean;
  sections: readonly string[];
}

export const machinePageGroups: readonly MachinePageGroup[] = [
  { id: "now", title: "Now", fold: "never", sections: ["setup", "sessions", "summary"] },
  { id: "capacity", title: "Capacity", fold: "never", sections: ["disks", "processes"] },
  { id: "software", title: "Software", fold: "whenQuiet", sections: ["agents", "runtimes", "worktrees", "resources"] },
  { id: "identityLinks", title: "Identity & links", fold: "whenQuiet", sections: ["labels", "providerLink", "yourSetup"] },
  { id: "controlPlane", title: "Control plane", fold: "never", adminOnly: true, sections: ["controlFigures", "controlMove"] },
];

export function machinePageGroup(id: MachinePageGroup["id"]): MachinePageGroup {
  return machinePageGroups.find((g) => g.id === id)!;
}

/** The one notice under the header: offline, or a Dragon Rider too old to say how the machine is doing. */
export function machineNotice(name: string, online: boolean, asksUsage: boolean): string | null {
  if (!online) return `${name} is offline, so it can’t say how it is doing now.`;
  if (!asksUsage) return `Update Dragon Rider on ${name} to see its CPU, memory and disks here.`;
  return null;
}

/** Software folded: "2 runtimes · 14 worktrees". */
export function softwareLine(runtimes: number | null, worktrees: number | null): string {
  const parts: string[] = [];
  if (runtimes !== null) parts.push(runtimes === 1 ? "1 runtime" : `${runtimes} runtimes`);
  if (worktrees !== null) parts.push(worktrees === 1 ? "1 worktree" : `${worktrees} worktrees`);
  return parts.join(" · ") || "Dragon Rider, runtimes and worktrees";
}

/** Identity & links folded: "linux, gpu · Codespaces: my-space". */
export function identityLine(labels: readonly string[], provider: string | null): string {
  const parts = [labels.length === 0 ? "No labels" : labels.join(", ")];
  if (provider) parts.push(provider);
  return parts.join(" · ");
}
