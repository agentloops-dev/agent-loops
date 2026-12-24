// A sidebar page row that folds (#10405), as the Mac's SidebarPageRow (#10397): a chevron at its right edge, taking no room from the label (#10447), and the
// page's sub-entries under it while it is open. The fold is kept per browser. Only Work and Reports have one.
import { useState } from "preact/hooks";
import { Icon, type IconName } from "./Icon";
import { QuietRow } from "./QuietRow";

export type SubEntry = { id: string; title: string; go: () => void };

const storage = globalThis.window?.localStorage;

function stored(id: string): boolean {
  try { return storage?.getItem(`sidebar-fold-${id}`) !== "closed"; } catch { return true; }
}

export function FoldEntry({ id, icon, title, on, open, subs, current }: {
  id: string; icon: IconName; title: string; on: boolean; open: () => void; subs: readonly SubEntry[]; current: string;
}) {
  const [shown, setShown] = useState(() => stored(id));
  const toggle = () => {
    setShown(!shown);
    // store-bounds: not a store: one fold flag for each of the two rows that fold, a few bytes, written on the click
    try { storage?.setItem(`sidebar-fold-${id}`, shown ? "closed" : "open"); } catch { /* a browser that keeps nothing folds for this visit */ }
  };
  return (
    <div class="nav-item fold-entry">
      <div class="fold-head">
        <QuietRow kind="pick" icon={icon} title={title} help={title} chosen={on && !shown} onClick={open} />
        <button type="button" class="fold-chevron" aria-expanded={shown} aria-label={`${shown ? "Fold" : "Unfold"} ${title}`} onClick={toggle}>
          <Icon name={shown ? "chevron-down" : "chevron-right"} />
        </button>
      </div>
      {shown && <div class="fold-subs" role="group" aria-label={title}>
        {subs.map((sub) => (
          <QuietRow key={sub.id} kind="pick sub" title={sub.title} help={sub.title} chosen={on && sub.id === current} onClick={sub.go} />
        ))}
      </div>}
    </div>
  );
}
