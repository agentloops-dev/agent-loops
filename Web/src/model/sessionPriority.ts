// A session's priority on its row and in its menu (#5849), in the words of SessionPriorityWords.swift,
// which the window and the Remote hold. The row has a chip for urgent, high, low and lowest, with the look of the
// Work rows' (#5690): medium and none are the usual, and a chip on every row would say nothing.
import type { Agent, SessionPriority } from "../protocol/generated";
import { labelKind } from "./labels";
import { priorityChoiceWords } from "./forgeNextOrder";

export const priorityMenu = "Priority";

type Prioritised = Pick<Agent, "priority" | "prioritySet" | "prioritySource" | "labels" | "worksOn">;

/** High or Low for the row's chip; null for medium and none. */
export function priorityChip(agent: Prioritised): string | null {
  return agent.priority === "urgent" || agent.priority === "high" || agent.priority === "low" || agent.priority === "lowest" ? priorityChoiceWords(agent.priority) : null;
}

/** The first label that links the session to an issue, else to a pull request: #5849, ENG-4, P#5895. */
export function issueLabel(agent: Prioritised): string | null {
  const labels = agent.labels ?? [];
  return labels.find((l) => labelKind(l.value) === "issue")?.value
    ?? labels.find((l) => labelKind(l.value) === "pullRequest")?.value ?? null;
}

/** The chip's tooltip and spoken label: "High, from #5849", "Low, from the session that started it". */
export function priorityHelp(agent: Prioritised): string | null {
  const words = priorityChip(agent);
  if (!words) return null;
  switch (agent.prioritySource) {
    case "issue": return `${words}, from ${issueLabel(agent) ?? "its issue"}`;
    case "starter": return `${words}, from the session that started it`;
    case "set": return `${words}, set on this session`;
    default: return words;
  }
}

/** Whether the session has an issue to follow: a label that links one, or a priority read from one. */
export function hasIssue(agent: Prioritised): boolean {
  return agent.prioritySource === "issue" || agent.worksOn?.some(({ ref }) => ref.key.itemKind === "issue") === true || issueLabel(agent) !== null;
}

/** One item of Priority ▸: a level, or `follow`, which clears the set priority. */
export type PriorityChoice = SessionPriority | "follow";

export const priorityChoices: readonly PriorityChoice[] = ["urgent", "high", "medium", "low", "lowest", "follow"];

/** The item's title: High, Medium, Low, then "From issue (High)", "From issue", or "None" with no issue. */
export function priorityTitle(choice: PriorityChoice, agent: Prioritised, issuePriorityName?: string): string {
  if (choice !== "follow") return priorityChoiceWords(choice);
  if (!hasIssue(agent)) return "None";
  if (!agent.prioritySet && agent.prioritySource === "issue" && agent.priority) {
    return `From issue (${issuePriorityName || priorityChoiceWords(agent.priority)})`;
  }
  return "From issue";
}

/** The item with the check: the priority set on the session, else the one that follows its issue. */
export function priorityChecked(agent: Prioritised): PriorityChoice {
  return agent.prioritySet ?? "follow";
}

/** A workflow's Priority menu (#8048): a level, or `none`, which takes `priority:` out of the file. */
export type WorkflowPriorityChoice = SessionPriority | "none";

export const workflowPriorityChoices: readonly WorkflowPriorityChoice[] = ["none", "urgent", "high", "medium", "low", "lowest"];

/** The workflow menu's item: "Priority: High", or "No priority" for none (SessionPriorityWords.workflowTitle). */
export function workflowPriorityTitle(choice: WorkflowPriorityChoice): string {
  return choice === "none" ? "No priority" : `Priority: ${priorityChoiceWords(choice)}`;
}

/** The sentence beside a workflow's Priority menu: what its priority does to the sessions its runs start. */
export function workflowPrioritySentence(priority: SessionPriority | undefined): string {
  switch (priority) {
    case "urgent": return "Priority urgent: the sessions it starts go first for a lease or a place.";
    case "high": return "Priority high: the sessions it starts go first for a lease or a place.";
    case "medium": return "Priority medium: the sessions it starts go before those with none.";
    case "low": return "Priority low: the sessions it starts go after the others.";
    case "lowest": return "Priority lowest: the sessions it starts go after the others.";
    default: return "No priority: the sessions it starts follow their issue.";
  }
}
