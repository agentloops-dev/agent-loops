public extension DaemonAPI {
    struct WorkGoalStripRequest: Codable, Sendable {
        public let project: String

        public init(project: String) { self.project = project }
    }

    struct WorkGoalStrip: Codable, Sendable {
        public let goals: [WorkGoalSummary]
        public let resolving: Bool
    }

    struct WorkGoalSummary: Codable, Sendable, Identifiable {
        public let ref: String
        public let title: String
        public let done: Int
        public let total: Int
        public let open: Int
        public let blocked: Int
        public let unresolved: Int
        public var readyCount: Int?
        public let issueRefs: [String]?
        public let status: WorkGoalStatus
        /// The intended outcome, as Markdown (#8027).
        public let description: String?
        /// The rest of the document, without its title and intended outcome (#8027).
        public let document: String?
        /// The open issues, in the work order of forge/next (#8027).
        public let issues: [WorkLaneIssue]?
        /// The document as Docs names it (`<forge>:doc:<repo>#<path>`, #8175): a relative link in its
        /// Markdown is read against the path after `#`. Nil when the host could not read it.
        public var docRef: String?

        public var id: String { ref }
    }

    enum WorkGoalStatus: String, Codable, Sendable {
        case noIssues, unknown, blocked, inProgress, done
    }
}

public extension DaemonAPI.Method {
    static let workGoalStrip = "work/goal-strip"
}
