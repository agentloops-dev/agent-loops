// What a word such as #12 or P#12 names, as SessionLabel.kind says it on the window. Session labels
// themselves went in #9848; a work ref made from one still says its word.

/** Swift's whitespacesAndNewlines, near enough for typed text. */
function trim(value: string): string {
  return value.replace(/^[\s\u0085]+|[\s\u0085]+$/gu, "");
}

export type LabelKind = "issue" | "pullRequest" | "finished" | "plain";

/** What a word names, by its text alone, so a chip can be coloured by it (SessionLabel.kind, #2958). */
export function labelKind(value: string): LabelKind {
  const text = trim(value);
  if (/^#[0-9]+$/.test(text) || /^[A-Z][A-Z0-9]*-[0-9]+$/.test(text)) return "issue";
  if (/^[Pp]#[0-9]+$/.test(text)) return "pullRequest";
  if (["merged", "closed", "archived"].includes(text.toLowerCase())) return "finished";
  return "plain";
}
