import type { Agent, SessionRefInput } from "../protocol/generated";

export function canAssignCharge(agent: Agent): boolean {
  return agent.state !== "archived" && !agent.purpose && !agent.startedByWorkflow && !agent.chargeAssignment
    && !agent.worksOn?.some(({ ref }) => ref.key.itemKind === "issue")
    && !agent.labels?.some(({ value }) => value === "lead" || value.startsWith("feature:") || /^#\d+$/.test(value));
}

export function showsUnassignedCharge(agent: Agent): boolean {
  return canAssignCharge(agent) && Object.values(agent.costToDate ?? {}).some((cost) => cost > 0);
}

export function chargePreview(refs: SessionRefInput[] | undefined, labels: string[], prompt: string): string {
  const ref = refs?.find(({ key }) => key.itemKind === "issue");
  if (ref) return ref.itemKey ?? (/^\d+$/.test(ref.key.itemID) ? `#${ref.key.itemID}` : ref.key.itemID);
  const label = labels.find((value) => value.startsWith("feature:") || /^#\d+$/.test(value));
  if (label) return label;
  const link = prompt.match(/https?:\/\/[^\s/]+\/[^\s]+\/(?:issues|workitems\/edit)\/(\d+)/);
  return link ? `#${link[1]}` : "Unassigned";
}
