// Reports ▸ Cost ▸ Statement (#5526, wireframe 9 of spike #5540): a month's spend for finance, of the lens
// or of one cost centre, as figures to forward and a FOCUS CSV to download. The control plane makes it
// when asked (reports/statement) and keeps no copy (Principle 7). The words are here, the page draws them.
import type { ReportScope, ReportStatement, ReportStatementLine } from "../protocol/generated";
import { money } from "./limits";
import { dayWords, noCostCentre } from "./costCentres";

export const noStatementSpend = "No spend in this month.";
export const notKept = "Made now from this month’s records. Not kept.";
export const directOnly = "Shared cost is shown only in a cost centre’s statement. Here it is in its own lines.";
export const sharedNote = "Shared is this centre’s part of the overhead and idle spend that has no cost centre, by its share of direct spend each day. Unassigned is never spread.";
export const seatCaption = "Seat spread";
export const estimatedCaption = "Estimated";
export const allCentres = "All";
export const allHeldCentres = "All my cost centres";

/** The months a statement can be of, newest first: this month and the 12 before it (13 months are kept). */
export function statementMonths(now: Date): { value: string; title: string }[] {
  const out: { value: string; title: string }[] = [];
  for (let i = 0; i < 13; i++) {
    const at = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth() - i, 1));
    out.push({ value: at.toISOString().slice(0, 7), title: monthTitle(at.toISOString().slice(0, 7)) });
  }
  return out;
}

/** "November 2026" of "2026-11". */
export function monthTitle(month: string): string {
  const at = new Date(`${month}-01T00:00:00Z`);
  if (Number.isNaN(at.getTime())) return month;
  return at.toLocaleDateString("en-GB", { month: "long", year: "numeric", timeZone: "UTC" });
}

/** Last month, the one finance asks for first. */
export function lastMonth(now: Date): string {
  return new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth() - 1, 1)).toISOString().slice(0, 7);
}

/** Whether the month is final, as the header says it. */
export function statusWords(st: ReportStatement): string {
  return st.closed ? `Closed ${dayWords(st.closesOn)}. Final.` : `Open until ${dayWords(st.closesOn)}. Figures can still change.`;
}

/** What the statement is of: the centre (with finance's code), else the lens. */
export function statementOf(st: ReportStatement, lensName: string): string {
  if (st.centre === undefined) return lensName;
  if (st.centre === "") return noCostCentre;
  const name = st.centreName ?? st.centre;
  return st.centreCode ? `${name} (${st.centreCode})` : name;
}

/** The table's heading: "Statement: Platform (P-1042) · November 2026 · USD". */
export function statementHeading(st: ReportStatement, lensName: string, currency: string): string {
  return `Statement: ${statementOf(st, lensName)} · ${monthTitle(st.month)} · ${currency}`;
}

/** Whether to show the Shared column: only a cost centre's statement takes a part of shared spend. */
export function showsShared(st: ReportStatement): boolean {
  return st.centre !== undefined && st.centre !== "";
}

/** A line's figure with its basis caption: "$40.00 · Seat spread". */
export function lineCaption(l: ReportStatementLine, closed: boolean): string | null {
  const parts: string[] = [];
  if (l.seatSpread) parts.push(closed ? seatCaption : `${seatCaption}, final at the close`);
  if (l.estimated) parts.push(estimatedCaption);
  return parts.length > 0 ? parts.join(" · ") : null;
}

/** An amount, or a dash for none, as the wireframe's Shared column. */
export function amountOrDash(amount: number, currency: string): string {
  return Math.abs(amount) < 0.005 ? "–" : money(amount, currency);
}

/** The file the CSV is saved as. */
export function statementFile(st: ReportStatement): string {
  const centre = st.centre === undefined ? "" : `-${st.centre === "" ? "no-cost-centre" : st.centre}`;
  return `statement-${st.month}${centre}.csv`;
}

/** The cost centre choices of the organisation's lens: an admin's are All, each centre and No cost centre;
 * a holder's are their centres (by id: a holder reads no names). The value "*" is all. */
export function centreChoices(admin: boolean, centres: readonly { id: string; name: string }[], held: readonly string[]): (readonly [string, string])[] {
  if (admin) return [["*", allCentres], ...centres.map((c) => [c.id, c.name] as const), ["", noCostCentre]];
  return [["*", allHeldCentres], ...held.map((id) => [id, centres.find((c) => c.id === id)?.name ?? id] as const)];
}

/** reports/statement's query for a lens, a month and a centre choice ("*" is all). */
export function statementQuery(scope: ReportScope, month: string, centre: string): { month: string; scope: ReportScope; centre?: string } {
  return scope.kind === "org" && centre !== "*" ? { month, scope, centre } : { month, scope };
}
