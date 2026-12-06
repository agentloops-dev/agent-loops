// Console ▸ Report Policy (#1804): the budgets (#5522) of the organisation, a project or a cost
// centre, a day or a month, Warn only or Stop, drawn on Reports ▸ Spend under the lens each applies
// to; a Stop budget also makes machines refuse new turns of what it covers until the period ends.
// Reports has no group lens, so no group budgets or leads (#5278). And a seat
// price a month for each runtime (#5524), which Reports spreads over the days of each person
// who used the runtime that month, marked Seat spread.
//
// Edits not saved are kept (#2072): a person joining reloads the policy, not the edits;
// the edits stay while the admin opens another page and comes back; and closing the tab asks first,
// from any page (#2202), while the Console's list marks Report Policy "Not saved".
import { useEffect } from "preact/hooks";
import { signal, useSignal } from "@preact/signals";
import type { Store } from "../model/store";
import type { CostCentre, CostCentres, OutputBaseline, ReportPolicy } from "../protocol/generated";
import { budgetDrafts, budgetInput, budgetModes, budgetPeriods, budgetsOf, reportBudgetsFoot, budgetValue, failedWords, newBudgetDraft, noBudgets, notSaved,
  policyFoot, seatsFoot } from "../model/console";
import type { BudgetDraft } from "../model/console";
import { runtimeIDs, runtimeName } from "../model/orgPolicy";
import { MessageBanner } from "./MessageKinds";

/** The edits not saved yet, of a store's control plane: kept while the page is closed. */
interface Draft {
  store: Store;
  policy: ReportPolicy;
  budgets: BudgetDraft[];
  seats: Record<string, string>;
}
const draft = signal<Draft | null>(null);

/** Closing the tab with edits not saved asks first, whichever page is open (#2202). */
function askBeforeClosing(e: BeforeUnloadEvent) {
  if (!draft.value) return;
  e.preventDefault();
  e.returnValue = "";
}
addEventListener("beforeunload", askBeforeClosing);

/** Whether the store's control plane has Report Policy edits not saved, for the Console's list (#2202). */
export function policyNotSaved(store: Store): boolean {
  return draft.value?.store === store;
}

export function ReportPolicyPage({ store, down }: { store: Store; down: boolean }) {
  const loaded = useSignal<ReportPolicy | null>(null);
  const loadedBudgets = useSignal<BudgetDraft[]>([]);
  // What a budget can be of: the organisation, each project, each cost centre, as [BudgetDraft.of, name].
  const targets = useSignal<readonly (readonly [string, string])[]>([["org", "Organisation"]]);
  const centres = useSignal<CostCentre[] | null>(null);
  const loadedSeats = useSignal<Record<string, string>>({});
  const problem = useSignal<string | null>(null);
  const saved = useSignal(false);
  const busy = useSignal(false);
  const edits = draft.value?.store === store ? draft.value : null;
  const policy = edits?.policy ?? loaded.value;
  const budgets = edits?.budgets ?? loadedBudgets.value;
  const seats = edits?.seats ?? loadedSeats.value;
  const load = async () => {
    try {
      const [p, scopes, centreList] = await Promise.all([store.link.call("reports/policy", {}), store.link.call("reports/scopes", {}),
        store.link.call("reports/costCentres", {}).catch((): CostCentres | null => null)]);
      targets.value = [["org", "Organisation"],
        ...scopes.scopes.filter((o) => o.scope.kind === "project").map((o) => [`project:${o.scope.project ?? ""}`, `Project ${o.name}`] as const),
        ...(centreList?.centres ?? []).map((c) => [`centre:${c.id}`, `Cost centre ${c.name}`] as const)];
      centres.value = centreList?.centres ?? null;
      loaded.value = p;
      loadedBudgets.value = budgetDrafts(p);
      loadedSeats.value = Object.fromEntries(Object.entries(p.seatsUSD ?? {}).map(([k, v]) => [k, budgetInput(v)]));
      problem.value = null;
    } catch (error) {
      problem.value = failedWords(error);
    }
  };
  const changes = store.peopleChanges.value;
  useEffect(() => { if (!down) void load(); }, [down, changes]);
  const shown = policy;
  const edit = (next: Partial<Omit<Draft, "store">>) => {
    if (!shown) return;
    draft.value = { store, policy: next.policy ?? shown, budgets: next.budgets ?? budgets, seats: next.seats ?? seats };
    saved.value = false;
  };
  const setBudget = (i: number, change: Partial<BudgetDraft>) => edit({ budgets: budgets.map((b, j) => j === i ? { ...b, ...change } : b) });
  const addBudget = () => edit({ budgets: [...budgets, newBudgetDraft(budgets, targets.value.map(([of]) => of))] });
  const removeBudget = (i: number) => edit({ budgets: budgets.filter((_, j) => j !== i) });
  const setSeat = (runtime: string, text: string) => edit({ seats: { ...seats, [runtime]: text } });
  const setBaseline = (centre: string, day: keyof OutputBaseline, value: string) => {
    if (!shown) return;
    const outputBaselines = { ...shown.outputBaselines };
    const period = { ...(outputBaselines[centre] ?? { from: "", through: "" }), [day]: value };
    if (period.from || period.through) outputBaselines[centre] = period;
    else delete outputBaselines[centre];
    edit({ policy: { ...shown, outputBaselines } });
  };
  const save = async () => {
    if (!shown) return;
    const asked = budgetsOf(budgets);
    if ("problem" in asked) { problem.value = asked.problem; return; }
    const seatsUSD: Record<string, number> = {};
    for (const [runtime, text] of Object.entries(seats)) {
      const usd = budgetValue(text);
      if (usd === null) { problem.value = `“${text}” is not an amount of dollars.`; return; }
      if (usd > 0) seatsUSD[runtime] = usd;
    }
    const outputBaselines = centres.value && shown.outputBaselines
      ? Object.fromEntries(centres.value.flatMap(({ id }) => {
        const period = shown.outputBaselines?.[id];
        return period ? [[id, period]] : [];
      }))
      : shown.outputBaselines;
    busy.value = true;
    try {
      const p = await store.link.call("reports/setPolicy", { ...shown, budgets: asked.budgets, seatsUSD, ...(outputBaselines ? { outputBaselines } : {}) });
      loaded.value = p;
      loadedBudgets.value = budgetDrafts(p);
      loadedSeats.value = Object.fromEntries(Object.entries(p.seatsUSD ?? {}).map(([k, v]) => [k, budgetInput(v)]));
      draft.value = null;
      problem.value = null;
      saved.value = true;
    } catch (error) {
      problem.value = failedWords(error);
    } finally {
      busy.value = false;
    }
  };
  const targetName = (of: string) => targets.value.find(([t]) => t === of)?.[1] ?? of;
  const budgetRow = (b: BudgetDraft, i: number) => (
    <li class="budget-row" key={i}>
      <select aria-label="Budget of" value={b.of} onChange={(e) => setBudget(i, { of: e.currentTarget.value })}>
        {!targets.value.some(([t]) => t === b.of) && <option value={b.of}>{b.of}</option>}
        {targets.value.map(([t, name]) => <option key={t} value={t}>{name}</option>)}
      </select>
      <span class="budget-field">$ <input type="text" inputMode="decimal" placeholder="None" aria-label={`${targetName(b.of)}, US dollars`}
        value={b.amount} onInput={(e) => setBudget(i, { amount: (e.currentTarget as HTMLInputElement).value })} /></span>
      <select aria-label="Period" value={b.period} onChange={(e) => setBudget(i, { period: e.currentTarget.value as BudgetDraft["period"] })}>
        {budgetPeriods.map(([v, words]) => <option key={v} value={v}>{words}</option>)}
      </select>
      <select aria-label="When it is reached" value={b.mode} onChange={(e) => setBudget(i, { mode: e.currentTarget.value as BudgetDraft["mode"] })}>
        {budgetModes.map(([v, words]) => <option key={v} value={v}>{words}</option>)}
      </select>
      <button type="button" class="link" disabled={down} aria-label={`Remove the budget of ${targetName(b.of)}`} onClick={() => removeBudget(i)}>Remove</button>
    </li>
  );
  const seatField = (runtime: string) => (
    <label class="setting" key={runtime}>
      <span>{runtimeName(runtime)}</span>
      <span class="budget-field">$ <input type="text" inputMode="decimal" placeholder="None" aria-label={`${runtimeName(runtime)} seat, US dollars a month`}
        value={seats[runtime] ?? ""} onInput={(e) => setSeat(runtime, (e.currentTarget as HTMLInputElement).value)} /> a month</span>
    </label>
  );
  return (
    <form class="report-policy" onSubmit={(e) => { e.preventDefault(); void save(); }}>
      {problem.value && <MessageBanner tone="failure">{problem.value}</MessageBanner>}
      {!shown && !problem.value && <p class="hint">Loading…</p>}
      {shown && (
        <>
          <section aria-labelledby="policy-budgets">
            <h3 class="section-head" id="policy-budgets">Budgets</h3>
            <p class="hint">{reportBudgetsFoot}</p>
            {budgets.length === 0 ? <p class="quiet small">{noBudgets}</p> : <ul class="budget-rows">{budgets.map(budgetRow)}</ul>}
            <span><button type="button" disabled={down} onClick={addBudget}>Add Budget</button></span>
          </section>
          <section aria-labelledby="policy-seats">
            <h3 class="section-head" id="policy-seats">Seats</h3>
            <p class="hint">{seatsFoot}</p>
            {runtimeIDs.map(seatField)}
          </section>
          {centres.value && <section aria-labelledby="policy-baselines">
            <h3 class="section-head" id="policy-baselines">Baselines</h3>
            {centres.value.length === 0 && <p class="hint">Add a cost centre to set its baseline.</p>}
            {centres.value.length > 0 && <p class="hint">Select the first and last UTC day to compare with Reports ▸ Output.</p>}
            {centres.value.map(({ id, name }) => {
              const period = shown.outputBaselines?.[id];
              return <fieldset class="setting" key={id} disabled={busy.value}>
                <legend>{name}</legend>
                <label>From <input type="date" value={period?.from ?? ""} required={!!period?.through}
                  aria-label={`${name} baseline from`} onInput={(e) => setBaseline(id, "from", e.currentTarget.value)} /></label>
                <label>Through <input type="date" value={period?.through ?? ""} required={!!period?.from} min={period?.from || undefined}
                  aria-label={`${name} baseline through`} onInput={(e) => setBaseline(id, "through", e.currentTarget.value)} /></label>
              </fieldset>;
            })}
          </section>}
          <div class="sheet-actions">
            {edits ? <span class="quiet small attention" role="status">{notSaved}</span>
              : saved.value && <span class="quiet small" role="status">Saved.</span>}
            {edits && <button type="button" disabled={busy.value} onClick={() => { draft.value = null; }}>Revert</button>}
            <button type="submit" class="prominent" disabled={down || busy.value}>Save</button>
          </div>
          <p class="hint">{policyFoot}</p>
        </>
      )}
    </form>
  );
}
