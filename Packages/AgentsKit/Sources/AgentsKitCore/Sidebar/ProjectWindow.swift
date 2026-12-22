import Foundation

/// Which project a Mac project window shows (#8729, epic #8728): one main window per project.
/// A folder in a project goes by the project's id, so every folder of it, on every machine,
/// opens the same window. A folder in no project is a project alone, by its folder key, as
/// the sidebar's groups have it (`SidebarProjects`).
public enum ProjectWindowKey: Hashable, Sendable, CustomStringConvertible {
    case project(String)
    case folder(FolderKey)

    /// The window of the project that `summary` is in.
    public init(_ summary: DaemonAPI.FolderSummary) {
        if let project = summary.project, !project.isEmpty {
            self = .project(project)
        } else {
            self = .folder(summary.key)
        }
    }

    /// Whether `summary` is one of this project's folders.
    public func holds(_ summary: DaemonAPI.FolderSummary) -> Bool { ProjectWindowKey(summary) == self }

    /// This project's group of the sidebar's groups, or nil when no folder of it is known.
    public func group(in groups: [SidebarProjects.Group]) -> SidebarProjects.Group? {
        groups.first { holds($0.main) }
    }

    /// How it is kept, and restored with: `project:<id>` or `folder:<host|path>`.
    public var stored: String {
        switch self {
        case .project(let id): "project:\(id)"
        case .folder(let key): "folder:\(key.stored)"
        }
    }

    public init?(stored: String) {
        if stored.hasPrefix("project:") {
            let id = String(stored.dropFirst("project:".count))
            guard !id.isEmpty else { return nil }
            self = .project(id)
        } else if stored.hasPrefix("folder:"), let key = FolderKey(stored: String(stored.dropFirst("folder:".count))) {
            self = .folder(key)
        } else {
            return nil
        }
    }

    public var description: String { stored }
}

/// As its `stored` form, one string: what a project window is restored with.
extension ProjectWindowKey: Codable {
    public init(from decoder: Decoder) throws {
        let text = try decoder.singleValueContainer().decode(String.self)
        guard let key = ProjectWindowKey(stored: text) else {
            throw DecodingError.dataCorrupted(.init(codingPath: decoder.codingPath,
                                                    debugDescription: "Not project:<id> or folder:<host|path>: \(text)"))
        }
        self = key
    }

    public func encode(to encoder: Encoder) throws {
        var container = encoder.singleValueContainer()
        try container.encode(stored)
    }
}

/// The words of a project window's title bar (#8729): the title is the project, and the
/// subtitle is "section · page" (`docs/reference/design-system.md`, Windows).
public enum ProjectWindowTitle {
    /// One of the rail's eight places (the design system's word list). Workflows, Artifacts
    /// and Connectors are project work, so they go after Work and before the app's places
    /// (#8909).
    public enum Section: String, Sendable, CaseIterable {
        case sessions = "Sessions"
        case work = "Work"
        case workflows = "Workflows"
        case artifacts = "Artifacts"
        case connectors = "Connectors"
        case machines = "Machines"
        case reports = "Reports"
        case status = "Status"
    }

    /// The section that a pick in a project window is in. A session, the new session, a
    /// folder's pages and its archive are Sessions; workflows, artifacts and connectors
    /// have sections of their own (#8584, #8588, #8909).
    public static func section(of pick: SidebarItem?) -> Section {
        switch pick {
        case .work, .messages: .work
        case .workflow, .archivedWorkflows, .allWorkflows: .workflows
        case .allArtifacts, .projectArtifacts, .projectArtifact, .docs: .artifacts
        case .folderMCPServers: .connectors
        case .spending, .tokens, .time, .velocity, .cycletime, .achievements: .reports
        case .machine, .allMachines, .resources: .machines
        case .events, .runtimes, .secretsStatus, .accountsStatus, .environmentStatus,
             .autopilotStatus, .projectConnectorsStatus, .personalConnectorsStatus: .status
        case nil, .folder, .session, .pin, .archivedSessions, .review, .card: .sessions
        }
    }

    /// The page of a pick, for the pages that have a fixed name. Nil for a session, a
    /// workflow and a pinned page, whose names come from the model.
    public static func fixedPage(of pick: SidebarItem?) -> String? {
        switch pick {
        case nil, .folder: newSession
        case .archivedSessions: "Archived Sessions"
        case .archivedWorkflows: "Archived Workflows"
        case .projectArtifacts: "Artifacts"
        case .folderMCPServers: "Connectors"
        case .review: "Review"
        default: nil
        }
    }

    /// "Sessions · Fix the login bug", or the section alone when the page has no name.
    public static func subtitle(section: Section, page: String?) -> String {
        guard let page = page?.trimmingCharacters(in: .whitespacesAndNewlines), !page.isEmpty else {
            return section.rawValue
        }
        return "\(section.rawValue) · \(page)"
    }

    /// The page of a project window with nothing picked: a new session in the project.
    public static let newSession = "New Session"
}

/// The machine and account cards in a project window (#8731): the same in every window, and
/// so marked. A secret offer is about one machine: it shows in the windows of the projects
/// with folders on that machine, else in every window (`docs/reference/design-system.md`,
/// Windows).
public enum ProjectWindowCards {
    /// The words that mark the cards that every project window shows the same.
    public static let scope = "Same in every window"
    /// The line of a card answered in another window, for `SettledCards.shownFor`.
    public static let settled = "Answered in another window"

    /// Whether an offer saved on `machine` shows in a project window. `projectMachines`: the
    /// machines the window's project has folders on. `machinesWithFolders`: the machines any
    /// known project has folders on.
    public static func showsOffer(on machine: String, projectMachines: Set<String>,
                                  machinesWithFolders: Set<String>) -> Bool {
        projectMachines.contains(machine) || !machinesWithFolders.contains(machine)
    }
}

/// The cards of one project window that left while another window was in front (#8731):
/// answered there, so this window says so for `shownFor`, then lets the line go. A card
/// answered in this window leaves with no line.
public struct SettledCards: Sendable, Equatable {
    /// How long a settled line shows.
    public static let shownFor: TimeInterval = 4

    public struct Line: Sendable, Equatable, Identifiable {
        /// The card's id.
        public let id: String
        /// What the card was about, for the line.
        public let what: String
        public let at: Date
    }

    /// The cards on show, by id, with what each is about.
    public private(set) var present: [String: String] = [:]
    private var lines: [Line] = []

    public init() {}

    /// The cards on show now. One that left while `inFront` is false gets a line.
    public mutating func update(_ cards: [String: String], at now: Date, inFront: Bool) {
        if !inFront {
            for (id, what) in present where cards[id] == nil {
                lines.append(Line(id: id, what: what, at: now))
            }
        }
        present = cards
        lines.removeAll { now.timeIntervalSince($0.at) >= Self.shownFor || cards[$0.id] != nil }
        lines.sort { ($0.at, $0.id) < ($1.at, $1.id) }
    }

    /// The lines to show at `now`, oldest first.
    public func shown(at now: Date) -> [Line] {
        lines.filter { now.timeIntervalSince($0.at) < Self.shownFor }
    }

    /// When the first line left shows no more: when to look again. Nil with none.
    public var nextChange: Date? {
        lines.map { $0.at.addingTimeInterval(Self.shownFor) }.min()
    }
}

/// Where New Session (⌘N) starts in a project window (#8736, `docs/reference/design-system.md`,
/// Windows): always in the window's project, in the folder of the selected session, else the
/// last folder used, else the project's main folder.
public enum ProjectWindowNewSession {
    /// The first of `session` (the selected session's folder) and `last` that is one of the
    /// project's `folders`; else `main`.
    public static func folder(session: FolderKey?, last: FolderKey?, main: FolderKey, folders: [FolderKey]) -> FolderKey {
        [session, last].compactMap { $0 }.first { folders.contains($0) } ?? main
    }

    /// The "New session" row at the top of the Sessions list (#9331): only once the person has
    /// typed in the new session's prompt, and gone when the prompt is empty again. Spaces and
    /// new lines alone are not a prompt.
    public static func showsDraftRow(prompt: String) -> Bool {
        !prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }
}

/// What Add Folder… (⇧⌘A) does in a project window (#8736): it has no project picker, the
/// folder joins the window's project; a folder from another project gets a warning and
/// "Move to <project>".
public enum ProjectWindowAddFolder: Equatable, Sendable {
    /// Add it to the window's project (nil: a project window of a folder in no project, so
    /// the folder gets one of its own, as before).
    case add(project: String?)
    /// It is in `from`, another project: ask before it moves.
    case move(from: String)

    /// What to do with a folder that names `folderProject` (nil or empty: none), in the window of `window`.
    public static func outcome(window: ProjectWindowKey, folderProject: String?) -> ProjectWindowAddFolder {
        let here: String? = if case .project(let id) = window { id } else { nil }
        guard let other = folderProject, !other.isEmpty, other != here else { return .add(project: here) }
        return .move(from: other)
    }

    /// The project a folder on disk names in its `.agents/folder.json`, or nil when it names
    /// none or has no such file: what a folder not added yet is in.
    public static func projectOnDisk(_ folder: URL) -> String? {
        let file = folder.appendingPathComponent(".agents/folder.json")
        guard let data = try? Data(contentsOf: file),
              let object = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              let project = object["project"] as? String, !project.isEmpty else { return nil }
        return project
    }

    /// The warning's words: "“api” is in another project".
    public static func warningTitle(folder: String) -> String { "“\(folder)” is in another project" }

    /// "It is in web. Move it to shop? It leaves web's window and shows in this one."
    public static func warningMessage(from: String, to: String) -> String {
        "It is in \(from). Move it to \(to)? It leaves \(from)’s window and shows in this one."
    }

    /// The button that moves it: "Move to shop".
    public static func moveButton(to: String) -> String { "Move to \(to)" }
}

/// The folder a window's prompt bar works in (#8884): the window's own (a project's or a
/// folder's window, #1089), else the main window's selected folder. Charge to, its issue
/// search, label suggestions and the counts all go by it, so a project window never charges
/// a session to another project's issue.
public enum PromptBarFolder {
    public static func key(window: FolderKey?, selected: FolderKey?) -> FolderKey? { window ?? selected }

    /// The machine of that folder: the window's, else the selected folder's machine.
    public static func host(window: FolderKey?, selectedHost: MachineRef) -> MachineRef { window?.host ?? selectedHost }

    /// The line under Charge to: the folder's project, else its own name.
    public static func caption(_ folder: DaemonAPI.FolderSummary?, projectName: (String?) -> String?) -> String? {
        folder.map { projectName($0.project) ?? $0.name }
    }
}

/// The folder Project Settings keeps its settings in (#9142): a project window's own folder,
/// else the main window's selected folder. Its panes, Folder Settings…, Move… and the
/// catalog's Add go by it, so a project window never changes another project's settings.
public enum ProjectSettingsFolder {
    public static func key(window: FolderKey?, selected: FolderKey?) -> FolderKey? { window ?? selected }
}
