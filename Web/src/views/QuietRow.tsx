// A quiet row (#9832, #9839), the Mac's PaperRow under `.paperRowDots()` and `.paperRowQuiet()`:
// a row with status is its title on the left and an 8 px coloured dot on the right, with one pull request icon between
// them when a session has an open, draft or merged pull request. A row without status is a grey icon and its title, with no count and no
// colour. The line, the place, the time and the marks move to the `title` attribute; a screen reader hears them all.
import type { ButtonHTMLAttributes, ComponentChildren } from "preact";
import { rowDotWords, type RowDot } from "../model/rowDot";
import type { SessionPullMark } from "../model/sessionPulls";
import { Icon, type IconName } from "./Icon";

/** The dot at a quiet row's right: one colour per state, from the tokens; working breathes, gone is a ring. */
export function RowDotMark({ dot }: { dot: RowDot }) {
  return <span class={`row-dot ${dot}`} aria-hidden="true" />;
}

/** The pull request icon between a session's title and its dot. The row says its state and numbers. */
export function PullMark({ state }: { state: SessionPullMark["state"] }) {
  return <span class={`row-pull ${state}`} aria-hidden="true"><Icon name={state === "merged" ? "git-merge" : "git-pull-request"} /></span>;
}

export type QuietRowProps = {
  title: string;
  /** A row with status: its dot at the right. */
  dot?: RowDot | undefined;
  /** A row without status: its grey icon at the left. */
  icon?: IconName | undefined;
  /** The session's pull request state and help. */
  pull?: SessionPullMark | null | undefined;
  /** Everything else the row knew, in its `title` and its accessible description. */
  help: string;
  /** A nested row's place, said first in its accessible description (#8091): "under Billing page, level 3". */
  nesting?: string | undefined;
  chosen?: boolean;
  /** Unread: the title is semibold, a weight and not a mark. */
  unread?: boolean;
  /** Archived, or its machine is offline: the title is grey too. */
  faded?: boolean;
  /** More classes for the row (session, approval, page-row), which the list's keys find it by. */
  kind?: string;
  /** Just right of the title (#10479): a page row's fold chevron. */
  after?: ComponentChildren;
} & Omit<ButtonHTMLAttributes<HTMLButtonElement>, "title" | "icon">;

/** One quiet row: a `<button>`, so a list's keys, menus and drops work on it as on the full row. */
export function QuietRow({ title, dot, icon, pull, help, nesting, chosen = false, unread = false, faded = false, kind = "", after, ...rest }: QuietRowProps) {
  const classes = ["row", "quiet", kind, chosen ? "chosen" : "", faded || dot === "gone" ? "faded" : ""].filter(Boolean).join(" ");
  const description = [help, pull?.words].filter(Boolean).join(". ");
  return (
    <button type="button" class={classes} aria-current={chosen} title={description}
      aria-description={[nesting, dot ? rowDotWords[dot] : "", description].filter(Boolean).join(". ")} {...rest}>
      {icon && <Icon name={icon} class="row-icon" />}
      <span class={`title${unread ? " unread" : ""}`}>{title}</span>
      {after}
      {after && <span class="row-gap" aria-hidden="true" />}
      {pull && <PullMark state={pull.state} />}
      {dot && <RowDotMark dot={dot} />}
    </button>
  );
}
