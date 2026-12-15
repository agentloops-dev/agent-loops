// The Tasks pane (#9094, #9095): the agent's plan as it is now, moved out of the Now card at the
// head of the chat, as the window's TasksPane. The title row says "2 of 5 done", then every step
// with its state's mark and word, a done step dimmed. It follows the agent live. The
// transcript keeps a one-line record each time the plan changed, which opens to the steps as
// they were then.
import { useEffect } from "preact/hooks";
import type { Store } from "../model/store";
import { planDoneWords, planInForce, planKey } from "../model/currentPlan";
import { paneOf, setPane } from "./files/paneState";
import { PlanView } from "./chat/Rows";
import { Icon } from "./Icon";

const noPlan = "No plan";
const noPlanDetail = "When the agent makes a plan, its steps are listed here.";

export function TasksPane({ store, host, session }: { store: Store; host: string; session: string }) {
  const agent = store.agent(host, session);
  const plan = agent ? planInForce(agent) : null;
  const key = planKey(plan);
  // Shown, so the plan in it counts as seen and the tab's badge goes (TasksPane.markSeen).
  useEffect(() => {
    if (paneOf(session).seenPlan !== key) setPane(session, { seenPlan: key });
  }, [session, key]);
  return (
    <div class="tasks-pane">
      <div class="crumbs">
        <span class="title" role="heading" aria-level={2}>Tasks</span>
        {plan && <span class="count">{planDoneWords(plan)}</span>}
      </div>
      {plan
        ? <PlanView plan={plan} whole />
        : (
          <div class="chat empty tasks-empty">
            <Icon name="square-check" class="glyph" />
            <h2>{noPlan}</h2>
            <p>{noPlanDetail}</p>
          </div>
        )}
    </div>
  );
}
