// The list page pattern (#10252, epic #10005), as the Mac's PaperListPage: Find, one + button and a table of Name, Kind and
// State. The project filter names the one project, so there is no Project column (#10223). A row opens its item.

/** One row of a list page. */
export interface ListRow {
  id: string;
  name: string;
  kind: string;
  state: string;
}

/** The rows whose name, kind or state has the words, as the Mac's `localizedStandardContains`: no case, no accents. */
export function findRows<R extends ListRow>(rows: readonly R[], find: string): R[] {
  const words = fold(find.trim());
  if (words === "") return [...rows];
  return rows.filter((r) => [r.name, r.kind, r.state].some((cell) => fold(cell).includes(words)));
}

function fold(text: string): string {
  return text.normalize("NFD").replace(/\p{M}/gu, "").toLowerCase();
}

/** The rows by name, as a person counts: `a2` before `a10`. */
export function byName<R extends { name: string; id: string }>(rows: readonly R[]): R[] {
  return [...rows].sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: "base" }) || a.id.localeCompare(b.id));
}

/** The line under an empty table: the page has nothing, or nothing matches the Find words. */
export function listEmptyWords(noun: string, project: string | undefined, matching: boolean): string {
  const where = project === undefined ? "" : ` in ${project}`;
  return matching ? `No ${noun} match${where}.` : `No ${noun}${where}.`;
}
