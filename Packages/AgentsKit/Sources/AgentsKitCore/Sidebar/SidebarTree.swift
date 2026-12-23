import Foundation

/// One list of the sidebar with each session under the session that started it (#835): a
/// lead's lanes, a lane's helpers.
///
/// Each session sits under the nearest of its starters that the same list holds, at every
/// depth, one more indent a level up to `maxIndent` (#3553; one indent whatever the depth
/// put a lane's helper under a later lane, #495). Folded by default, the fold kept per row.
/// A folded parent's mark is the most urgent of its own and its live descendants'. A tree
/// in each list: a session is once in a list (#587, #5917), under its parent only when the
/// same list holds the parent, otherwise as a row of its own with the started-by mark.
///
/// The list stays flat, the children indented rows of it, so no row moves from one parent
/// to another in `NSOutlineView` (#237).
public enum SidebarTree {
    /// The deepest indent drawn; a row deeper still sits at this one, so the sidebar keeps
    /// its width.
    public static let maxIndent = 3

    /// What the tree needs of a session: who it is, who started it, its lead, and when it
    /// started. Not its state, title or activity, so a fold that holds only these is not
    /// drawn again when one of its sessions writes a line (#8922).
    public struct Member: Identifiable, Equatable, Sendable {
        public let id: UUID
        public let startedByAgent: UUID?
        public let parent: SessionParent?
        public let createdAt: Date

        public init(id: UUID, startedByAgent: UUID?, parent: SessionParent?, createdAt: Date) {
            self.id = id
            self.startedByAgent = startedByAgent
            self.parent = parent
            self.createdAt = createdAt
        }

        public init(_ agent: Agent) {
            self.init(id: agent.id, startedByAgent: agent.startedByAgent, parent: agent.parent,
                      createdAt: agent.createdAt)
        }
    }

    /// One row as the list draws it: the session's id and its place, never a copy of the
    /// session (#8922). The row reads its session through `AgentsModel.agent(_:)`, so a
    /// change to one session draws only its own row, and the list compares ids, not sessions.
    public struct Row: Identifiable, Equatable, Sendable {
        public let id: UUID
        /// How many parents it sits under in the list: 0 at the top.
        public let depth: Int
        /// The row it sits under in the list, nil at the top: the lead VoiceOver names (#8091).
        public let parent: UUID?
        /// How many of the list's rows sit under it: the rows its fold shows. With session
        /// parents (#7539) a lead holds rows it did not start.
        public let children: Int
        /// How many of `children` it started itself (#7980).
        public let started: Int
        /// For a parent, whether its children are shown.
        public let isUnfolded: Bool
        /// Under another row of the list.
        public var isChild: Bool { depth > 0 }
        /// How many indents in it is drawn.
        public var indent: Int { min(depth, SidebarTree.maxIndent) }
        /// Its outline level, the top 1, as VoiceOver says it (#7980): the real depth, not
        /// the indent, which stops at `maxIndent`.
        public var level: Int { depth + 1 }

        public init(id: UUID, depth: Int, children: Int, started: Int? = nil, isUnfolded: Bool,
                    parent: UUID? = nil) {
            self.id = id
            self.depth = depth
            self.parent = parent
            self.children = children
            self.started = started ?? children
            self.isUnfolded = isUnfolded
        }

        /// What its fold says to VoiceOver (#7980): "started" only when it started every
        /// row under it, so a lead that holds moved sessions does not claim them.
        public var foldLabel: String {
            let noun = children == 1 ? "session" : "sessions"
            let what = started == children ? "started \(noun)" : "\(noun) under it"
            return "\(isUnfolded ? "Hide" : "Show") \(children) \(what)"
        }

        /// The fold's tooltip, in the same words.
        public var foldHelp: String {
            if started == children {
                return isUnfolded ? "Hide the sessions it started" : "Show the \(children) sessions it started"
            }
            return isUnfolded ? "Hide the sessions under it" : "Show the \(children) sessions under it"
        }

        /// What VoiceOver says after a child's title, nil at the top (#7980, #8091): the row
        /// it sits under, named `lead` when the list holds its title, and its real level.
        public func spokenPlace(lead: String?) -> String? {
            isChild ? SessionParents.accessibilityPlace(lead: lead, level: level) : nil
        }
    }

    /// `list`, in its order, with each session taken out from where it was and put under
    /// the nearest of its starters the list also holds, oldest started first: the rows at
    /// the top, and each parent's own children. `starter` says who started a session the
    /// list does not hold, so a chain is followed through one listed elsewhere.
    ///
    /// With `followsParent` (the Mac, #7539, #8900), a session with a `parent`
    /// sits under that lead when the list holds it, and at the top otherwise or when its
    /// parent says so (spec 7535): the starter is ignored for it. Without it, the tree is the
    /// starter's only, as the Remote and the web draw it until the port (#7540).
    public static func nest(_ list: [Agent], starter: (UUID) -> UUID?,
                            followsParent: Bool = false) -> (tops: [Agent], children: [UUID: [Agent]]) {
        let (tops, children) = nest(list.map(Member.init), starter: starter, followsParent: followsParent)
        let byID = Dictionary(list.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        return (tops.compactMap { byID[$0.id] }, children.mapValues { $0.compactMap { byID[$0.id] } })
    }

    /// The same for the members of a list (#8922).
    public static func nest(_ list: [Member], starter: (UUID) -> UUID?,
                            followsParent: Bool = false) -> (tops: [Member], children: [UUID: [Member]]) {
        let listed = Dictionary(list.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        var parentOf: [UUID: UUID] = [:]
        for agent in list {
            if followsParent, let parent = agent.parent {
                if let id = parent.id, id != agent.id, listed[id] != nil { parentOf[agent.id] = id }
                continue
            }
            var parent: UUID?
            var seen: Set<UUID> = [agent.id]
            var next = agent.startedByAgent
            while let id = next {
                // A chain that comes back on itself is no chain: the session stands alone.
                guard seen.insert(id).inserted else { parent = nil; break }
                if parent == nil, listed[id] != nil { parent = id }
                next = listed[id]?.startedByAgent ?? starter(id)
            }
            if let parent { parentOf[agent.id] = parent }
        }
        // A parent and a starter can make a loop the daemon never made (an old cache): each
        // session in one stands alone, as a starter's loop does.
        if followsParent {
            for agent in list where parentOf[agent.id] != nil {
                var seen: Set<UUID> = [agent.id]
                var next = parentOf[agent.id]
                while let id = next {
                    if id == agent.id { parentOf[agent.id] = nil; break }
                    guard seen.insert(id).inserted else { break }
                    next = parentOf[id]
                }
            }
        }
        var children: [UUID: [Member]] = [:]
        for agent in list {
            if let parent = parentOf[agent.id] { children[parent, default: []].append(agent) }
        }
        for key in children.keys { children[key]?.sort { $0.createdAt < $1.createdAt } }
        return (list.filter { parentOf[$0.id] == nil }, children)
    }

    /// The rows to draw: each parent, then, while it is unfolded, each of its children with
    /// that child's own rows under it.
    public static func rows(_ list: [Agent], starter: (UUID) -> UUID?, isOpen: (UUID) -> Bool,
                            followsParent: Bool = false) -> [Row] {
        rows(list.map(Member.init), starter: starter, isOpen: isOpen, followsParent: followsParent)
    }

    /// The same for the members of a list (#8922).
    public static func rows(_ list: [Member], starter: (UUID) -> UUID?, isOpen: (UUID) -> Bool,
                            followsParent: Bool = false) -> [Row] {
        let (tops, children) = nest(list, starter: starter, followsParent: followsParent)
        func rows(of agent: Member, depth: Int, parent: UUID?) -> [Row] {
            let own = children[agent.id] ?? []
            let open = !own.isEmpty && isOpen(agent.id)
            let row = Row(id: agent.id, depth: depth, children: own.count,
                          started: own.count(where: { $0.startedByAgent == agent.id }), isUnfolded: open,
                          parent: parent)
            guard open else { return [row] }
            return [row] + own.flatMap { rows(of: $0, depth: depth + 1, parent: agent.id) }
        }
        return tops.flatMap { rows(of: $0, depth: 0, parent: nil) }
    }

    /// The rows of a list as the model holds it.
    @MainActor
    public static func rows(_ list: [Agent], in work: AgentsModel, folds: SidebarFolds,
                            followsParent: Bool = false) -> [Row] {
        rows(list.map(Member.init), in: work, folds: folds, followsParent: followsParent)
    }

    /// The same for the members of a list (#8922).
    @MainActor
    public static func rows(_ list: [Member], in work: AgentsModel, folds: SidebarFolds,
                            followsParent: Bool = false) -> [Row] {
        rows(list, starter: { work.starter(of: $0) }, isOpen: { folds.isOpen(session: $0) },
             followsParent: followsParent)
    }

    /// The session whose mark a folded parent shows (#835): the most urgent of the parent
    /// and its live descendants — needs you, asks to be archived, working, waiting, unread,
    /// paused, done — the parent on a tie.
    @MainActor
    public static func markAgent(of parent: Agent, in work: AgentsModel) -> Agent {
        var shown = parent
        var rank = urgency(of: parent, in: work.group(of: parent))
        for child in work.liveDescendants(of: parent.id) {
            let own = urgency(of: child, in: work.group(of: child))
            if own < rank { (shown, rank) = (child, own) }
        }
        return shown
    }

    /// How urgent a session's mark is, the most urgent lowest: the order of the marks.
    public static func urgency(of agent: Agent, in group: AgentGroup) -> Int {
        switch group {
        case .needsAttention, .blocked: 0
        case _ where agent.asksToArchive: 1
        case .running: 2
        case .waiting: 3
        case .finished where agent.showsUnread: 4
        case .stopped: 5
        case .finished: 6
        case .archived: 7
        }
    }
}
