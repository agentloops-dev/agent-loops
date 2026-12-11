import Foundation

/// The rail's Sessions list (#9131, epic #8559): one flat list with no groups. The sessions
/// that need you first (#9214), newest last activity first, pinned or not; then the pinned
/// sessions, each folder's in their pin order; then every other live session of the project's
/// folders by creation time, newest first (#9217), so a row does not move when its session
/// writes a line. While searching, the
/// archived sessions that match come last, newest first. No smart groups, no folder groups and
/// no page rows: the Needs you cards over it are the window's, not this list's.
///
/// Worked out here, not in the view, so the Remote (#9120) can take the same rule.
@MainActor
public struct SessionsRailList: Equatable {
    /// One folder's pinned sessions, in the order they were dragged into.
    public struct Pins: Equatable, Sendable {
        public let folder: FolderKey
        public let ids: [UUID]
    }

    /// The live sessions that need you (#9214): asking, blocked, asking to be archived or with an
    /// open request, as Needs you counts them; newest last activity first, pinned ones too.
    public private(set) var waiting: [UUID] = []
    /// The pinned sessions, folder by folder in the project's order, as the search leaves them.
    public private(set) var pinned: [Pins] = []
    /// Every other live session, newest created first (#9217): a line it writes does not move it.
    public private(set) var recent: [UUID] = []
    /// While searching: the archived sessions that match, newest first. Empty with no search.
    public private(set) var archived: [UUID] = []
    /// The search's words, trimmed; empty when there is no search.
    public let query: String

    public var isSearching: Bool { !query.isEmpty }
    /// Nothing to list: no pinned, live or matching archived session.
    public var isEmpty: Bool { waiting.isEmpty && pinned.isEmpty && recent.isEmpty && archived.isEmpty }
    /// How many sessions it lists.
    public var count: Int { waiting.count + pinned.reduce(0) { $0 + $1.ids.count } + recent.count + archived.count }

    /// The list for `folders`, in the project's order. `labels` are the folders' names, which
    /// a search also matches (as a folder's group did); a folder with none goes by its path.
    public init(_ folders: [FolderKey], labels: [FolderKey: String] = [:], in work: AgentsModel, query: String = "") {
        let words = query.trimmingCharacters(in: .whitespacesAndNewlines)
        self.query = words
        var seen = Set<UUID>()
        var live: [Agent] = []
        var gone: [Agent] = []
        var folds: [(key: FolderKey, fold: SidebarFolderFold, found: [Agent])] = []
        for key in folders {
            let fold = SidebarFolderFold(key, label: labels[key] ?? key.folder.lastPathComponent, in: work,
                                         query: words, isOpen: true)
            // A search for an epic puts what it found under each issue (#3900): no groups here.
            let found = fold.issueGroups.flatMap(\.sessions)
            folds.append((key, fold, found))
            let askers = SidebarSmartRow.askers(in: work, key)
            live += (fold.pinned + fold.sessions + found)
                .filter { $0.state != .archived && Self.needsYou($0, askers: askers, in: work) }
        }
        waiting = Self.newestFirst(live, by: \.lastActivityAt).filter { seen.insert($0).inserted }
        live = []
        for (key, fold, found) in folds {
            let pins = fold.pinned.map(\.id).filter { seen.insert($0).inserted }
            if !pins.isEmpty { pinned.append(Pins(folder: key, ids: pins)) }
            live += (fold.sessions + found.filter { $0.state != .archived })
            gone += (fold.archived + found.filter { $0.state == .archived })
        }
        recent = Self.newestFirst(live, by: \.createdAt).filter { seen.insert($0).inserted }
        if isSearching {
            archived = Self.newestFirst(gone, by: \.archivedOrder).filter { seen.insert($0).inserted }
        }
    }

    /// Whether a live session needs you (#9214): Needs you's rule (`SidebarSmartRow.home`, pin
    /// aside), or it asked an open request.
    private static func needsYou(_ agent: Agent, askers: Set<UUID>, in work: AgentsModel) -> Bool {
        askers.contains(agent.id)
            || SidebarSmartRow.home(of: agent, in: work.group(of: agent), isPinned: false) == .needsYou
    }

    /// Newest first; the same time by id, so two rows never swap.
    private static func newestFirst(_ agents: [Agent], by time: KeyPath<Agent, Date>) -> [UUID] {
        agents.sorted {
            $0[keyPath: time] != $1[keyPath: time] ? $0[keyPath: time] > $1[keyPath: time]
                : $0.id.uuidString < $1.id.uuidString
        }.map(\.id)
    }
}
