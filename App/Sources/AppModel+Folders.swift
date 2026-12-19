import AgentsKitCore
import AppKit
import Foundation
import os

/// Folders: the sidebar's lists, the archived fold and search.
extension AppModel {
    // MARK: Folders

    /// The ones the sidebar lists.
    var liveFolders: [DaemonAPI.FolderSummary] { work.liveFolders }

    var archivedFolders: [DaemonAPI.FolderSummary] { work.archivedFolders }

    var selectedFolderSummary: DaemonAPI.FolderSummary? { work.folder(selectedFolderKey) }

    /// `key`'s project's folders, the one on this Mac first, in the sidebar's order (#8883). A
    /// view that reads it draws again only for a change in that project, not in every folder.
    func projectGroup(_ key: ProjectWindowKey) -> SidebarProjects.Group? {
        projectGroups.cell(key).group
    }

    /// `key`'s project's group as a window frames itself with it (#9062): set again only when
    /// its folders, names or machines change, not for each line or start of a session, which
    /// changes its folders' summaries. The views that draw those values read them themselves.
    func projectShape(_ key: ProjectWindowKey) -> SidebarProjects.Group? {
        projectGroups.shapeCell(key).group
    }

    /// Every live project's group, in the sidebar's order, grouped once for each change of the
    /// folders (#8892). Welcome, Open Project, Open Recent and the Dock menu read it.
    var allProjectGroups: [SidebarProjects.Group] { projectGroups.all.groups }

    /// The folder `key`, archived or not (#8883). A view that reads it draws again only for a
    /// change in that folder, where `liveFolders` draws it again for every folder's.
    func observedFolder(_ key: FolderKey?) -> DaemonAPI.FolderSummary? {
        guard let key else { return nil }
        return projectGroups.cell(key).summary
    }

    /// The folder `key` as a window with `pace` shows it (#8946): live in front, and behind
    /// taken at most once every 3 s, since its summary changes with each line a session writes.
    func observedFolder(_ key: FolderKey?, pace: SessionPace?) -> DaemonAPI.FolderSummary? {
        guard let key, let pace, !pace.isLive else { return observedFolder(key) }
        return pace.value(key) { [weak self] in self?.observedFolder(key) }
    }

    /// Reads the organisation's cost centres again (#8970), for the Charge to pill. With no
    /// control plane, or for a person who may not read them, there are none: the pill says
    /// "Unassigned" as before.
    func loadCostCentres() async {
        guard let controlRequests else { return }
        let read = try? await controlRequests.call(DaemonAPI.Method.reportsCostCentres, DaemonAPI.Empty(),
                                                   returning: DaemonAPI.CostCentres.self)
        if costCentres != read { costCentres = read }
    }

    /// Groups the folders again each time they or the servers change: once for every window.
    /// Called once, at the model's start.
    func keepProjectGroups() {
        guard !projectGroupsKept else { return }
        projectGroupsKept = true
        groupProjects()
    }

    private func groupProjects() {
        let (folders, servers) = withObservationTracking {
            (work.folders, hosts.servers)
        } onChange: { [weak self] in
            Task { @MainActor in self?.groupProjects() }
        }
        projectGroups.update(folders: folders, servers: servers)
    }

    /// A folder's agents in one group, newest first.
    func agents(in key: FolderKey?, group: AgentGroup) -> [Agent] {
        work.agents(in: key, group: group)
    }

    /// A folder's newest `limit` archived sessions, for its Archived page when it opens
    /// (#164): the window holds the live agents, and a page of archived ones per open
    /// Archived page. Answers whether the host
    /// did, so the page can tell an empty archive from a silent host (#664).
    @discardableResult
    func loadArchived(in key: FolderKey, limit: Int = archivedShown) async -> Bool {
        let request = DaemonAPI.ListRequest(archivedOnly: true, folder: key.folder,
                                            limit: limit, lean: true)
        guard let listed = try? await client(for: key.host).call(DaemonAPI.Method.agentsList, request,
                                                                  returning: [Agent].self) else { return false }
        work.takeListed(listed.map { var agent = $0; agent.host = key.host; return agent })
        return true
    }

    /// The archived sessions of a folder that hold `words`, for the Archived Sessions page's
    /// filter (#4448), so one older than the page held is found too. Let go with the rest
    /// when the page closes.
    @discardableResult
    func searchArchived(in key: FolderKey, words: String) async -> Bool {
        guard SessionSearch.allowsHostList(words) else { return false }
        let request = DaemonAPI.ListRequest(archivedOnly: true, folder: key.folder, limit: Self.searchShown,
                                            lean: true, query: words)
        guard let listed = try? await client(for: key.host).call(DaemonAPI.Method.agentsList, request,
                                                                  returning: [Agent].self) else { return false }
        work.takeListed(listed.map { var agent = $0; agent.host = key.host; return agent })
        return true
    }

    /// Let go of a folder's archived sessions when its Archived fold closes (#165),
    /// keeping the one being read and any with a window of its own (#2744).
    func letGoOfArchived(in key: FolderKey) {
        let held = work.agents(in: key, group: .archived).map(\.id).filter { !isBeingRead($0) }
        work.forget(held)
    }

    /// Whether a session is open, in the main window or a window of its own: a let-go
    /// keeps it, or its window says it was deleted (#2744).
    func isBeingRead(_ id: UUID) -> Bool {
        id == selection || popouts[id] != nil
    }
    /// Whether a host has more matches for the window's search than it has sent: More
    /// matches… asks for them.
    func searchHasMore(in window: UUID) -> Bool { sessionSearches.hasMore(window) }

    /// Ask every host for the sessions matching `words`, archived ones included, a capped
    /// page each (#165): the sidebar holds the live ones and filters those itself. Every host
    /// is asked at once, and each answer shows as it comes (#5572): a slow or far machine does
    /// not hold back the others' matches. Each window searches on its own (#9213): `window`
    /// names the search, and another window's matches stay as they are. A project's window
    /// asks for its project's sessions only (`scope`, #9212), so its page is not filled with
    /// other projects' matches; a folder's window asks its folder's host for that folder's.
    func searchSessions(_ words: String, in window: UUID, scope: ProjectWindowKey? = nil) async {
        // Let the last page go before the next is asked, including a refinement.
        // Forgetting only when the field was cleared left every query's matches held (#285).
        letGoOfSearched(sessionSearches.begin(window, words: words, in: work))
        guard !words.isEmpty else { return }
        var request = DaemonAPI.ListRequest(archivedCommands: false, limit: Self.searchShown, lean: true, query: words)
        var hosts: [MachineRef] = (hasMacHost ? [.mac] : []) + self.hosts.servers.filter { !hostUnreachable($0) }
        switch scope {
        case .project(let id): request.project = id
        case .folder(let key):
            request.folder = key.folder
            hosts = hosts.filter { $0 == key.host }
        case nil: break
        }
        await SessionSearch.askEveryHost(hosts, words: words, project: request.project, into: work,
                                         has: { self.host($0, has: $1) },
                                         client: { self.client(for: $0) },
                                         page: { await self.search(request, on: $0, in: window) })
    }

    /// The window's search ends with it: its finds and the archived sessions it brought in go,
    /// unless another window's search has them.
    func endSessionSearch(in window: UUID) {
        letGoOfSearched(sessionSearches.end(window, in: work))
    }

    private func letGoOfSearched(_ brought: Set<UUID>) {
        work.forget(archivedToLetGo(brought))
    }

    /// The next page from each host that has more, newest first as the host lists them; every
    /// host at once (#5572).
    func searchMore(in window: UUID) async {
        let next = sessionSearches.takeNext(window)
        await SessionSearch.askMore(next) { await self.search($0, on: $1, in: window) }
    }

    func search(_ request: DaemonAPI.ListRequest, on host: MachineRef, in window: UUID) async {
        guard let page = await ArchiveActions.searchArchived(request, on: host, fetch: {
            try? await self.client(for: host).call(DaemonAPI.Method.agentsList, request, returning: [Agent].self)
        }), !Task.isCancelled else { return }
        let fresh = Set(page.agents.filter { heldAgent($0.id) == nil }.map(\.id))
        // A page for words the window no longer searches for is not taken.
        guard sessionSearches.took(page.agents.map(\.id), fresh: fresh, next: page.next,
                                   on: host, for: window, words: request.query) else { return }
        work.takeListed(page.agents)
        SessionSearch.noteFound(page.agents, words: request.query, into: work)
    }

    /// Held, by the model's index (#9327), without making a cell: a search or a history page
    /// asking must not leave one behind for every id it looked at (#285). A page's 200 ids
    /// once cost a scan of every held session each.
    func heldAgent(_ id: UUID) -> Agent? {
        work.held(id)
    }

    /// Of the archived sessions a search or a history page brought in, those to let go: not
    /// being read, and not on show in their folder's open Archived fold. Each id is looked up
    /// once, and the folds are read once for them all (#9327).
    func archivedToLetGo(_ ids: Set<UUID>) -> Set<UUID> {
        guard !ids.isEmpty else { return [] }
        // As the sidebar keeps them: in defaults.
        let folds = SidebarFolds()
        return ids.filter { id in
            guard !isBeingRead(id), let agent = heldAgent(id), agent.state == .archived else { return false }
            return !folds.isOpen(FolderKey(host: agent.host, folder: agent.folderPath), .archivedSessions)
        }
    }

    /// A workflow's newest runs, archived ones included, for its History (#164).
    /// Archived runs this page brought in are remembered, so a larger page can let go
    /// of the ones that left it, and closing the page lets go of the rest (#285).
    func loadRuns(of workflowID: String, in folder: URL, on host: MachineRef, limit: Int) async {
        let key = RunsKey(host: host, folder: Folder.standardize(folder), workflowID: workflowID)
        let request = DaemonAPI.ListRequest(archivedCommands: false, folder: folder,
                                            startedByWorkflow: workflowID, limit: limit, lean: true)
        guard let listed = try? await client(for: host).call(DaemonAPI.Method.agentsList, request,
                                                              returning: [Agent].self) else { return }
        guard !Task.isCancelled else { return }
        let stamped = listed.map { var agent = $0; agent.host = host; return agent }
        let previous = runsIntroduced[key] ?? []
        var introduced = Set<UUID>()
        for agent in stamped where agent.state == .archived {
            // Already held by a fold, or live, is not this page's to drop later.
            if previous.contains(agent.id) || heldAgent(agent.id) == nil {
                introduced.insert(agent.id)
            }
        }
        work.forget(archivedToLetGo(previous.subtracting(introduced)))
        work.takeListed(stamped)
        runsIntroduced[key] = introduced
    }

    /// The archived runs one History page brought in, let go when that page closes.
    func letGoOfRuns(of workflowID: String, in folder: URL, on host: MachineRef) {
        let key = RunsKey(host: host, folder: Folder.standardize(folder), workflowID: workflowID)
        guard let ids = runsIntroduced.removeValue(forKey: key) else { return }
        work.forget(archivedToLetGo(ids))
    }

    struct RunsKey: Hashable {
        var host: MachineRef
        var folder: URL
        var workflowID: String
    }

    /// This window's own counts for a folder, from the grouping its panel uses.
    func counts(in key: FolderKey?) -> [AgentGroup: Int] { work.counts(in: key) }
    func unreadCount(in key: FolderKey?) -> Int { work.unreadCount(in: key) }

    /// How many requests and sessions across every folder need the person: each open
    /// request (#3864), and the sessions under Needs you and Blocked that asked none; not
    /// unread finishes (#1565), and a terminal's agents-secret (#4179). Drives the Dock badge.
    var needsPersonCount: Int {
        liveFolders.reduce(work.terminalRequests.count) { $0 + work.attentionCount(in: $1.key) + work.requestBadgeShift(in: $1.key.folder) }
    }

    /// Agent status on the Dock tile (#1317), from the same groups the sidebar shows.
    /// With windows open, only their projects' (Alex, 2026-12-08, #8960): the hosts tell
    /// this Mac nothing of a project with no window, so its sessions here are as they were.
    var iconMood: IconMood {
        let watched = watchedProjects.map(Set.init)
        return IconMood(counts: liveFolders.lazy.filter { self.countsOnDock($0, watched: watched) }
            .map { self.work.counts(in: $0.key) })
    }

    /// Whether the daemon is bringing this chat back by itself after a restart.
    func isComingBack(_ agent: Agent) -> Bool { work.isComingBack(agent) }

    /// "Started by …" for an agent another agent started, and nil otherwise (028).
    func startedByAgentLabel(_ agent: Agent) -> String? { work.startedByAgentLabel(agent) }

    /// Whether Stop is offered for this chat, in the toolbar and on the card alike.
    func canStop(_ agent: Agent) -> Bool { work.canStop(agent) }
    func blockLines(_ agent: Agent) -> [String] { work.blockLines(agent) }
    func queuedLine(_ agent: Agent) -> String? { work.queuedLine(agent) }
    func isBlocked(_ agent: Agent) -> Bool { work.isHeld(agent) }
}
