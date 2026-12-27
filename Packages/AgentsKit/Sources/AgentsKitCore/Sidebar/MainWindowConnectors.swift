import Foundation

/// Connectors in the new main window (#10014, epic #10005): every project's connectors on the list
/// page pattern. One row for each connector name, with the projects that use it in the Project
/// column. The State column says **Sign in again** when the connector needs a new sign-in.
public enum MainWindowConnectors {
    /// The sidebar row and the page's title.
    public static let title = "Connectors"
    /// The State column when the connector needs a new sign-in.
    public static let signInAgain = "Sign in again"
    /// The list page's + button.
    public static let addConnector = "Add Connector\u{2026}"
    /// The + button's help with All projects: the catalogue adds a connector to one project.
    public static let pickProjectToAdd = "Pick a project in the filter to add a connector to it"
    /// The + button's help when the project has no folder on this Mac: the catalogue writes this Mac's files.
    public static let addOnItsMac = "This project's connectors are added on the Mac that holds its folder"

    /// The toolbar button that opens a project's Connectors page (#10552): its set-up slots and
    /// Platform connectors, also when the project has no connector yet.
    public static let projectPage = "Project Connectors"
    /// Its help with one project in the filter.
    public static func projectPageHelp(_ project: String) -> String { "Open \(project)'s Connectors page" }
    /// Its help with All projects: a menu of the projects.
    public static let projectPageMenuHelp = "Open a project's Connectors page"

    /// One project's Connectors page, as the toolbar's Project Connectors button opens it (#10552).
    public struct Page: Identifiable, Equatable, Sendable {
        public let name: String
        public let folder: FolderKey
        public var id: String { folder.stored }
    }

    /// The Connectors pages under the project filter, one for each project it shows, in the
    /// projects' order, with or without connectors (#10552).
    public static func pages(_ projects: [Project], filter: ProjectWindowKey?) -> [Page] {
        projects.filter { filter == nil || $0.key == filter }.map { Page(name: $0.name, folder: $0.folder) }
    }

    /// One project's connectors, as the folder that holds its `.agents/mcp.json` reads them.
    public struct Project: Sendable {
        public let key: ProjectWindowKey
        public let name: String
        /// The folder whose `.agents/mcp.json` the project's Connectors page reads.
        public let folder: FolderKey
        public let servers: [DaemonAPI.MCPServerHealth]
        /// The project's connection that ended, when one did.
        public let ended: DaemonAPI.Connection?

        public init(key: ProjectWindowKey, name: String, folder: FolderKey,
                    servers: [DaemonAPI.MCPServerHealth], ended: DaemonAPI.Connection? = nil) {
            self.key = key; self.name = name; self.folder = folder; self.servers = servers; self.ended = ended
        }
    }

    /// One connector, in every project that names it.
    public struct Row: Identifiable, Equatable, Sendable {
        public let name: String
        public let kind: String
        public let state: String
        /// How it is doing, in a line, for its worst copy (#10400).
        public let line: String
        /// It needs a sign-in or a secret, or does not work (#10400): the sidebar's Needs you.
        public let needsYou: Bool
        /// The projects that use it, by name, in the projects' order.
        public let projects: [String]
        /// Its projects' Connectors folders, in the same order. A press opens the first.
        public let folders: [FolderKey]

        public var id: String { name }
    }

    /// The State column for one project's copy of a connector.
    public static func state(_ server: DaemonAPI.MCPServerHealth, ended: DaemonAPI.Connection? = nil) -> String {
        if needsSignIn(server, ended: ended) { return signInAgain }
        return MCPHealthWords.markLabel(MCPHealthWords.mark(server))
    }

    /// The connector asks for a sign-in, or it is named for the project's connection that ended:
    /// a `github` connector when the GitHub connection ended.
    static func needsSignIn(_ server: DaemonAPI.MCPServerHealth, ended: DaemonAPI.Connection?) -> Bool {
        if server.check == .signIn { return true }
        guard let ended else { return false }
        let name = server.name.lowercased()
        return name.contains(ended.provider.rawValue)
            || name.contains(ConnectorSetupWords.name(ended.provider).lowercased())
    }

    /// The rows under the project filter: every project's connectors with All projects (nil), else
    /// only the filtered project's. A connector in several projects is one row; its State is the
    /// worst of its copies. Sorted by name.
    public static func rows(_ projects: [Project], filter: ProjectWindowKey?) -> [Row] {
        var order: [String] = []
        var byName: [String: (kind: String, rank: Int, state: String, line: String, projects: [String],
                              folders: [FolderKey])] = [:]
        for project in projects where filter == nil || project.key == filter {
            for server in project.servers {
                let state = state(server, ended: project.ended)
                let rank = rank(server, ended: project.ended)
                guard var row = byName[server.name] else {
                    order.append(server.name)
                    byName[server.name] = (MCPHealthWords.kind(server), rank, state, line(server, ended: project.ended),
                                           [project.name], [project.folder])
                    continue
                }
                if rank < row.rank { row.rank = rank; row.state = state; row.line = line(server, ended: project.ended) }
                if !row.projects.contains(project.name) { row.projects.append(project.name) }
                if !row.folders.contains(project.folder) { row.folders.append(project.folder) }
                byName[server.name] = row
            }
        }
        return order.compactMap { name in
            byName[name].map { Row(name: name, kind: $0.kind, state: $0.state, line: $0.line, needsYou: $0.rank <= 2,
                    projects: $0.projects, folders: $0.folders)
            }
        }
        .sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending }
    }

    /// The row's second line: why it needs a sign-in, else its health line.
    static func line(_ server: DaemonAPI.MCPServerHealth, ended: DaemonAPI.Connection?) -> String {
        needsSignIn(server, ended: ended) ? "Sign in again to use it." : MCPHealthWords.healthLine(server)
    }

    /// Lower is worse: a sign-in first, then not working, needs you, checking, not started, works.
    private static func rank(_ server: DaemonAPI.MCPServerHealth, ended: DaemonAPI.Connection?) -> Int {
        if needsSignIn(server, ended: ended) { return 0 }
        switch MCPHealthWords.mark(server) {
        case .warning: return 1
        case .needsYou: return 2
        case .checking: return 3
        case .quiet: return 4
        case .ok: return 5
        }
    }
}
