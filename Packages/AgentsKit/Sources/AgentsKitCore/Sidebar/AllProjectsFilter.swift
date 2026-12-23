import Foundation

/// The project filter in the new main window's toolbar (#10009, epic #10005): one pop-up shared by
/// every page. It always names one project (#10223): it has no All projects.
public enum AllProjectsFilter {
    /// One choice of the project filter: a project's window key and its name.
    public struct Choice: Identifiable, Equatable, Sendable {
        public let key: ProjectWindowKey
        public let name: String

        public var id: String { key.stored }
    }

    /// Each project in the sidebar's order. `name` gives a project's name, or nil when no name is
    /// known; the group's main folder's name is used then.
    public static func choices(_ groups: [SidebarProjects.Group],
                               name: (SidebarProjects.Group) -> String?) -> [Choice] {
        groups.map { Choice(key: ProjectWindowKey($0.main), name: name($0) ?? $0.main.name) }
    }

    /// The filter menu's item that opens a project's own window (#10010): "Open Harbor in a
    /// Project Window".
    public static func openProjectWindow(_ name: String) -> String { "Open \(name) in a Project Window" }

    /// The groups a window shows: every group in the main window, only the locked project's in a
    /// project window (#10010), so its Pinned and Recent are that project's only. None when the
    /// locked project has no folder any more.
    public static func groups(_ groups: [SidebarProjects.Group],
                              locked: ProjectWindowKey?) -> [SidebarProjects.Group] {
        guard let locked else { return groups }
        return locked.group(in: groups).map { [$0] } ?? []
    }

    /// The project the filter names (#10223): the picked one while its project has a folder; else the
    /// project of the newest session (`newest`, its folder); else the first project by name. Nil only
    /// with no project at all. `newest` is lazy: it runs only when the filter is unset or its project
    /// has gone, because the caller builds the whole session list to answer it (#10267).
    public static func active(_ filter: ProjectWindowKey?, in groups: [SidebarProjects.Group],
                              newest: @autoclosure () -> FolderKey? = nil,
                              name: (SidebarProjects.Group) -> String?) -> ProjectWindowKey? {
        if let filter, filter.group(in: groups) != nil { return filter }
        if let newest = newest(), let group = groups.first(where: { $0.folders.contains { $0.key == newest } }) {
            return ProjectWindowKey(group.main)
        }
        return groups.min {
            let (a, b) = (name($0) ?? $0.main.name, name($1) ?? $1.main.name)
            return a.localizedStandardCompare(b) == .orderedAscending
        }.map { ProjectWindowKey($0.main) }
    }

    /// Whether a machine's page belongs under the filter: only a machine that holds a folder of the
    /// filtered project. With no project named (none exists), every machine.
    public static func includes(_ host: MachineRef, filter: ProjectWindowKey?,
                                in groups: [SidebarProjects.Group]) -> Bool {
        guard let filter else { return true }
        guard let group = filter.group(in: groups) else { return false }
        return group.folders.contains { $0.key.host == host }
    }
}
