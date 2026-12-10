import Foundation

/// New Session in Background (⇧⌘N) and Reach for one project (#8757; the #8589
/// wireframes, section 9). The window starts a session in the
/// front project: its subtitle is the project, and the folder pill (Start in, #8746) is the one
/// picker for that project's folders and machines. There is no project picker.
public enum BackgroundStart {
    /// The foot's line beside Start.
    public static let footHint = "Return starts it and closes this window · Esc keeps the draft"
    /// The foot's primary button.
    public static let start = "Start"

    /// The one way forward when the project has no folder: its title.
    public static func noFolderTitle(project: String) -> String { "\(project) has no folder yet" }
    public static let noFolderNote = "A session runs in a folder of this project."
    public static let addFolder = "Add Folder…"

    /// The banner when the chosen machine has no agent runtime: "No agent runtime on build-01".
    public static func noRuntimeTitle(machine: String) -> String { "No agent runtime on \(machine)" }
    public static let noRuntimeNote = "Install one there and sign in, then check again."
    public static let checkAgain = "Check Again"

    /// Where the window starts: the folder it kept, when it is still one of the front project's,
    /// else the one New Session (⌘N) would start in there, else the project's first.
    public static func folder(kept: FolderKey?, front: FolderKey?, folders: [FolderKey]) -> FolderKey? {
        if let kept, folders.contains(kept) { return kept }
        if let front, folders.contains(front) { return front }
        return folders.first
    }
}

/// Reach, "Folders and connectors" (#8757): what a new session may reach besides its folder.
public enum ReachWords {
    public static let title = "Folders and connectors"
    public static let subtitle = "What this session may reach, besides its folder."
    public static let folders = "Folders"
    public static let connectors = "Connectors"
    public static let addFolder = "Add Folder…"
    /// Add Folder…'s last item: the system's folder panel.
    public static let otherFolder = "Other Folder…"
    /// The note under the folder the session runs in.
    public static let whereItRuns = "where it runs"
    public static let connectorNote = "A connector that will not start is reported on the session and does not stop it."
    /// The Reach pill when the session reaches nothing more: its name, not "This folder",
    /// so the folder pill is the one choice of folder in the bar (#9175).
    public static let pillName = "Reach"

    /// What the Reach pill says: what the session reaches beyond its folder, else its name.
    public static func pillTitle(folders: Int, servers: Int) -> String {
        if folders == 0 && servers == 0 { return pillName }
        var parts: [String] = []
        if folders > 0 { parts.append("\(folders + 1) folders") }
        if servers > 0 { parts.append(servers == 1 ? "1 connector" : "\(servers) connectors") }
        return parts.joined(separator: " · ")
    }

    /// What the Worktree pill says before it starts: the worktree chosen, else the folder's
    /// branch, as on a session's page. Not "Folder", which the folder pill already chooses (#9175).
    public static func worktreeTitle(chosen: String?, folderBranch: String?) -> String {
        chosen ?? folderBranch ?? "No worktree"
    }

    /// Add Folder…'s list: the project's other folders on the session's machine, first, with
    /// none the session already reaches. Each by its path, once.
    public static func offered(project: [URL], cwd: URL?, reached: [URL]) -> [URL] {
        var seen = Set(([cwd].compactMap { $0 } + reached).map(pathKey))
        return project.filter { seen.insert(pathKey($0)).inserted }
    }

    /// A folder's path with no trailing slash, so `/a/b` and `/a/b/` are one folder.
    static func pathKey(_ url: URL) -> String {
        let path = url.standardizedFileURL.path(percentEncoded: false)
        return path.count > 1 && path.hasSuffix("/") ? String(path.dropLast()) : path
    }
}
