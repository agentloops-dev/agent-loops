// Features show their maturity (#6052, epic #6552): the level of each capability that is not GA, from
// Packages/Wire/maturity.json (protocol/maturity.generated.ts), as the window's and the Remote's (Maturity.swift).
import { earlyFeatures, type EarlyFeatureInfo, type EarlyLevel } from "../protocol/maturity.generated";

export type Maturity = EarlyLevel | "ga";

/** The badge's word and its help line, as the window's; none at GA. */
export const maturityWords: Readonly<Record<EarlyLevel, { badge: string; help: string }>> = {
  pilot: { badge: "Pilot", help: "Pilot: this feature is a trial with a few people. It can change or go away." },
  alpha: { badge: "Alpha", help: "Alpha: this feature works, but parts are missing and it can change much." },
  beta: { badge: "Beta", help: "Beta: this feature is complete, and we still look for faults." },
};

/** The level of `capability`, from the list this page was built with; GA when it is not listed. */
export function maturityOf(capability: string, list: readonly EarlyFeatureInfo[] = earlyFeatures): Maturity {
  return list.find((f) => f.capability === capability)?.level ?? "ga";
}

/** What a part says of its levels (#6579): the `maturity` of control/status or of a host's row in machines/list.
 *  Undefined from a part older than that. */
export type SaidMaturity = Readonly<Record<string, string>> | undefined;

const known: readonly Maturity[] = ["pilot", "alpha", "beta", "ga"];

/** The level of `capability` as a part said it: a part that says none is older than #6579, so the page's own list
 *  stands in; a level the page does not know, too. A capability the part does not name is GA there. */
export function saidMaturity(capability: string, said: SaidMaturity, list: readonly EarlyFeatureInfo[] = earlyFeatures): Maturity {
  if (!said) return maturityOf(capability, list);
  const raw = said[capability];
  if (raw === undefined) return "ga";
  return (known as readonly string[]).includes(raw) ? raw as Maturity : maturityOf(capability, list);
}

/** The level of `capability` where no one part runs it, such as Settings: the lowest that the parts say (the control
 *  plane's and each host's), so a person is told the least ready one. With no part, the page's own list. */
export function lowestMaturity(capability: string, parts: readonly SaidMaturity[],
  list: readonly EarlyFeatureInfo[] = earlyFeatures): Maturity {
  if (parts.length === 0) return maturityOf(capability, list);
  return parts.map((p) => saidMaturity(capability, p, list)).reduce((a, b) => known.indexOf(a) <= known.indexOf(b) ? a : b);
}

/** Whether the capability is available on the web during a pilot. */
export function showsFeature(capability: string, list: readonly EarlyFeatureInfo[] = earlyFeatures): boolean {
  return list.find((feature) => feature.capability === capability)?.clients?.includes("web") ?? true;
}
