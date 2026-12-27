import Foundation

/// Your settings for agents and a folder's (#10659): commit trailers, the levels of connectors'
/// tools, notice limits and the helpers' session total. Yours are in agent-settings.json on the
/// machine; a folder's are in its `.agents/folder.json`. A folder's value comes before yours, and
/// yours before the default. The types are hand-written against `Packages/Wire/schema`
/// (`WireSchemaTests`); `agentsettings` in Go reads them.
public extension DaemonAPI {
    /// What agents may do with one tool of a connector (#4099): use it without asking, ask the
    /// person first, or never use it. A level this build does not know reads as Ask.
    enum ConnectorToolLevel: String, Codable, Sendable, Hashable, CaseIterable {
        case allow, ask, off

        public init(from decoder: Decoder) throws {
            self = Self(rawValue: try decoder.singleValueContainer().decode(String.self)) ?? .ask
        }

        /// Allow, Ask, Off.
        public var order: Int { Self.allCases.firstIndex(of: self) ?? 1 }
    }

    /// The levels for one connector's tools (#4099). A tool's own level comes before the
    /// switch for every tool that writes.
    struct ConnectorToolRule: Codable, Sendable, Hashable {
        public var writes: ConnectorToolLevel?
        public var tools: [String: ConnectorToolLevel]?

        public init(writes: ConnectorToolLevel? = nil, tools: [String: ConnectorToolLevel]? = nil) {
            self.writes = writes
            self.tools = tools
        }
    }

    /// One trailer's value in `commitTrailers` (#6365).
    enum CommitTrailerValue: String, Codable, Sendable, Hashable, CaseIterable {
        case on, off
    }

    /// How many notices a burst allows, and how long to wait after one. Unset means 3 and
    /// 10 minutes.
    struct NoticeLimitSettings: Codable, Sendable, Hashable {
        public var burst: Int?
        public var waitMinutes: Int?

        public init(burst: Int? = nil, waitMinutes: Int? = nil) {
            self.burst = burst
            self.waitMinutes = waitMinutes
        }
    }

    /// The total limit for starts by agents and automation (#8543), yours or a folder's.
    struct HelperSettings: Codable, Sendable, Hashable {
        public var mostNotArchived: Int?

        public init(mostNotArchived: Int? = nil) {
            self.mostNotArchived = mostNotArchived
        }
    }

    /// Your settings or a folder's (#10659). Every field is optional: absent leaves the next one.
    struct AgentSettings: Codable, Sendable, Hashable {
        /// Which trailers an agent's commits carry, by the trailer's key. A key this build does
        /// not know is kept.
        public var commitTrailers: [String: CommitTrailerValue]?
        /// The level of each connector's tools, by the connector's name (#4099).
        public var connectorTools: [String: ConnectorToolRule]?
        /// Yours only: a folder's is refused.
        public var noticeLimits: NoticeLimitSettings?
        public var helpers: HelperSettings?

        public init(commitTrailers: [String: CommitTrailerValue]? = nil, connectorTools: [String: ConnectorToolRule]? = nil,
                    noticeLimits: NoticeLimitSettings? = nil, helpers: HelperSettings? = nil) {
            self.commitTrailers = commitTrailers
            self.connectorTools = connectorTools
            self.noticeLimits = noticeLimits
            self.helpers = helpers
        }
    }

    /// `agentSettings/get`: yours, and a folder's when folder is given.
    struct AgentSettingsRequest: Codable, Sendable, Hashable {
        public var folder: String?

        public init(folder: String? = nil) {
            self.folder = folder
        }
    }

    /// `agentSettings/get`'s result: yours, and the folder's as last approved, with a waiting
    /// change of its `.agents/folder.json` when one is pending.
    struct AgentSettingsState: Codable, Sendable, Hashable {
        public var yours: AgentSettings
        public var folder: AgentSettings?
        public var pending: GuardedChange?

        public init(yours: AgentSettings = AgentSettings(), folder: AgentSettings? = nil, pending: GuardedChange? = nil) {
            self.yours = yours
            self.folder = folder
            self.pending = pending
        }
    }

    /// `agentSettings/setYours`: your settings, all of them.
    struct SetAgentSettingsRequest: Codable, Sendable, Hashable {
        public var settings: AgentSettings

        public init(settings: AgentSettings) {
            self.settings = settings
        }
    }

    /// `agentSettings/setFolder`: a folder's settings, all of them, written into its
    /// `.agents/folder.json` and approved.
    struct SetFolderAgentSettingsRequest: Codable, Sendable, Hashable {
        public var project: String?
        public var folder: String
        public var settings: AgentSettings

        public init(project: String? = nil, folder: String, settings: AgentSettings) {
            self.project = project
            self.folder = folder
            self.settings = settings
        }
    }

    /// `agentSettings/changed`: your settings changed, or, with folder, that folder's.
    struct AgentSettingsChanged: Codable, Sendable, Hashable {
        public var folder: String?

        public init(folder: String? = nil) {
            self.folder = folder
        }
    }

    /// `FolderSummary.helperTotalFrom` (#10659): where the folder's session total comes from.
    enum HelperTotalFrom: String, Codable, Sendable, Hashable {
        case folder, you, project, `default`
    }
}

public extension DaemonAPI.Method {
    /// `AgentSettingsRequest` → `AgentSettingsState` (#10659).
    static let agentSettingsGet = "agentSettings/get"
    /// `SetAgentSettingsRequest` → `AgentSettingsState` (#10659).
    static let agentSettingsSetYours = "agentSettings/setYours"
    /// `SetFolderAgentSettingsRequest` → `AgentSettingsState` (#10659).
    static let agentSettingsSetFolder = "agentSettings/setFolder"
}

public extension DaemonAPI.Notification {
    /// `AgentSettingsChanged` (#10659): clients call `agentSettings/get` again.
    static let agentSettingsChanged = "agentSettings/changed"
}

/// The words of Settings ▸ Agents ▸ Agent Settings (#10659), the Mac's and the Remote's.
public enum AgentSettingsWords {
    public static let title = "Agent Settings"
    public static let symbol = "slider.horizontal.3"
    public static let intro = "Settings for the work of your agents. A folder's own value, in its .agents/folder.json, comes before yours."

    public static let helpersTitle = "Sessions started by agents"
    public static let helpersRow = "Most not archived"
    public static let helpersFoot = "The total number of sessions that may be open before a start by an agent or automation is refused. 1 to 1000."
    public static let defaultMostNotArchived = 5

    public static let noticesTitle = "Notices"
    public static let burstRow = "Notices in a burst"
    public static let waitRow = "Minutes to wait after a burst"
    public static let noticesFoot = "How many notices an agent may send at once, and how long it waits before it may send more."
    public static let defaultBurst = 3
    public static let defaultWaitMinutes = 10

    public static let folderTitle = "This folder"
    public static let useYours = "Use yours"
    public static let notSaved = "Not saved:"

    /// Where a folder's session total comes from, as a short line.
    public static func from(_ from: DaemonAPI.HelperTotalFrom?) -> String {
        switch from {
        case .folder: "Set by this folder."
        case .you: "Set by you."
        case .project: "Set by the project."
        case .default, nil: "Default limit."
        }
    }

    /// The value in force: the folder's, else yours, else the default.
    public static func value<T>(_ folder: DaemonAPI.AgentSettings?, _ yours: DaemonAPI.AgentSettings,
                                _ field: (DaemonAPI.AgentSettings) -> T?, default value: T) -> T {
        folder.flatMap(field) ?? field(yours) ?? value
    }
}

public extension DaemonClient {
    /// `agentSettings/get`.
    func agentSettings(folder: String? = nil) async throws -> DaemonAPI.AgentSettingsState {
        try await call(DaemonAPI.Method.agentSettingsGet, DaemonAPI.AgentSettingsRequest(folder: folder),
                       returning: DaemonAPI.AgentSettingsState.self)
    }

    /// `agentSettings/setYours`.
    func setYourAgentSettings(_ settings: DaemonAPI.AgentSettings) async throws -> DaemonAPI.AgentSettingsState {
        try await call(DaemonAPI.Method.agentSettingsSetYours, DaemonAPI.SetAgentSettingsRequest(settings: settings),
                       returning: DaemonAPI.AgentSettingsState.self)
    }

    /// `agentSettings/setFolder`.
    func setFolderAgentSettings(_ folder: String, _ settings: DaemonAPI.AgentSettings,
                                project: String? = nil) async throws -> DaemonAPI.AgentSettingsState {
        try await call(DaemonAPI.Method.agentSettingsSetFolder,
                       DaemonAPI.SetFolderAgentSettingsRequest(project: project, folder: folder, settings: settings),
                       returning: DaemonAPI.AgentSettingsState.self)
    }
}
