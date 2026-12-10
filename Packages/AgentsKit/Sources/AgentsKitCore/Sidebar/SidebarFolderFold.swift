import Foundation

/// What one folder's fold of the sidebar holds: its pinned sessions (#180), its live
/// groups in their order (#182), its archived sessions, and its workflows — as held, and
/// as a search leaves them.
///
/// Worked out here once for every screen that draws the sidebar (#226): the Mac's window,
/// and the Remote on an iPad or an iPhone. The views differ by platform; which row goes
/// under which heading, in what order, does not.
@MainActor
public struct SidebarFolderFold: Equatable {
    /// The most archived sessions the Archived page holds while open: a page from the host (#164).
    nonisolated public static let archivedShown = 50
    /// The most archived matches a fold shows before Show all (#176).
    public static let matchesShown = 10

    /// One live group's heading, and the rows under it.
    public struct Group: Identifiable, Equatable, Sendable {
        public let group: AgentGroup
        public let heading: AgentHeading
        public var id: AgentGroup { group }
        public var agents: [Agent] { heading.agents }
        /// How many under it nobody has opened since they finished (#70).
        public var unread: Int { heading.agents.count(where: \.showsUnread) }
    }

    public let key: FolderKey
    /// The search's words, trimmed; empty when there is no search.
    public let query: String
    /// The pinned sessions held and not archived, in the order they were put in, as the
    /// search leaves them.
    public private(set) var pinned: [Agent] = []
    /// The pinned workflows held and not archived (#432), in their order, after the pinned
    /// sessions under the same heading, as the search leaves them. They leave `workflows`.
    public private(set) var pinnedWorkflows: [WorkflowSummary] = []
    /// The live groups with something in them, in `AgentGroup.live`'s order.
    public private(set) var groups: [Group] = []
    /// Every live session, those a smart group lists too (#5917), as one list newest started first (#495):
    /// no heading per state, the state is the row's mark. By when they started, not by
    /// their last activity, so a working session does not climb past the pointer with
    /// every line it writes (as folders stopped doing, #357).
    public private(set) var sessions: [Agent] = []
    /// `sessions` as the tree needs them (#8922). With `readsAgents` off and no search, the
    /// only list filled: `groups`, `sessions` and `archived` stay empty.
    public private(set) var members: [SidebarTree.Member] = []
    /// How many archived sessions the shelf holds, read off its counts (#8922).
    private var archivedHeld = 0
    /// While a search names an epic (#3900): every session it found here, pinned, live and
    /// archived, under its issue's heading. `sessions`, `pinned` and `archived` are then empty.
    public private(set) var issueGroups: [SidebarIssueGroup] = []
    /// The archived sessions held, newest first: a page while the fold is open (#165).
    public private(set) var archived: [Agent] = []
    /// Whether the folder has a session that is not archived, search or not.
    public private(set) var hasLive = false
    public private(set) var workflows: [WorkflowSummary] = []
    /// The two sections within the Workflows fold, after pins and archived files leave it.
    public var folderWorkflows: [WorkflowSummary] { workflows.filter { $0.scope != "user" } }
    public var userWorkflows: [WorkflowSummary] { workflows.filter { $0.scope == "user" } }
    public private(set) var archivedWorkflows: [WorkflowSummary] = []
    /// The folder's own name matches the search.
    public private(set) var nameMatches = false

    public var isSearching: Bool { !query.isEmpty }

    /// Whether the folder's rows are open, by hand or by a search. Folded, it holds no
    /// rows at all, not even the ones that need nothing filed (#356): `NSOutlineView`
    /// does not follow the children of an item it has not expanded, so a row that came or
    /// went under a folded folder (an Archived fold appearing as a session is archived,
    /// a pinned page, "No sessions yet") left its count apart from SwiftUI's. The next
    /// update then threw (#237), and Apple Intelligence reading the list asked for a row
    /// SwiftUI no longer had, which is a crash.
    public let isUnfolded: Bool

    /// Whether the folder is drawn at all: always, unless a search found nothing in it.
    public var isShown: Bool {
        !isSearching || nameMatches || hasPinned || !groups.isEmpty || !archived.isEmpty || !issueGroups.isEmpty
            || !workflows.isEmpty || !archivedWorkflows.isEmpty
    }

    /// Whether there is a Pinned heading to draw: a pinned session or workflow.
    public var hasPinned: Bool { !pinned.isEmpty || !pinnedWorkflows.isEmpty }

    /// How many archived sessions the fold says it holds: the host's count while there is
    /// no search, since the client holds a page of them only while the fold is open (#165).
    public func archivedCount(_ summary: DaemonAPI.FolderSummary?) -> Int {
        isSearching ? archived.count : max(summary?.counts[.archived] ?? 0, archived.count, archivedHeld)
    }

    /// Whether the folder has an Archived fold to draw: never while it is folded.
    public func showsArchivedFold(_ summary: DaemonAPI.FolderSummary?) -> Bool {
        isUnfolded && archivedCount(summary) > 0
    }

    /// Whether the folder's pinned pages (#159) go first: unfolded, and not while
    /// searching, since the search is for sessions.
    public var showsPinnedPages: Bool { isUnfolded && !isSearching }

    /// Whether the fold says it has no sessions yet: unfolded, with none that is live.
    public var showsNoSessions: Bool { isUnfolded && !isSearching && !hasLive }

    /// The archived rows to draw: a page with no search, the first few matches until Show
    /// all with one.
    public func archivedShown(showingAll: Bool) -> ArraySlice<Agent> {
        archived.prefix(!isSearching ? Self.archivedShown : showingAll ? archived.count : Self.matchesShown)
    }

    /// One folder's fold. `isOpen` is whether it is unfolded: folded, nothing under the
    /// row is drawn, so nothing is filed for it, and the row reads its own numbers off the
    /// folder's shelf (#165). A search unfolds every folder, and `label` is the name the
    /// row shows, which the search also matches. `on` is the smart
    /// groups turned on (#846): with Pinned on, the pinned workflows are out of Workflows. `alsoIn` is the
    /// project's other folders (#3278): their live sessions are listed with this folder's,
    /// and only this folder's pages, workflows and archive are the fold's.
    ///
    /// With `readsAgents` off (#8922), and no search, it reads each shelf's `members` and
    /// counts, never its sessions, so a view that makes it is drawn again only when a
    /// session comes, goes or moves, not each time one writes a line. Its rows then read
    /// their sessions by id.
    public init(_ key: FolderKey, label: String, in work: AgentsModel, query: String = "", isOpen: Bool,
                on: Set<SidebarSmartRow> = SidebarSmartRow.all, alsoIn: [FolderKey] = [],
                readsAgents: Bool = true) {
        self.key = key
        let words = query.trimmingCharacters(in: .whitespacesAndNewlines)
        self.query = words
        let matcher = words.isEmpty ? nil : SessionLabelQuery(words, said: work.saidLines, found: work.searchFound, onIssue: work.issueSessions)
        isUnfolded = isOpen || matcher != nil
        if matcher != nil { nameMatches = label.localizedCaseInsensitiveContains(words) }
        guard isUnfolded else { return }
        let held = work.workflows(in: key.folder)
        let workflows = matcher.map { held.filter($0.matches) } ?? held
        // Pinned (#432): in the pin's order, out of the Workflows group. An archived one
        // shows only under Archived workflows, though its pin may linger until the host
        // takes it off.
        let pinsOn = on.contains(.pinned)
        let pinnedFlows = !pinsOn ? [] : work.pinnedWorkflows(in: key.folder).compactMap { id in
            workflows.first { $0.workflowID == id && !$0.isArchived }
        }
        let pinnedFlowIDs = Set(pinnedFlows.map(\.workflowID))
        pinnedWorkflows = pinnedFlows
        self.workflows = workflows.filter { !$0.isArchived && !pinnedFlowIDs.contains($0.workflowID) }
        archivedWorkflows = workflows.filter(\.isArchived)

        let shelf = work.shelf(key)
        // Not the pinned sessions either: the smart group draws them.
        if !readsAgents, matcher == nil {
            members = ([shelf] + alsoIn.map { work.shelf($0) }).flatMap(\.members).sorted {
                $0.createdAt != $1.createdAt ? $0.createdAt > $1.createdAt : $0.id.uuidString < $1.id.uuidString
            }
            hasLive = !members.isEmpty
            archivedHeld = shelf.archivedHeld
            return
        }
        let pinned = !pinsOn ? [] : ([key] + alsoIn).flatMap { folder in
            work.pinnedSessions(in: folder.folder).compactMap { work.agent($0) }
                .filter { $0.host == folder.host && $0.state != .archived }
        }
        self.pinned = matcher.map { pinned.filter($0.matches) } ?? pinned
        let shelves = [shelf] + alsoIn.map { work.shelf($0) }
        for group in AgentGroup.live {
            let held = shelves.flatMap { $0.groups[group] ?? [] }
            if !held.isEmpty { hasLive = true }
            let shown = matcher.map { held.filter($0.matches) } ?? held
            for heading in group.headings(shown) {
                groups.append(Group(group: group, heading: heading))
            }
        }
        // A smart group may list a session too: it does not leave its folder's list (#5917).
        sessions = groups.flatMap(\.agents).sorted { $0.createdAt > $1.createdAt }
        members = sessions.map(SidebarTree.Member.init)
        let archived = shelf.groups[.archived] ?? []
        self.archived = matcher.map { archived.filter($0.matches) } ?? archived
        // A search for an epic (#3900): no smart group takes a session from its issue's
        // heading, so each is listed here once, under it.
        if matcher != nil, SidebarIssueGroup.isOn(query: words, in: work) {
            let found = sessions + self.archived
            issueGroups = SidebarIssueGroup.groups(found, in: work)
            (self.pinned, sessions, members, self.archived) = ([], [], [], [])
        }
    }
}

/// The order the sidebar lists folders in: the pinned first, then the rest; each of the
/// two this Mac's, then each server's in the order the hosts are listed (#145), each
/// host's oldest added first (#357). No headings for hosts: a server's folder carries its
/// server's name.
public enum SidebarOrder {
    /// Oldest added first, then by folder, so a row stays where it is however busy its
    /// folder is and a new folder lands at the end (#357). Ordered by activity, every
    /// `folder/changed` moved a folder to the top under the pointer. The web's
    /// `byAdded` is the same.
    public static func byAdded(_ a: DaemonAPI.FolderSummary, _ b: DaemonAPI.FolderSummary) -> Bool {
        if a.folder.addedAt != b.folder.addedAt { return a.folder.addedAt < b.folder.addedAt }
        if a.folder.folder.path != b.folder.folder.path { return a.folder.folder.path < b.folder.folder.path }
        return a.host.rawValue < b.host.rawValue
    }

    /// Sorted here, not taken in the caller's order, so every window that groups by project
    /// picks the same main folder and so the same fallback name (#8890).
    public static func folders(_ live: [DaemonAPI.FolderSummary], servers: [MachineRef]) -> [DaemonAPI.FolderSummary] {
        let live = live.sorted(by: byAdded)
        let byHost = live.filter { $0.host == .mac } + servers.flatMap { host in live.filter { $0.host == host } }
        return byHost.filter(\.folder.isPinned) + byHost.filter { !$0.folder.isPinned }
    }

    /// The name a folder's row shows: `server:Folder` on a server, so no heading is
    /// needed for each host (Alex, #145).
    public static func label(_ summary: DaemonAPI.FolderSummary, hostLabel: (MachineRef) -> String) -> String {
        summary.host == .mac ? summary.name : "\(hostLabel(summary.host)):\(summary.name)"
    }
}
