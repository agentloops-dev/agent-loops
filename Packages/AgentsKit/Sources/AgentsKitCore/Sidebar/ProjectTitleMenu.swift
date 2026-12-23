import Foundation

/// The project title menu on the Remote (#9241, #10258): the project in view above each section's
/// large title, as a menu of the projects to pick from, then Project Settings… and, on an iPad, Open
/// in New Window. It has no All Projects: the filter always names one project (#10223).
public enum ProjectTitleMenu {
    /// The heading over the projects in the menu.
    public static let heading = ProjectPick.label
    public static let projectSettings = "Project Settings…"
    public static let projectSettingsIcon = "gearshape"
    public static let openInNewWindow = "Open in New Window"
    public static let openInNewWindowIcon = "macwindow.badge.plus"
    /// What VoiceOver says the menu does.
    public static let hint = "Shows the projects to pick from and Project Settings"

    /// What VoiceOver reads for the menu: "Project: Harbor".
    public static func label(project: String) -> String { "\(heading): \(project)" }

    /// The empty state: no folder on any machine yet.
    public static let noProjects = "No projects"
    public static let noProjectsLine = "Add a folder on a machine to start a project."
}
