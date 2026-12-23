// Reports' tabs (#10254), as the Mac's MainWindowReports (#10016): Cost, Velocity, Cycle time and Achievements for the
// project filter's project (#10221, #10223), and the daily limit at the top of Cost.
import type { CostState, ReportScope } from "../protocol/generated";
import { money } from "./limits";
import { costTabs } from "./nav";
import { wireProject } from "./projectPick";

/** The tabs, in order: each a page of Reports with its own address (#/reports/velocity). Cost's own tabs (Spend, Tokens,
 * Time, Statement) are all Cost. */
export const reportTabs: readonly (readonly [id: string, title: string])[] = [
  ["spend", "Cost"], ["velocity", "Velocity"], ["cycletime", "Cycle time"], ["achievements", "Achievements"],
];

/** The pages that draw as Velocity, Cycle time and Achievements. */
export const reportPanes: ReadonlySet<string> = new Set(["velocity", "cycletime", "achievements"]);

/** Whether a page of Reports is one of the tabs, or one of Cost's own. */
export function inReportTabs(page: string): boolean {
  return reportPanes.has(page) || costTabs.some(([id]) => id === page);
}

/** The tab a page is under: Cost's own pages are Cost. */
export function reportTabOf(page: string): string {
  return reportPanes.has(page) ? page : "spend";
}

/** What the tabs read: the filter's project, or the person's own machines for a folder in no project (#10223). */
export function tabScope(shown: string | undefined): ReportScope {
  const project = wireProject(shown);
  return project === undefined ? { kind: "me" } : { kind: "project", project };
}

/** The daily limit for all projects (#8774), as the Mac's DailyLimitWords: "$34 of $40". */
export interface DailyLimit { spent: number; limit: number; currency: string; value: string; left: string; used: number }

/** The first host's daily money limit, nil with none set. The limit is the person's, across every project. */
export function dailyLimit(costs: Record<string, CostState | undefined>): DailyLimit | undefined {
  for (const state of Object.values(costs)) {
    const daily = state?.limits.daily;
    if (!state || !daily || daily.amount <= 0) continue;
    const spent = state.today[daily.currency] ?? 0;
    const left = Math.max(daily.amount - spent, 0);
    return {
      spent, limit: daily.amount, currency: daily.currency, used: Math.min(spent / daily.amount, 1),
      value: `${money(spent, daily.currency)} of ${money(daily.amount, daily.currency)}`,
      left: left > 0 ? `${money(left, daily.currency)} left of ${money(daily.amount, daily.currency)}` : "Reached: no new turn starts until tomorrow",
    };
  }
  return undefined;
}

export const dailyLimitTitle = "Daily limit for all projects";
