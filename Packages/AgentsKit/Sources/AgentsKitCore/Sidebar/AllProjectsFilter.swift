import Foundation

/// The project filter in the new main window's toolbar (#10009, epic #10005): one pop-up
/// shared by every page. Nil is All projects.
public enum AllProjectsFilter {
    /// The words for All projects, the default choice.
    public static let allProjects = "All projects"

    /// One choice of the project filter: All projects, or a project's window key.
    public struct Choice: Identifiable, Equatable, Sendable {
        /// Nil for All projects.
        public let key: ProjectWindowKey?
        public let name: String

        public var id: String { key?.stored ?? "" }
    }

    /// All projects, then each project in the sidebar's order. `name` gives a project's name,
    /// or nil when no name is known; the group's main folder's name is used then.
    public static func choices(_ groups: [SidebarProjects.Group],
                               name: (SidebarProjects.Group) -> String?) -> [Choice] {
        [Choice(key: nil, name: allProjects)]
            + groups.map { Choice(key: ProjectWindowKey($0.main), name: name($0) ?? $0.main.name) }
    }

    /// The project the filter shows: nil for All projects, or when the picked project has no
    /// folder any more.
    public static func active(_ filter: ProjectWindowKey?,
                              in groups: [SidebarProjects.Group]) -> ProjectWindowKey? {
        guard let filter, filter.group(in: groups) != nil else { return nil }
        return filter
    }

    /// Whether a machine's page belongs under the filter: every machine with All projects,
    /// else only a machine that holds a folder of the filtered project.
    public static func includes(_ host: MachineRef, filter: ProjectWindowKey?,
                                in groups: [SidebarProjects.Group]) -> Bool {
        guard let filter else { return true }
        guard let group = filter.group(in: groups) else { return false }
        return group.folders.contains { $0.key.host == host }
    }
}
