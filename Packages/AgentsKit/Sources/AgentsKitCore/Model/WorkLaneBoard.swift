import Foundation

public extension DaemonAPI {
    struct WorkLaneBoardRequest: Codable, Sendable {
        public let project: String
        /// Join each lane to its live lead and the folder a lead starts in (#8106, #9991).
        public var leads: Bool?

        public init(project: String, leads: Bool? = nil) {
            self.project = project
            self.leads = leads
        }
    }

    struct WorkLaneBoard: Codable, Sendable {
        public let lanes: [WorkLaneColumn]
        public let resolving: Bool
        /// The project's leads could not be read now (#8106); nil when they could.
        public var leadsUnavailable: Bool?
    }

    struct WorkLaneColumn: Codable, Sendable, Identifiable {
        public let ref: String
        public let title: String
        public let issues: [WorkLaneIssue]
        public let incomplete: Bool
        public var readyCount: Int?
        /// The rationale, as Markdown (#8027).
        public let description: String?
        /// The rest of the document, without its title and rationale (#8027).
        public let document: String?
        /// The document as Docs names it (`<forge>:doc:<repo>#<path>`, #8175): a relative link in its
        /// Markdown is read against the path after `#`. Nil when the host could not read it.
        public var docRef: String?
        /// The lane's live lead, when the request asked for leads (#8106).
        public var lead: WorkLead?
        /// A folder on this machine in the lane's repo, where its lead starts (#8106).
        public var folder: URL?
        /// The machine this column was read from, and whether its leads could be read (#9991); set by the app, not sent.
        public var host: String?
        public var leadsUnavailable: Bool?

        public var id: String { ref }

        private enum CodingKeys: String, CodingKey {
            case ref, title, issues, incomplete, readyCount, description, document, docRef, lead, folder
        }
    }

    struct WorkLaneIssue: Codable, Sendable, Identifiable {
        public let ref: String
        public let title: String
        public let blockers: [WorkLaneBlocker]
        /// The issue's priority, as forge/next reads it: high, medium or low; nil for none (#8027).
        public var priority: String?
        /// The issue is on hold (#8027); nil when it is not.
        public var onHold: Bool?
        /// An issue it is blocked by is still open (#8027); nil when none is.
        public var blocked: Bool?
        /// The sessions on the host that are not archived and work on it (#8027); nil when none.
        public var sessions: [WorkLaneSession]?

        public var id: String { ref }
    }

    /// A session on an issue of Goals or Lanes (#8027).
    struct WorkLaneSession: Codable, Sendable, Identifiable, Hashable {
        public let id: String
        public let title: String
        public let state: AgentState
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
