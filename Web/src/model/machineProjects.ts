// The projects a new machine pulls (#7625, as the window's MachineProjectsSection): a case-insensitive name filter,
// pages of eight, and a Return that selects or clears the one available match. A project with no Git address cannot be
// pulled, so it stays unchecked and says why; a choice stays when the filter hides it.
import type { Project } from "../protocol/generated";
import { gitRemote } from "./gitRemote";

const projectPageSize = 8;

/** The projects whose name holds the filter, ignoring case; all of them for an empty filter. */
export function matchProjects(projects: readonly Project[], term: string): Project[] {
  const t = term.trim().toLowerCase();
  return t ? projects.filter((p) => p.name.toLowerCase().includes(t)) : [...projects];
}

/** A project can be pulled only with a repository address. */
export function canPull(project: Project): boolean {
  return !!project.repository?.url && gitRemote(project.repository.url) !== null;
}

/** The selected or saved projects the machine can pull. */
export function pullableProjectIds(projects: readonly Project[], ids: ReadonlySet<string>): string[] {
  return projects.filter((p) => ids.has(p.id) && canPull(p)).map((p) => p.id);
}

/** The page of results, clamped to the pages there are, with the 1-based range shown. */
export function pageOf<T>(matches: readonly T[], page: number): { items: T[]; page: number; last: number; from: number; to: number } {
  const last = Math.max(0, Math.floor((matches.length - 1) / projectPageSize));
  const at = Math.min(Math.max(page, 0), last);
  const start = at * projectPageSize;
  const items = matches.slice(start, start + projectPageSize);
  return { items, page: at, last, from: start + 1, to: start + items.length };
}

/** The one project that Return selects or clears: the filter has text and exactly one match that can be pulled. */
export function returnChoice(matches: readonly Project[], term: string): Project | undefined {
  return term.trim() && matches.length === 1 && canPull(matches[0]!) ? matches[0] : undefined;
}

/** The line under a project: where it is pulled from, or why it cannot be. */
export function repositoryLine(project: Project): string {
  const repository = project.repository;
  if (!repository?.url) return `${project.name} has no Git URL.`;
  const url = repository.url.replace(/^[a-z+]+:\/\//i, "").replace(/\.git$/, "");
  return `${url} · ${repository.branch}`;
}

const recentCount = 3;

/**
 * The projects the person last started a session in (#8554), newest first, at most three, that can be pulled. A session
 * is in a project when its folder is one of the project's folders. No new record: the sessions the page holds say it.
 */
export function recentProjects(projects: readonly Project[], sessions: readonly { cwd: string; createdAt: string | number | Date }[]): Project[] {
  const byFolder = new Map<string, Project>();
  for (const p of projects) if (canPull(p)) for (const f of p.folders ?? []) byFolder.set(f.folder.replace(/\/+$/, ""), p);
  const newest = new Map<Project, number>();
  for (const s of sessions) {
    const p = byFolder.get(s.cwd.replace(/\/+$/, ""));
    const at = new Date(s.createdAt).getTime();
    if (p && Number.isFinite(at) && at > (newest.get(p) ?? -Infinity)) newest.set(p, at);
  }
  return [...newest].sort((a, b) => b[1] - a[1]).slice(0, recentCount).map(([p]) => p);
}
