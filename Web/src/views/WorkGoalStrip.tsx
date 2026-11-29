import { useEffect, useState } from "preact/hooks";
import type { Store } from "../model/store";
import type { WorkGoalStatus, WorkGoalSummary } from "../protocol/generated";

interface GoalRead {
  project: string;
  goals: WorkGoalSummary[];
  at: number;
}

export function useGoalStrip(store: Store, project: string, hostKey: string, refresh: number) {
  const [reads, setReads] = useState<Record<string, GoalRead>>({});
  useEffect(() => {
    const hosts = hostKey ? hostKey.split(",") : [];
    setReads((previous) => Object.fromEntries(hosts.flatMap((host) => {
      const read = previous[host];
      return read?.project === project ? [[host, read]] : [];
    })));
    let active = true;
    const timers: ReturnType<typeof setTimeout>[] = [];
    const readGoals = async (host: string, index: number, attempt = 0) => {
      try {
        const answer = await store.link.call("work/goal-strip", { project }, host);
        if (!active) return;
        const read = { project, goals: answer.goals, at: Date.now() };
        setReads((previous) => ({ ...previous, [host]: read }));
        // Give the background lookups up to 30 seconds before the next normal refresh.
        if (answer.resolving && attempt < 15) {
          timers[index] = setTimeout(() => { void readGoals(host, index, attempt + 1); }, 2000);
        }
      } catch {
        // Keep the last read and its time until Timeline refreshes.
      }
    };
    for (const [index, host] of hosts.entries()) void readGoals(host, index);
    return () => { active = false; for (const timer of timers) clearTimeout(timer); };
  }, [store, project, hostKey, refresh]);

  const goals = new Map<string, WorkGoalSummary>();
  let at: number | undefined;
  for (const host of hostKey.split(",")) {
    const read = reads[host];
    if (!read || read.project !== project) continue;
    for (const goal of read.goals) {
      if (goals.has(goal.ref)) continue;
      goals.set(goal.ref, goal);
      at = Math.min(at ?? read.at, read.at);
    }
  }
  return {
    goals: [...goals.values()].sort((a, b) => a.title.localeCompare(b.title) || a.ref.localeCompare(b.ref)),
    at,
  };
}

const statusWords: Record<WorkGoalStatus, string> = {
  noIssues: "No issues",
  unknown: "Unknown",
  blocked: "Blocked",
  inProgress: "In progress",
  done: "Done",
};

export function WorkGoalStrip({ goals }: { goals: WorkGoalSummary[] }) {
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
