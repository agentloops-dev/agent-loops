// The legacy label policy for start requests from connected app views.
/** Plain labels. Links (`#12`, `ENG-4`, `P#12`) and the finished words (only three) are not
 *  counted in it (#7241), so a lane that joins several issues still links its PR and shows it merged. */
export const maximumLabels = 5;
/** Links to issues and pull requests, a bound of their own. */
export const maximumLinks = 20;
export const maximumLabelLength = 24;

/** Swift's whitespacesAndNewlines, near enough for typed text. */
function trim(value: string): string {
  return value.replace(/^[\s\u0085]+|[\s\u0085]+$/gu, "");
}

type Counted = "plain" | "link" | "finished";

function counted(value: string): Counted {
  const kind = labelKind(value);
  return kind === "issue" || kind === "pullRequest" ? "link" : kind;
}

/** Why one more label like `value` does not fit beside `existing`, or null (SessionLabelPolicy.roomRefusal). */
export function roomRefusal(value: string, existing: readonly string[]): string | null {
  const kind = counted(value);
  const same = existing.filter((l) => counted(l) === kind);
  if (kind === "link" && same.length >= maximumLinks) {
    return `A session can have at most ${maximumLinks} links to issues and pull requests (#12, P#12). It has ${same.join(", ")}.`;
  }
  if (kind === "plain" && same.length >= maximumLabels) {
    return `A session can have at most five labels, apart from links (#12, P#12) and merged, closed or archived. It has ${same.join(", ")}.`;
  }
  return null;
}

/** Why a whole set of labels is refused, if it is (SessionLabelPolicy.refusal(of:), a start's labels). */
export function setRefusal(labels: readonly string[]): string | null {
  const kept: string[] = [];
  for (const value of labels) {
    const refusal = roomRefusal(value, kept);
    if (refusal) return refusal;
    kept.push(value);
  }
  return null;
}

export type LabelKind = "issue" | "pullRequest" | "finished" | "plain";

/** What a label names, by its text alone, so a chip can be coloured by it (SessionLabel.kind, #2958). */
export function labelKind(value: string): LabelKind {
  const text = trim(value);
  if (/^#[0-9]+$/.test(text) || /^[A-Z][A-Z0-9]*-[0-9]+$/.test(text)) return "issue";
  if (/^[Pp]#[0-9]+$/.test(text)) return "pullRequest";
  if (["merged", "closed", "archived"].includes(text.toLowerCase())) return "finished";
  return "plain";
}
