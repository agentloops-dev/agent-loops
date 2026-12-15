import Foundation

/// The words of Folder Settings (⌃⌥⌘,) on the approved design (#8754, epic #8750; the #8585
/// spec, section 7): the title, the General rows, the
/// banners of an offline machine and a missing folder, and Move….
public enum FolderSettingsWords {
    /// The sheet's title: the folder first, so a person with several folders knows which one
    /// changes ("shop-api · General").
    public static func title(folder: String, pane: String) -> String { "\(folder) · \(pane)" }

    /// The General pane's section.
    public static let folderSection = "Folder"
    public static let name = "Name"
    public static let place = "Place"
    public static let project = "Project"
    public static let cost = "Cost since it was added"
    public static let archiveSection = "Archive"
    public static let archiveRow = "Put this folder away"
    public static let archiveHelp = "Its sessions are kept; unarchive it from Archived in the sidebar."
    /// Export and Import, in Folder Settings since the rail's list has no folder groups (#9131).
    public static let sessionsRow = "Sessions"
    public static let sessionsHelp = "Export this folder's sessions as a file, or bring an export back here."
    public static let exportSessions = "Export Sessions…"
    public static let importSessions = "Import Sessions…"

    /// The Place row's help line: "On build-01 · Online".
    public static func placeHelp(machine: String, offline: Bool) -> String {
        "On \(machine) · \(offline ? "Offline" : "Online")"
    }

    /// The Project row's help line.
    public static let projectHelp = "Moving it takes it out of this window."
    /// The Project row's value with no project named yet.
    public static let noProject = "None"
    /// The project's name is not known because the control plane does not list it (#9177).
    public static let notNamed = "Not named on the control plane"
    /// The project's name is not known because the control plane did not answer (#9177).
    public static let cannotReach = "Cannot reach the control plane"
    /// The Project row's value while the control plane's list is read.
    public static let reading = "Reading…"

    /// The Project row's value (#9177): the project's name, or why it has none. `listed` is
    /// every project the control plane listed, nil until a read worked.
    public static func projectValue(project: String?, name: String?, reachable: Bool,
                                    listed: Set<String>?) -> String {
        guard project != nil else { return noProject }
        if let name { return name }
        guard reachable else { return cannotReach }
        return listed == nil ? reading : notNamed
    }

    /// The note beside Project Settings' Name when it is the folder's own name (#9177): nil
    /// when the control plane named the project.
    public static func nameNote(named: Bool, reachable: Bool) -> String? {
        named ? nil : reachable ? notNamed : cannotReach
    }

    // MARK: Banners

    /// The machine is offline: the settings show as last read, and changes wait.
    public static func offlineLine(machine: String) -> String { "\(machine) is offline" }

    public static func offlineDetail(folder: String, since: Date?, now: Date = Date()) -> String {
        let read = since.map { "as last read, \(WorkLook.ago($0, now: now))" } ?? "as last read"
        return "The settings of \(folder) show \(read). Changes wait until it is back."
    }

    /// The folder is not on its machine any more.
    public static let missingLine = "Folder is missing"

    public static func missingDetail(path: String, machine: String) -> String {
        "\(path) is not on \(machine) any more."
    }

    /// The missing banner's action: the folder goes to Archived, as Archive Folder does. It
    /// says "Archive", as that button does: "Remove…" takes a folder out of a project (#9177).
    public static let archive = "Archive…"
    public static let archiveBannerHelp = "Put this folder away: its sessions are kept in Archived"

    public static func archiveQuestion(_ folder: String) -> String { "Archive \(folder)?" }

    public static let archiveMessage =
        "It goes to Archived in the sidebar with its sessions. Unarchive it there when the folder is back."
    public static let archiveButton = "Archive Folder"
    /// General's Archive row (#9180): it asks first, as the banner's Archive… does, so it
    /// ends in "…"; the question's own button is `archiveButton`.
    public static let archiveRowButton = "Archive Folder…"
    /// What the row's button says while the folder is archived.
    public static let archiving = "Archiving…"

    // MARK: Move…

    /// The Project row's button.
    public static let move = "Move…"
    public static let moveHelp = "Move this folder to another project"

    /// The narrow sheet's title.
    public static func moveTitle(_ folder: String) -> String { "Move \(folder) to another project" }

    /// What a move does (#9169): no window opens; the folder shows under the other project.
    public static let moveNote =
        "The folder and its sessions leave this project and go to the project you choose."

    /// Cancel's busy verb while the move runs: Cancel is off then, because the move goes on.
    public static let moving = "Moving…"
}
