import Foundation

/// What one smart group draws of its sessions (#8991): whether it is drawn, its count and
/// the places of its sessions, worked out at once. A window that is not in front takes it
/// through its `SessionPace`, so a session that starts and moves through its states and
/// groups (Working, Unread, Needs You) is one update of its list, not one for each change.
/// The window in front reads the model, as before.
public struct SidebarSmartList: Equatable, Sendable {
    /// It has something to list (`SidebarSmartRow.isShown`).
    public let waits: Bool
    /// It has something to list, or it keeps the session opened from it.
    public let isShown: Bool
    /// Its heading's count, the cards' asks left out.
    public let count: Int
    /// Its sessions as the tree needs them, newest started first; none while folded.
    public let members: [SidebarTree.Member]

    public init(waits: Bool, isShown: Bool, count: Int, members: [SidebarTree.Member]) {
        self.waits = waits
        self.isShown = isShown
        self.count = count
        self.members = members
    }

    /// `row` across `folders` as `work` holds it now. `kept` is the session Unread (or For
    /// Review) keeps while it is open (`SidebarSmartRow.keptInUnread`).
    @MainActor
    public init(_ row: SidebarSmartRow, in work: AgentsModel, folders: [FolderKey], query: String = "",
                on: Set<SidebarSmartRow> = SidebarSmartRow.all, isOpen: Bool, kept: Agent?) {
        waits = row.isShown(in: work, folders: folders, query: query, on: on)
        isShown = waits || kept != nil
        count = row.count(in: work, folders: folders, on: on)
        guard isOpen, row != .pinned else {
            members = []
            return
        }
        members = Self.shown(row.agents(in: work, folders: folders, query: query, on: on), keeping: kept)
            .map(SidebarTree.Member.init)
    }

    /// What the group lists: the kept session in its place by start, when the list has
    /// left it out (its count has already dropped).
    public static func shown(_ agents: [Agent], keeping kept: Agent?) -> [Agent] {
        guard let kept, !agents.contains(where: { $0.id == kept.id }) else { return agents }
        var agents = agents
        let at = agents.firstIndex { $0.createdAt < kept.createdAt } ?? agents.endIndex
        agents.insert(kept, at: at)
        return agents
    }
}
