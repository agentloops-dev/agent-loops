// Lane and issue leads on the web page (#8106, build step 3 of #7946; the approved UX of #7948):
// the words and the states of a lead card, the issue lead of each member of a lane, and the
// members that left a lane since the last read. Behind the person's `lane-leads` flag (#6254).
import type { AgentState, UUID, WorkLaneIssue, WorkLead, WorkStartLead } from "../protocol/generated";
import { leadWords } from "./epicPlan";

export type LeadKind = "lane" | "issue";

/** The flag the cards are behind. */
export const leadsFlag = "lane-leads";

/** What a card shows: no lead, the start in flight, a lead (queued or there), or a start that failed with the old
 *  state back. */
export type LeadCardState =
  | { kind: "none" }
  | { kind: "starting" }
  | { kind: "lead"; lead: WorkLead }
  | { kind: "failed"; problem: string; before: WorkLead | undefined };

/** The card's state from the last read, when no start is in flight or failed. */
export function readState(lead: WorkLead | undefined): LeadCardState {
  return lead && lead.state !== "ended" ? { kind: "lead", lead } : { kind: "none" };
}

/** The card after work/start-lead answers: its lead (made now, or the one there already, from any start path), or the
 *  old state with the reason. */
export function startAnswered(answer: WorkStartLead, before: WorkLead | undefined): LeadCardState {
  if (answer.lead && answer.lead.state !== "ended") return { kind: "lead", lead: answer.lead };
  return { kind: "failed", problem: answer.refusal?.message ?? "No session was made.", before };
}

/** The card after work/start-lead failed on the link. */
export function startFailed(message: string, before: WorkLead | undefined): LeadCardState {
  return { kind: "failed", problem: message, before };
}

export const startWords = (kind: LeadKind) => kind === "lane" ? "Start lane lead" : "Start issue lead";
export const openWords = (kind: LeadKind) => kind === "lane" ? "Open lane lead" : "Open issue lead";
export const noLeadWords = (kind: LeadKind) => kind === "lane" ? "No lane lead" : "No issue lead";
export const startingWords = "Starting…";
export const requestingWords = "Requesting a session";
export const openQueuedWords = "Open queued session";
export const tryAgainWords = "Try again";
export const noSubIssuesWords = "The lead will work from this issue.";
export const emptyLaneWords = "No open member issues. The lane can still have a lead.";

/** Whether the lead waits for a place: reserved, or its start in the queue. */
export const waits = (lead: WorkLead) => lead.state === "pending" || lead.state === "queued";

/** The card's line under its title: "Queued · Waiting for a place", else "Session on Mac Studio · working", with the
 *  chat's own state where this page has the chat. */
export function leadLine(lead: WorkLead, machine: string | undefined, chat: AgentState | undefined): string {
  if (waits(lead)) return "Queued · Waiting for a place";
  const where = machine ? `Session on ${machine}` : "Session on another machine";
  return chat ? `${where} · ${leadWords(chat)}` : where;
}

/** "Could not start the lead. <why>" */
export const failedWords = (problem: string) => `Could not start the lead. ${problem}`;

/** A member row's issue lead state, when it has no link: "No issue lead", or "Queued" while it waits. */
export function memberLeadWords(lead: WorkLead | undefined): string {
  if (!lead || lead.state === "ended") return noLeadWords("issue");
  return waits(lead) ? "Queued · Waiting for a place" : openWords("issue");
}

/** "Last update 2 minutes ago", and "Refreshing · " before it while a read is out. */
export function updateWords(reading: boolean, at: number | undefined, now = Date.now()): string | undefined {
  if (at === undefined) return reading ? "Refreshing" : undefined;
  const seconds = Math.max(0, (now - at) / 1000);
  const when = seconds < 45 ? "just now" : seconds < 3600 ? `${Math.max(1, Math.round(seconds / 60))} min ago`
    : seconds < 86_400 ? `${Math.round(seconds / 3600)} h ago` : `${Math.round(seconds / 86_400)} d ago`;
  return `${reading ? "Refreshing · " : ""}Last update ${when}`;
}

/** A member of a lane, as the page last read it. */
export interface LaneMember { ref: string; title: string; lead?: WorkLead | undefined }

/** The members of the last read that are not members now and had an issue lead: their lead stays theirs, on the
 *  issue's page. Only a full read of the members tells who left, not a later page. */
export function leftMembers(before: readonly LaneMember[], now: readonly WorkLaneIssue[]): LaneMember[] {
  const current = new Set(now.map((issue) => issue.ref));
  return before.filter((member) => !current.has(member.ref) && member.lead !== undefined && member.lead.state !== "ended");
}

/** "“Find the issue behind a session” left this lane." */
export const leftWords = (member: LaneMember) => `“${member.title || member.ref}” left this lane.`;

/** A new request ID for one start; a Try again after a link failure sends the same one, so a start the daemon made
 *  comes back, not a second. */
export function newRequestId(): UUID {
  return crypto.randomUUID().toUpperCase() as UUID;
}
