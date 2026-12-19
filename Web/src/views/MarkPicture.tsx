// Mark a region of an attached picture and say what it is (#8797), as the Mac's sheet does
// (App/Sources/Chat/PictureMark.swift): drag on the picture, type a note, Mark. Remove Mark puts
// the picture back as it was attached.
import { useSignal } from "@preact/signals";
import { useRef } from "preact/hooks";
import type { Attachment } from "../protocol/generated";
import { dragRegion, type PictureMark, type Region } from "../model/pictureMark";
import { Modal } from "./Modal";

export function MarkPicture({ original, mark, done, close }: {
  /** The picture as it was attached. */
  original: Attachment;
  /** The mark it has now, if any. */
  mark: PictureMark | undefined;
  /** The new mark, or null to remove the one it has. */
  done: (mark: PictureMark | null) => void;
  close: () => void;
}) {
  const region = useSignal<Region | null>(mark?.region ?? null);
  const note = useSignal(mark?.note ?? "");
  const from = useRef<{ x: number; y: number } | null>(null);
  const field = useRef<HTMLInputElement>(null);
  const block = original.block;
  if (block.type !== "image") return null;
  const title = `Mark a region of ${original.displayName}`;
  const at = (event: PointerEvent) => {
    const box = (event.currentTarget as HTMLElement).getBoundingClientRect();
    return { point: { x: event.clientX - box.left, y: event.clientY - box.top }, box };
  };
  const drawn = region.value;
  return (
    <Modal label={title} close={close}>
      <form class="sheet-body mark-picture" onSubmit={(e) => {
        e.preventDefault();
        if (region.value) done({ region: region.value, note: note.value });
        close();
      }}>
        <h2>{title}</h2>
        <p class="sheet-note">Drag on the picture to mark the region. The agent gets a copy with the mark and the note. The picture itself is not changed.</p>
        <div class="mark-canvas" role="img" aria-label={drawn ? "Picture, a region is marked" : "Picture, no region marked"}
          onPointerDown={(e) => {
            e.preventDefault();
            (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
            from.current = at(e).point;
          }}
          onPointerMove={(e) => {
            if (!from.current) return;
            const { point, box } = at(e);
            region.value = dragRegion(from.current, point, box.width, box.height) ?? region.value;
          }}
          onPointerUp={() => { from.current = null; field.current?.focus(); }}
          onPointerCancel={() => { from.current = null; }}>
          <img src={`data:${block.mimeType};base64,${block.data}`} alt="" draggable={false} />
          {drawn && <span class="mark-region" style={{ /* design-token-ignore inline-style: The box follows the region the person dragged. */ left: `${drawn.x * 100}%`, top: `${drawn.y * 100}%`,
            width: `${drawn.width * 100}%`, height: `${drawn.height * 100}%` }} />}
        </div>
        <input type="text" ref={field} aria-label="Note about the region" placeholder="Note about the region"
          value={note.value} onInput={(e) => { note.value = (e.target as HTMLInputElement).value; }} />
        <div class="sheet-actions">
          {mark && <button type="button" class="link" onClick={() => { done(null); close(); }}>Remove Mark</button>}
          <span class="spacer" />
          <button type="button" onClick={close}>Cancel</button>
          <button type="submit" class="prominent" disabled={!drawn}>Mark</button>
        </div>
      </form>
    </Modal>
  );
}
