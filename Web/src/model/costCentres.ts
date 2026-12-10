// Console ▸ Cost centres (#5521, wireframe 6 of spike #5540): the words and the arithmetic of the
// admin's page and of Spend's By ▸ Cost centre. The control plane keeps the centres and their dated
// rules (#5520) and applies a rule when spend is read, so a new rule does not move past spend.
import type { CostCentre, CostCentreMatch, CostCentreRule, CostCentres, SpendTotal } from "../protocol/generated";
import { money } from "./limits";

/** The name of the row of spend that no rule gives a centre. */
export const noCostCentre = "No cost centre";
export const noCentres = "No cost centres. A cost centre is a name and a code from your finance team. Spend is shown by project until you add one.";
export const rulesHead = "The first matching rule wins: feature, then project, then person.";
export const rulesFoot = "A new rule applies from its date. Spend before it stays where it was.";
/** The allocation key for shared cost (spike #5519, question 3): the one the control plane uses. */
export const sharedKey = "Shared cost (overhead and idle with no cost centre) is spread over the centres by each centre’s share of direct spend in the same period. Unassigned spend is never spread.";
/** Spend ▸ By ▸ Cost centre with no centre yet, to an admin. */
export const addCentreLink = "Add a cost centre in Settings ▸ Cost Centres ▸";
/** Spend ▸ By ▸ Cost centre to a holder, who reads the rows but not the centres' names. */
export const centreIDsNote = "Cost centres are shown by their id. An admin sees their names.";
export const peopleWords ={ totals: "Totals only", each: "Let holders see each person’s spend" } as const;
export const matchTitle: Record<Exclude<CostCentreMatch, "feature">, string> = { project: "Project", person: "Person" };
/** The match kinds a rule can have on this page: a feature rule has no screen (spike #5519). */
export const matchKinds = ["project", "person"] as const;

/** A UTC day, 2006-01-02, of a time. */
export function utcDay(at: Date): string {
  return at.toISOString().slice(0, 10);
}

/** The centre of work on day with this feature label and project id: the rule of that day for its
 * feature, else its project, as the control plane's spendreport.Resolver does (#8970). The person's
 * rule is left out: the page does not know its person's control plane id. */
export function centreOn(c: CostCentres, day: string, feature: string | undefined, project: string | undefined): CostCentre | null {
  for (const [match, value] of [["feature", feature], ["project", project]] as const) {
    if (!value) continue;
    let id = "";
    let from = "";
    for (const rule of c.rules) {
      // The last rule from on or before the day; of two on one day, the later in the list.
      if (rule.match === match && rule.value === value && rule.from <= day && rule.from >= from) {
        id = rule.centre;
        from = rule.from;
      }
    }
    if (id) return c.centres.find((centre) => centre.id === id) ?? { id, name: id, holders: [], showPeople: false };
  }
  return null;
}

/** The name of the centre a new session in project with labels is charged to today (#8970), or null. */
export function chargeCentreName(c: CostCentres | null, project: string | undefined, labels: readonly string[], at = new Date()): string | null {
  if (!c) return null;
  return centreOn(c, utcDay(at), labels.find((label) => label.startsWith("feature:")), project)?.name ?? null;
}

/** A UTC day as people read it: "1 Oct 2026". */
export function dayWords(day: string): string {
  const at = new Date(`${day}T00:00:00Z`);
  if (Number.isNaN(at.getTime())) return day;
  return at.toLocaleDateString("en-GB", { day: "numeric", month: "short", year: "numeric", timeZone: "UTC" });
}

/** A new centre's id from its name, not one of `taken`: letters, digits, - and _, at most 64. */
export function centreID(name: string, taken: readonly string[]): string {
  const base = name.toLowerCase().normalize("NFKD").replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 56) || "centre";
  let id = base;
  for (let n = 2; taken.includes(id); n++) id = `${base}-${n}`;
  return id;
}

/** The rules that pay to a centre ("" for No cost centre), oldest first. */
export function rulesOf(c: CostCentres, centre: string): CostCentreRule[] {
  return c.rules.filter((r) => r.centre === centre).sort((a, b) => a.from.localeCompare(b.from) || a.value.localeCompare(b.value));
}

/** "Replaces 1 Jan 2026 rule." when an earlier rule matched the same project or person, for the table's caption. */
export function replacesWords(c: CostCentres, rule: CostCentreRule): string | null {
  const earlier = c.rules.filter((r) => r !== rule && r.match === rule.match && r.value === rule.value && r.from < rule.from)
    .sort((a, b) => b.from.localeCompare(a.from))[0];
  return earlier ? `Replaces ${dayWords(earlier.from)} rule.` : null;
}

/** Why a centre cannot be removed: it still has rules. */
export function removeRefusal(c: CostCentres, centre: CostCentre): string | null {
  const n = c.rules.filter((r) => r.centre === centre.id).length;
  if (n === 0) return null;
  return `${centre.name} has ${n} ${n === 1 ? "rule" : "rules"}. Move or remove them first.`;
}

/** Remove's question: the title, then the detail. */
export function removeQuestion(centre: CostCentre): string {
  return `Remove ${centre.name}?\n\nIts holders no longer see its spend. Its spend shows as ${noCostCentre}.`;
}

/** The warning of a rule that starts before today: the reports change, closed months do not. */
export function pastWarning(from: string, pays: string, today: string): string | null {
  if (!from || from >= today) return null;
  return `Spend since ${dayWords(from)} moves to ${pays} in reports. Last month’s statement changes only if it is not closed.`;
}

/** A holder who is not in People any more. */
export function leftWords(holder: string): string {
  return `${holder} has left. Choose a holder.`;
}

/** "2 holders", "1 rule". */
export function countWords(n: number, one: string): string {
  return `${n} ${n === 1 ? one : `${one}s`}`;
}

/** The centres with one changed; the rest as they were. */
export function withCentre(c: CostCentres, centre: CostCentre): CostCentres {
  const has = c.centres.some((x) => x.id === centre.id);
  return { ...c, centres: has ? c.centres.map((x) => (x.id === centre.id ? centre : x)) : [...c.centres, centre] };
}

/** The centres with one removed, and no rule of it. */
export function withoutCentre(c: CostCentres, id: string): CostCentres {
  return { centres: c.centres.filter((x) => x.id !== id), rules: c.rules.filter((r) => r.centre !== id) };
}

/** The rules with `old` replaced by `next` (or `next` added when `old` is null). */
export function withRule(c: CostCentres, old: CostCentreRule | null, next: CostCentreRule): CostCentres {
  return { ...c, rules: old ? c.rules.map((r) => (r === old ? next : r)) : [...c.rules, next] };
}

export function withoutRule(c: CostCentres, rule: CostCentreRule): CostCentres {
  return { ...c, rules: c.rules.filter((r) => r !== rule) };
}

/** One row of Spend ▸ By ▸ Cost centre: what the centre's own work cost, the shared cost it takes, and the two. */
export interface CentreTotal {
  id: string;
  name: string;
  direct: Record<string, number>;
  shared: Record<string, number>;
  total: Record<string, number>;
}

/** The rows of By ▸ Cost centre: largest first, No cost centre last, so the totals always add up. A centre
 * the caller cannot name (a holder reads no centres) is shown by its id. */
export function centreTotals(rows: readonly SpendTotal[] | undefined, centres: readonly CostCentre[]): CentreTotal[] {
  const name = (id: string) => (id === "" ? noCostCentre : centres.find((c) => c.id === id)?.name ?? id);
  const out = (rows ?? []).map((r): CentreTotal => {
    const shared = r.shared ?? {};
    const total: Record<string, number> = { ...r.cost };
    for (const [currency, amount] of Object.entries(shared)) total[currency] = (total[currency] ?? 0) + amount;
    return { id: r.key, name: name(r.key), direct: r.cost, shared, total };
  });
  const first = (t: CentreTotal) => Object.values(t.total)[0] ?? 0;
  return out.sort((a, b) => Number(a.id === "") - Number(b.id === "") || first(b) - first(a) || a.name.localeCompare(b.name));
}

/** Amounts by currency as one line: "$12.30", "$12.30 + €4.00", "–" for none. */
export function amountWords(cost: Record<string, number>): string {
  const parts = Object.entries(cost).filter(([, v]) => Math.abs(v) >= 0.005).map(([currency, v]) => money(v, currency));
  return parts.length === 0 ? "–" : parts.join(" + ");
}
