// The Mac window's layout in a tab (071 US2, US6; #151, #235). As the window since #145: one
// sidebar (New Session, Activity, the smart groups, a group per folder, the hosts' state at its
// foot; #499), then the chat, a folder's new-session form, a workflow, its Archived Sessions or
// Archived Workflows, an Activity page, a change's Review page (#1472), this browser's Settings (#846), or New Session with nothing chosen (#9588); the files pane a third column from 1440, over the chat below that. Below 760 the same
// sidebar is the root list, as the iPhone Remote's is (#226), and what it picks takes its place,
// with ‹ Agents back to it. Above it all, the bar of sections (#2141): this is Agents; the Overview
// and every other section take the place of the sidebar and the chat.
import { useEffect } from "preact/hooks";
import type { Store } from "../model/store";
import { folderKey } from "../model/groups";
import { pageReadAt } from "../model/lastUpdate";
import { alone, replace, route } from "../route";
import { pathOf, setPane, textShownAs } from "./files/paneState";
import type { Session } from "../session";
import { Banner } from "./Banner";
import { Chat } from "./Chat";
import { NewAgent } from "./NewAgent";
import { NewFolderDialog } from "./NewFolder";
import { BackgroundStartDialog } from "./BackgroundStart";
import { DropboxDialog } from "./DropboxDialog";
import { ReportProblemDialog } from "./ReportProblemDialog";
import { MoveToMachineDialog } from "./MoveToMachineDialog";
import { NewMachineSheet } from "./NewMachineSheet";
import { ExportImportDialog } from "./ExportImport";
import { Alerts, Toasts } from "./MessageKinds";
import { FilesPane } from "./FilesPane";
import { WorkflowPage } from "./WorkflowPage";
import { PinnedPage } from "./Pins";
import { ArchivedSessionsPage } from "./ArchivedSessionsPage";
import { ArchivedWorkflowsPage } from "./ArchivedWorkflowsPage";
import { MCPServersPage } from "./MCPServers";
import { ReviewPage } from "./Review";
import { newSessionTarget, orderedFolders, projectNameOf, Sidebar } from "./Sidebar";
import { ContextMenu } from "./ContextMenu";
import { AchievementCard } from "./AchievementCard";
import { machinesNeedingYou, railStatus, NavBar, PageView, SectionPage } from "./Nav";
import { Overview } from "./Overview";
import { inProject } from "../model/projectPick";
import { navPages } from "../model/nav";
import { sectionOf } from "../route";
import { flagOn } from "../model/featureFlags";
import { SectionRail } from "./SectionRail";
import { ReachedBudgetNotices } from "./chat/PolicyStopCard";
import { OrgPolicyStrip } from "./OrgPolicyLine";
import { ControlMoveStrip } from "./ControlMove";
import { ControlCapacityStrip } from "./ControlPlane";
import { Icon } from "./Icon";
import { RuntimeSignInPanel } from "./RuntimeSignInDialog";

export function Columns({ session, store }: { session: Session; store: Store }) {
  const r = route.value;
  const rail = flagOn("section-rail");
  const initialSessions = rail && !location.hash;
  // Connecting with this device's copy on show (#4790) is drawn as down: greyed, sending off.
  const kind = session.state.value.kind;
  const down = kind === "down" || kind === "connecting" || kind === "loading";
  // When what a page shows of a host was last live while it, or the link, is down (#5143).
  const liveUntil = (host: string): number | undefined =>
    down ? pageReadAt(session.state.value, store.copyAt.value) : store.downSince.value[host];
  // What a narrow window shows: the list, or what the route opens in the chat's place.
  const section = initialSessions ? "agents" : sectionOf(r);
  useEffect(() => {
    if (initialSessions && !location.hash) replace({ nav: "agents" });
  }, [initialSessions]);
  const agentsPage = section === "agents" && !r.host ? navPages.agents.find((p) => p.id === r.section) : undefined;
  const depth = section !== "agents" || agentsPage || r.session || r.workflow || r.page || r.compose || r.archive || r.mcp || r.review ? "chat" : "list";
  const folder = r.host && r.folder
    ? (store.folders.value[r.host] ?? []).find((p) => folderKey(p.folder.folder) === folderKey(r.folder!))
    : undefined;
  const held = alone.value;
  const project = store.shownProject.value;
  const defaultFolder = depth === "list" && (project !== undefined || held)
    ? newSessionTarget(orderedFolders(store.hosts.value, store.folders.value, store.macHostID.value)
      .filter(({ host, folder }) => held
        ? host.id === held.host && folderKey(folder.folder.folder) === folderKey(held.folder)
        : inProject(host.id, folder, project)))
    : undefined;
  const composeHost = r.compose ? r.host : defaultFolder?.host;
  const composeFolder = r.compose ? folder : defaultFolder && (store.folders.value[defaultFolder.host] ?? [])
    .find((entry) => folderKey(entry.folder.folder) === folderKey(defaultFolder.folder));
  useEffect(() => {
    if (r.host && r.session) void store.openSession(r.host, r.session);
    else store.closeSession();
  }, [r.host, r.session]);
  // A tab opened straight on one artifact (#3034), from Exchanged's Open in New Window:
  // seeded once the agent is in hand (not yet on the tab's very first render), so it lands
  // on that file under Files instead of whatever this session's Files tab last had. Keyed
  // on whether the agent has arrived rather than on the agent itself, so a working
  // session's later redraws do not reset the person's own clicks in Files back to it.
  const artifactAgentHere = !!(r.artifactFile && r.host && r.session && store.agent(r.host, r.session));
  useEffect(() => {
    const path = r.artifactFile;
    const agent = r.host && r.session ? store.agent(r.host, r.session) : undefined;
    if (!path || !agent) return;
    const root = pathOf(agent.cwd);
    const parent = path.slice(0, path.lastIndexOf("/")) || "/";
    setPane(agent.id, { tab: "files", file: path, fileLine: undefined, last: path, folder: parent === root ? undefined : parent });
  }, [r.host, r.session, r.artifactFile, artifactAgentHere]);
  // A file the agent asks to be put in front of the person, beside the open chat (US4 scenario
  // 3): Markdown on the Page, anything else under Files at its line, as the Remote's
  // PaneState.open does; a chart is drawn there (#836). Shown for another session, it waits for that one.
  const shown = store.shownFile.value;
  useEffect(() => {
    if (!shown || shown.host !== r.host || shown.agentID !== r.session) return;
    if (textShownAs(shown.path) === "page") setPane(shown.agentID, { tab: "page", page: shown.path, line: shown.line });
    else setPane(shown.agentID, { tab: "files", file: shown.path, fileLine: shown.line, last: shown.path });
    if (!route.peek().files) replace({ ...route.peek(), files: true });
  }, [shown?.at, r.session]);
  return (
    <div class={`app depth-${depth}${r.files && r.session ? " files-open" : ""}${down ? " down" : ""}`}>
      <NavBar store={store} session={session} rail={rail} />
      {/* The page's banners, under its toolbar (docs/reference/design-system.md, "Messages"). */}
      {down && <Banner session={session} store={store} />}
      <OrgPolicyStrip store={store} />
      {!rail && <ReachedBudgetNotices />}
      {/* The control plane moving to another machine, or just moved, for an admin (#6614). */}
      <ControlMoveStrip store={store} />
      {/* A copy of the control plane near or at capacity, for an admin (#6592). */}
      <ControlCapacityStrip store={store} down={down} />
      {store.newMachineAsk.value && <NewMachineSheet key={JSON.stringify(store.newMachineAsk.value)} store={store} ask={store.newMachineAsk.value} />}
      <div class={rail ? "section-workspace" : "legacy-workspace"}>
        {rail && <SectionRail store={store} machines={machinesNeedingYou(store).size} status={railStatus(store)} />}
        {section === "overview" ? <div class="columns overview-columns console" aria-busy={down}><Overview store={store} down={down} /></div>
          : section !== "agents" ? <SectionPage store={store} section={section} down={down} rail={rail} /> : <div class="columns with-sidebar" aria-busy={down}>
          <Sidebar session={session} store={store} linkDown={down} rail={rail} />
          {agentsPage ? <PageView store={store} page={agentsPage} down={down} />
            : r.host && r.folder && folder && r.review ? (
              <ReviewPage key={`${r.host}|${r.review}`} store={store} host={r.host} folder={folder.folder.folder} folderName={folder.name}
                id={r.review} down={down || !store.hostIsOnline(r.host)} />
            ) : r.host && r.session ? (store.agent(r.host, r.session)
              ? <Chat store={store} host={r.host} session={r.session} down={down} />
              : <MissingSession store={store} looked={!down && store.hostIsOnline(r.host)
                && store.lookedFor.value?.host === r.host && store.lookedFor.value.session === r.session} />)
            : r.host && r.folder && folder && r.workflow ? (
              <WorkflowPage store={store} host={r.host} folder={folder.folder.folder} folderName={folder.name}
                workflowID={r.workflow} down={down || !store.hostIsOnline(r.host)} />
            ) : r.host && r.folder && folder && r.page ? (
              <PinnedPage store={store} host={r.host} folder={folder.folder.folder} path={r.page} down={down || !store.hostIsOnline(r.host)} />
            ) : r.host && r.folder && folder && r.archive === "workflows" ? (
              <ArchivedWorkflowsPage key={`${r.host}|${folder.folder.folder}`} store={store} host={r.host} folder={folder.folder.folder}
                folderName={folder.name} down={down} liveUntil={liveUntil(r.host)} />
            ) : r.host && r.folder && folder && r.archive ? (
              // Keyed by folder: another folder's page starts with its own page held, filter and state.
              <ArchivedSessionsPage key={`${r.host}|${folder.folder.folder}`} store={store} host={r.host} folder={folder.folder.folder}
                folderName={folder.name} down={down} liveUntil={liveUntil(r.host)} />
            ) : r.host && r.folder && folder && r.mcp ? (
              <MCPServersPage store={store} host={r.host} folder={folder.folder.folder}
                folderName={projectNameOf(folder.project) ?? folder.name} />
            ) : composeHost && composeFolder ? (
              <NewAgent store={store} host={composeHost} folder={composeFolder.folder.folder} folderName={composeFolder.name} down={down} />
            ) : <div class="chat empty" />}
          {r.host && r.session && r.files && <FilesPane store={store} host={r.host} session={r.session} />}
        </div>}
      </div>
      <NewFolderDialog store={store} />
      <BackgroundStartDialog store={store} />
      <DropboxDialog store={store} />
      <ReportProblemDialog store={store} />
      <MoveToMachineDialog store={store} />
      <RuntimeSignInPanel store={store} />
      <ExportImportDialog store={store} />
      <ContextMenu />
      {!rail && <AchievementCard store={store} />}
      {/* The one toast and the alerts (#4740), over everything the page shows. */}
      <Toasts store={store} />
      <Alerts />
    </div>
  );
}

/**
 * A session chosen that is not in hand (#2652), as the window's ChatView (#2651): a spinner until it has
 * been looked for, then that it was deleted. Never an empty chat to type into, which is New Session's.
 */
/**
 * A session not in hand: deleted only once its host has answered that it is not there (#2652). A lookup that
 * failed says so, with Try Again, as the chat's history does (#400, #2743); until then, on its way.
 */
function MissingSession({ store, looked }: { store: Store; looked: boolean }) {
  const failure = store.transcriptLoadFailure.value;
  if (!looked && failure) {
    return (
      <section class="chat empty session-not-loaded" aria-label="Session did not load">
        <Icon name="triangle-alert" class="glyph" />
        <h2>This session did not load</h2>
        <p role="status">{failure.reason}</p>
        <p><button class="link" onClick={() => { void store.reloadTranscript(); }}>Try Again</button></p>
      </section>
    );
  }
  if (!looked) return <section class="chat empty" aria-label="Loading" aria-busy="true"><span class="spinner" aria-hidden="true" /></section>;
  return (
    <section class="chat empty session-deleted" aria-label="Session deleted">
      <Icon name="trash-2" class="glyph" />
      <h2>This session was deleted</h2>
      <p>There is nothing left of it to show. Pick another session on the left.</p>
    </section>
  );
}
