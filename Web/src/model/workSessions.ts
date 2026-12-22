// The sessions that work on Work's items (#5453), of those this page knows, as the window's WorkSessions.
import type { Agent, AgentState, LineageCostRollup, LineageLink, LineageNode, SessionRefInput } from "../protocol/generated";
import { sessionIdOf } from "../protocol/ref";
import { shortRef } from "./work";
import { workRefWords } from "./workRefWords";

const holdsRuntime = (s: AgentState) => s === "starting" || s === "running" || s === "waitingOnUser";

function bestSession(agents: readonly Agent[], label: string, rank: (agent: Agent) => number): Agent | undefined {
  let best: Agent | undefined;
  let priority = 0;
  for (const agent of agents) {
    const score = rank(agent);
    if (score === 0 || !workRefWords(agent).includes(label)) continue;
    if (!best || score > priority || score === priority && agent.createdAt > best.createdAt) {
      best = agent;
      priority = score;
    }
  }
  return best;
}

/** The word of a session's work ref on an item (#5453, #9848): "#12" for an issue (ENG-5 on Linear), "P#12" for a
 * pull request. */
export const itemLabel = (node: LineageNode) => (node.kind === "pr" ? "P" : "") + shortRef(node.ref);

/** The session that works on a row's item now (#5453), of those this page knows: with a work ref on the item and
 * starting, running or waiting on a person. One that needs you first, then the newest; undefined with none. */
export function workingSession(node: LineageNode, agents: readonly Agent[]): Agent | undefined {
  return bestSession(agents, itemLabel(node), (a) => a.state === "waitingOnUser" ? 2 : holdsRuntime(a.state) ? 1 : 0);
}

/** A start uses the full forge identity, including the repository and forge instance. */
export function hasActiveSession(refs: readonly SessionRefInput[], agents: readonly Agent[]): boolean {
  const key = ({ key: k }: SessionRefInput) => JSON.stringify([k.provider, k.instance, k.scopeKind, k.scopeID, k.itemKind, k.itemID]);
  const keys = new Set(refs.map(key));
  return keys.size > 0 && agents.some((agent) => holdsRuntime(agent.state) &&
    agent.worksOn?.some(({ ref }) => keys.has(key(ref))));
}

/** A row's session in words (#5453): "Working", or "Needs you" when it waits on a person. */
export const workingWords = (state: AgentState) => state === "waitingOnUser" ? "Needs you" : "Working";

/** The sessions of a node, by id in capitals: its links, then its parts' costs, each once. */
export function nodeSessions(node: LineageNode, links: readonly LineageLink[], rollup: LineageCostRollup | undefined): string[] {
  const refs: string[] = [];
  for (const l of links) {
    if (l.to.ref === node.ref && l.to.kind === node.kind && l.from.kind === "session") refs.push(l.from.ref);
    if (l.from.ref === node.ref && l.from.kind === node.kind && l.to.kind === "session") refs.push(l.to.ref);
  }
  for (const part of rollup?.parts ?? []) refs.push(...part.sessions ?? []);
  const seen: string[] = [];
  for (const ref of refs) {
    const id = (sessionIdOf(ref) ?? "").toUpperCase();
    if (id && !seen.includes(id)) seen.push(id);
  }
  return seen;
}
