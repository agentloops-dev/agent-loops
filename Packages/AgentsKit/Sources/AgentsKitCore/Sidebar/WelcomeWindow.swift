import Foundation

/// Welcome to Dragon Rider, the no-project window (#8733, epic #8728), behind `project-windows`:
/// recent projects, the ways to start one, and only the machine and account cards. No rail and
/// no sessions. It shows at start-up with nothing to restore, on the first run, from ⇧⌘1, and
/// from a machine's or an account's notification when there is no project window yet. It
/// closes itself when a project window opens (`docs/reference/design-system.md`, Windows).
public enum WelcomeWindow {
    /// Window ▸ Welcome to Dragon Rider (⇧⌘1).
    public static let menuItem = "Welcome to Dragon Rider"
    /// The window's title.
    public static let title = "Dragon Rider"
    /// Its size: 860 wide, fixed, and 560 tall at least.
    public static let width: Double = 860
    public static let height: Double = 560

    /// Under the name: what to do here.
    public static func subtitle(hasProjects: Bool) -> String {
        hasProjects ? "Open a project to see its sessions." : "Add a folder to make your first project."
    }

    public static let openProject = "Open Project…"
    public static let newProject = "New Project…"
    public static let cloneProject = "Clone from Git URL…"
    public static let recent = "Recent"
    public static let search = "Search projects"
    public static let needsYou = "Needs you"
    /// The Needs you group with no card: it keeps its place.
    public static let nothingWaits = "Nothing needs you now."
    /// The list on the first run.
    public static let noProjects = "No projects yet"
    public static let noProjectsDetail = "Projects you open show here."
    /// The list's search with no match.
    public static func noMatch(_ query: String) -> String { "No project matches “\(query)”." }
    public static let settings = "Settings…"

    /// The help tag of a menu item that needs a project window in front, while none is
    /// (closing the last window, #8733).
    public static let openProjectFirst = "Open a project first"

    /// One recent project: a two-line row (#8583), its name, then how many folders and on
    /// which machines, and when it was last active.
    public struct Row: Identifiable, Equatable, Sendable {
        public let key: ProjectWindowKey
        public let title: String
        /// "3 folders · This Mac, build-01".
        public let detail: String
        public let lastActive: Date
        /// The machine named when every machine of the project is offline; else nil.
        public let offline: String?

        public var id: ProjectWindowKey { key }
    }

    /// The projects, the last active first. `groups` is the sidebar's (`SidebarProjects`).
    public static func rows(_ groups: [SidebarProjects.Group], projectName: (String?) -> String?,
                            hostLabel: (MachineRef) -> String, isOffline: (MachineRef) -> Bool) -> [Row] {
        groups.map { group in
            let folders = group.folders
            var machines: [MachineRef] = []
            for folder in folders where !machines.contains(folder.host) { machines.append(folder.host) }
            let offline = machines.allSatisfy(isOffline) ? machines.first.map(hostLabel) : nil
            return Row(key: ProjectWindowKey(group.main),
                       title: SidebarProjects.label(group, projectName: projectName(group.main.project), hostLabel: hostLabel),
                       detail: detail(folders: folders.count, machines: machines.map(hostLabel)),
                       lastActive: folders.map(\.lastActivityAt).max() ?? .distantPast,
                       offline: offline)
        }
        .sorted { $0.lastActive != $1.lastActive ? $0.lastActive > $1.lastActive : $0.title < $1.title }
    }

    /// "1 folder · This Mac", "3 folders · This Mac, build-01, build-02".
    public static func detail(folders: Int, machines: [String]) -> String {
        let count = folders == 1 ? "1 folder" : "\(folders) folders"
        return machines.isEmpty ? count : "\(count) · \(machines.joined(separator: ", "))"
    }

    /// The rows whose name or machines hold every word of `query`.
    public static func filter(_ rows: [Row], query: String) -> [Row] {
        let words = query.lowercased().split(whereSeparator: \.isWhitespace)
        guard !words.isEmpty else { return rows }
        return rows.filter { row in
            let text = "\(row.title) \(row.detail)".lowercased()
            return words.allSatisfy { text.contains($0) }
        }
    }

    /// What the window shows (#8589's states): the first load, the first run with no
    /// project, or the list. A failed read keeps the last list under the control plane's
    /// banner, which the window draws above every state.
    public enum State: Equatable, Sendable {
        case loading, firstRun, loaded
    }

    public static func state(foldersLoaded: Bool, rows: Int) -> State {
        guard foldersLoaded else { return .loading }
        return rows == 0 ? .firstRun : .loaded
    }

    /// Whether the window closes itself: a project window opened while it is open.
    public static func closes(projectWindowsBefore: Int, after: Int) -> Bool { after > projectWindowsBefore }

    /// What a Dock click with no window opens (closing the last window, #8733): the last-used
    /// project's window while that project is still known, else this window.
    public enum Reopen: Equatable, Sendable {
        case project(ProjectWindowKey)
        case welcome
    }

    public static func reopen(last: ProjectWindowKey?, known: [ProjectWindowKey]) -> Reopen {
        guard let last, known.contains(last) else { return .welcome }
        return .project(last)
    }
}
