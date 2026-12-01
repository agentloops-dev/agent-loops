public extension DaemonAPI {
    struct WorkLaneBoardRequest: Codable, Sendable {
        public let project: String

        public init(project: String) { self.project = project }
    }

    struct WorkLaneBoard: Codable, Sendable {
        public let lanes: [WorkLaneColumn]
        public let resolving: Bool
    }

    struct WorkLaneColumn: Codable, Sendable, Identifiable {
        public let ref: String
        public let title: String
        public let issues: [WorkLaneIssue]
        public let incomplete: Bool
        /// The rationale, as Markdown (#8027).
        public let description: String?
        /// The rest of the document, without its title and rationale (#8027).
        public let document: String?

        public var id: String { ref }
    }

    struct WorkLaneIssue: Codable, Sendable, Identifiable {
        public let ref: String
        public let title: String
        public let blockers: [WorkLaneBlocker]

        public var id: String { ref }
    }

    struct WorkLaneBlocker: Codable, Sendable, Identifiable {
        public let ref: String
        public let lanes: [WorkLaneName]
        public let unresolved: Bool

        public var id: String { ref }
    }

    struct WorkLaneName: Codable, Sendable, Identifiable {
        public let ref: String
        public let title: String

        public var id: String { ref }
    }
}

public extension DaemonAPI.Method {
    static let workLaneBoard = "work/lane-board"
}
