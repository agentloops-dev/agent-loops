// The Stopped by a policy card (#2957, FR-025, frame E): the rule, the layer that decides and its value, the machine's
// words, and one answer: Change for a layer the person can edit (yours, or a folder's), Open Spending for an
// organisation budget, See Organisation Policy for another organisation rule. At the organisation's budget, Ask for
// More asks an admin to raise it for today (#3262), as an Ask at the end of the chat (#5031), and the card then says where the request stands. The window's is
// Shared/UI/Chat/PolicyStopCard.swift.
import { useSignal } from "@preact/signals";
import type { ComponentChildren } from "preact";
import { askedFor, budgetNotices, openBudgetAsk, reachedBudget, requestForBudget } from "../../model/policyAsks";
import { fromWireDate } from "../../protocol/dates";
import { Modal } from "../Modal";
import { Strip } from "../Strip";
import type { BudgetRequest, PolicyAskForMore, PolicyRefusal } from "../../protocol/generated";
import { amountPrompt, amountTitle, askBudgetHelp, askedWords, askForMoreHelp, askForMoreTitle, askRefusal, budgetOf, canAskForMore, reasonPrompt, reasonTitle, typedAmount, organisationItem, policyItem, stopAction, stoppedTitle,
  stopLayerLine, stopRuleTitle, type StopAction } from "../../model/policyLayers";
import { failedWords } from "../../model/console";
import { go, usageAsked } from "../../route";
import { meLens } from "../../model/nav";
import { Ask } from "../Ask";
import { RecordLine } from "./RecordLine";

function open(action: StopAction): void {
  switch (action.kind) {
    case "yours":
      go({ nav: "settings", section: "settings", item: policyItem() });
      break;
    case "folder":
      go({ nav: "settings", section: "settings", item: policyItem(action.folder) });
      break;
    case "spending":
      // Usage's Cost pane, the web page's Spending: in Reports ▸ Spend's Me lens since #5280.
      usageAsked.value = "spending";
      go({ nav: "reports", section: "spend", query: meLens });
      break;
    case "organisation":
      go({ nav: "settings", section: "settings", item: organisationItem });
      break;
  }
}


/**
 * A policy stop on the record, as a Line (#5036): Stopped by a policy, the rule, and one link to where
 * to change it; it opens to the layer and the words. Ask for More is an Ask at the end of the chat while
 * it can be raised (PolicyStopAsk); this line then says where the request stands.
 */
export function PolicyStopCard({ refusal, entryID }: { refusal: PolicyRefusal; entryID: string }) {
  const rule = stopRuleTitle(refusal.rule);
  const layer = stopLayerLine(refusal);
  const action = stopAction(refusal);
  const asked = askedFor.value[entryID];
  return (
    <RecordLine head={stoppedTitle} detail={asked ? askedWords(asked) : rule ?? undefined} extra="policy-stop"
      action={{ label: action.label, run: () => open(action) }} openTitles={["Show why", "Hide why"]}
      more={<>
        {asked && rule && <p>{rule}</p>}
        {layer && <p class="quiet small">{layer}</p>}
        <p class="quiet">{refusal.words}</p>
      </>} />
  );
}

/** Whether the stop at `entryID` can still be raised by Ask for More from here. */
export function canRaise(refusal: PolicyRefusal, entryID: string, send: unknown): boolean {
  return !!send && !askedFor.value[entryID] && canAskForMore(refusal);
}

/** A policy stop that can be raised (#3262), as an Ask (#5031): Ask for More, or where to change it. At a project's,
 * cost centre's or the organisation's Stop budget (#5528) it asks the budget's holder for an amount more, with a
 * reason, so it has those two fields. */
export function PolicyStopAsk({ refusal, entryID, send }: { refusal: PolicyRefusal; entryID: string; send: (ask: PolicyAskForMore) => Promise<BudgetRequest> }) {
  const rule = stopRuleTitle(refusal.rule);
  const action = stopAction(refusal);
  return <BudgetAskForm title={stoppedTitle} words={refusal.words} rule={rule} budget={budgetOf(refusal)}
    decline={<button class="link" onClick={() => open(action)}>{action.label}</button>}
    send={send} accepted={(request) => (askedFor.value = { ...askedFor.value, [entryID]: request })} />;
}

export function ReachedBudgetNotices() {
  return <>{Object.keys(budgetNotices.value).map((id) => <ReachedBudgetNotice key={id} id={id} />)}</>;
}

export function ReachedBudgetNotice({ id }: { id: string }) {
  const target = budgetNotices.value[id];
  if (!target) return null;
  const request = requestForBudget(target);
  const dismiss = () => {
    const next = { ...budgetNotices.value };
    delete next[id];
    budgetNotices.value = next;
  };
  return <Strip key={id} tone="warning" name="budget-notice" icon="coins" line={target.title}
    detail={request ? askedWords(request) : target.words ?? null}
    primary={request ? null : { label: askForMoreTitle, title: askBudgetHelp, run: () => (openBudgetAsk.value = target) }}
    second={{ label: "Dismiss", run: dismiss }} />;
}

/** Open a notice from Web Push after the workspace is ready, or open the session strip's Ask. */
export function BudgetAskDialog({ send }: { send: (ask: PolicyAskForMore) => Promise<BudgetRequest> }) {
  const target = openBudgetAsk.value;
  if (!target) return null;
  const close = () => (openBudgetAsk.value = null);
  const request = requestForBudget(target);
  const status = request ? askedWords(request)
    : fromWireDate(target.until).getTime() <= Date.now() ? "This budget period ended." : null;
  return <Modal label={askForMoreTitle} close={close}>
    {status ? <Ask glyph="coins" title={askForMoreTitle} label={askForMoreTitle}
      buttons={<button type="button" class="prominent" onClick={close}>Done</button>}>
      <p role="status">{status}</p>
    </Ask> : <BudgetAskForm key={`${target.budget}#${target.until}`} title={askForMoreTitle}
      words={target.words} budget={target.budget} send={send}
      decline={<button type="button" class="link" onClick={close}>Cancel</button>}
      accepted={(answer) => (askedFor.value = { ...askedFor.value, [answer.id]: answer })} />}
  </Modal>;
}

export function openPushedBudgetAsk(): void {
  const url = new URL(location.href);
  const notice = url.searchParams.get("budgetNotice");
  if (notice === null) return;
  url.searchParams.delete("budgetNotice");
  history.replaceState(history.state, "", url);
  openBudgetAsk.value = reachedBudget(notice) ?? null;
}

function BudgetAskForm({ title, words, rule, budget, decline, send, accepted }: {
  title: string; words: string | undefined; rule?: string | undefined; budget: string | undefined;
  decline: ComponentChildren; send: (ask: PolicyAskForMore) => Promise<BudgetRequest>;
  accepted: (request: BudgetRequest) => void;
}) {
  const asking = useSignal(false);
  const problem = useSignal<string | null>(null);
  const amount = useSignal("");
  const why = useSignal("");
  const more = typedAmount(amount.value);
  const canSend = !asking.value && (budget === undefined || more !== undefined);
  const ask = async () => {
    if (!canSend) return;
    asking.value = true;
    const reason = why.value.trim();
    try {
      const request = await send({ ...(reason ? { why: reason } : {}), ...(budget !== undefined && more !== undefined ? { budget, amount: more } : {}) });
      accepted(request);
      problem.value = null;
    } catch (error) {
      problem.value = askRefusal(error) ?? failedWords(error);
    } finally {
      asking.value = false;
    }
  };
  return (
    <Ask glyph={title === stoppedTitle ? "ban" : "coins"} title={title} label={title} alert extra="policy-ask"
      decline={decline}
      buttons={<button class="prominent" title={budget === undefined ? askForMoreHelp : askBudgetHelp} disabled={!canSend} data-default=""
        onClick={() => void ask()}>{askForMoreTitle}</button>}>
      {rule && <p>{rule}</p>}
      {words && <p class="quiet small">{words}</p>}
      {budget !== undefined && <>
        <label class="field">
          <input type="text" inputMode="decimal" autocomplete="off" disabled={asking.value} aria-label={amountTitle} placeholder={amountPrompt}
            value={amount.value} onInput={(e) => (amount.value = (e.currentTarget as HTMLInputElement).value)} />
        </label>
        <label class="field">
          <input type="text" disabled={asking.value} aria-label={reasonTitle} placeholder={reasonPrompt} value={why.value}
            onInput={(e) => (why.value = (e.currentTarget as HTMLInputElement).value)}
            onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); void ask(); } }} />
        </label>
      </>}
      {problem.value && <p class="failure small" role="alert">{problem.value}</p>}
    </Ask>
  );
}
