import Foundation

/// The menu bar, the Window menu and the Dock with one main window per project (#8734, epic
/// #8728, behind `project-windows`; `docs/reference/design-system.md`, "Menu bar, Window menu
/// and Dock").
public enum ProjectMenus {
    /// File ▸ New Project…: a folder makes a project.
    public static let newProject = ProjectWords.newProject
    /// Dragon Rider ▸ Add Machine…: Settings ▸ Machines.
    public static let addMachine = "Add Machine…"
    /// The Dock menu's New Session, in the last-used project.
    public static let newSession = "New Session"
    /// New Session's help tag with no project to start it in.
    public static let newSessionNeedsProject = WelcomeWindow.openProjectFirst

    /// A project window's item in the Window menu: "project — section · page", as its title
    /// bar says it. With no subtitle, the project alone.
    public static func windowItem(title: String, subtitle: String) -> String {
        let subtitle = subtitle.trimmingCharacters(in: .whitespaces)
        return subtitle.isEmpty ? title : "\(title) — \(subtitle)"
    }

    /// The Dock badge: each card once, over every project; nothing at zero.
    public static func badge(_ count: Int) -> String? { count > 0 ? "\(count)" : nil }

    /// One item of the Dock menu.
    public enum DockItem: Equatable, Sendable {
        /// A project window that is open: it comes to the front.
        case window(ProjectWindowKey, name: String)
        case separator
        /// New Session in the last-used project; nil when there is none, and it is off.
        case newSession(ProjectWindowKey?)
        case openProject
        /// Open Recent, with its projects (the File menu's).
        case openRecent([OpenProjectList.Row])
    }

    /// The Dock menu: the project windows by name, then New Session in the last-used project,
    /// Open Project… and Open Recent. `lastUsed` counts only while its project is still known.
    public static func dock(_ lists: OpenProjectList.Lists, lastUsed: ProjectWindowKey?) -> [DockItem] {
        var items: [DockItem] = lists.open.map { .window($0.key, name: $0.name) }
        if !items.isEmpty { items.append(.separator) }
        let usable = lastUsed.flatMap { key in lists.all.first { $0.key == key && $0.canOpen }?.key }
        items.append(.newSession(usable))
        items.append(.openProject)
        items.append(.openRecent(OpenProjectList.recentMenu(lists)))
        return items
    }
}
