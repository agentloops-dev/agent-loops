// The words for Allow, Ask or Off on a connector's tools (#4099), as the window's ConnectorToolWords.
import type { ConnectorToolLevel, MCPToolRow, UserConnectorCallApproval, UserConnectorGrant, UserConnectorGrants, UserConnectorMemberMachine, UserConnectorRefusal, WireDate, OwnerLockPinRefusal } from "../protocol/generated";
import { fromWireDate, toWireDate } from "../protocol/dates";

export const toolLevels: ConnectorToolLevel[] = ["allow", "ask", "off"];

export function toolLevelTitle(level: ConnectorToolLevel): string {
  switch (level) {
    case "allow": return "Allow";
    case "ask": return "Ask";
    case "off": return "Off";
  }
  return level;
}

/** What a level does, for its title. */
export function toolLevelHelp(level: ConnectorToolLevel): string {
  switch (level) {
    case "allow": return "Agents use it without asking.";
    case "ask": return "Agents ask you first.";
    case "off": return "Agents never use it.";
  }
  return "";
}

export const writesTitle = "Tools that write";
/** The switch's choice when the layer sets nothing for it. */
export const eachTool = "Each tool's own";
export const writesChip = "writes";
export const noTools = "It has no tools.";

/** Tighter is later: Allow, Ask, Off. An unknown level is Ask. */
export function toolLevelOrder(level: ConnectorToolLevel | undefined): number {
  const i = toolLevels.indexOf(level as ConnectorToolLevel);
  return i < 0 ? 1 : i;
}

/** The level a tool has with its own cleared: the switch for one that writes, else Ask for one that
 * writes and Allow for one that only reads, never looser than a cap. */
export function defaultToolLevel(row: MCPToolRow, writes: ConnectorToolLevel | undefined): ConnectorToolLevel {
  let level: ConnectorToolLevel = row.writes ? (writes ?? "ask") : "allow";
  if (row.cap && toolLevelOrder(row.cap) > toolLevelOrder(level)) level = row.cap;
  return level;
}

/** A tool's choice when the layer sets nothing for it, with what applies then. */
export function byDefault(level: ConnectorToolLevel): string {
  return `Default (${toolLevelTitle(level)})`;
}

/** Whether a row's cap line applies: its own level is looser than the layer above allows. */
export function capped(row: MCPToolRow): boolean {
  return row.own !== undefined && row.cap !== undefined && toolLevelOrder(row.own) < toolLevelOrder(row.cap);
}

export const userGrantsTitle = "Your connectors for the project leader";
export const userGrantConnectorLabel = "Connector name";
export const userGrantToolsLabel = "Tools to allow, separated by commas";
export const userGrantAddHint = "The machine you choose becomes the project leader for the connector and signs the grant with its key. Only your own sessions may call. The connector must be hosted on that machine.";
export const userGrantLeaderLabel = "Leader machine";
export const userGrantEndLabel = "End date (optional)";
export const userGrantEndPast = "The end date has passed.";

/**
 * The machines that may lead (#10338): each online machine of the person with a folder in the
 * project, the machine this page is open on first when it is one, then by name.
 */
export function leaderChoices(folders: readonly { machine: string }[], machines: readonly { id: string; name: string }[], first: string): { id: string; name: string }[] {
  const inProject = new Set(folders.map((folder) => folder.machine));
  return machines.filter((machine) => inProject.has(machine.id))
    .map(({ id, name }) => ({ id, name }))
    .sort((a, b) => Number(b.id === first) - Number(a.id === first) || a.name.localeCompare(b.name));
}

/** The last second of a day typed as YYYY-MM-DD, in the person's time zone, as a wire date; none for no or a bad day. */
export function grantEnd(day: string): WireDate | undefined {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(day.trim());
  if (!match) return undefined;
  const [year, month, date] = [Number(match[1]), Number(match[2]), Number(match[3])];
  const end = new Date(year, month - 1, date, 23, 59, 59);
  if (end.getMonth() !== month - 1) return undefined;
  return toWireDate(end);
}

/** Whether the day typed has already ended. */
export function grantEndHasPassed(day: string, now: Date): boolean {
  const end = grantEnd(day);
  return end !== undefined && fromWireDate(end) <= now;
}

export const userGrantMemberLabel = "Also allow a member";
export const userGrantNoMember = "No member";
export const userGrantNoMachines = "This member has no machines.";
export const userGrantMemberHint = "Pick a member to see their machines. Before you tick one, check its fingerprint with the member, on a call or in person: the control plane supplies it and cannot vouch for it. Only your own sessions and sessions on the machines you tick may call.";

/** One member machine's line: its name and the key's fingerprint, in groups of four digits. */
export function memberMachineLine(machine: UserConnectorMemberMachine): string {
  const groups = machine.fingerprint.match(/.{1,4}/g) ?? [];
  return `${machine.name === "" ? machine.id : machine.name} · ${groups.join(" ")}`;
}

export const lockFingerprintTitle = "Your lock's fingerprint";
export const lockFingerprintHint = "Tell a project member this fingerprint on a call or in person, not in chat or mail the control plane carries. They pin it before their sessions may call your connectors: the control plane cannot vouch for it.";
export const lockFingerprintNone = "This machine holds no lock yet, so it has no fingerprint to tell.";
export const lockPinsTitle = "Owners you trust";
export const lockPinsHint = "Pin the fingerprint an owner told you. A call to that owner's connectors from your sessions is refused until you pin it, or when the lock the control plane shows has another fingerprint.";
export const lockPinsNone = "You have pinned no owner.";
export const lockPinOwnerLabel = "Owner";
export const lockPinNoOwner = "Pick an owner";
export const lockPinRootLabel = "Fingerprint the owner told you";
export const lockPinAction = "Pin";
export const lockPinRefusalsTitle = "Calls refused for a missing or wrong pin";

/** Why a call was refused for the owner's pin (#10345), with the way to pin. */
export function lockPinRefusalReason(reason: OwnerLockPinRefusal["reason"], owner: string): string {
  switch (reason) {
    case "no-pin": return `you have not pinned ${owner}'s fingerprint. Ask ${owner} for it and pin it above.`;
    case "wrong-pin": return `the lock the control plane shows for ${owner} has another fingerprint than the one you pinned. Ask ${owner} for the right one and pin it above.`;
  }
}

/** One refused call's line: the day, the connector and why, with the owner's name. */
export function lockPinRefusalLine(refusal: OwnerLockPinRefusal, owner: string): string {
  return `${fromWireDate(refusal.at).toISOString().slice(0, 10)} · ${refusal.connector} · ${lockPinRefusalReason(refusal.reason, owner)}`;
}
export const lockUnpinAction = "Remove";

/** A fingerprint in groups of four digits, to read out and compare. */
export function fingerprintGroups(root: string): string {
  return (root.match(/.{1,4}/g) ?? []).join(" ");
}

/** The fingerprint a person typed or pasted: no spaces or colons, lower case; undefined unless it is 64 hex digits. */
export function lockRootInput(text: string): string | undefined {
  const digits = text.toLowerCase().replace(/[\s:]/g, "");
  return /^[0-9a-f]{64}$/.test(digits) ? digits : undefined;
}

/** The callers of a grant: the owner as "You", and each other member by name with the machines the owner approved. */
export function userGrantCallers(grant: UserConnectorGrant, names: Record<string, string> = {}): string {
  if (grant.callers.length === 0) return "No callers";
  return grant.callers.map((person) => {
    if (person === grant.owner) return "You";
    const count = (grant.members ?? []).filter((member) => member.person === person).length;
    const name = names[person] ?? person;
    return count === 0 ? name : `${name} (${count} ${count === 1 ? "machine" : "machines"})`;
  }).join(", ");
}

export const userGrantNoMachineTicked = "Tick at least one machine of this member, or pick No member.";

/** One user connector grant's line: who may call, which tools, and when it ends. */
export function userGrantLine(grant: UserConnectorGrant, names: Record<string, string> = {}): string {
  const tools = grant.operations.length === 0 ? "No tools" : grant.operations.join(", ");
  const callers = userGrantCallers(grant, names);
  const parts = [`Callers: ${callers}`, `Tools: ${tools}`];
  if (grant.expires !== undefined) parts.push(`Ends ${fromWireDate(grant.expires).toISOString().slice(0, 10)}`);
  return parts.join(" · ");
}

/** Why a grant cannot run now: the leader it names is not the leader, or there is none. */
export function userGrantRefusal(grant: UserConnectorGrant, answer: UserConnectorGrants, now: Date): string | undefined {
  if (grant.expires !== undefined && fromWireDate(grant.expires) <= now) return "Refused: this grant has ended.";
  if (!answer.leader) return "Refused: the project has no leader machine now, so a call has nowhere to go.";
  if (answer.leader.machine !== grant.leader.machine) {
    return "Refused: another machine leads the project now. Approve this connector on the new leader.";
  }
  return undefined;
}

export const userRefusalsTitle = "Calls the leader refused";

/** Why the leader refused a call, as the window's ConnectorToolWords.userRefusalReason. */
export function userRefusalReason(reason: string): string {
  switch (reason) {
    case "ended": return "The grant had ended.";
    case "wrong-leader": return "This machine was not the project leader.";
    case "not-allowed": return "The grant did not cover that caller or tool.";
    case "no-grant": return "No grant covered the call.";
    case "no-leader": return "The project had no leader machine.";
    case "leader-offline": return "The leader machine was offline.";
    case "no-credential": return "No credential on the leader.";
    default: return "The call was old, sent twice, or not from a chat session.";
  }
}

/** One refused call's line: the day, the connector and tool, and the reason. */
export function userRefusalLine(refusal: UserConnectorRefusal): string {
  const name = refusal.tool === undefined ? refusal.connector : `${refusal.connector} · ${refusal.tool}`;
  return `${fromWireDate(refusal.at).toISOString().slice(0, 10)} · ${name} · ${userRefusalReason(refusal.reason)}`;
}

export const callApprovalsTitle = "Call approvals";

export function callApprovalStatus(status: UserConnectorCallApproval["status"]): string {
  switch (status) {
    case "pending": return "Waiting for your approval";
    case "approved": return "Approved for this call";
    case "denied": return "Denied";
    case "used": return "Approved and used";
    case "expired": return "Expired";
  }
}

/** One call approval's line: the acting identity, the tool, the destination and where it stands. */
export function callApprovalLine(approval: UserConnectorCallApproval): string {
  const parts = [approval.caller, approval.operation];
  if (approval.destination !== undefined) parts.push(approval.destination);
  parts.push(callApprovalStatus(approval.status));
  return parts.join(" · ");
}
