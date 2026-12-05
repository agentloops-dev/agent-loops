// Lane and issue leads on the web page (#8106, build step 3 of #7946; the approved UX of #7948):
// the words and the states of a lead card, the issue lead of each member of a lane, and the
// members that left a lane since the last read. Behind the person's `lane-leads` flag (#6254).
import type { AgentState, LeadTarget, UUID, WorkLaneIssue, WorkLead, WorkLeadAnswer, WorkLeadClaim, WorkStartLead } from "../protocol/generated";
import { agoWords } from "./activity";
import { leadWords } from "./epicPlan";
import { routeHash } from "../route";
import { shortRef } from "./work";

export type LeadKind = "lane" | "issue";

/** The flag the cards are behind. */
export const leadsFlag = "lane-leads";

/** What a card shows: no lead, the start in flight, a lead (queued or there), or a start that failed with the old
 *  state back. */
export type LeadCardState =
  | { kind: "none" }
  | { kind: "starting" }
  | { kind: "lead"; lead: WorkLead }
  | { kind: "failed"; problem: string; before: WorkLead | undefined; deferred?: boolean };

/** The card's state from the last read, when no start is in flight or failed. */
export function readState(lead: WorkLead | undefined): LeadCardState {
  return lead && lead.state !== "ended" ? { kind: "lead", lead } : { kind: "none" };
}

/** The card after work/start-lead answers: its lead (made now, or the one there already, from any start path), or the
 *  old state with the reason. */
export function startAnswered(answer: WorkStartLead, before: WorkLead | undefined): LeadCardState {
  if (answer.lead && answer.lead.state !== "ended") return { kind: "lead", lead: answer.lead };
  if (answer.refusal?.code === "deferred") return { kind: "failed", problem: answer.refusal.message, before, deferred: true };
  return { kind: "failed", problem: answer.refusal?.message ?? "No session was made.", before };
}

/** The scope is waiting for its machines to import their earlier leads. */
export function leadImportWait(answer: WorkLeadAnswer | undefined, name: (id: string) => string | undefined): string | undefined {
  if (!answer || answer.cutover === true) return undefined;
  const machines = answer.waitingFor ?? [];
  if (machines.length === 0) return "Waiting for the project's machines to bring their leads in";
  const names = machines.map((id) => name(id) || id);
  const owners = new Intl.ListFormat("en").format(names);
  return `Waiting for ${owners} to bring ${names.length === 1 ? "its" : "their"} leads in`;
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

/** A member row's issue lead (#8106, #8448): the Open button only where this page can open the chat (`opens`), and
 *  words beside it or in its place: "No issue lead", "Queued · Waiting for a place", or the card's line, "Session on
 *  Mac Studio" or "Session on another machine", when the lead's chat is not on this page. */
export function memberLead(lead: WorkLead | undefined, opens: boolean, machine: string | undefined): { open: boolean; words?: string } {
  if (!lead || lead.state === "ended") return { open: false, words: noLeadWords("issue") };
  if (waits(lead)) return { open: opens, words: leadLine(lead, machine, undefined) };
  return opens ? { open: true } : { open: false, words: leadLine(lead, machine, undefined) };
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

// Autopilot and confirming a legacy lead (#8107, build step 4 of #7946): the person's choice whether Autopilot may
// start or restart an issue's lead, and the two sessions that claim an issue until one is confirmed.
export const autopilotWords = "Let Autopilot start or restart the lead";
export const autopilotFailedWords = (problem: string) => `Could not change Autopilot. ${problem}`;
export const conflictNoticeWords = "Two existing sessions claim this issue. Starting a new lead is paused.";
export const conflictChooseWords = "Choose the current lead after checking both sessions.";
export const conflictReviewWords = "Review existing leads";
export const conflictTitle = "Issue lead needs confirmation";
export const confirmTitle = "Confirm the current issue lead";
export const confirmNote = "The other session stays open.";
export const confirmWords = "Confirm existing lead";
export const confirmingWords = "Confirming…";
export const confirmFailedWords = (problem: string) => `Could not confirm the lead. ${problem}`;
/** When a claim's session started and last did anything (#8447): what tells two claims apart when their chats have
 *  the same title on one machine. */
export interface ClaimTimes { startedAt: Date; activeAt: Date }

/** "started 3 hours ago · last activity 12 minutes ago". */
export function claimTimesWords(times: ClaimTimes, now = new Date()): string {
  return `started ${agoWords(times.startedAt, now)} · last activity ${agoWords(times.activeAt, now)}`;
}

/** "Open session on Mac Studio"; with the chat's title, and when it started and last did anything, when two claims are
 *  on one machine, so the links differ (#8447). */
export function openClaimWords(machine: string, title?: string, times?: ClaimTimes, now = new Date()): string {
  const open = title?.trim() ? `Open “${title.trim()}” on ${machine}` : `Open session on ${machine}`;
  return times ? `${open}, ${claimTimesWords(times, now)}` : open;
}

/** A claim's state in words: the chat's own when this page has it, else the lead record's. */
export function claimStateWords(claim: WorkLeadClaim, chat: AgentState | undefined): string {
  if (chat) return leadWords(chat);
  return claim.state === "active" ? "working" : claim.state === "ended" ? "ended" : "queued";
}

/** "Mac Studio · working": one session that claims an issue; "“Fix the build” · Mac Studio · working · started 3 hours
 *  ago · last activity 12 minutes ago" with the chat's title and times, when two claims are on one machine (#8447). */
export function claimLine(claim: WorkLeadClaim, machine: string | undefined, chat: AgentState | undefined, title?: string,
  times?: ClaimTimes, now = new Date()): string {
  const named = title?.trim() ? `“${title.trim()}” · ` : "";
  const when = times ? ` · ${claimTimesWords(times, now)}` : "";
  return `${named}${machine ?? "Another machine"} · ${claimStateWords(claim, chat)}${when}`;
}

/** The sessions that claim an issue: its lead and the claims another lead already took (#8108). Empty when one
 *  session alone owns it, so new starts are not paused. */
export function claimsOf(answer: WorkLeadAnswer | undefined): WorkLeadClaim[] {
  const lead = answer?.lead;
  if (!lead || lead.state === "ended" || !answer?.conflicts?.length) return [];
  return [{ session: lead.session, machine: lead.machine, state: lead.state },
    ...answer.conflicts.map(({ session, machine, state }) => ({ session, machine, state }))];
}

/** The target's name for "Leading <target>": an issue's "#12", or a lane's name. */
export function leadTargetName(target: LeadTarget): string {
  if (target.kind === "issue") return shortRef(target.ref);
  const hash = target.ref.indexOf("#");
  return hash >= 0 ? target.ref.slice(hash + 1) : target.ref;
}

/** Where "Leading <target>" opens in Work: the issue's page, or its lane on Work ▸ Lanes (#8107). */
export function leadTargetHref(target: LeadTarget): string {
  return target.kind === "issue"
    ? routeHash({ nav: "work", section: "issue", item: target.ref })
    : routeHash({ nav: "work", section: "lanes", item: target.ref });
}
