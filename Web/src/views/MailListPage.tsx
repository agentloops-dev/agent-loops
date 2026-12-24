// The Mail layout of a list page (#10405), as the Mac's MailListPage (#10397): a list column of rows beside a detail column.
// The states are the web's own: placeholder rows while the first read runs, a banner over the rows when a read failed,
// and an empty state. A dot marks a row: blue for unread or new, orange for what needs you.
import type { ComponentChildren } from "preact";
import { useEffect } from "preact/hooks";
import { signal } from "@preact/signals";
import { MessageBanner } from "./MessageKinds";
import { holdForMenu, isMenuKey, openContextMenu, type MenuItem } from "./ContextMenu";

/** The picked item's actions, drawn in the page's one toolbar (#10469), as the Mac's toolbar has them. */
const itemActions = signal<ComponentChildren>(null);

/** Put the picked item's actions in the toolbar of the Mail page around it; they leave with the item. */
export function ItemActions({ children, bar }: { children: ComponentChildren; bar: boolean }) {
  useEffect(() => { if (bar) itemActions.value = children; });
  useEffect(() => () => { if (bar) itemActions.value = null; }, [bar]);
  return bar ? null : <div class="controls">{children}</div>;
}

export type MailRow = {
  id: string;
  name: string;
  /** The time, or the state word, at the right of line 1. */
  trailing: string;
  line2: string;
  preview: string;
  /** "unread": blue, unread or new. "needs": orange, needs you. */
  dot?: "unread" | "needs" | undefined;
  /** The row's right-click menu: a right click, the menu key or a finger held on it. */
  menu?: (() => MenuItem[]) | undefined;
};

export const dotWords = { unread: "Unread", needs: "Needs you" } as const;

export function MailListPage({ title, toolbar, rows, selected, select, detail, reading = false, problem, emptyTitle, emptyLine, nothingPicked, hasDetail, header, footer }: {
  title: string;
  /** Above the rows: the page's own controls (its filters). */
  toolbar?: ComponentChildren;
  rows: readonly MailRow[];
  selected: string | undefined;
  select: (id: string) => void;
  /** The detail column's content for the selected row. */
  detail: ComponentChildren;
  /** The first read: placeholder rows, no spinner. */
  reading?: boolean;
  /** A read that failed: a banner over the rows. */
  problem?: string | undefined;
  emptyTitle: string;
  emptyLine: string;
  /** The detail column's words when no row is picked. */
  nothingPicked?: string;
  /** The narrow screen shows the detail and not the list: by default when a row is picked. */
  hasDetail?: boolean;
  /** Above the rows, in the list column (Work ▸ Next's Autopilot card). */
  header?: ComponentChildren;
  /** After the rows, in the list column (Work's Load more). */
  footer?: ComponentChildren;
}) {
  // One toolbar over both columns, outside what scrolls (#10457).
  return (
    <div class="mail-frame">
    <div class="mail-bar">
      {toolbar}
      {itemActions.value && <div class="mail-item-actions" role="group" aria-label="Item actions">{itemActions.value}</div>}
    </div>
    <div class={`mail-page${hasDetail ?? selected !== undefined ? " has-detail" : ""}`}>
      <div class="mail-list" role="region" aria-label={title} aria-busy={reading}>
        {header}
        {problem && <MessageBanner tone="failure" name="banner">{problem}</MessageBanner>}
        {reading ? (
          <div class="mail-rows" aria-hidden="true">
            {[0, 1, 2, 3, 4].map((i) => <div key={i} class="mail-row placeholder"><span class="ph" /><span class="ph wide" /><span class="ph wide soft" /></div>)}
          </div>
        ) : rows.length === 0 ? (
          <div class="mail-empty"><h2>{emptyTitle}</h2><p>{emptyLine}</p></div>
        ) : (
          <ul class="mail-rows">
            {rows.map((r) => (
              <li key={r.id}>
                <button type="button" class={`mail-row${r.id === selected ? " chosen" : ""}${r.dot ? " has-dot" : ""}`}
                  aria-current={r.id === selected} aria-description={r.dot ? dotWords[r.dot] : undefined} onClick={() => select(r.id)}
                  {...r.menu ? {
                    onContextMenu: (e: MouseEvent) => openContextMenu(e, r.menu!()),
                    onKeyDown: (e: KeyboardEvent) => { if (isMenuKey(e)) openContextMenu(e, r.menu!()); },
                    ...holdForMenu(r.menu),
                  } : {}}>
                  <span class={`mail-dot${r.dot ? ` ${r.dot}` : ""}`} aria-hidden="true" />
                  <span class="mail-name">{r.name}</span>
                  <span class="mail-trailing">{r.trailing}</span>
                  <span class="mail-line2">{r.line2}</span>
                  <span class="mail-preview">{r.preview}</span>
                </button>
              </li>
            ))}
          </ul>
        )}
        {footer}
      </div>
      <div class="mail-detail">
        {selected !== undefined && !reading ? detail : <div class="mail-empty"><p>{nothingPicked ?? ""}</p></div>}
      </div>
    </div>
    </div>
  );
}
