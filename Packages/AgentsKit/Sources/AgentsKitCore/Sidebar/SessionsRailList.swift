import Foundation

/// The project list (#9968) has no separate group for
/// sessions that need you. A pinned one is in its pins and every other one is in `recent`, so
/// the list has two groups, Pinned and Recent, and each session is in it once. A lead always
/// shows the sessions under it there (#9980): no fold, so a fold kept from before cannot hide one.
///
/// Worked out here, not in the view, so the Remote (#9120) can take the same rule.
@MainActor
public struct SessionsRailList: Equatable {
    /// What a quiet Sessions list says with no session (#9835).
    public static let emptyWords = "No sessions yet. Press + to start one."
    /// The two groups of quiet rows (#9968, #9838).
    public static let pinnedTitle = "Pinned"
    public static let recentTitle = "Recent"

    /// One folder's pinned sessions, in the order they were dragged into.
    public struct Pins: Equatable, Sendable {
        public let folder: FolderKey
        public let ids: [UUID]
    }

    /// The pinned sessions, folder by folder in the project's order, as the search leaves them.
    public private(set) var pinned: [Pins] = []
    /// Every other live session at the top of the tree, newest created first (#9217): a line it
    /// writes does not move it. A session under a listed lead is in its lead's rows, not here.
    public private(set) var recent: [UUID] = []
    /// The rows to draw for each folder's pins, in `pinned`'s order.
    public private(set) var pinnedRows: [FolderKey: [SidebarTree.Row]] = [:]
    /// The rows to draw for `recent`: each with its tree under it.
    public private(set) var recentRows: [SidebarTree.Row] = []
    /// While searching: the archived sessions that match, newest first. Empty with no search.
    public private(set) var archived: [UUID] = []
    /// The search's words, trimmed; empty when there is no search.
    public let query: String

    public var isSearching: Bool { !query.isEmpty }
    /// Nothing to list: no pinned, live or matching archived session.
    public var isEmpty: Bool { pinned.isEmpty && recent.isEmpty && archived.isEmpty }
    /// How many sessions it lists, each once.
    public private(set) var count = 0

    /// The list for `folders`, in the project's order. `labels` are the folders' names, which
    /// a search also matches (as a folder's group did); a folder with none goes by its path.
    /// `made` are folds a caller has already made for the same words, open (#9327): one that
    /// is there is taken, not made again; one for other words is not.
    public init(_ folders: [FolderKey], labels: [FolderKey: String] = [:], in work: AgentsModel, query: String = "",
                made: [SidebarFolderFold] = []) {
        let words = query.trimmingCharacters(in: .whitespacesAndNewlines)
        self.query = words
        var seen = Set<UUID>()
        var live: [Agent] = []
        var gone: [Agent] = []
        var folds: [(key: FolderKey, fold: SidebarFolderFold, found: [Agent])] = []
        let given = Dictionary(made.filter { $0.query == words && $0.isUnfolded }.map { ($0.key, $0) }) { first, _ in first }
        for key in folders {
            let fold = given[key] ?? SidebarFolderFold(key, label: labels[key] ?? key.folder.lastPathComponent, in: work,
                                                       query: words, isOpen: true)
            // A search for an epic puts what it found under each issue (#3900): no groups here.
            let found = fold.issueGroups.flatMap(\.sessions)
            folds.append((key, fold, found))
        }
        for (key, fold, found) in folds {
            let pins = fold.pinned.map(\.id).filter { seen.insert($0).inserted }
            if !pins.isEmpty { pinned.append(Pins(folder: key, ids: pins)) }
            live += (fold.sessions + found.filter { $0.state != .archived })
            gone += (fold.archived + found.filter { $0.state == .archived })
        }
        let rest = Self.newestFirst(live, by: \.createdAt).filter { seen.insert($0).inserted }
        if isSearching {
            archived = Self.newestFirst(gone, by: \.archivedOrder).filter { seen.insert($0).inserted }
        }
        count = seen.count

        // The tree of every live session listed, the tops in the bands' order (#9288).
        var byID: [UUID: Agent] = [:]
        for (_, fold, found) in folds {
            for agent in fold.pinned + fold.sessions + found where agent.state != .archived { byID[agent.id] = agent }
        }
        var listed = (pinned.flatMap(\.ids) + rest).compactMap { byID[$0] }.map(SidebarTree.Member.init)
        let starter: (UUID) -> UUID? = { work.starter(of: $0) }
        let pins = pinned.flatMap(\.ids)
        var children: [UUID: [SidebarTree.Member]] = [:]
        var nested = Set<UUID>()
        var trees: [UUID: [SidebarTree.Row]] = [:]
        /// Every session under these, folded or not.
        func under(_ tops: [UUID]) -> Set<UUID> {
            var found = Set<UUID>()
            var next = tops
            while let id = next.popLast() {
                for child in children[id] ?? [] where found.insert(child.id).inserted { next.append(child.id) }
            }
            return found
        }
        func grow() {
            children = SidebarTree.nest(listed, starter: starter, followsParent: true).children
            nested = Set(children.values.flatMap { $0.map(\.id) })
            trees = [:]
            var top: UUID?
            // Quiet rows (#9980): every lead open, whatever fold the defaults kept.
            for row in SidebarTree.rows(listed, starter: starter, isOpen: { _ in true },
                                        followsParent: true) {
                if row.depth == 0 { top = row.id }
                if let top { trees[top, default: []].append(row) }
            }
        }
        grow()
        // Quiet rows (#9980): a pinned session under a lead that is not pinned is a top of Pinned
        // with its own tree, and not under its lead in Recent, so it is listed once.
        let inPins = under(pins.filter { !nested.contains($0) })
        let cut = Set(pins.filter { nested.contains($0) && !inPins.contains($0) })
        if !cut.isEmpty {
            listed = listed.map { member in
                cut.contains(member.id)
                    ? SidebarTree.Member(id: member.id, startedByAgent: nil, parent: nil, createdAt: member.createdAt)
                    : member
            }
            grow()
        }
        for folder in pinned { pinnedRows[folder.folder] = folder.ids.flatMap { trees[$0] ?? [] } }
        recent = rest.filter { !nested.contains($0) }
        recentRows = recent.flatMap { trees[$0] ?? [] }
    }

    /// The pins of `folder` after a drag of `from` to `to`, offsets of `rows` (#9288): only a row
    /// at the top moves, before the next row at the top, and the rows under it go with it.
    public static func movedPins(_ ids: [UUID], rows: [SidebarTree.Row], from: IndexSet, to: Int) -> [UUID] {
        let moved = from.compactMap { rows.indices.contains($0) && rows[$0].depth == 0 ? rows[$0].id : nil }
        guard !moved.isEmpty else { return ids }
        let before = rows[min(to, rows.count)...].first { $0.depth == 0 && !moved.contains($0.id) }?.id
        var kept = ids.filter { !moved.contains($0) }
        let at = before.flatMap { kept.firstIndex(of: $0) } ?? kept.endIndex
        kept.insert(contentsOf: moved.filter(ids.contains), at: at)
        return kept
    }

    /// Newest first; the same time by id, so two rows never swap.
    private static func newestFirst(_ agents: [Agent], by time: KeyPath<Agent, Date>) -> [UUID] {
        agents.sorted {
            $0[keyPath: time] != $1[keyPath: time] ? $0[keyPath: time] > $1[keyPath: time]
                : $0.id.uuidString < $1.id.uuidString
        }.map(\.id)
    }
}
