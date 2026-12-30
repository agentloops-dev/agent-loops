import Foundation

public extension DaemonAPI {
    /// `merges/changed` (#9493, #10724): a PR the person's agents worked on merged, so a report
    /// page (Velocity, Cycle time) reads again.
    struct MergesChanged: Codable, Sendable, Hashable {
        /// The PR that merged.
        public var changedBy: LineageNode
        /// The projects whose folders on the host have its repo. Nil from a host that does not say.
        public var projects: [String]?

        public init(changedBy: LineageNode, projects: [String]? = nil) {
            self.changedBy = changedBy
            self.projects = projects
        }
    }
}

/// The merges heard on `merges/changed` since the app connected (#9493), so a project's
/// window reads its reports again only for its own merges, not for every merge on the host.
public struct MergeCount: Sendable, Equatable {
    /// Every merge heard.
    public private(set) var all = 0
    /// The merges each project's repos had.
    public private(set) var byProject: [String: Int] = [:]
    /// The merges from a host that does not say the projects: each project counts them.
    public private(set) var unscoped = 0

    public init() {}

    /// The count that moves a window's reports: its project's, or every merge for a window
    /// with no project (the host answers it for every repo).
    public func of(project: String?) -> Int {
        guard let project else { return all }
        return byProject[project, default: 0] + unscoped
    }

    /// Counts a `merges/changed`.
    public mutating func heard(_ merge: DaemonAPI.MergesChanged) {
        all += 1
        guard let projects = merge.projects else {
            unscoped += 1
            return
        }
        for project in Set(projects) { byProject[project, default: 0] += 1 }
    }
}
