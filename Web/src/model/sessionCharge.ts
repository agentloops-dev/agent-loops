import type { Agent, SessionRefInput } from "../protocol/generated";

export function canAssignCharge(agent: Agent): boolean {
  return agent.state !== "archived" && !agent.purpose && !agent.startedByWorkflow && !agent.chargeAssignment
    && !agent.worksOn?.some(({ ref }) => ref.key.itemKind === "issue")
    && !agent.labels?.some(({ value }) => value === "lead" || value.startsWith("feature:") || /^#\d+$/.test(value));
}

export function showsUnassignedCharge(agent: Agent): boolean {
  return canAssignCharge(agent) && Object.values(agent.costToDate ?? {}).some((cost) => cost > 0);
}

/** What a new session will be charged to: the chosen issue or epic, a feature or issue label, an
 * issue linked in the prompt, else its cost centre's name (#8970), else "Unassigned". */
export function chargePreview(refs: SessionRefInput[] | undefined, labels: string[], prompt: string, costCentre?: string | null): string {
  const ref = refs?.find(({ key }) => key.itemKind === "issue");
  if (ref) return ref.itemKey ?? (/^\d+$/.test(ref.key.itemID) ? `#${ref.key.itemID}` : ref.key.itemID);
  const label = labels.find((value) => value.startsWith("feature:") || /^#\d+$/.test(value));
  if (label) return label;
  const link = prompt.match(/https?:\/\/[^\s/]+\/[^\s]+\/(?:issues|workitems\/edit)\/(\d+)/);
  return link ? `#${link[1]}` : costCentre || "Unassigned";
}
