// A sidebar page row that folds (#10405), as the Mac's SidebarPageRow (#10397): a chevron just right of the title (#10479), and the
// page's sub-entries under it while it is open. The fold is kept per browser. Only Work and Reports have one.
// The row is the fold's button (#10521): it opens no page, its sub-entries do.
import { useState } from "preact/hooks";
import { Icon, type IconName } from "./Icon";
import { QuietRow } from "./QuietRow";

export type SubEntry = { id: string; title: string; go: () => void };

const storage = globalThis.window?.localStorage;

function stored(id: string): boolean {
  try { return storage?.getItem(`sidebar-fold-${id}`) !== "closed"; } catch { return true; }
}

export function FoldEntry({ id, icon, title, on, subs, current }: {
  id: string; icon: IconName; title: string; on: boolean; subs: readonly SubEntry[]; current: string;
}) {
  const [shown, setShown] = useState(() => stored(id));
  const show = (open: boolean) => {
    setShown(open);
    // store-bounds: not a store: one fold flag for each of the two rows that fold, a few bytes, written on the click
    try { storage?.setItem(`sidebar-fold-${id}`, open ? "open" : "closed"); } catch { /* a browser that keeps nothing folds for this visit */ }
  };
  // A click (Enter or Space too) on the row folds or unfolds it (#10521); → unfolds and ← folds. Its sub-entries open the pages.
  return (
    <div class="nav-item fold-entry">
      <div class="fold-head">
        <QuietRow kind="pick fold" icon={icon} title={title} help={title} chosen={on && !shown} aria-expanded={shown}
          onClick={() => show(!shown)}
          onKeyDown={(e) => {
            if (e.key === "ArrowRight" && !shown) { e.preventDefault(); show(true); }
            if (e.key === "ArrowLeft" && shown) { e.preventDefault(); show(false); }
          }}
          after={<span class="fold-chevron" aria-hidden="true"><Icon name={shown ? "chevron-down" : "chevron-right"} /></span>} />
      </div>
      {shown && <div class="fold-subs" role="group" aria-label={title}>
        {subs.map((sub) => (
          <QuietRow key={sub.id} kind="pick sub" title={sub.title} help={sub.title} chosen={on && sub.id === current} onClick={sub.go} />
        ))}
      </div>}
    </div>
  );
}
