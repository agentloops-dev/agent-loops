import Foundation

/// The menu bar's project items and the Dock's badge (#8734, #10019).
public enum ProjectMenus {
    /// File ▸ New Project…: a folder makes a project.
    public static let newProject = ProjectWords.newProject
    /// Dragon Rider ▸ Add Machine…: Settings ▸ Machines.
    public static let addMachine = "Add Machine…"
    /// The help tag of an item that needs a project, with none yet (#8733).
    public static let addProjectFirst = "Add a project first"

    /// The Dock badge: each card once, over every project; nothing at zero.
    public static func badge(_ count: Int) -> String? { count > 0 ? "\(count)" : nil }
}
