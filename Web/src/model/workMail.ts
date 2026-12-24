// A Work row as a Mail row (#10471), as the Mac's MainWindowWorkMail.row (#10433): the title and its age or state; the number,
// the repo and the labels; what the forge says of it. An orange dot marks a pull request whose checks fail.
import { ago } from "./connectorSetup";
import { titleParts } from "./forgeMarkdown";
import { checksGlyph, repoName, rowLine, rowReviewWords, shortRef, type WorkRow } from "./work";

export type WorkMailRow = { id: string; name: string; trailing: string; line2: string; preview: string; dot?: "needs" | undefined };

export function workMailRow(row: WorkRow, now: number = Date.now()): WorkMailRow {
  const review = row.review === "review_required" ? "Review required" : rowReviewWords(row.review);
  const preview = [review, checksGlyph(row.checks)?.words, row.status, row.author,
    row.comments ? `${row.comments} comments` : undefined].filter((s): s is string => !!s);
  return {
    id: row.node.ref,
    name: titleParts(row.title).map((p) => p.text).join(""),
    trailing: row.state === "open" && row.updated > 0 ? ago(new Date(row.updated * 1000), new Date(now))
      : row.state ? row.state.charAt(0).toUpperCase() + row.state.slice(1) : "",
    line2: [shortRef(row.node.ref), repoName(row.repo), ...row.labels.map((l) => l.name)].filter(Boolean).join(" · "),
    preview: (preview.length > 0 ? preview : [rowLine(row, now).short]).join(" · "),
    dot: row.checks === "failing" ? "needs" : undefined,
  };
}
