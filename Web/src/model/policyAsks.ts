// Ask for More's answers, by the policy stop's entry (#3262, #5031): the record line and its Ask say the same. A
// holder's answer heard from the control plane reaches the stop that asked it (#5528). The window's is
// PolicyStopAsks in Shared/UI/Chat/PolicyStopCard.swift.
import { signal } from "@preact/signals";
import { toWireDate } from "../protocol/dates";
import type { BudgetRequest, WireDate } from "../protocol/generated";

export const askedFor = signal<Record<string, BudgetRequest>>({});

/** An answer to an Ask for More reached this page: the stop that asked it says it. */
export function heardBudgetRequest(request: BudgetRequest): void {
  const entries = Object.entries(askedFor.value).filter(([, asked]) => asked.id === request.id);
  if (entries.length === 0) return;
  askedFor.value = { ...askedFor.value, ...Object.fromEntries(entries.map(([entry]) => [entry, request])) };
}

export type BudgetAskTarget = { budget: string; until: WireDate; words?: string };
export const budgetNotices = signal<Record<string, BudgetAskTarget & { title: string }>>({});
export const openBudgetAsk = signal<BudgetAskTarget | null>(null);

/** A warning has no action. The reached notice ID also names its budget period. */
export function reachedBudget(notice: string): BudgetAskTarget | undefined {
  const match = /^budget:([^#]+)#reached@(.+)$/.exec(notice);
  if (!match?.[1] || !match[2]) return undefined;
  const until = new Date(match[2]);
  if (!Number.isFinite(until.getTime())) return undefined;
  return { budget: match[1], until: toWireDate(until) };
}

export function requestForBudget(target: BudgetAskTarget): BudgetRequest | undefined {
  return Object.values(askedFor.value).reduce<BudgetRequest | undefined>((latest, request) =>
    request.budget === target.budget && request.until === target.until && (!latest || request.at > latest.at)
      ? request : latest, undefined);
}
