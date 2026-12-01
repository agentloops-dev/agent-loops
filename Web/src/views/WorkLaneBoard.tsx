import { Capability } from "../protocol/capabilities.generated";
import { WorkPlanningPage } from "./WorkPlanningPage";
import { routeHash } from "../route";
import type { Store } from "../model/store";
import type { WorkLaneColumn, WorkLaneIssue } from "../protocol/generated";
import { usePlanningRows } from "./usePlanningRows";

async function readLanes(store: Store, project: string, host: string) {
  const { lanes, resolving } = await store.link.call("work/lane-board", { project }, host);
  return { items: lanes, resolving };
}

export function useLaneBoard(store: Store, project: string, hostKey: string, refresh: number) {
  return usePlanningRows(store, project, hostKey, refresh, readLanes);
}

export function WorkLanesPage({ store }: { store: Store }) {
  return <WorkPlanningPage store={store} kind="lanes" capability={Capability.workLaneBoard1} read={readLanes}
    render={(items) => <WorkLaneBoard lanes={items} />} />;
}

function WorkLaneBoard({ lanes }: { lanes: WorkLaneColumn[] }) {
  return (
    <section class="work-lanes" aria-labelledby="work-lanes-title">
      <h2 id="work-lanes-title">Lane board</h2>
      <ul class="work-lane-columns" aria-labelledby="work-lanes-title" tabIndex={0}>
        {lanes.map((lane) => (
          <li class="work-lane-column" key={lane.ref}>
            <h3>{lane.title}</h3>
            {lane.incomplete && <p>Results incomplete</p>}
            {lane.issues.length === 0
              ? <p>No known matches</p>
              : <ul class="work-lane-issues" aria-label={lane.title} tabIndex={0}>
                  {lane.issues.map((issue) => <LaneIssue key={issue.ref} issue={issue} />)}
                </ul>}
          </li>
        ))}
      </ul>
    </section>
  );
}

function LaneIssue({ issue }: { issue: WorkLaneIssue }) {
  return (
    <li>
      <a href={routeHash({ nav: "work", section: "issue", item: issue.ref })}>{issue.title || issue.ref}</a>
      {issue.blockers.map((blocker) => (
        <div class="work-lane-tags" key={blocker.ref}>
          {blocker.unresolved && <span>Blocker pending · {blocker.ref}</span>}
          {blocker.lanes.map((lane) => <span key={lane.ref}>Blocked by {lane.title}</span>)}
        </div>
      ))}
    </li>
  );
}
