// Compare Before and After (#9654): the pictures a session's chat holds, as SessionPictures
// (Packages/AgentsKit/.../SessionPictures.swift). Only a picture with its own bytes; one sent
// twice is kept once, at its first place.
import type { ContentBlock, TranscriptEntry } from "../protocol/generated";
import { fields } from "./turns";

export interface SessionPicture {
  /** Its place among the session's pictures, from 0. */
  id: number;
  data: string;
  mimeType: string;
  entryID: string;
  from: "person" | "agent" | "tool";
}

const whose = { person: "from you", agent: "from the agent", tool: "from a tool" } as const;

/** Its name in a picker: "Picture 3 · from you". */
export function pictureName(picture: SessionPicture): string {
  return `Picture ${picture.id + 1} · ${whose[picture.from]}`;
}

/** The pictures in `entries`, in order. */
export function sessionPictures(entries: readonly TranscriptEntry[]): SessionPicture[] {
  const found: SessionPicture[] = [];
  const seen = new Set<string>();
  const add = (blocks: readonly ContentBlock[] | undefined, entryID: string, from: SessionPicture["from"]) => {
    for (const block of blocks ?? []) {
      if (block.type !== "image" || !block.data || !/^image\/[a-z0-9.+-]+$/i.test(block.mimeType) || seen.has(block.data)) continue;
      seen.add(block.data);
      found.push({ id: found.length, data: block.data, mimeType: block.mimeType, entryID, from });
    }
  };
  for (const entry of entries) {
    const asked = fields(entry, "userMessage");
    if (asked) { add(asked.blocks, entry.id, "person"); continue; }
    const said = fields(entry, "agentMessage");
    if (said) { add(said.blocks, entry.id, "agent"); continue; }
    const call = (fields(entry, "toolCall") ?? fields(entry, "toolCallUpdate"))?._0;
    if (call) add(call.content.flatMap((part) => part.type === "content" ? [part.content] : []), entry.id, "tool");
  }
  return found;
}

/** The Before for a picture chosen as After: the one just before it, else the one just after. */
export function beforeOf(after: SessionPicture, pictures: readonly SessionPicture[]): SessionPicture | undefined {
  if (pictures.length < 2) return undefined;
  const index = Math.max(0, pictures.findIndex((p) => p.id === after.id));
  return index > 0 ? pictures[index - 1] : pictures[index + 1];
}
