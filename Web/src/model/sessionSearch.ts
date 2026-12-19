import type { Agent, LineageSessionIssue } from "../protocol/generated";

export interface SessionQuery {
  /** The issue the search names (#3899): `#3465`, `issue:#3465` or `issue:3465`, as a word of its own. */
  issue: number | null;
  text: string;
  /** The sessions whose prompts or replies hold the words, by id, as their hosts found them (agents/said, #1585). */
  said?: Readonly<Record<string, string>>;
  /** The sessions a host's list page matched for the plain words. */
  found?: ReadonlySet<string> | undefined;
  /** The sessions Lineage links to the issue, its sub-issues or their PRs, by id (lineage/sessions, #3899). */
  onIssue?: Readonly<Record<string, unknown>>;
  /** The issue, then its sub-issues in the epic's order, as the hosts said them (lineage/sessions, #3900). */
  issueHeadings?: readonly LineageSessionIssue[];
}

/** A search can name an issue with `#<n>`. The remaining words match session text. */
export function parseQuery(input: string): SessionQuery {
  const issue = /(?:^|\s)(?:issue:#?|#)([0-9]{1,9})(?=\s|$)/i.exec(input);
  if (!issue) return { issue: null, text: input.trim() };
  const text = input.slice(0, issue.index) + input.slice(issue.index + issue[0].length);
  return { issue: Number(issue[1]), text: text.trim() };
}

/** Whether text holds `#<n>` as a number of its own: `#38` is not in "#3899". */
function namesIssue(text: string, mark: string): boolean {
  for (let at = text.indexOf(mark); at >= 0; at = text.indexOf(mark, at + mark.length)) {
    if (!/[0-9]/.test(text.charAt(at + mark.length))) return true;
  }
  return false;
}

function containsIgnoringCase(haystack: string, needle: string): boolean {
  return haystack.toLocaleLowerCase().includes(needle.toLocaleLowerCase());
}

export function queryMatches(query: SessionQuery, agent: Agent): boolean {
  if (query.issue !== null) {
    const mark = `#${query.issue}`;
    if (query.onIssue?.[agent.id] === undefined && !agent.worksOn?.some(({ ref: { key } }) => key.itemKind === "issue" && key.itemID === String(query.issue))
      && !(agent.title !== undefined && namesIssue(agent.title, mark))) return false;
  }
  if (!query.text) return true;
  return [agent.title, agent.report?.message].some((value) => value !== undefined && containsIgnoringCase(value, query.text))
    || query.said?.[agent.id] !== undefined
    || query.found?.has(agent.id) === true;
}
