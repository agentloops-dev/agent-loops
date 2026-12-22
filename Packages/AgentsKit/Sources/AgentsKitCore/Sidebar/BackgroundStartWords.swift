import Foundation

/// New Session in Background (⇧⌘N) and Reach for one project (#8757; the #8589
/// wireframes, section 9). The window starts a session in the
/// front project: its subtitle is the project, and the folder pill (Start in, #8746) is the one
/// picker for that project's folders and machines. The Project pill moves the window to
/// another project, and the Persona pill picks the kind of session (#9437).
public enum BackgroundStart {
    /// The Project pill's name, at the top of its list and in its help tag (#9437).
    public static let projectField = "Project"
    /// The Persona pill's name (#9437).
    public static let personaField = "Persona"
    /// The Persona pill when none is picked.
    public static let noPersona = "No persona"

    /// One project the window can start in: its window's key and its name.
    public struct Project: Equatable, Sendable, Identifiable {
        public let key: ProjectWindowKey
        public let name: String
        public var id: ProjectWindowKey { key }
        public init(key: ProjectWindowKey, name: String) {
            self.key = key
            self.name = name
        }
    }

    /// The Project pill's list (#9437): each project with a folder, once, in the sidebar's
    /// order. The one chosen stays in the list, also when no folder of it is known now.
    public static func projects(_ groups: [SidebarProjects.Group], chosen: ProjectWindowKey?,
                                name: (ProjectWindowKey) -> String) -> [Project] {
        var seen = Set<ProjectWindowKey>()
        var list: [Project] = []
        for group in groups {
            let key = ProjectWindowKey(group.main)
            guard seen.insert(key).inserted else { continue }
            list.append(Project(key: key, name: name(key)))
        }
        if let chosen, !seen.contains(chosen) { list.insert(Project(key: chosen, name: name(chosen)), at: 0) }
        return list
    }

    /// What the Persona pill says: the picked one's name, else "No persona".
    public static func personaTitle(picked: String?, usable: [Persona]) -> String {
        usable.first { $0.id == picked }?.name ?? noPersona
    }

    /// The words in the bar after the Project pill (or the folder pill) moves the window's draft
    /// to another project's (#9437): the words typed go with it. When that project kept words of
    /// its own, they stay too, after them, so nothing typed is lost.
    public static func carriedWords(_ typed: String, kept: String?) -> String {
        let typedWords = typed.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let kept, !kept.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return typed }
        if typedWords.isEmpty { return kept }
        if kept.trimmingCharacters(in: .whitespacesAndNewlines) == typedWords { return typed }
        return typed + "\n\n" + kept
    }

    /// The persona picked by hand before the folder changed, when the new folder has it and can
    /// read it (#9437); nil clears the choice.
    public static func keptPersona(_ id: String?, in listed: [Persona]) -> Persona? {
        guard let id else { return nil }
        return listed.first { $0.id == id && $0.problem == nil }
    }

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

    /// Prefer the current checkout to the branch recorded at start. A detached
    /// worktree keeps its name. A folder with no branch keeps the icon alone.
    public static func sessionPlace(_ tree: AgentWorktree?, listed: DaemonAPI.WorktreesListResponse?) -> String? {
        guard let tree else { return listed?.worktrees.first(where: \.isFolderPath)?.branch }
        let current = listed?.worktrees.first { $0.root.path == tree.root.path }
        let branch = current == nil ? tree.branch : current?.branch
        guard let branch, branch != tree.name else { return tree.name }
        return "\(branch) · \(tree.name)"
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
