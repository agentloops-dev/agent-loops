// The list page pattern (#10252, epic #10005), as the Mac's PaperListPage: Find, one + button, and a table of Name, Kind
// and State. A row opens its item. The page's project is the header's filter (#10251), so there is no Project column.
import { useState } from "preact/hooks";
import type { ComponentChildren } from "preact";
import { findRows, type ListRow } from "../model/listPage";
import { Icon } from "./Icon";

export function ListPage({ title, findPrompt, addTitle, addHelp, emptyMessage, noMatchesMessage, rows, open, add, loading, startFind = "", children }: {
  title: string;
  findPrompt: string;
  addTitle: string;
  /** The + button's help when it cannot add here; its title otherwise. */
  addHelp?: string | undefined;
  emptyMessage: string;
  noMatchesMessage: string;
  rows: readonly ListRow[];
  open: (id: string) => void;
  /** Absent: the + button shows and is off. */
  add?: (() => void) | undefined;
  loading?: boolean;
  /** The Find words the page opens with. */
  startFind?: string;
  children?: ComponentChildren;
}) {
  const [find, setFind] = useState(startFind);
  const shown = findRows(rows, find);
  return (
    <div class="list-page">
      <div class="list-page-bar" role="group" aria-label={`${title} toolbar`}>
        <input type="search" placeholder={findPrompt} aria-label={findPrompt} value={find}
          onInput={(e) => setFind((e.currentTarget as HTMLInputElement).value)} />
        <button type="button" class="icon" aria-label={addTitle} title={add ? addTitle : addHelp ?? addTitle}
          disabled={!add} onClick={() => add?.()}><Icon name="plus" /></button>
      </div>
      <div class="data-table-wrap" role="region" aria-label={title} tabIndex={0}>
        <table class="data-table console-table list-page-table" aria-label={title} aria-busy={loading === true}>
          <thead><tr><th scope="col">Name</th><th scope="col">Kind</th><th scope="col">State</th></tr></thead>
          <tbody>
            {shown.length === 0 && (
              <tr class="empty"><td colSpan={3}>{loading ? "Loading…" : find.trim() === "" ? emptyMessage : noMatchesMessage}</td></tr>
            )}
            {shown.map((r) => (
              <tr key={r.id} class="opens" onClick={(e) => { if (!(e.target as HTMLElement).closest("button, a")) open(r.id); }}>
                <td><button type="button" class="link strong" onClick={() => open(r.id)}>{r.name}</button></td>
                <td>{r.kind}</td>
                <td>{r.state}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {children}
    </div>
  );
}
