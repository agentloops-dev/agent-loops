// Ask for More's answers, by the policy stop's entry (#3262, #5031): the record line and its Ask say the same. A
// holder's answer heard from the control plane reaches the stop that asked it (#5528). The window's is
// PolicyStopAsks in Shared/UI/Chat/PolicyStopCard.swift.
import { signal } from "@preact/signals";
import type { BudgetRequest } from "../protocol/generated";

export const askedFor = signal<Record<string, BudgetRequest>>({});

/** An answer to an Ask for More reached this page: the stop that asked it says it. */
export function heardBudgetRequest(request: BudgetRequest): void {
  const entries = Object.entries(askedFor.value).filter(([, asked]) => asked.id === request.id);
  if (entries.length === 0) return;
  askedFor.value = { ...askedFor.value, ...Object.fromEntries(entries.map(([entry]) => [entry, request])) };
}
