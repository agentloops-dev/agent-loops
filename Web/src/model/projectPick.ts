// One project at a time (#8961, epic #8952): the web page shows the project the picker names, as a
// Mac window shows its own (#8728), and sends that project's ID on every project-scoped call and in
// presence/report's `projects`. The rule is ProjectPick in Packages/AgentsKit, the same on the Remote.
import { signal } from "@preact/signals";
import { ProjectScopedMethods } from "../protocol/capabilities.generated";
import { fits, putEntry } from "./keyValue";
import { newSessionProjectID, newSessionProjects, type NewSessionProject } from "./projects";

/** The words of the picker, as ProjectPickWords in Packages/AgentsKit. */
export const projectPickWords = {
  label: "Project",
  help: "Show one project: its folders, sessions and work",
  none: "No projects",
} as const;

/**
 * Project-scoped methods the picked project never fills: the project a new folder joins and the one a
 * folder moves to mean another project, and the folder list stays whole, as the picker lists every
 * project from it.
 */
const ownProject: ReadonlySet<string> = new Set(["folders/add", "folders/setProject", "folders/list"]);

/** A project's ID as the wire takes it: undefined for a folder in no project, which the picker names `folder:…`. */
export function wireProject(picked: string | undefined): string | undefined {
  return picked === undefined || picked.startsWith("folder:") ? undefined : picked;
}

/**
 * `params` with the picked project when `method` is project-scoped and the caller named none. An older
 * server ignores the field (#8954), so it is sent to every server.
 */
export function withProject<P>(method: string, params: P, project: string | undefined): P {
  if (project === undefined || !ProjectScopedMethods.has(method) || ownProject.has(method)) return params;
  if (params === undefined || params === null) return { project } as P;
  if (typeof params !== "object" || Array.isArray(params)) return params;
  if ((params as { project?: unknown }).project !== undefined) return params;
  return { ...params, project } as P;
}

/** The picker's projects, in the sidebar's order: each folder's project, a folder in none its own. */
export function pickChoices<T extends { host: { id: string }; folder: { name: string; project?: string; folder: { folder: string } } }>(
  ordered: readonly T[]): NewSessionProject<T>[] {
  return newSessionProjects(ordered);
}

/**
 * The project the filter names, settled (#10251, as the Mac's AllProjectsFilter.active #10223): the one picked
 * while it has a folder, else the one named now while it has, else the newest session's project, else the first.
 * `newest` is read only then (#10267): the filter is not worked out from every folder on each read.
 */
export function settleProject(ids: readonly string[], picked: string | undefined, current: string | undefined,
  newest: () => string | undefined): string | undefined {
  if (picked !== undefined && ids.includes(picked)) return picked;
  if (current !== undefined && ids.includes(current)) return current;
  const recent = newest();
  return recent !== undefined && ids.includes(recent) ? recent : ids[0];
}

/** The project of the folder with the newest activity. */
export function newestProject<T extends { host: { id: string }; folder: { project?: string; lastActivityAt: number; folder: { folder: string } } }>(
  rows: readonly T[]): string | undefined {
  let best: T | undefined;
  for (const r of rows) if (best === undefined || r.folder.lastActivityAt > best.folder.lastActivityAt) best = r;
  return best && newSessionProjectID(best.host.id, best.folder);
}

/** Whether a placed folder is in the project shown. */
export function inProject(host: string, folder: { folder: { folder: string }; project?: string }, shown: string | undefined): boolean {
  return shown === undefined || newSessionProjectID(host, folder) === shown;
}

const pickedKey = "agents.pickedProject";
const pickedBytes = 2048;

/** This browser's storage; none off a page (a test), whose Node would warn on reading it. */
function storage(): Storage | undefined {
  try {
    return typeof document === "undefined" ? undefined : globalThis.localStorage;
  } catch {
    return undefined;
  }
}

function readPicked(): string | undefined {
  try {
    const kept = storage()?.getItem(pickedKey) ?? undefined;
    return kept && fits(kept, pickedBytes) ? kept : undefined;
  } catch {
    return undefined;
  }
}

/** The project the person picked last, kept in this browser as a window keeps its own. */
export const pickedProject = signal<string | undefined>(readPicked());

export function pickProject(id: string): void {
  if (pickedProject.peek() === id) return;
  pickedProject.value = id;
  // store-bounds: kind=key-value; count=1; age=until-deleted; action=refuse; record=2KiB; applied=on write
  putEntry(storage(), pickedKey, id, pickedBytes);
}
