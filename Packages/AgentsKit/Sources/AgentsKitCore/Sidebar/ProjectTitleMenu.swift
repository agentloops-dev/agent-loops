import Foundation

/// The project title menu on the Remote (#9241, gates #9124 and #9126): the project in view
/// above each section's large title, as a menu of the projects to pick from, then All Projects,
/// Project Settings… and, on an iPad, Open in New Window. All Projects opens the view with no
/// project (#9092): Projects, Machines and Status for the whole app, which a new pairing also
/// shows before a project is picked. The Mac has a Welcome window.
public enum ProjectTitleMenu {
    /// The heading over the projects in the menu.
    public static let heading = ProjectPick.label
    public static let allProjects = "All Projects"
    public static let allProjectsIcon = "square.grid.2x2"
    public static let projectSettings = "Project Settings…"
    public static let projectSettingsIcon = "gearshape"
    public static let openInNewWindow = "Open in New Window"
    public static let openInNewWindowIcon = "macwindow.badge.plus"
    /// What VoiceOver says the menu does.
    public static let hint = "Shows the projects to pick from, All Projects and Project Settings"

    /// What VoiceOver reads for the menu: "Project: Harbor".
    public static func label(project: String) -> String { "\(heading): \(project)" }

    /// Whether the view with no project shows: when the person asked for it (All Projects), or
    /// when a paired device has more than one project and none is picked yet, as after a new
    /// pairing. With one project, that one shows; with none yet, the list waits for folders.
    public static func showsNoProject(asked: Bool, paired: Bool, picked: ProjectWindowKey?,
                                      groups: [SidebarProjects.Group]) -> Bool {
        guard paired else { return false }
        if asked { return true }
        guard groups.count > 1 else { return false }
        return picked?.group(in: groups) == nil
    }

    // MARK: The view with no project

    /// The sections available before a project is picked.
    public enum Section: String, CaseIterable, Hashable, Sendable {
        case projects = "Projects"
        case machines = "Machines"
        case status = "Status"

        public var icon: String {
            WelcomeRail.Section(rawValue: rawValue)?.icon ?? "folder"
        }
    }

    /// The title over the projects' list, and the line above it in place of a project.
    public static let noProjectTitle = "All projects"

    /// A project's row's second line: what waits and works, then its machines.
    /// "1 waiting · 2 working · 3 machines", or "No sessions · 1 machine".
    public static func projectDetail(working: Int, waiting: Int, machines: Int) -> String {
        let activity = [waiting > 0 ? "\(waiting) waiting" : nil, working > 0 ? "\(working) working" : nil]
            .compactMap(\.self)
        return ((activity.isEmpty ? ["No sessions"] : activity) + [machineCount(machines)]).joined(separator: " · ")
    }

    /// The line under the projects: "4 projects · 5 machines".
    public static func footer(projects: Int, machines: Int) -> String {
        "\(projects) project\(projects == 1 ? "" : "s") · \(machineCount(machines))"
    }

    private static func machineCount(_ count: Int) -> String { "\(count) machine\(count == 1 ? "" : "s")" }

    /// The projects whose name has every word of `query`, in their order; all with no query.
    public static func filter<Row>(_ rows: [Row], query: String, name: (Row) -> String) -> [Row] {
        let words = query.lowercased().split(whereSeparator: \.isWhitespace)
        guard !words.isEmpty else { return rows }
        return rows.filter { row in
            let lowered = name(row).lowercased()
            return words.allSatisfy { lowered.contains($0) }
        }
    }

    public static let searchPrompt = "Search in Projects"
    /// The empty state: no folder on any machine yet.
    public static let noProjects = "No projects"
    public static let noProjectsLine = "Add a folder on a machine to start a project."
    /// While the folders are read for the first time.
    public static let reading = "Reading the projects of your machines…"
    public static func noMatch(_ query: String) -> String { "No project matches “\(query)”" }
}
