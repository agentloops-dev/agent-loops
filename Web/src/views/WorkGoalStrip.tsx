import { signal } from "@preact/signals";
import { useState } from "preact/hooks";
import { pageFooterState } from "../model/workFooter";
import { forgeHosts } from "../model/workLists";
import { choiceFrom, remembered } from "../model/workRemembered";
import { Capability } from "../protocol/capabilities.generated";
import { workProjects } from "./Work";
import { EmptyState, FilterMenu, RefreshButton, WorkFooter } from "./WorkParts";
import type { Store } from "../model/store";
import type { WorkGoalStatus, WorkGoalSummary } from "../protocol/generated";
import { usePlanningRows } from "./usePlanningRows";

/** The project choice shared by Goals and Timeline. */
export const planningProject = signal<string>(choiceFrom(remembered("timeline"), "project", ""));

export function WorkGoalsPage({ store }: { store: Store }) {
  const [refresh, setRefresh] = useState(0);
  const projects = workProjects(store);
  const selected = projects.find((item) => item.id === planningProject.value) ?? projects[0];
  const selectedHosts = new Set([...selected?.folders ?? []].map((folder) => folder.split("|", 1)[0]));
  const hosts = forgeHosts(store).filter((host) => selectedHosts.has(host.id) && store.has(host.id, Capability.workGoalStrip1));
  const goals = useGoalStrip(store, selected?.id ?? "", hosts.map((host) => host.id).join(","), refresh);
  const reload = () => setRefresh((previous) => previous + 1);
  const failed = goals.answered !== undefined && goals.answered < hosts.length;
  const footer = pageFooterState(goals.readAt !== undefined, goals.reading, false,
    failed ? ["Some machines could not read goals."] : []);
  return (
    <div class="work-list work-footed">
      <div class="work-filters timeline-bar" role="group" aria-label="Goals">
        <div class="work-menus">
          {projects.length > 1 && (
            <FilterMenu label="Project" value={selected?.id ?? ""} choices={projects.map((item) => ({ value: item.id, words: item.name }))}
              onPick={(id) => { planningProject.value = id; }} />
          )}
        </div>
        <RefreshButton busy={goals.reading} onClick={reload} />
      </div>
      {goals.items.length > 0 ? <WorkGoalStrip goals={goals.items} />
        : !selected ? <EmptyState kind="goals" title="No project to show" />
        : hosts.length === 0 || goals.answered === 0 ? <EmptyState kind="goals" title="Goals unavailable" />
        : !goals.reading && <EmptyState kind="goals" title="No goals" />}
      <WorkFooter state={footer} at={goals.readAt} retry={reload} />
    </div>
  );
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
