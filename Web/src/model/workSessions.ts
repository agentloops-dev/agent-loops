// The sessions that work on Work's items (#5453), and the lead of an epic (#3265), of those this page knows, as the
// window's WorkSessions.
import type { Agent, AgentState, LineageNode } from "../protocol/generated";
import { shortRef } from "./work";
import { isLead } from "./leadProgress";

const holdsRuntime = (s: AgentState) => s === "starting" || s === "running" || s === "waitingOnUser";

function bestSession(agents: readonly Agent[], label: string, rank: (agent: Agent) => number): Agent | undefined {
  let best: Agent | undefined;
  let priority = 0;
  for (const agent of agents) {
    const score = rank(agent);
    if (score === 0 || !(agent.labels ?? []).some((entry) => entry.value === label)) continue;
    if (!best || score > priority || score === priority && agent.createdAt > best.createdAt) {
      best = agent;
      priority = score;
    }
  }
  return best;
}

/** Prefer a running epic lead, then the newest matching lead. */
export function epicLead(epic: LineageNode, agents: readonly Agent[]): Agent | undefined {
  return bestSession(agents, shortRef(epic.ref), (a) =>
    a.state === "archived" || !isLead(a) ? 0 : holdsRuntime(a.state) ? 2 : 1);
}

/** The label a session that works on an item has (#5453): "#12" for an issue (ENG-5 on Linear), "P#12" for a pull
 * request, as set_session_labels and Start Agent label it. */
export const itemLabel = (node: LineageNode) => (node.kind === "pr" ? "P" : "") + shortRef(node.ref);

/** The session that works on a row's item now (#5453), of those this page knows: labelled with the item's label and
 * starting, running or waiting on a person. One that needs you first, then the newest; undefined with none. */
export function workingSession(node: LineageNode, agents: readonly Agent[]): Agent | undefined {
  return bestSession(agents, itemLabel(node), (a) => a.state === "waitingOnUser" ? 2 : holdsRuntime(a.state) ? 1 : 0);
}

/** A row's session in words (#5453): "Working", or "Needs you" when it waits on a person. */
export const workingWords = (state: AgentState) => state === "waitingOnUser" ? "Needs you" : "Working";
