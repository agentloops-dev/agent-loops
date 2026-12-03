import { Capability } from "../protocol/capabilities.generated";
import { WorkPlanningPage } from "./WorkPlanningPage";
import type { Store } from "../model/store";
import type { WorkLaneColumn } from "../protocol/generated";
import { type PlanningRecord, readyLine, WorkPlanningSplit } from "./WorkPlanningSplit";
import { usePlanningRows } from "./usePlanningRows";

async function readLanes(store: Store, project: string, host: string) {
  const { lanes, resolving } = await store.link.call("work/lane-board", { project }, host);
  return { items: lanes, resolving };
}

export function useLaneBoard(store: Store, project: string, hostKey: string, refresh: number) {
  return usePlanningRows(store, project, hostKey, refresh, readLanes);
}

/** Work ▸ Lanes (#8027): each lane, and the selected one's rationale, document and the open issues its query matches, in its own order. */
export function WorkLanesPage({ store }: { store: Store }) {
  return <WorkPlanningPage store={store} kind="lanes" capability={Capability.workLaneBoard1} read={readLanes}
    render={(items, edit) => <WorkPlanningSplit kind="lanes" records={items.map(laneRecord)} edit={edit} />} />;
}

export function laneRecord(lane: WorkLaneColumn): PlanningRecord {
  return {
    ref: lane.ref,
    title: lane.title,
    line: lane.readyCount === undefined ? undefined : readyLine(lane.readyCount),
    description: lane.description,
    document: lane.document,
    docRef: lane.docRef,
    issues: lane.issues,
    note: lane.incomplete ? "Results incomplete" : undefined,
  };
}
