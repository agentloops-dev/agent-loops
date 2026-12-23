// The words for Allow, Ask or Off on a connector's tools (#4099), as the window's ConnectorToolWords.
import type { ConnectorToolLevel, MCPToolRow, UserConnectorCallApproval, UserConnectorGrant, UserConnectorGrants } from "../protocol/generated";
import { fromWireDate } from "../protocol/dates";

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

/** One user connector grant's line: who may call, which tools, and when it ends. */
export function userGrantLine(grant: UserConnectorGrant): string {
  const tools = grant.operations.length === 0 ? "No tools" : grant.operations.join(", ");
  const callers = grant.callers.length === 0 ? "No callers" : grant.callers.join(", ");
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
