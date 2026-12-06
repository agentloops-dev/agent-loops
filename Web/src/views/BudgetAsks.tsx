// Ask for More of a budget, answered (#5528, spec #5519 question 4): each waiting ask of a budget this person answers,
// as its holder (a budget's, or its cost centre's) or, for a budget with none, as an admin. The answer is an amount
// approved for the budget's period (policy/raise with the request and the amount), or Deny (policy/refuseMore). The
// person who asked is told it on the chat's stop. Drawn on Reports ▸ Spend, where a holder reads the budget, and on
// Console ▸ Requests ▸ Budgets for an admin. Web only by design: the issue puts the answer on the web.
import { useSignal } from "@preact/signals";
import type { BudgetRequest } from "../protocol/generated";
import type { Store } from "../model/store";
import { approveTitle, askAnswerFoot, budgetAskWords, failedWords, withBudgetRequest } from "../model/console";
import { typedAmount } from "../model/policyLayers";
import { MessageBanner } from "./MessageKinds";

export const budgetAsksTitle = "Asks for More";

/** The waiting asks of a budget this person answers. */
export function budgetAsks(store: Store): BudgetRequest[] {
  return store.budgetRequests.value.filter((r) => r.budget !== undefined);
}

export function BudgetAsks({ store, down = false }: { store: Store; down?: boolean }) {
  const problem = useSignal<string | null>(null);
  const amounts = useSignal<Record<string, string>>({});
  const answering = useSignal<string | null>(null);
  const list = budgetAsks(store);
  if (list.length === 0) return null;
  const amount = (r: BudgetRequest) => amounts.value[r.id] ?? (r.amount !== undefined ? String(r.amount) : "");
  const answer = async (r: BudgetRequest, approve: boolean) => {
    answering.value = r.id;
    try {
      const answered = approve
        ? (await store.link.call("policy/raise", { user: r.user, request: r.id, amount: typedAmount(amount(r)) ?? 0 })).request ?? r
        : await store.link.call("policy/refuseMore", { request: r.id });
      store.budgetRequests.value = withBudgetRequest(store.budgetRequests.value, { ...r, ...answered, state: approve ? "raised" : "refused" });
      problem.value = null;
    } catch (error) {
      problem.value = failedWords(error);
      void store.loadBudgetRequests();
    } finally {
      answering.value = null;
    }
  };
  return (
    <section class="budget-asks" aria-labelledby="budget-asks">
      <h3 class="section-head" id="budget-asks">{budgetAsksTitle}</h3>
      {problem.value && <MessageBanner tone="failure">{problem.value}</MessageBanner>}
      <ul class="request-list">
        {list.map((r) => {
          const busy = down || answering.value === r.id;
          return (
            <li key={r.id} class="request">
              <span>{budgetAskWords(r)}</span>
              <span class="request-actions">
                <label class="amount">
                  <span>{`More, ${r.currency ?? "USD"}`}</span>
                  <input type="number" min="0" step="any" disabled={busy}
                    aria-label={`How much more of ${r.budgetName ?? "the budget"} to approve for ${r.userName}, in ${r.currency ?? "USD"}`}
                    value={amount(r)} onInput={(e) => { amounts.value = { ...amounts.value, [r.id]: (e.currentTarget as HTMLInputElement).value }; }} />
                </label>
                <button type="button" disabled={busy} onClick={() => void answer(r, false)}>Deny</button>
                <button type="button" class="prominent" disabled={busy || typedAmount(amount(r)) === undefined} onClick={() => void answer(r, true)}>{approveTitle}</button>
              </span>
            </li>
          );
        })}
      </ul>
      <p class="hint">{askAnswerFoot}</p>
    </section>
  );
}
