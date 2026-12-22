// One thing waiting for the person's OK in Needs You (#773): an MCP server, a workflow, a plugin or a
// guarded file, as the window's and the Remote's ApprovalRowLabel (Shared/UI/ApprovalViews.swift).
import type { Approval as ApprovalItem, ApprovalAction } from "../protocol/generated";
import type { Store } from "../model/store";
import { actionWord, approvalID, approvalLine } from "../model/approvals";
import { fromWireDate } from "../protocol/dates";
import { holdForMenu, isMenuKey, openContextMenu, type MenuItem } from "./ContextMenu";
import { QuietRow } from "./QuietRow";
import { quietHelp } from "../model/rowDot";
import { go } from "../route";

/** The mark every approval row wears: a shield with a tick, in the attention tint. */
export function ApprovalMark() {
  return (
    <span class="sidebar-mark approval" aria-hidden="true">
      <svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" stroke-width="1.4"
        stroke-linejoin="round" stroke-linecap="round">
        <path d="M8 1.75 2.75 3.75v4c0 3.1 2.2 5.3 5.25 6.5 3.05-1.2 5.25-3.4 5.25-6.5v-4z" />
        <path d="m5.6 8.1 1.7 1.7 3.2-3.4" />
      </svg>
    </span>
  );
}


/**
 * A workflow that has stopped working, under Needs You (#989), as the window's FailedWorkflowRow:
 * the failure in its help text. A press opens the run's agent, which Needs You does not list again,
 * or the workflow when no agent ran; Dismiss, in its menu, takes it out until it fails again.
 */
export function FailedWorkflowRow({ store, host, folder, approval, place, down, chosen }: {
  store: Store; host: string; folder: string; approval: ApprovalItem; place: string; down: boolean; chosen: boolean;
}) {
  const since = approval.since === undefined ? undefined : fromWireDate(approval.since);
  const agentID = approval.agentID as string | undefined;
  const open = () => go(agentID ? { host, folder: folder, session: agentID } : { host, folder: folder, workflow: approval.key });
  const menu = (): MenuItem[] => [
    { label: "Open", run: open },
    ...(agentID ? [{ label: "Open Workflow", run: () => go({ host, folder: folder, workflow: approval.key }) }] : []),
    ...(approval.actions.includes("dismiss") ? [{
      label: actionWord(approval.kind, "dismiss"), disabled: down, help: "Out of Needs You until it fails again",
      run: () => void store.dismissWorkflowFailure(host, folder, approval),
    }] : []),
  ];
  return (
    <div class="nav-item">
      <QuietRow kind="session approval" title={approval.title} dot="failed" chosen={chosen} onClick={open}
        help={quietHelp("failed", "Stopped working", approvalLine(approval), place, since?.toLocaleString())}
        onContextMenu={(e) => openContextMenu(e, menu())}
        onKeyDown={(e) => { if (isMenuKey(e)) openContextMenu(e, menu()); }} {...holdForMenu(menu)} />
    </div>
  );
}

/**
 * Its row under Needs You, with its folder's name after the title, as the group's session rows
 * have theirs. A press, Enter or Space opens its Review page in the chat's place (#1472); its menu
 * answers at once, of the version the row was drawn from.
 */
export function ApprovalRow({ store, host, folder, approval, place, down, chosen }: {
  store: Store; host: string; folder: string; approval: ApprovalItem; place: string; down: boolean; chosen: boolean;
}) {
  const since = approval.since === undefined ? undefined : fromWireDate(approval.since);
  const open = () => go({ host, folder: folder, review: approvalID(approval) });
  // The row goes at once; a refusal brings it back, said as "Could not approve — …" (#4814).
  const answer = (action: ApprovalAction) => () => void store.settleApproval(host, folder, approval, action);
  const menu = (): MenuItem[] => [
    { label: "Review…", run: open },
    ...(approval.actions.includes("approve") ? [{ label: actionWord(approval.kind, "approve"), disabled: down, run: answer("approve") }] : []),
    ...(approval.actions.includes("deny") ? [{ label: actionWord(approval.kind, "deny"), disabled: down, run: answer("deny") }] : []),
    ...(approval.actions.includes("requestChanges") ? [{ label: `${actionWord(approval.kind, "requestChanges")}…`, run: open }] : []),
  ];
  return (
    <div class="nav-item">
      <QuietRow kind="session approval" title={approval.title} dot="attention" chosen={chosen} onClick={open}
        help={quietHelp("attention", "Waiting for your approval", approvalLine(approval), place, since?.toLocaleString())}
        onContextMenu={(e) => openContextMenu(e, menu())}
        onKeyDown={(e) => { if (isMenuKey(e)) openContextMenu(e, menu()); }} {...holdForMenu(menu)} />
    </div>
  );
}
