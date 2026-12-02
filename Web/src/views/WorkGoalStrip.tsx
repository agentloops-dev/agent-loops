import { Capability } from "../protocol/capabilities.generated";
import type { Store } from "../model/store";
import type { WorkGoalStatus, WorkGoalSummary } from "../protocol/generated";
import { WorkPlanningPage } from "./WorkPlanningPage";
import { type PlanningRecord, WorkPlanningSplit } from "./WorkPlanningSplit";
import { usePlanningRows } from "./usePlanningRows";

/** Work ▸ Goals (#8027): each goal, and the selected one's intended outcome, document and open issues in the work order. */
export function WorkGoalsPage({ store }: { store: Store }) {
  return <WorkPlanningPage store={store} kind="goals" capability={Capability.workGoalStrip1} read={readGoals}
    render={(items, edit) => <WorkPlanningSplit kind="goals" records={items.map(goalRecord)} edit={edit} />} />;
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

export function goalRecord(goal: WorkGoalSummary): PlanningRecord {
  return {
    ref: goal.ref,
    title: goal.title,
    line: `${goal.done} of ${goal.total} done · ${statusWords[goal.status]}`,
    description: goal.description,
    document: goal.document,
    docRef: goal.docRef,
    issues: goal.issues ?? [],
    note: goal.unresolved === 0 ? undefined : goal.unresolved === 1 ? "1 issue not yet read" : `${goal.unresolved} issues not yet read`,
  };
}
