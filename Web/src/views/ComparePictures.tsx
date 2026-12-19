// Compare Before and After (#9654), as the Mac's ComparePicturesSheet: two of a session's
// pictures side by side, Before on the left and After on the right, each chosen from a list of
// the session's pictures. Opened from a picture in the chat, which is the After; the Before is
// the picture just before it. The pictures are the chat's own bytes.
import { useSignal } from "@preact/signals";
import { beforeOf, pictureName, type SessionPicture } from "../model/sessionPictures";
import { Modal } from "./Modal";

export function ComparePictures({ pictures, after, close }: {
  pictures: readonly SessionPicture[];
  /** The bytes of the picture chosen as After. */
  after: string;
  close: () => void;
}) {
  const chosen = pictures.find((p) => p.data === after) ?? pictures[pictures.length - 1];
  const right = useSignal<SessionPicture | undefined>(chosen);
  const left = useSignal<SessionPicture | undefined>(chosen && beforeOf(chosen, pictures));
  const title = "Compare Before and After";
  const side = (label: string, picked: typeof left) => (
    <figure class="compare-side">
      <figcaption>
        <strong>{label}</strong>
        <select aria-label={label} value={picked.value?.id ?? ""}
          onChange={(e) => { picked.value = pictures[Number((e.target as HTMLSelectElement).value)]; }}>
          {pictures.map((p) => <option key={p.id} value={p.id}>{pictureName(p)}</option>)}
        </select>
      </figcaption>
      <div class="compare-well">
        {picked.value && <img src={`data:${picked.value.mimeType};base64,${picked.value.data}`} alt={`${label}: ${pictureName(picked.value)}`} />}
      </div>
    </figure>
  );
  return (
    <Modal label={title} close={close}>
      <div class="sheet-body compare-pictures">
        <h2>{title}</h2>
        {pictures.length < 2
          ? <p class="sheet-note">This chat has one picture only. Attach or ask for another, then compare them.</p>
          : <div class="compare-sides">{side("Before", left)}{side("After", right)}</div>}
        <div class="sheet-actions">
          <span class="spacer" />
          {pictures.length > 1 && (
            <button type="button" title="Put the After on the left and the Before on the right"
              onClick={() => { const was = left.value; left.value = right.value; right.value = was; }}>Swap</button>
          )}
          <button type="button" class="prominent" onClick={close}>Done</button>
        </div>
      </div>
    </Modal>
  );
}
