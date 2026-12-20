// A quiet row (#9832, #9839, flag `dot-rows`), the Mac's PaperRow under `.paperRowDots()` and `.paperRowQuiet()`:
// a row with status is its title on the left and an 8 px coloured dot on the right, with one pull request icon between
// them while a session has an open pull request; a row without status is a grey icon and its title, with no count and no
// colour. The line, the place, the time and the marks move to the `title` attribute; a screen reader hears them all.
import type { ButtonHTMLAttributes } from "preact";
import { rowDotWords, type RowDot } from "../model/rowDot";
import { Icon, type IconName } from "./Icon";

/** The dot at a quiet row's right: one colour per state, from the tokens; working breathes, gone is a ring. */
export function RowDotMark({ dot }: { dot: RowDot }) {
  return <span class={`row-dot ${dot}`} aria-hidden="true" />;
}

/** The pull request icon between a session's title and its dot: grey, said by its `title` and to a screen reader. */
export function PullMark({ words }: { words: string }) {
  return <span class="row-pull" role="img" aria-label={words} title={words}><Icon name="git-pull-request" /></span>;
}

export type QuietRowProps = {
  title: string;
  /** A row with status: its dot at the right. */
  dot?: RowDot | undefined;
  /** A row without status: its grey icon at the left. */
  icon?: IconName | undefined;
  /** What a session's open pull requests say: one icon before the dot. */
  pull?: string | null | undefined;
  /** Everything else the row knew, in its `title` and its accessible description. */
  help: string;
  chosen?: boolean;
  /** Unread: the title is semibold, a weight and not a mark. */
  unread?: boolean;
  /** Archived, or its machine is offline: the title is grey too. */
  faded?: boolean;
  /** More classes for the row (session, approval, page-row), which the list's keys find it by. */
  kind?: string;
} & Omit<ButtonHTMLAttributes<HTMLButtonElement>, "title" | "icon">;

/** One quiet row: a `<button>`, so a list's keys, menus and drops work on it as on the full row. */
export function QuietRow({ title, dot, icon, pull, help, chosen = false, unread = false, faded = false, kind = "", ...rest }: QuietRowProps) {
  const classes = ["row", "quiet", kind, chosen ? "chosen" : "", faded || dot === "gone" ? "faded" : ""].filter(Boolean).join(" ");
  return (
    <button type="button" class={classes} aria-current={chosen} title={help}
      aria-description={[dot ? rowDotWords[dot] : "", help].filter(Boolean).join(". ")} {...rest}>
      {icon && <Icon name={icon} class="row-icon" />}
      <span class={`title${unread ? " unread" : ""}`}>{title}</span>
      {pull && <PullMark words={pull} />}
      {dot && <RowDotMark dot={dot} />}
    </button>
  );
}
