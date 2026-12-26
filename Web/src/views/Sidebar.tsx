// The page's one sidebar (#151), as the window's (#145, FolderListView.swift) and the Remote's
// (RemoteSidebar.swift), and below 760 the root list, as the iPhone Remote's (#226, #235).
// Pinned and Recent list sessions across folders. Folder pages follow.
// One list for the keys: ↑ and ↓ move through every row shown, opening what they land on, as the
// window's selection does; → opens and ← closes Archived folders. The menu key, Shift-F10 or a right click opens a row's menu.
import { signal, useSignal } from "@preact/signals";
import { useEffect, useRef, useState } from "preact/hooks";
import { actDoing, type Store } from "../model/store";
import { byStart, folderKey } from "../model/groups";
import { smartGroupsOn } from "../model/smartGroups";
import { macHostNoticeDetail, macHostNoticeTitle } from "../model/macHostNotice";
import { Capability } from "../protocol/capabilities.generated";
import { appleKeys } from "../model/commandMenu";
import { queryMatches, type SessionQuery } from "../model/sessionSearch";
import { orderedFolders } from "../model/sidebar";
import { inProject, pickChoices, wireProject } from "../model/projectPick";
export { orderedFolders };
import { groupLabel, newSessionFolder, pinnedSessions, pinnedWorkflows, connectorsPlace, folderSessions, projectGroups, rememberedFolder, rememberFolder, sharedProjects, smartAgents, smartApprovals, type FolderKey, type ProjectGroup } from "../model/sidebar";
import { pageReadAt } from "../model/lastUpdate";
import { LastUpdate } from "./LastUpdate";
import { workflowSummary } from "../model/workflows";
import type { Agent, ControlMachine, FolderSummary, Request as PersonRequest, WorkflowSummary } from "../protocol/generated";
import { alone, go, route, sectionOf, showAll } from "../route";
import { onThisMac } from "../place";
import { browserName, type Session } from "../session";
import { holdForMenu, isMenuKey, openContextMenu, type MenuItem } from "./ContextMenu";
import { CloningRows, EmptyFolders, NewFolderMenu } from "./NewFolder";
import { useDropboxDrop } from "./DropboxDialog";
import { exportFromMenu } from "../model/exports";
import { QuietSessionRow, rowExtras, SessionRow } from "./SessionRow";
import { QuietRow } from "./QuietRow";
import { loadSessionPulls, sessionPullMarks, pullsRetryDelay, pullsTurn } from "../model/sessionPulls";
import { prefetchOnHover } from "./hoverPrefetch";
import { canMoveOn, openInNewTab, priorityItems, RenameInput, runSessionAction, sessionActions, startedBy } from "./SessionMenu";
import { spokenPlace, treeRows, type TreeRow } from "../model/tree";
import { WorkflowRow } from "./WorkflowRow";
import { FoldEntry } from "./FoldEntry";
import { pageRoute, workTabPages } from "../model/nav";
import { reportTabOf, reportTabs } from "../model/reportTabs";
import { RequestRow } from "./RequestRow";
import { ApprovalRow, FailedWorkflowRow } from "./Approval";
import { approvalID, failedRuns, opensItsSubject } from "../model/approvals";
import { memo } from "../render/memo";
import { useListKeys } from "./ListKeys";
import { Icon, type IconName } from "./Icon";

import { groupMenuTitle, groupRows, groupingTitles, sessionGrouping, sessionGroupings, type SessionGrouping, type RowGroup } from "../model/sessionGrouping";



/** The docs site: the guides and the statuses reference (#1327), as the window's Help ▸ Agents Help. */
const helpSite = "https://docs.agentloops.dev/";

/** The most archived matches a fold shows before Show all, as the window's (#176). */
const matchesShown = 10;

/** A folder's name in the sidebar: `host:Folder` on a server, the name alone on this Mac (`macID`, #1501). */
export function folderLabel(host: ControlMachine | undefined, folder: FolderSummary, macID = "mac"): string {
  return !host || host.id === macID ? folder.name : `${host.name}:${folder.name}`;
}

/** Every host's archived folders, the latest archived first (#2153), as the window's Archived folders (#343). */
export function archivedFolders(hosts: ControlMachine[], folders: Record<string, FolderSummary[]>):
  { host: ControlMachine; folder: FolderSummary }[] {
  return hosts.flatMap((host) => (folders[host.id] ?? [])
    .filter((folder) => folder.folder.archivedAt !== undefined)
    .map((folder) => ({ host, folder })))
    .sort((a, b) => (b.folder.folder.archivedAt ?? b.folder.lastActivityAt) - (a.folder.folder.archivedAt ?? a.folder.lastActivityAt));
}

/** The names of the projects the sidebar groups (#3278), read from the control plane, by id. */
const projectNames = signal<Record<string, string>>({});

/** A project's name when the sidebar groups several folders under it (#3278), else undefined. */
export function projectNameOf(project: string | undefined): string | undefined {
  return project === undefined ? undefined : projectNames.value[project];
}

function placeKey(host: string, folder: string): string {
  return `${host}|${folderKey(folder)}`;
}

/** Each folder's group name (#3278): its own label alone, or its project's name. */
function groupLabels(groups: readonly ProjectGroup<Placed>[], macID: string): Map<string, string> {
  const labels = new Map<string, string>();
  for (const group of groups) {
    const { host, folder } = group.main;
    const name = groupLabel(group, folderLabel(host, folder, macID),
      folder.project === undefined ? undefined : projectNames.value[folder.project], folder.name);
    for (const placed of [group.main, ...group.others]) labels.set(placeKey(placed.host.id, placed.folder.folder.folder), name);
  }
  return labels;
}

/** The name a smart group's row says after its title: its folder's group name. */
function placeOf(places: ReadonlyMap<string, string>, host: ControlMachine, folder: FolderSummary, macID: string): string {
  return places.get(placeKey(host.id, folder.folder.folder)) ?? folderLabel(host, folder, macID);
}

/** Search (#10463): opens the command menu as ⌘K does, in place of a search field; no key text (#10496). */
function SearchEntry() {
  const apple = appleKeys();
  const open = () => document.dispatchEvent(new KeyboardEvent("keydown", { key: "k", metaKey: apple, ctrlKey: !apple, bubbles: true, cancelable: true }));
  return (
    <div class="nav-item">
      <button type="button" class="row quiet pick" title="Search" aria-keyshortcuts={apple ? "Meta+K" : "Control+K"} onClick={open}>
        <Icon name="search" class="row-icon" />
        <span class="title">Search</span>
      </button>
    </div>
  );
}

export function Sidebar({ session, store, linkDown }: { session: Session; store: Store; linkDown: boolean }) {
  const r = route.value;
  // j and k, e and r, while no field has the keys (#4796).
  useListKeys(store);
  // The next New Session in the + menu starts here too (#495, #628).
  useEffect(() => {
    if (r.host && r.folder && r.compose) rememberFolder(storage, { host: r.host, folder: r.folder });
  }, [r.host, r.folder, r.compose]);
  // A tab holding one folder alone (#1089): its sidebar is that folder's only.
  const held = alone.value;
  const every = orderedFolders(store.hosts.value, store.folders.value, store.macHostID.value);
  // Every project's folders (#10250), as the Mac's one sidebar: the project filter never filters it.
  const choices = pickChoices(every);
  const folders = held ? every.filter(({ host, folder }) => host.id === held.host
    && folderKey(folder.folder.folder) === folderKey(held.folder))
    : every;
  // One group per project (#3278): a project's folders on every machine together.
  const groups = projectGroups(folders, store.macHostID.value);
  const places = groupLabels(groups, store.macHostID.value);
  // The names of the shared projects, and of every project the picker lists.
  const shared = [...new Set([...sharedProjects(groups), ...choices.flatMap((c) => wireProject(c.id) ?? [])])].sort().join("\n");
  useEffect(() => {
    if (!shared) return;
    void store.link.call("projects/list", {}).then((list) => {
      projectNames.value = Object.fromEntries(list.projects.map((p) => [p.id, p.name]));
    }, () => { /* A failed read keeps the names it had; the main folder's name stands in. */ });
  }, [shared]);
  // The connections that ended (#3407): the host tells no client, so they are read on opening and every five minutes,
  // with the stored set-up of each project's Connectors folder on a host where one ended.
  const connectorPlaces = groups.map((g) => connectorsPlace(g, store.macHostID.value, (h) => store.hostIsOnline(h)))
    .map((p) => ({ host: p.host.id, folder: p.folder.folder.folder }));
  const connectorPlacesKey = connectorPlaces.map((p) => placeKey(p.host, p.folder)).join("\n");
  useEffect(() => {
    const read = () => void store.refreshEndedConnections(connectorPlaces);
    read();
    const every = window.setInterval(read, 5 * 60 * 1000);
    return () => window.clearInterval(every);
  }, [connectorPlacesKey]);
  const macHost = store.hosts.value.find((h) => h.id === store.macHostID.value);
  const macNotice = store.macHostNotice.value;
  // The sidebar has no search field (#10463): ⌘K finds sessions, and the folds show every row.
  const query = "";
  // Quiet rows (#9839): the Mac's entries, then Pinned and Recent of every project (#10250).
  const readSince = pageReadAt(session.state.value, store.copyAt.value);
  const start = newSessionStart(store, folders, linkDown);
  const shownGroup = groups.find((g) => [g.main, ...g.others].some((p) => inProject(p.host.id, p.folder, store.shownProject.value))) ?? groups[0];
  const connectors = shownGroup ? connectorsPlace(shownGroup, store.macHostID.value, (h) => store.hostIsOnline(h)) : undefined;
  const here = sectionOf(r);
  const entry = (icon: IconName, title: string, chosen: boolean, open: (() => void) | undefined, help = title) => (
    <div class="nav-item" key={title}>
      <QuietRow kind="pick" icon={icon} title={title} help={help} chosen={chosen} onClick={open ?? (() => {})} />
    </div>
  );
  const workPage = (id: string) => here === "work" && r.section === id;
  // Places folds (#10501); a folded Places shows the needs-you dot, so an ask is never hidden.
  const placesOpen = useSignal(true);
  const waiting = folders.some(({ host, folder }) => {
    const path = folder.folder.folder;
    const failed = failedRuns(folder.approvals);
    return smartAgents("needsYou", liveSessions(store, host.id, path), undefined, store.sessionPinsIn(host.id, path), smartGroupsOn.value)
      .some((a) => !failed.has(a.id));
  }) || smartApprovals(folders.map((placed) => ({ folder: placed, approvals: placed.folder.approvals })), "", liveIDs(store)).length > 0;
  return (
    <nav class="sidebar" aria-label="Sidebar">
      <header class="column-head sidebar-head">
        {/* The root list's title at a phone's width, as the iPhone's (#235). */}
        {held ? <>
          <button class="link back-all" aria-label="All folders" onClick={showAll}>‹ All</button>
          <h1 class="alone-title">{folders[0] ? folderLabel(folders[0].host, folders[0].folder, store.macHostID.value) : "Folder"}</h1>
        </> : <h1 class="sessions-heading">Sessions</h1>}
        {/* New folder, which the window has in its File menu (#115): the page has no menu bar. */}
        <NewFolderMenu store={store} newSession={start} />
      </header>
      <div class="scroll" onKeyDown={(e) => moveWithKeys(e)}>
        {!held && <section class="sidebar-entries" aria-label="Go to">
          {entry("plus", "New session", false, start, "Start a new session")}
          <SearchEntry />
          <h2 class="sidebar-head-label places-head" id="quiet-places">
            <button class="recent-fold" aria-expanded={placesOpen.value} onClick={() => (placesOpen.value = !placesOpen.value)}>
              Places<Icon name={placesOpen.value ? "chevron-down" : "chevron-right"} />
              {!placesOpen.value && waiting && <span class="row-dot attention" role="img" aria-label="Needs you" />}
            </button>
          </h2>
          {placesOpen.value && <>
          {entry("messages-square", "Messages", workPage("messages"), () => go({ nav: "work", section: "messages" }))}
          <FoldEntry id="work" icon="square-check" title="Work" on={here === "work" && !workPage("messages") && !workPage("docs") && !workPage("artifacts")}
            current={r.section ?? "issue"}
            subs={workTabPages().map((p) => ({ id: p.id, title: p.title, go: () => go(pageRoute("work", p)) }))} />
          {entry("plug", "Connectors", !!r.mcp, connectors && !linkDown
            ? () => go({ host: connectors.host.id, folder: connectors.folder.folder.folder, mcp: true }) : undefined)}
          {entry("workflow", "Workflows", here === "workflows", () => go({ nav: "workflows" }))}
          {entry("server", "Machines", here === "machines", () => go({ nav: "machines" }))}
          <FoldEntry id="reports" icon="chart-column" title="Reports" on={here === "reports"}
            current={reportTabOf(r.section ?? "spend")}
            subs={reportTabs.map(([id, title]) => ({ id, title, go: () => go({ nav: "reports", section: id }) }))} />
          {/* The web has Docs where the Mac has Artifacts: its page today (#10250); a later slice changes it. */}
          {entry("package", "Artifacts", workPage("artifacts"), () => go({ nav: "work", section: "artifacts" }))}
          </>}
          <hr class="sidebar-rule" />
        </section>}
        {held && <SearchEntry />}
        {folders.length > 0 && <SmartFold row="pinned" store={store} folders={folders} places={places} query={query}
          linkDown={linkDown} heading={recentWords.pinned} />}
        <RecentSessions store={store} folders={folders} places={places} query={query} linkDown={linkDown} readSince={readSince} />
        <section class="folder-list quiet-pages-list" aria-label="Folders">
          {held && <Elsewhere store={store} folders={every.filter((p) => !folders.includes(p))} />}
          {store.hosts.value.map((host) => <CloningRows key={host.id} store={store} host={host.id} />)}
          <EmptyFolders store={store} />
        </section>
      </div>
      {/* What the hosts and this browser are doing, pinned at the foot: status lines rather than
          somewhere to go. Each is absent when there is nothing to say. */}
      <footer class="sidebar-foot">
        {/* This Mac's host: still connecting is said as the window says it, not as down (#250); down,
            why, in the window's words, when the control plane knows (#666). */}
        {macNotice && (macHost?.state === "connecting" && macNotice.kind === "notAnswering" ? (
          <p class="foot-line quiet" role="status">Connecting…</p>
        ) : (
          <div class="host-down" role="status">
            <p class="strong">⚠︎ {macHostNoticeTitle(macNotice)}</p>
            <p class="quiet small">{macHostNoticeDetail(macNotice)}</p>
          </div>
        ))}
        {/* A machine gone quiet is not listed here (#6138): its folders are greyed, and Machines,
            its page and a session's strip say why. */}
        {/* A file a host keeps that could not be read (#205, #223): why paired devices or folders
            may have gone from view, and that what they held is kept. A server's are named. */}
        {store.hosts.value.flatMap((host) => (store.storeNotes.value[host.id] ?? []).map((note) => (
          <p class="foot-line store-note" role="status" key={`${host.id}|${note}`}>
            <Icon name="triangle-alert" /> {store.isMac(host.id) ? note : `${host.name}: ${note}`}
          </p>
        )))}
        <div class="identity">
          <span>{browserName()} {onThisMac() ? "on this Mac" : "on the web"}</span>
          {/* The docs site (#1327), as the window's Help ▸ Agents Help. */}
          <a class="link" href={helpSite} target="_blank" rel="noopener">Help</a>
          {/* Forget This Browser is in the person's menu, in the top bar (#2142). */}
        </div>
      </footer>
    </nav>
  );
}

// Through window, so a test without a page reads nothing (Node warns on a bare localStorage).
const storage = globalThis.window?.localStorage;

type Placed = { host: ControlMachine; folder: FolderSummary };

/** Who started a session, on whichever host holds it: a smart group gathers every host's (#835). */
function startedByOf(store: Store, id: string): string | undefined {
  for (const agents of Object.values(store.agents.value)) {
    const found = agents?.find((a) => a.id === id);
    if (found) return found.startedByAgent;
  }
  return undefined;
}

/** The ids of the archived sessions on every host: an archived session needs nothing (#10512). */
/** The sessions held and not archived (#10621): an approval of any other session waits on no one. */
function liveIDs(store: Store): Set<string> {
  return new Set(Object.values(store.agents.value).flatMap((agents) =>
    (agents ?? []).filter((a) => a.state !== "archived").map((a) => a.id)));
}

function liveSessions(store: Store, host: string, folder: string): Agent[] {
  return store.folderView(host, folder).headings.flatMap((h) => h.agents);
}

/** A search narrows workflows by name and what they are; one asking for an issue leaves them out. */
export function workflowMatches(store: Store, host: string, query: SessionQuery | undefined): (w: WorkflowSummary) => boolean {
  if (!query) return () => true;
  const runtimeName = (id: string) => (store.runtimes.value[host] ?? []).find((s) => s.runtime.id === id)?.runtime.name;
  const text = query.text.toLowerCase();
  return (w) => query.issue === null && (!text
    || [w.workflow.name, workflowSummary(w.workflow, runtimeName)].some((t) => t.toLowerCase().includes(text)));
}

/** New Session in the + menu (#628): its start, or undefined while there is nowhere to start one. */
function newSessionStart(store: Store, folders: Placed[], linkDown: boolean): (() => void) | undefined {
  const target = newSessionTarget(folders);
  if (linkDown || !target || !store.hostIsOnline(target.host)) return undefined;
  return () => go({ host: target.host, folder: target.folder, compose: true });
}

/** The folder New Session in the + menu starts in (#628). */
export function newSessionTarget(folders: Placed[]): FolderKey | undefined {
  const r = route.value;
  const live = folders.map(({ host, folder }) => ({ host: host.id, folder: folder.folder.folder }));
  const open = r.host && r.folder ? { host: r.host, folder: r.folder } : undefined;
  return newSessionFolder(live, rememberedFolder(storage), open);
}

/** A row under a group at the top: a session or a pinned workflow, with the folder it is in. */
type SmartLine = Placed & ({ kind: "session"; agent: Agent } | { kind: "workflow"; summary: WorkflowSummary })
  & { pins?: string[] | undefined; tree?: TreeRow | undefined };

function SmartFold({ row, store, folders, places, query, linkDown, readSince, heading }: {
  row: "pinned" | "needsYou"; store: Store; folders: Placed[]; query: string; linkDown: boolean;
  /** Needs you's requests and approvals alone, not its sessions: Recent lists every session once (#9968). */
  /** In the rail, a heading that does not fold (Pinned, #9968), drawn only with rows under it. */
  heading?: string;
  /** Each folder's group name (#3278), which a row says after its title. */
  places: ReadonlyMap<string, string>;
  /** When the link was lost: Needs You says its count was last true then (#1163). */
  /** When what the page shows was read, while it is not live (#5141). */
  readSince?: number | undefined;
}) {
  const r = route.value;
  const parsed = query ? store.sidebarQuery(query) : undefined;
  // Pinned workflows of folded folders are listed too, held while Pinned is drawn (#432).
  const flowPinned = row !== "pinned" ? [] : folders.filter(({ host, folder }) =>
    store.hostIsOnline(host.id) && store.workflowPinsIn(host.id, folder.folder.folder).length > 0);
  const holding = flowPinned.map(({ host, folder }) => `${host.id}|${folder.folder.folder}`).join("\n");
  useEffect(() => {
    const held = flowPinned.map(({ host, folder }) => ({ host: host.id, folder: folder.folder.folder }));
    for (const p of held) store.holdWorkflows(p.host, p.folder);
    return () => { for (const p of held) store.releaseWorkflows(p.host, p.folder); };
  }, [holding]);

  const lines: SmartLine[] = [];
  if (row === "pinned") {
    for (const placed of folders) {
      const host = placed.host.id;
      const folder = placed.folder.folder.folder;
      const pins = store.sessionPinsIn(host, folder);
      const flowPins = store.workflowPinsIn(host, folder);
      if (!pins.length && !flowPins.length) continue;
      const live = liveSessions(store, host, folder);
      const flows = pinnedWorkflows(store.folderWorkflows(host, folder), flowPins);
      // The whole order for Move Up and Down, which a search shows only some of.
      lines.push(...pinnedSessions(live, pins, parsed)
        .map((agent): SmartLine => ({ ...placed, kind: "session", agent, pins: parsed ? undefined : pins })));
      lines.push(...flows.filter(workflowMatches(store, host, parsed))
        .map((summary): SmartLine => ({ ...placed, kind: "workflow", summary, pins: parsed ? undefined : flowPins })));
    }
  }
  // Each request to the person, each folder's, before the sessions (#3864). A search matches the title.
  // A terminal's agents-secret (#4179) is in no folder: each machine's are listed with the rest.
  const hostsHere = [...new Map(folders.map((placed) => [placed.host.id, placed.host])).values()];
  const requests: { host: Placed["host"]; folder?: Placed; request: PersonRequest }[] = row !== "needsYou" ? [] : [
    ...hostsHere.flatMap((host) => store.terminalRequests(host.id).map((request) => ({ host, request }))),
    ...folders.flatMap((placed) => store.personRequestsIn(placed.host.id, placed.folder.folder.folder)
      .map((request) => ({ host: placed.host, folder: placed, request }))),
  ].sort((a, b) => a.request.askedAt - b.request.askedAt);
  const asked = parsed ? requests.filter(({ request }) => request.title.toLowerCase().includes(query.toLowerCase())) : requests;
  // What waits for an OK, each folder's, after the sessions (#773).
  const waiting = row !== "needsYou" ? [] : folders.map((placed) => ({ folder: placed, approvals: placed.folder.approvals }));
  const approvals = smartApprovals(waiting, query, liveIDs(store));
  // How old the count is while the link is lost (#1163, #5141).
  if (!lines.length && !asked.length && !approvals.length) return null;
  const readAt = row === "needsYou" ? readSince : undefined;
  // Pinned's sessions in groups (#10375) while a grouping is on; its workflows follow, ungrouped.
  const by = sessionGrouping.grouping.value;
  const sessionLines = new Map<string, Extract<SmartLine, { kind: "session" }>>();
  for (const line of lines) if (line.kind === "session") sessionLines.set(line.agent.id, line);
  const pinnedGroups = row === "pinned" && by !== "none"
    ? groupRows([...sessionLines.values()].map((line) => ({ agent: line.agent, depth: 0, line })), by, {
      project: (agent) => { const at = sessionLines.get(agent.id); return at ? placeOf(places, at.host, at.folder, store.macHostID.value) : ""; },
      machine: (agent) => sessionLines.get(agent.id)?.host.name ?? "",
    }) : undefined;
  const drawLine = (line: SmartLine) => {
      const host = line.host.id;
      const folder = line.folder.folder.folder;
      const down = linkDown || !store.hostIsOnline(host);
      const place = placeOf(places, line.host, line.folder, store.macHostID.value);
      return line.kind === "session" ? (
        <SidebarSession key={`${host}|${line.agent.id}`} store={store} host={host} folder={folder} agent={line.agent}
          chosen={r.host === host && r.session === line.agent.id} down={down} pinnedAt={line.pins} place={place} tree={line.tree} />
      ) : (
        <div class="nav-item" key={`${host}|${line.summary.workflow.workflowID}`}>
          <WorkflowRow store={store} host={host} summary={line.summary} disabled={down} place={place}
            chosen={r.host === host && r.workflow === line.summary.workflow.workflowID} pinnedAt={line.pins}
            onPick={() => go({ host, folder: folder, workflow: line.summary.workflow.workflowID })} />
        </div>
      );
  };
  const rows = <>
      {asked.map(({ host: on, folder: placed, request }) => {
        const host = on.id;
        return <RequestRow key={`${host}|${request.id}`} store={store} host={host} folder={placed?.folder.folder.folder ?? ""} request={request}
          place={placed ? placeOf(places, placed.host, placed.folder, store.macHostID.value) : ""}
          chosen={!!request.askedBy && r.host === host && r.session === request.askedBy} />;
      })}
      {pinnedGroups ? pinnedGroups.map((group) => <GroupSection key={group.id} section="pinned" group={group}
        draw={(inside) => inside.map((entry) => drawLine(entry.line))} />) : null}
      {(pinnedGroups ? lines.filter((line) => line.kind !== "session") : lines).map(drawLine)}
      {approvals.map(({ folder: placed, approval }) => {
        const host = placed.host.id;
        const folder = placed.folder.folder.folder;
        const key = `${host}|${folder}|${approvalID(approval)}`;
        const place = placeOf(places, placed.host, placed.folder, store.macHostID.value);
        const down = linkDown || !store.hostIsOnline(host);
        if (opensItsSubject(approval)) {
          const agentID = approval.agentID as string | undefined;
          return (
            <FailedWorkflowRow key={key} store={store} host={host} folder={folder} approval={approval} place={place} down={down}
              chosen={agentID ? r.host === host && r.session === agentID : r.host === host && r.workflow === approval.key} />
          );
        }
        return <ApprovalRow key={key} store={store} host={host} folder={folder} approval={approval} place={place} down={down}
          chosen={r.host === host && r.review === approvalID(approval) && r.folder !== undefined && folderKey(r.folder) === folderKey(folder)} />;
      })}
  </>;
  if (heading) return (
    <section class="quiet-group" aria-labelledby={`quiet-${row}`}>
      <h2 class="sidebar-head-label" id={`quiet-${row}`}>{heading}</h2>
      {rows}
    </section>
  );
  return <>{readAt !== undefined && <LastUpdate at={readAt} />}{rows}</>;
}

/** The Group by menu on Recent's header (#10375): None, Project, Machine or State, kept across visits. */
function GroupMenu() {
  const grouped = sessionGrouping.grouping.value !== "none";
  const title = `${groupMenuTitle}: ${groupingTitles[sessionGrouping.grouping.value]}`;
  return (
    <label class={`group-by${grouped ? " on" : ""}`} title={title}>
      <Icon name="layers" />
      <select aria-label={groupMenuTitle} title={title} value={sessionGrouping.grouping.value}
        onChange={(e) => sessionGrouping.setGrouping((e.currentTarget as HTMLSelectElement).value as SessionGrouping)}>
        {sessionGroupings.map((g) => <option value={g}>{groupingTitles[g]}</option>)}
      </select>
    </label>
  );
}

/** One group of a grouped list (#10375): a header with its name and count that folds, and the rows under it while open. */
function GroupSection<R extends { agent: Agent; depth: number }>({ section, group, draw }: {
  section: string; group: RowGroup<R>; draw: (rows: R[]) => preact.ComponentChildren;
}) {
  const open = sessionGrouping.isOpen(section, group.id);
  return (
    <div class="session-group" role="group" aria-label={group.title}>
      <button class="session-group-head" aria-expanded={open}
        onClick={() => sessionGrouping.setOpen(section, group.id, !open)}>
        <span class="session-group-name">{group.title}</span>
        <Icon name={open ? "chevron-down" : "chevron-right"} />
        <span class="session-group-count">{group.rows.length}</span>
      </button>
      {open && draw(group.rows)}
    </div>
  );
}

/**
 * Recent (#9968): Needs you's cards, requests and approvals at its top, then every live session of the
 * project that is not pinned, newest started first, grouped by assigned parent or starter (#10078), each once. While
 * searching, the archived matches follow, a few at a time. Its heading does not fold.
 */
function RecentSessions({ store, folders, places, query, linkDown, readSince }: {
  store: Store; folders: Placed[]; places: ReadonlyMap<string, string>; query: string; linkDown: boolean;
  readSince?: number | undefined;
}) {
  const r = route.value;
  const parsed = query ? store.sidebarQuery(query) : undefined;
  const showsAllMatches = useSignal(false);
  // Recent folds (#10479); ungrouped only, as the Mac's.
  const recentOpen = useSignal(true);
  useEffect(() => { showsAllMatches.value = false; }, [query]);
  const placed = new Map<string, Placed>();
  const live: Agent[] = [];
  const archived: Agent[] = [];
  for (const at of folders) {
    const host = at.host.id;
    const folder = at.folder.folder.folder;
    const pins = new Set(store.sessionPinsIn(host, folder));
    for (const agent of folderSessions(liveSessions(store, host, folder), parsed)) {
      if (pins.has(agent.id)) continue;
      placed.set(agent.id, at);
      live.push(agent);
    }
    if (parsed) {
      for (const agent of store.folderView(host, folder).archived.filter((a) => queryMatches(parsed, a))) {
        placed.set(agent.id, at);
        archived.push(agent);
      }
    }
  }
  live.sort(byStart);
  const several = folders.length > 1;
  const row = (agent: Agent, tree?: TreeRow) => {
    const at = placed.get(agent.id)!;
    const host = at.host.id;
    return (
      <SidebarSession key={`${host}|${agent.id}`} store={store} host={host} folder={at.folder.folder.folder} agent={agent}
        chosen={r.host === host && r.session === agent.id} down={linkDown || !store.hostIsOnline(host)} tree={tree}
        place={several ? placeOf(places, at.host, at.folder, store.macHostID.value) : undefined} />
    );
  };
  // No fold (#9980): every lead shows its sessions, whatever fold was kept.
  const rows = treeRows(live, (id) => startedByOf(store, id), () => true, true);
  // Grouped (#10375): one pass over the rows, and only while a grouping is on.
  const by = sessionGrouping.grouping.value;
  const groups = groupRows(rows, by, {
    project: (agent) => { const at = placed.get(agent.id); return at ? placeOf(places, at.host, at.folder, store.macHostID.value) : ""; },
    machine: (agent) => placed.get(agent.id)?.host.name ?? "",
  });
  const shownArchived = archived.slice(0, showsAllMatches.value ? archived.length : matchesShown);
  return (
    <section class="quiet-group" aria-labelledby="quiet-recent">
      <div class="quiet-head">
        {by === "none"
          ? <h2 class="sidebar-head-label" id="quiet-recent">
            <button class="recent-fold" aria-expanded={recentOpen.value} onClick={() => (recentOpen.value = !recentOpen.value)}>
              {recentWords.title}<Icon name={recentOpen.value ? "chevron-down" : "chevron-right"} />
            </button>
          </h2>
          : <span id="quiet-recent" class="visually-hidden">{recentWords.title}</span>}
        <GroupMenu />
      </div>
      <SmartFold row="needsYou" store={store} folders={folders} places={places} query={query}
        linkDown={linkDown} readSince={readSince} />
      {by === "none" ? (recentOpen.value ? rows.map((tree) => row(tree.agent, tree)) : null)
        : groups.map((group) => <GroupSection key={group.id} section="recent" group={group}
          draw={(inside) => inside.map((tree) => row(tree.agent, tree))} />)}
      {shownArchived.map((agent) => row(agent))}
      {!showsAllMatches.value && archived.length > matchesShown && (
        <button class="link show-all" onClick={() => (showsAllMatches.value = true)}>Show all {archived.length}</button>
      )}
      {query && Object.keys(store.searchNext.value).length > 0 && (
        <button class="link more-matches" onClick={() => void store.searchMore()}>More matches…</button>
      )}
      {rows.length === 0 && archived.length === 0 && (
        <p class="quiet-empty">{query ? recentWords.noMatches : recentWords.empty}</p>
      )}
    </section>
  );
}

/** The words of the quiet Sessions list (#9968), as the Mac's SessionsSectionWords. */
export const recentWords = {
  pinned: "Pinned",
  title: "Recent",
  empty: "No sessions yet. Press + to start one.",
  noMatches: "No sessions match",
} as const;

/**
 * One session's row in the sidebar, drawn again only when the agent, whether it is chosen, or its
 * host's state changes, or something is on its way to it: not when its neighbours change.
 */
export const SidebarSession = memo(function SidebarSession({ store, host, folder, agent, chosen, down, pinnedAt, place, tree, archivedTime }: {
  store: Store; host: string; folder: string; agent: Agent; chosen: boolean; down: boolean;
  /** On the Archived Sessions page (#4451): the time is when it was archived, not its last activity. */
  archivedTime?: boolean | undefined;
  /** Where it sits in its list's tree (#835): a parent with its count and fold, or a child one indent in. */
  tree?: TreeRow | undefined;
  /** Under Pinned: the whole pinned order, for its Move Up and Move Down (#180). */
  pinnedAt?: string[] | undefined;
  /** Under a group at the top, which gathers every folder's: its folder's name (#495). */
  place?: string | undefined;
}) {
  const act = store.onItsWay.value[agent.id];
  const going = act && typeof act === "string" ? { doing: actDoing(act), recipient: store.recipient(host) } : undefined;
  const move = (by: number) => {
    const ids = [...(pinnedAt ?? [])];
    const at = ids.indexOf(agent.id);
    if (at < 0 || at + by < 0 || at + by >= ids.length) return;
    [ids[at], ids[at + by]] = [ids[at + by]!, ids[at]!];
    void store.arrangeSessionPins(host, folder, ids);
  };
  const menu = (): MenuItem[] => [
    // Beside this tab or in a window of its own (#826), as the Mac's Open in New Window.
    { label: "Open in New Tab", help: "Open this session in a new browser tab", run: () => openInNewTab(host, agent) },
    ...sessionActions(agent, store.sessionPinsIn(host, folder).includes(agent.id), startedBy(store, host, agent),
      canMoveOn(store, host), store.has(host, Capability.agentsStartNow1)).map(({ action, label: words, help, shortcut }) => ({
      label: words, help, disabled: down || !!store.onItsWay.value[agent.id], ...shortcut ? { shortcut } : {},
      run: () => action === "rename" ? renameHere() : runSessionAction(store, host, agent, action),
    })),
    // High, Medium, Low or From issue (#5849), as the window's row menu has it.
    ...priorityItems(store, host, agent, down || !!store.onItsWay.value[agent.id]),
    // Its record and transcript as a .tar.gz (#1001), as the window's Export….
    ...(store.has(host, Capability.agentsExport1) ? [
      { label: "Export…", help: "Download this session as a .tar.gz", disabled: down || !!store.exportImport.value,
        run: () => exportFromMenu(store, host, { agentID: agent.id }) },
    ] : []),
    ...(pinnedAt ? [
      { label: "Move Up", disabled: down || pinnedAt[0] === agent.id, run: () => move(-1) },
      { label: "Move Down", disabled: down || pinnedAt[pinnedAt.length - 1] === agent.id, run: () => move(1) },
    ] : []),
  ];
  // Into its folder's drop box, never its worktree (#231).
  const drop = useDropboxDrop(store, host, folder, down);
  // A session a group at the top lists has a second row in its folder (#5917): its title is edited in one,
  // the row it was asked in, else the first in sight to take it.
  const self = useRef({}).current;
  const renaming = store.renaming.value?.id === agent.id && !store.renaming.value.inChat;
  useEffect(() => {
    const now = store.renaming.peek();
    if (renaming && now && !now.row) store.renaming.value = { ...now, row: self };
  }, [renaming]);
  const renameHere = () => { store.renaming.value = { id: agent.id, inChat: false, row: self }; };
  const parent = tree !== undefined && tree.children > 0;
  const treeClass = `${tree?.isChild ? " child" : ""}${parent ? " parent" : ""}`;
  // A quiet row's pull request icon (#9943): read again when its refs or its state change. A read that failed goes
  // again, at once when this browser joins its machine's lock, else after a wait (#10085): a browser's first read can
  // go before its machine takes it.
  const turn = archivedTime ? "" : pullsTurn(agent) ?? "";
  const inLock = turn !== "" ? store.machineLock.device.value.kind : "";
  const [pullTries, setPullTries] = useState(0);
  useEffect(() => { setPullTries(0); }, [turn]);
  useEffect(() => {
    if (archivedTime || down) return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let gone = false;
    void loadSessionPulls(agent, (node) => store.link.call("forge/pull", { node }, host).then((got) => got.item)).then((read) => {
      if (!read && !gone) timer = setTimeout(() => setPullTries((n) => n + 1), pullsRetryDelay(pullTries));
    });
    return () => { gone = true; clearTimeout(timer); };
  }, [archivedTime, down, turn, inLock, pullTries]);
  const pick = () => { if (chosen) store.toEndAsks.value++; store.putAwayMove(agent.id); go({ host, folder: folder, session: agent.id }); };
  return (
    <>
    <div class={`nav-item${treeClass}${drop.targeted ? " drop-target" : ""}`}
      style={tree?.isChild ? { "--indent": tree.indent } : undefined} onContextMenu={(e) => openContextMenu(e, menu())}
      onKeyDown={(e) => { if (isMenuKey(e)) openContextMenu(e, menu()); }} {...holdForMenu(menu)} {...drop.props}
      // Its chat fetched while the pointer rests on it, so a click draws it at once (#4795).
      {...(down ? {} : prefetchOnHover(() => { void store.prefetch(host, agent.id); }))}
      // A double-click edits its title in the row, as the window's does (#1518).
      onDblClick={(e) => {
        if (agent.state === "archived" || (e.target as HTMLElement).closest(".renaming")) return;
        e.preventDefault();
        renameHere();
      }}>
      {/* No wait lines: in the sidebar a session's row is its title and one line (#587). */}
      {renaming && store.renaming.value?.row === self
        ? <div class="row session renaming"><RenameInput store={store} host={host} agent={agent} /></div>
        : !archivedTime ? <QuietSessionRow agent={agent} chosen={chosen} onPick={pick} going={going} extras={rowExtras(store, host, agent)}
          place={place} nesting={spokenPlace(tree)} offline={!store.hostIsOnline(host)} pull={sessionPullMarks.value[agent.id]} />
        : <SessionRow agent={agent} chosen={chosen} onPick={pick} going={going}
        extras={rowExtras(store, host, agent)}
        inSidebar place={place} archivedTime={archivedTime} />}
    </div>
    <DropNote note={drop.note} />
    </>
  );
});

/** Where files dropped on the row above went (#934), for a moment; read out as it comes. */
function DropNote({ note }: { note: string | null }) {
  return <div class="drop-note" role="status">{note}</div>;
}

/** Every row the keys move through, in the order shown. */
function navRows(list: HTMLElement): HTMLElement[] {
  return [...list.querySelectorAll<HTMLElement>(
    ".activity .row, .agents-pages .activity-row, .nav-item .row.pin .pick, .nav-item .row.session, .nav-item .row.workflow .pick, .nav-item .row.page-row .pick, details.archived > summary",
  )].filter((el) => el.offsetParent !== null);
}

/**
 * ↑ and ↓ through the list, opening what they land on (a fold's summary and an approval are landed
 * on and not opened); → opens and ← closes Archived folders; Home and End.
 */
function moveWithKeys(e: KeyboardEvent): void {
  const list = e.currentTarget as HTMLElement;
  const rows = navRows(list);
  const here = rows.findIndex((el) => el === document.activeElement || el.contains(document.activeElement));
  if (here < 0 || e.altKey || e.metaKey || e.ctrlKey) return;
  const current = rows[here]!;
  const land = (el: HTMLElement | undefined) => {
    if (!el) return;
    e.preventDefault();
    el.focus();
    el.scrollIntoView({ block: "nearest" });
    // A fold's summary, and what waits for an OK, whose sheet Enter opens (#773), are only landed on.
    if (el.tagName !== "SUMMARY" && !el.classList.contains("approval")) el.click();
  };
  switch (e.key) {
    case "ArrowDown": land(rows[here + 1]); break;
    case "ArrowUp": land(rows[here - 1]); break;
    case "Home": land(rows[0]); break;
    case "End": land(rows[rows.length - 1]); break;
    case "ArrowRight":
      if (current.tagName === "SUMMARY" && !(current.parentElement as HTMLDetailsElement).open) {
        e.preventDefault();
        current.click();
      }
      break;
    case "ArrowLeft":
      if (current.tagName === "SUMMARY" && (current.parentElement as HTMLDetailsElement).open) {
        e.preventDefault();
        current.click();
      }
      break;
  }
}

/**
 * "✋ N elsewhere" (#1089): sessions in other folders need the person. A click shows every folder
 * again, at the first of them.
 */
function Elsewhere({ store, folders }: { store: Store; folders: Placed[] }) {
  const on = smartGroupsOn.value;
  let count = 0;
  let first: { host: string; folder: string; id: string } | undefined;
  for (const { host, folder } of folders) {
    const path = folder.folder.folder;
    const failed = failedRuns(folder.approvals);
    const asking = smartAgents("needsYou", liveSessions(store, host.id, path), undefined, store.sessionPinsIn(host.id, path), on)
      .filter((a) => !failed.has(a.id));
    count += asking.length;
    if (!first && asking[0]) first = { host: host.id, folder: path, id: asking[0].id };
  }
  count += smartApprovals(folders.map((placed) => ({ folder: placed, approvals: placed.folder.approvals })), "", liveIDs(store)).length;
  if (count === 0) return null;
  return (
    <button class="link elsewhere" title="Sessions in other folders need you"
      onClick={() => {
        showAll();
        if (first) go({ host: first.host, folder: first.folder, session: first.id });
      }}>✋ {count} elsewhere</button>
  );
}

