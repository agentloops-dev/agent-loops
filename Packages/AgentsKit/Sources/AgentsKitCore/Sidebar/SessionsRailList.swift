import Foundation

/// The rail's Sessions list (#9131, epic #8559): one flat list with no groups. The sessions
/// that need you first (#9214), newest last activity first, pinned or not; then the pinned
/// sessions, each folder's in their pin order; then every other live session of the project's
/// folders by creation time, newest first (#9217), so a row does not move when its session
/// writes a line. While searching, the
/// archived sessions that match come last, newest first. No smart groups, no folder groups and
/// no page rows: the Needs you cards over it are the window's, not this list's.
///
/// A tree in it (#9288), as `SidebarTree` draws one with session parents (#7540): a session
/// whose lead the list holds is under that lead, at every depth, oldest started first, with the
/// lead's fold. The order above is for the rows at the top. A session under a lead that needs
/// you, or is pinned, also has a row of its own in that band, with no tree under it, unless it
/// is under a row of that band already.
///
/// With quiet rows (#9968, flag `dot-rows`), `waitsFirst` is false: there is no band for the
/// sessions that need you. A pinned one is in its pins and every other one is in `recent`, so
/// the list has two groups, Pinned and Recent, and each session is in it once. A lead always
/// shows the sessions under it there (#9980): no fold, so a fold kept from before cannot hide one.
///
/// Worked out here, not in the view, so the Remote (#9120) can take the same rule.
@MainActor
public struct SessionsRailList: Equatable {
    /// What a quiet Sessions list says with no session (#9835, flag `dot-rows`).
    public static let emptyWords = "No sessions yet. Press + to start one."
    /// The two groups of quiet rows (#9968, #9838).
    public static let pinnedTitle = "Pinned"
    public static let recentTitle = "Recent"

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
    /// Every other live session at the top of the tree, newest created first (#9217): a line it
    /// writes does not move it. A session under a listed lead is in its lead's rows, not here.
    public private(set) var recent: [UUID] = []
    /// The rows to draw for `waiting`: each with its tree under it when it is at the top.
    public private(set) var waitingRows: [SidebarTree.Row] = []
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
    public var isEmpty: Bool { waiting.isEmpty && pinned.isEmpty && recent.isEmpty && archived.isEmpty }
    /// How many sessions it lists, each once.
    public private(set) var count = 0

    /// The list for `folders`, in the project's order. `labels` are the folders' names, which
    /// a search also matches (as a folder's group did); a folder with none goes by its path.
    /// `isOpen` says whether a lead's fold shows the sessions under it (`SidebarFolds`).
    /// `made` are folds a caller has already made for the same words, open (#9327): one that
    /// is there is taken, not made again; one for other words is not.
    /// `waitsFirst`: the sessions that need you are a band at the top (#9214); false for the
    /// two groups of quiet rows (#9968), where every lead is open and `isOpen` is not read (#9980).
    public init(_ folders: [FolderKey], labels: [FolderKey: String] = [:], in work: AgentsModel, query: String = "",
                made: [SidebarFolderFold] = [], waitsFirst: Bool = true, isOpen: (UUID) -> Bool = { _ in false }) {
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
            guard waitsFirst else { continue }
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
        var listed = (waiting + pinned.flatMap(\.ids) + rest).compactMap { byID[$0] }.map(SidebarTree.Member.init)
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
            for row in SidebarTree.rows(listed, starter: starter, isOpen: { !waitsFirst || isOpen($0) },
                                        followsParent: true) {
                if row.depth == 0 { top = row.id }
                if let top { trees[top, default: []].append(row) }
            }
        }
        grow()
        // Quiet rows (#9980): a pinned session under a lead that is not pinned is a top of Pinned
        // with its own tree, and not under its lead in Recent, so it is listed once.
        if !waitsFirst {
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
        }
        /// A band's rows: a top with its tree; a session under a lead outside the band, alone.
        func band(_ ids: [UUID], within: [UUID]) -> [SidebarTree.Row] {
            let inBand = under(within.filter { !nested.contains($0) })
            return ids.flatMap { id -> [SidebarTree.Row] in
                if !nested.contains(id) { return trees[id] ?? [] }
                return inBand.contains(id) ? [] : [SidebarTree.Row(id: id, depth: 0, children: 0, isUnfolded: false)]
            }
        }
        waitingRows = band(waiting, within: waiting)
        for folder in pinned { pinnedRows[folder.folder] = band(folder.ids, within: pins) }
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
