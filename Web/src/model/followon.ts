import type { FollowOnBucket, FollowOnHistory, FollowOnSample } from "../protocol/generated";
import { mergeTiers, usageSlots, type HistoryTiers, type UsageRange } from "./usage";
import { repoWords } from "./velocity";

/** One bar: the mean follow-on commits per PR that merged in the slot (#10090). */
export interface FollowOnBar {
  stamp: string;
  start: Date;
  value: number;
  count: number;
}

/** PRs with this many follow-on commits; `commits` 4 is "4 or more". */
export interface FollowOnSplit {
  commits: number;
  count: number;
}

export interface FollowOnChart {
  range: UsageRange;
  repo: string | null;
  bars: FollowOnBar[];
  split: FollowOnSplit[];
  mean: number;
  p50: number;
  p85: number;
  p95: number;
  count: number;
}

const emptyBucket = (): FollowOnBucket => ({ samples: [] });

function addBucket(into: FollowOnBucket, b: FollowOnBucket): void {
  into.samples.push(...b.samples);
}

function wrap(tier: Record<string, FollowOnBucket>): Record<string, Record<string, FollowOnBucket>> {
  return Object.fromEntries(Object.entries(tier).map(([key, bucket]) => [key, { all: bucket }]));
}

function unwrap(tier: Record<string, Record<string, FollowOnBucket>>): Record<string, FollowOnBucket> {
  return Object.fromEntries(Object.entries(tier).map(([key, buckets]) => [key, buckets.all ?? emptyBucket()]));
}

/** The host's history in the viewer's calendar, as Cycle time's is. */
export function followOnHere(history: FollowOnHistory): FollowOnHistory {
  const tiers: HistoryTiers<FollowOnBucket> = {
    hours: wrap(history.hours),
    days: wrap(history.days),
    now: history.now,
    ...(history.timeZone === undefined ? {} : { timeZone: history.timeZone }),
  };
  const merged = mergeTiers([tiers], emptyBucket, addBucket);
  return {
    hours: unwrap(merged.hours),
    days: unwrap(merged.days),
    now: merged.now,
    ...(merged.timeZone === undefined ? {} : { timeZone: merged.timeZone }),
  };
}

/** The value at fraction of the sorted list, by linear interpolation (the one Cycle time uses). */
export function percentile(sorted: readonly number[], fraction: number): number {
  if (sorted.length === 0) return 0;
  const rank = (sorted.length - 1) * fraction;
  const lower = Math.floor(rank);
  const upper = Math.ceil(rank);
  return sorted[lower]! + (sorted[upper]! - sorted[lower]!) * (rank - lower);
}

const mean = (samples: readonly FollowOnSample[]): number =>
  samples.length === 0 ? 0 : samples.reduce((sum, s) => sum + s.commits, 0) / samples.length;

export const splitTop = 4;

export function followOnChart(history: FollowOnHistory, range: UsageRange, repo: string | null = null): FollowOnChart {
  const slots = usageSlots(history.now, range);
  const tier = range === "D" ? history.hours : history.days;
  const all: FollowOnSample[] = [];
  const bars = slots.map((slot) => {
    const samples: FollowOnSample[] = [];
    for (const key of slot.keys) {
      const bucket = tier[key];
      if (bucket) samples.push(...bucket.samples.filter((sample) => repo === null || sample.repo === repo));
    }
    all.push(...samples);
    return { stamp: slot.stamp, start: slot.start, value: mean(samples), count: samples.length };
  });
  const sorted = all.map((s) => s.commits).sort((a, b) => a - b);
  const split: FollowOnSplit[] = [];
  for (let commits = 0; commits <= splitTop; commits++) {
    const count = all.filter((s) => commits === splitTop ? s.commits >= splitTop : s.commits === commits).length;
    split.push({ commits, count });
  }
  return {
    range, repo, bars, split,
    mean: mean(all),
    p50: percentile(sorted, 0.5),
    p85: percentile(sorted, 0.85),
    p95: percentile(sorted, 0.95),
    count: all.length,
  };
}

export const followOnHeadline = "Follow-on commits per PR";

const figure = new Intl.NumberFormat(undefined, { minimumFractionDigits: 0, maximumFractionDigits: 2 });

/** A count of commits to two places at most: "0.92". */
export function commitsWords(value: number): string {
  return figure.format(Number.isFinite(value) ? value : 0);
}

/** The headline: the picked bar's mean, the range's, or "—" when nothing merged. */
export function followOnHeadlineWords(chart: FollowOnChart, bar: { value: number } | null): string {
  if (bar) return commitsWords(bar.value);
  return chart.count === 0 ? "—" : commitsWords(chart.mean);
}

export function percentilesWords(chart: FollowOnChart): string {
  if (chart.count === 0) return "";
  return `P50 ${commitsWords(chart.p50)} · P85 ${commitsWords(chart.p85)} · P95 ${commitsWords(chart.p95)}`;
}

export function splitName(s: FollowOnSplit): string {
  if (s.commits === 0) return "No follow-on commits";
  if (s.commits >= splitTop) return `${splitTop} or more`;
  return s.commits === 1 ? "1 follow-on commit" : `${s.commits} follow-on commits`;
}

export function followOnRepositories(history: FollowOnHistory): string[] {
  const keys = new Set<string>();
  for (const tier of [history.hours, history.days]) {
    for (const bucket of Object.values(tier)) for (const sample of bucket.samples) keys.add(sample.repo);
  }
  return [...keys].sort((a, b) => repoWords(a).localeCompare(repoWords(b)));
}
