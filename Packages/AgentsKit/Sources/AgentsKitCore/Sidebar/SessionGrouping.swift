import Foundation
import Observation

/// How a list of sessions is grouped (#10374): None, Project, Machine or State. Worked out
/// from the row data a client already has, so the Remote (#10376) and the web (#10375) can
/// take the same rule. Not a wire type.
public enum SessionGrouping: String, CaseIterable, Sendable, Identifiable {
    case none, project, machine, state

    public var id: String { rawValue }

    /// The menu's words.
    public var title: String {
        switch self {
        case .none: "None"
        case .project: "Project"
        case .machine: "Machine"
        case .state: "State"
        }
    }

    public static let menuTitle = "Group by"

    /// The groups of State, in this order.
    public enum StateGroup: Int, CaseIterable, Sendable {
        case needsYou, working, waiting, done, failed

        public var title: String {
            switch self {
            case .needsYou: "Needs you"
            case .working: "Working"
            case .waiting: "Waiting"
            case .done: "Done"
            case .failed: "Failed"
            }
        }

        /// A session waiting for its place is Waiting; one that ended for a crash or a limit is
        /// Failed (the design system's rule, #8618); any other that ended is Done.
        public init(_ agent: Agent) {
            switch agent.state {
            case .waitingOnUser: self = .needsYou
            case .starting, .running: self = .working
            case .queued: self = .waiting
            case .finished, .archived: self = .done
            case .stopped: self = TurnFoot.isFailure(agent.endedReason) ? .failed : .done
            }
        }
    }

    /// One group: a header with its name and count, and the rows under it.
    public struct Group: Equatable, Identifiable, Sendable {
        public let id: String
        public let title: String
        /// Every session of the group, each top with its tree, in the list's order.
        public let rows: [SidebarTree.Row]
        /// How many sessions: the tops and the sessions nested under them.
        public var count: Int { rows.count }
    }

    /// `rows` (tops with their trees, as `SessionsRailList` leaves them) in groups. A top and
    /// its tree stay together, in the group of the top. With `.none` there is no group.
    /// Groups are sorted by name, State in its fixed order; the rows keep their order. One pass
    /// over the rows, so it does not slow a long list.
    public static func groups(_ rows: [SidebarTree.Row], by grouping: SessionGrouping,
                              agent: (UUID) -> Agent?, project: (Agent) -> String,
                              machine: (Agent) -> String) -> [Group] {
        guard grouping != .none else { return [] }
        var order: [String] = []
        var titles: [String: String] = [:]
        var sorts: [String: Int] = [:]
        var held: [String: [SidebarTree.Row]] = [:]
        var current: String?
        for row in rows {
            if row.depth == 0 {
                let id: String
                if let found = agent(row.id) {
                    switch grouping {
                    case .none: id = ""
                    case .project: id = project(found)
                    case .machine: id = machine(found)
                    case .state:
                        let state = StateGroup(found)
                        id = state.title
                        sorts[id] = state.rawValue
                    }
                } else {
                    id = ""
                }
                if titles[id] == nil {
                    order.append(id)
                    titles[id] = id
                }
                current = id
            }
            if let current { held[current, default: []].append(row) }
        }
        let sorted = grouping == .state
            ? order.sorted { (sorts[$0] ?? .max) < (sorts[$1] ?? .max) }
            : order.sorted { $0.localizedStandardCompare($1) == .orderedAscending }
        return sorted.map { Group(id: $0, title: $0, rows: held[$0] ?? []) }
    }
}

/// The grouping a list keeps, and the groups folded, across launches (#10374). One per client,
/// not per window: it is kept in the client's own defaults.
@MainActor
@Observable
public final class SessionGroupingStore {
    /// The grouping of the sidebar's lists. None until chosen.
    public var grouping: SessionGrouping {
        didSet {
            guard grouping != oldValue else { return }
            defaults.set(grouping.rawValue, forKey: groupingKey) // store-bounds: kind=key-value; count=1; age=until-deleted; action=replace; record=8B; applied=on write
        }
    }

    /// The groups that are folded, as `grouping/name`: kept apart per grouping, so a fold of a
    /// project is not a fold of a machine of the same name.
    public private(set) var folded: Set<String>
    @ObservationIgnored private let defaults: UserDefaults
    @ObservationIgnored private let groupingKey: String
    @ObservationIgnored private let foldedKey: String

    public init(defaults: UserDefaults = .standard, scope: String = "") {
        self.defaults = defaults
        groupingKey = "sessions.groupBy" + scope
        foldedKey = "sessions.groupFolded" + scope
        grouping = defaults.string(forKey: groupingKey).flatMap(SessionGrouping.init(rawValue:)) ?? .none
        folded = Set(KeyValueBounds.folds.kept(defaults.stringArray(forKey: foldedKey) ?? []))
    }

    private func name(_ group: String) -> String { "\(grouping.rawValue)/\(group)" }

    /// Groups start open (a group is folded only when the person folds it).
    public func isOpen(_ group: String) -> Bool { !folded.contains(name(group)) }

    public func set(_ group: String, open isOpen: Bool) {
        let name = name(group)
        guard folded.contains(name) == isOpen else { return }
        if isOpen {
            folded.remove(name)
        } else if folded.count < KeyValueBounds.folds.count, name.utf8.count <= KeyValueBounds.folds.bytes {
            folded.insert(name)
        } else {
            return
        }
        // store-bounds: kind=key-value; count=1000; age=until-deleted; action=refuse; record=2KiB; applied=on write
        defaults.putEntry(folded.sorted(), forKey: foldedKey, most: KeyValueBounds.folds.total)
    }
}
