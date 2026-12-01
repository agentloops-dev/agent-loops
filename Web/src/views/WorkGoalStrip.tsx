import { Capability } from "../protocol/capabilities.generated";
import type { Store } from "../model/store";
import type { WorkGoalStatus, WorkGoalSummary } from "../protocol/generated";
import { WorkPlanningPage } from "./WorkPlanningPage";
import { usePlanningRows } from "./usePlanningRows";

export function WorkGoalsPage({ store }: { store: Store }) {
  return <WorkPlanningPage store={store} kind="goals" capability={Capability.workGoalStrip1} read={readGoals}
    render={(items) => <WorkGoalStrip goals={items} />} />;
}

async function readGoals(store: Store, project: string, host: string) {
  const { goals, resolving } = await store.link.call("work/goal-strip", { project }, host);
  return { items: goals, resolving };
}

export function useGoalStrip(store: Store, project: string, hostKey: string, refresh: number) {
  return usePlanningRows(store, project, hostKey, refresh, readGoals);
}

const statusWords: Record<WorkGoalStatus, string> = {
  noIssues: "No issues",
  unknown: "Unknown",
  blocked: "Blocked",
  inProgress: "In progress",
  done: "Done",
};

function WorkGoalStrip({ goals }: { goals: WorkGoalSummary[] }) {
  return (
    <section class="work-goals" aria-labelledby="work-goals-title">
      <h2 id="work-goals-title">Goals</h2>
      <ul aria-labelledby="work-goals-title" tabIndex={0}>
        {goals.map((goal) => (
          <li key={goal.ref}>
            <h3>{goal.title}</h3>
            <div class="work-goal-progress">
              <strong>{goal.done} of {goal.total} done</strong>
              <span class="work-goal-status" data-status={goal.status}>{statusWords[goal.status]}</span>
            </div>
            <div class="work-goal-counts">
              <span>{goal.open} open</span>
              <span>{goal.blocked} blocked</span>
              {goal.unresolved > 0 && <span>{goal.unresolved} unknown</span>}
            </div>
          </li>
        ))}
      </ul>
    </section>
  );
}
