import Foundation

/// The sidebar of Window ▸ New Main Window (#10006, epic #10005): one list for every project.
/// It has + New session, Search, Pinned and Recent. Recent holds the sessions of every
/// project, newest first. A row is a dot and the title (#9832); its project is in the help tag.
public enum AllProjectsSidebar {
    /// The menu item that opens the window (Window ▸ New Main Window).
    public static let menuItem = "New Main Window"
    /// The menu item that brings the main window forward, or opens one (Window ▸ Main Window,
    /// #10010): the way back from a project window.
    public static let mainWindowItem = "Main Window"
    /// The first row of the sidebar: it opens New Session's form.
    public static let newSession = "New session"
    /// The row under New session that opens the command menu, ⌘K (#10463).
    public static let search = "Search"
    /// The detail with no session picked.
    public static let pickSession = "Pick a session"
    public static let pickSessionNote = "Pick a session in Pinned or Recent, or press New session."

    /// Every folder of every project, in the projects' order, each project's main folder first.
    public static func folders(_ groups: [SidebarProjects.Group]) -> [FolderKey] {
        var seen = Set<FolderKey>()
        return groups.flatMap { $0.folders.map(\.key) }.filter { seen.insert($0).inserted }
    }

    /// Each folder's project name, which a row's help tag says. `name` gives a project's name,
    /// or nil when no name is known; the group's main folder's name is used then.
    public static func labels(_ groups: [SidebarProjects.Group],
                              name: (SidebarProjects.Group) -> String?) -> [FolderKey: String] {
        var labels: [FolderKey: String] = [:]
        for group in groups {
            let label = name(group) ?? group.main.name
            for folder in group.folders where labels[folder.key] == nil {
                labels[folder.key] = label
            }
        }
        return labels
    }

    /// The project New session starts in: the picked session's, else the project filter's,
    /// else the newest session's, else the first project's. Nil with no project.
    public static func newSessionProject(picked: FolderKey?, filter: ProjectWindowKey?,
                                         newest: FolderKey?,
                                         groups: [SidebarProjects.Group]) -> ProjectWindowKey? {
        func project(of key: FolderKey) -> ProjectWindowKey? {
            groups.first { $0.folders.contains { $0.key == key } }.map { ProjectWindowKey($0.main) }
        }
        if let picked, let project = project(of: picked) { return project }
        if let filter, filter.group(in: groups) != nil { return filter }
        if let newest, let project = project(of: newest) { return project }
        return groups.first.map { ProjectWindowKey($0.main) }
    }
}
