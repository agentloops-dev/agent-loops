import Foundation

/// What a client says about the projects it shows (#8960, epic #8952): the `project` of each
/// project-scoped call, and the projects its connection watches.
///
/// A call names a folder or a session; its project is that folder's. The client fills it in,
/// so a host with `project.scope/1` checks it (`notInProject`) and a list answers for that
/// project only. A host without it ignores the field.
public enum ProjectScope {
    /// The project of a call that names it: `project` itself, else the session it names
    /// (`agentID`, `session`, `starter`), else the folder (`folder`, `cwd`). Nil when it names
    /// none of them, or what it names is not known here.
    public static func project(of params: [String: JSONValue], on host: MachineRef,
                               agentFolder: (UUID) -> FolderKey?,
                               folderProject: (FolderKey) -> String?) -> String? {
        if case .string(let named)? = params["project"], !named.isEmpty { return named }
        for key in sessionKeys {
            guard case .string(let text)? = params[key], let id = UUID(uuidString: text),
                  let folder = agentFolder(id) else { continue }
            return nonEmpty(folderProject(folder))
        }
        for key in folderKeys {
            guard case .string(let text)? = params[key], let url = folderURL(text) else { continue }
            return nonEmpty(folderProject(FolderKey(host: host, folder: url)))
        }
        return nil
    }

    /// `value` with `project` added, when `method` takes one, `value` is an object that names
    /// none, and `project` finds it. Otherwise `value` as it was.
    public static func scoped(_ method: String, _ value: JSONValue?,
                              project: ([String: JSONValue]) async -> String?) async -> JSONValue? {
        guard Capability.projectScoped.contains(method), case .object(var object)? = value else { return value }
        if case .string(let named)? = object["project"], !named.isEmpty { return value }
        guard let found = await project(object) else { return value }
        object["project"] = .string(found)
        return .object(object)
    }

    /// The projects a connection watches, for `presence/report.projects`: those of its open
    /// windows (a project's window, a folder's window, a session's window), each once, in
    /// order. Nil with none: a connection that names no projects hears every project, which
    /// is what a Mac with no window of a project open wants (its banners).
    public static func watched(_ projects: some Sequence<String?>) -> [String]? {
        let ids = Set(projects.compactMap { nonEmpty($0) })
        return ids.isEmpty ? nil : ids.sorted()
    }

    /// Whether going from watching `before` to `now` needs a catch-up: a project is heard
    /// now that was not before, whose notifications did not come. From every project (nil)
    /// to some, nothing was missed.
    public static func missed(before: [String]?, now: [String]?) -> Bool {
        guard let before else { return false }
        guard let now else { return true }
        return !Set(now).isSubset(of: before)
    }

    /// The sessions' keys a call can name.
    static let sessionKeys = ["agentID", "session", "starter"]
    /// The folders' keys a call can name: a path, or a `file:` URL.
    static let folderKeys = ["folder", "cwd"]

    static func folderURL(_ text: String) -> URL? {
        let path: String
        if text.hasPrefix("file:") {
            guard let url = URL(string: text), url.isFileURL else { return nil }
            path = url.path
        } else {
            path = text
        }
        guard path.hasPrefix("/") else { return nil }
        // As a folder's summary has it: no trailing slash.
        return URL(filePath: path, directoryHint: .notDirectory)
    }

    private static func nonEmpty(_ text: String?) -> String? {
        guard let text, !text.isEmpty else { return nil }
        return text
    }
}

/// How a client finds the project of a call (#8960): handed to each host's `DaemonClient`,
/// asked for each project-scoped call that names no `project`.
public typealias ProjectOfCall = @Sendable (_ host: MachineRef?, _ params: [String: JSONValue]) async -> String?
