// Marking a region of an attached picture before it is sent (#8797): one box and a short note,
// drawn on a copy that takes the picture's place on the prompt. The Mac's rules
// (App/Sources/Chat/PictureMark.swift): the same region, caption and sizes.
import type { Attachment } from "../protocol/generated";
import { base64, fromBase64 } from "../wire/bytes";

/** A region in the picture's unit space (0 to 1), from its top left. */
export type Region = { x: number; y: number; width: number; height: number };
/** One marked region and its note; an empty note means the box alone. */
export type PictureMark = { region: Region; note: string };
/** A picture as it was attached, kept so that a changed or removed mark starts from it. */
export type MarkedPicture = { original: Attachment; mark: PictureMark };
type Point = { x: number; y: number };

/** The least side of a region, in the unit space: a click is not a mark. */
export const leastSide = 0.01;

/** The region a drag from `start` to `end` marks on a picture drawn `width` × `height`, held
 * inside the picture; null when the drag is too small to be a region. */
export function dragRegion(start: Point, end: Point, width: number, height: number): Region | null {
  if (!(width > 0) || !(height > 0)) return null;
  const unit = (value: number, length: number) => Math.min(1, Math.max(0, value / length));
  const x0 = unit(Math.min(start.x, end.x), width), x1 = unit(Math.max(start.x, end.x), width);
  const y0 = unit(Math.min(start.y, end.y), height), y1 = unit(Math.max(start.y, end.y), height);
  if (x1 - x0 < leastSide || y1 - y0 < leastSide) return null;
  return { x: x0, y: y0, width: x1 - x0, height: y1 - y0 };
}

/** The words under the marked picture, or null for a note with no words. */
export function caption(note: string): string | null {
  const words = note.split(/\s+/).filter((word) => word !== "").join(" ");
  return words === "" ? null : `Marked region: ${words}`;
}

/** The sizes of the marks on a picture: they follow the picture, so a mark on a large
 * screenshot is still seen when the picture is shown small. */
export function metrics(width: number, height: number): { stroke: number; font: number; padding: number } {
  const stroke = Math.max(3, Math.round(Math.max(width, height) / 250));
  const font = Math.min(36, Math.max(14, Math.round(width / 50)));
  return { stroke, font, padding: Math.round(font * 0.6) };
}

/** `text` in lines no wider than `width` as `measure` counts them; a word wider than a line
 * has a line of its own. */
export function wrap(text: string, width: number, measure: (line: string) => number): string[] {
  const lines: string[] = [];
  let line = "";
  for (const word of text.split(" ")) {
    const longer = line === "" ? word : `${line} ${word}`;
    if (line !== "" && measure(longer) > width) {
      lines.push(line);
      line = word;
    } else {
      line = longer;
    }
  }
  if (line !== "") lines.push(line);
  return lines;
}

/** The colours of a mark: the page's own tokens. */
export type MarkColours = { line: string; edge: string; band: string; ink: string };

/** The tokens' values on this page. In a page only. */
export function pageColours(): MarkColours {
  const style = getComputedStyle(document.documentElement);
  const token = (name: string) => style.getPropertyValue(name).trim();
  return { line: token("--tint-failure"), edge: token("--paper-raised"), band: token("--paper-raised"), ink: token("--paper-ink") };
}

/** `attachment` with `mark` drawn on it: a box round the region, and the note in a band under
 * the picture, as a JPEG. The same id, so it takes the original's place. Null when it is not a
 * picture that can be read. In a page only. */
export async function marked(attachment: Attachment, mark: PictureMark, colours: MarkColours): Promise<Attachment | null> {
  const block = attachment.block;
  if (block.type !== "image") return null;
  try {
    const bitmap = await createImageBitmap(new Blob([fromBase64(block.data)], { type: block.mimeType }));
    const { width, height } = bitmap;
    const sizes = metrics(width, height);
    const font = `500 ${sizes.font}px system-ui, sans-serif`;
    const measuring = new OffscreenCanvas(1, 1).getContext("2d");
    if (!measuring) return null;
    measuring.font = font;
    const words = caption(mark.note);
    const lines = words ? wrap(words, width - 2 * sizes.padding, (line) => measuring.measureText(line).width) : [];
    const lineHeight = Math.round(sizes.font * 1.3);
    const band = lines.length ? lines.length * lineHeight + 2 * sizes.padding : 0;
    const canvas = new OffscreenCanvas(width, height + band);
    const context = canvas.getContext("2d");
    if (!context) return null;
    context.drawImage(bitmap, 0, 0);
    bitmap.close();
    const box = [mark.region.x * width, mark.region.y * height, mark.region.width * width, mark.region.height * height] as const;
    // An edge under the line, so the box is seen on a picture of the line's own colour.
    context.strokeStyle = colours.edge;
    context.lineWidth = sizes.stroke * 2;
    context.strokeRect(...box);
    context.strokeStyle = colours.line;
    context.lineWidth = sizes.stroke;
    context.strokeRect(...box);
    if (lines.length) {
      context.fillStyle = colours.band;
      context.fillRect(0, height, width, band);
      context.fillStyle = colours.ink;
      context.font = font;
      context.textBaseline = "middle";
      for (const [i, line] of lines.entries()) {
        context.fillText(line, sizes.padding, height + sizes.padding + lineHeight * (i + 0.5));
      }
    }
    const jpeg = await canvas.convertToBlob({ type: "image/jpeg", quality: 0.8 });
    const data = base64(new Uint8Array(await jpeg.arrayBuffer()));
    return { ...attachment, block: { type: "image", mimeType: "image/jpeg", data } };
  } catch {
    return null;
  }
}
