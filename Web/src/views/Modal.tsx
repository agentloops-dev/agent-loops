// A modal sheet, shared by the dialogs: here, apart from any of them, so a page can open one
// without loading another's module.
import type { ComponentChildren, JSX, RefObject } from "preact";
import { useEffect, useRef } from "preact/hooks";

/** What a dialog that is not a sheet gives to its `<dialog>`: its size, and its own keys and clicks. */
type DialogOwn = Partial<Pick<JSX.IntrinsicElements["dialog"], "style" | "tabIndex" | "onClick" | "onMouseDown" | "onKeyDown">>;

/** A modal `<dialog>`: Escape and the backdrop's focus come with it. `keep` true leaves it open on Escape.
 * `modeless` opens it as a panel in the corner instead, with the page under it still working (#5203).
 * `shape` is the class of a dialog that is not a sheet (the image viewer, the ⌘K menu; #8700), and
 * `dialogRef` gives its owner the element. */
export function Modal({ label, close, keep, modeless, shape, dialogRef, children, ...own }: {
  label: string; close: () => void; keep?: () => boolean; modeless?: boolean; shape?: string;
  dialogRef?: RefObject<HTMLDialogElement | null>; children: ComponentChildren;
} & DialogOwn) {
  const made = useRef<HTMLDialogElement>(null);
  const ref = dialogRef ?? made;
  useEffect(() => {
    const dialog = ref.current;
    if (dialog && !dialog.open) { if (modeless) dialog.show(); else dialog.showModal(); }
    return () => dialog?.close();
  }, []);
  return (
    <dialog {...own} class={shape ?? (modeless ? "sheet modeless" : "sheet")} ref={ref} aria-label={label} onClose={close}
      onCancel={(event) => { if (keep?.()) event.preventDefault(); }}>
      {children}
    </dialog>
  );
}
