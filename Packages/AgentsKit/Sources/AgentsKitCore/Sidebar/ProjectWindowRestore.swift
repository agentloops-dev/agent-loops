import Foundation

/// What a project window keeps to open again at start-up (#8730, epic #8728): its title,
/// its folders and its last session rows. The window shows them while its machines are
/// offline, and names the project in the toast when the project has been removed.
public struct ProjectWindowSnapshot: Codable, Hashable, Sendable {
    /// One folder of the project, as its sidebar heading shows it.
    public struct Folder: Codable, Hashable, Sendable {
        public var key: FolderKey
        public var name: String

        public init(key: FolderKey, name: String) {
            self.key = key
            self.name = name
        }
    }

    /// One session row of the sidebar, as it was last shown.
    public struct Row: Codable, Hashable, Sendable, Identifiable {
        public var id: UUID
        public var title: String
        public var folder: FolderKey

        public init(id: UUID, title: String, folder: FolderKey) {
            self.id = id
            self.title = title
            self.folder = folder
        }
    }

    public var title: String
    /// The main folder first, then the others, in the sidebar's order.
    public var folders: [Folder]
    /// At most `rowLimit`, newest first.
    public var rows: [Row]

    /// The rows kept: enough to fill a sidebar, and a small string to keep.
    public static let rowLimit = 30

    public init(title: String, folders: [Folder], rows: [Row]) {
        self.title = title
        self.folders = folders
        self.rows = Array(rows.prefix(Self.rowLimit))
    }

    /// The project's last rows (#8883): every folder's sessions, newest activity first, cut to
    /// `rowLimit` before any row is made.
    public static func rows(_ folders: [(key: FolderKey, agents: [Agent])]) -> [Row] {
        folders.flatMap { folder in folder.agents.map { (folder: folder.key, agent: $0) } }
            .sorted {
                if $0.agent.lastActivityAt != $1.agent.lastActivityAt { return $0.agent.lastActivityAt > $1.agent.lastActivityAt }
                return $0.agent.id.uuidString < $1.agent.id.uuidString
            }
            .prefix(rowLimit)
            .map { Row(id: $0.agent.id, title: $0.agent.title ?? "Untitled", folder: $0.folder) }
    }

    /// The machines of the project's folders, each once, in the folders' order.
    public var hosts: [MachineRef] {
        var seen = Set<MachineRef>()
        return folders.map(\.key.host).filter { seen.insert($0).inserted }
    }

    /// The rows of one folder.
    public func rows(in key: FolderKey) -> [Row] { rows.filter { $0.folder == key } }

    /// As a scene keeps it: one JSON string. Empty when it cannot be made.
    public var stored: String {
        (try? JSONEncoder().encode(self)).flatMap { String(data: $0, encoding: .utf8) } ?? ""
    }

    public init?(stored: String) {
        guard !stored.isEmpty, let data = stored.data(using: .utf8),
              let snapshot = try? JSONDecoder().decode(Self.self, from: data) else { return nil }
        self = snapshot
    }
}

/// A project window's pick as the scene keeps it (#8730), so the window opens again at its
/// section and page. Only the picks a project window has are kept; the rest open on a new
/// session.
public enum ProjectWindowPick {
    private struct Stored: Codable {
        var kind: String
        var id: String?
        var folder: FolderKey?
    }

    /// The pick as one string, or nil for one a project window does not keep.
    public static func stored(_ pick: SidebarItem?) -> String? {
        let stored: Stored
        switch pick {
        case .folder(let key): stored = Stored(kind: "folder", folder: key)
        case .session(let id): stored = Stored(kind: "session", id: id.uuidString)
        case .workflow(let id, let key): stored = Stored(kind: "workflow", id: id, folder: key)
        case .pin(let path, let key): stored = Stored(kind: "pin", id: path, folder: key)
        case .archivedSessions(let key): stored = Stored(kind: "archivedSessions", folder: key)
        case .archivedWorkflows(let key): stored = Stored(kind: "archivedWorkflows", folder: key)
        case .projectArtifacts(let key): stored = Stored(kind: "projectArtifacts", folder: key)
        case .folderMCPServers(let key): stored = Stored(kind: "folderMCPServers", folder: key)
        case .review(let id, let key): stored = Stored(kind: "review", id: id, folder: key)
        default: return nil
        }
        return (try? JSONEncoder().encode(stored)).flatMap { String(data: $0, encoding: .utf8) }
    }

    /// The pick a kept string names, or nil when it names none.
    public static func item(stored text: String) -> SidebarItem? {
        guard let data = text.data(using: .utf8), let stored = try? JSONDecoder().decode(Stored.self, from: data) else {
            return nil
        }
        switch (stored.kind, stored.id, stored.folder) {
        case ("session", let id?, _): return UUID(uuidString: id).map(SidebarItem.session)
        case ("folder", _, let key?): return .folder(key)
        case ("workflow", let id?, let key?): return .workflow(id, in: key)
        case ("pin", let path?, let key?): return .pin(path, in: key)
        case ("archivedSessions", _, let key?): return .archivedSessions(key)
        case ("archivedWorkflows", _, let key?): return .archivedWorkflows(key)
        case ("projectArtifacts", _, let key?): return .projectArtifacts(key)
        case ("folderMCPServers", _, let key?): return .folderMCPServers(key)
        case ("review", let id?, let key?): return .review(id, in: key)
        default: return nil
        }
    }
}

/// What a project window shows when it opens, also at start-up (#8730).
public enum ProjectWindowRestore {
    public enum State: Equatable, Sendable {
        /// Its folders are here: the window as it was.
        case open
        /// Its data is on the way: the shape of its rows.
        case loading
        /// Every machine of the project is offline: the warning banner and the last rows.
        case offline
        /// The project is gone: the window closes, and a failure toast says so.
        case removed
        /// Nothing of it is known, and nothing more is coming: "This project is not open".
        case empty
    }

    /// - Parameters:
    ///   - key: the project the window was opened with.
    ///   - isLive: whether a folder of the project is listed now.
    ///   - projects: the control plane's project ids, nil until read (or with no control
    ///     plane).
    ///   - macFoldersLoaded: whether this Mac's folders have been listed.
    ///   - hosts: the machines of the project, from its snapshot.
    ///   - offline: whether a machine is offline now.
    ///   - pending: whether a machine's folders may still come (connecting, not listed yet).
    public static func state(key: ProjectWindowKey?, isLive: Bool, projects: Set<String>?,
                             macFoldersLoaded: Bool, hosts: [MachineRef],
                             offline: (MachineRef) -> Bool, pending: (MachineRef) -> Bool) -> State {
        guard let key else { return .empty }
        if isLive { return .open }
        var hosts = hosts
        switch key {
        case .project(let id):
            // Gone only when this Mac's folders are here too: `projects/list` can answer
            // before `folders/list`, and the project's folders may be in that list (#8887).
            if macFoldersLoaded, let projects, !projects.contains(id) { return .removed }
        case .folder(let folder):
            // A folder in no project, on this Mac: gone once this Mac's list leaves it out.
            if folder.host == .mac, macFoldersLoaded { return .removed }
            if !hosts.contains(folder.host) { hosts.append(folder.host) }
        }
        if !hosts.isEmpty, hosts.allSatisfy(offline) { return .offline }
        if !macFoldersLoaded || hosts.contains(where: { !offline($0) && pending($0) }) { return .loading }
        return .empty
    }

    /// The failure toast's words for a removed project.
    public static func removedLine(title: String?) -> String {
        guard let title = title?.trimmingCharacters(in: .whitespacesAndNewlines), !title.isEmpty else {
            return "Could not open a project window: the project has been removed."
        }
        return "Could not open “\(title)”: the project has been removed."
    }
}
