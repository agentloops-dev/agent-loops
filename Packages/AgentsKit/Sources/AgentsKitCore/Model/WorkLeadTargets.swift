import Foundation

/// Lane and issue lead targets (#8105, #7946): the web page reads and starts them (#8106), so
/// WebSignatures names their types. The Mac's link to the web page is #7949.
public extension DaemonAPI {
    /// What a lead leads: a lane (kind `lane`) or an issue (kind `issue`), by its full ref.
    struct LeadTarget: Codable, Sendable, Hashable {
        public let kind: String
        public let ref: String

        public init(kind: String, ref: String) {
            self.kind = kind
            self.ref = ref
        }
    }

    /// A target's lead: its session, the machine it is on, and its state (pending, queued,
    /// active or ended).
    struct WorkLead: Codable, Sendable, Hashable {
        public let target: LeadTarget
        public let session: String
        public let machine: String
        public let state: String
        public let version: Int
        public let updatedAt: Date
    }

    /// work/lead: one target's lead, in a folder's scope.
    struct WorkLeadRequest: Codable, Sendable {
        public let target: LeadTarget
        public let folder: URL

        public init(target: LeadTarget, folder: URL) {
            self.target = target
            self.folder = folder
        }
    }

    /// work/lead's answer: the lead, or none.
    struct WorkLeadAnswer: Codable, Sendable {
        public let lead: WorkLead?
    }

    /// work/start-lead: start the target's lead, through its one reservation.
    struct WorkStartLeadRequest: Codable, Sendable {
        public let target: LeadTarget
        public let folder: URL
        public let requestId: String
        public var start: ForgeStart?
        public var runtimeId: String?

        public init(target: LeadTarget, folder: URL, requestId: String, start: ForgeStart? = nil, runtimeId: String? = nil) {
            self.target = target
            self.folder = folder
            self.requestId = requestId
            self.start = start
            self.runtimeId = runtimeId
        }
    }

    /// Why work/start-lead started nothing: full, closed, unavailable or invalid, with words.
    struct WorkLeadRefusal: Codable, Sendable, Hashable {
        public let code: String
        public let message: String
    }

    /// work/start-lead's answer: the lead (started says this call made it), or the refusal.
    struct WorkStartLead: Codable, Sendable {
        public let lead: WorkLead?
        public let started: Bool?
        public let refusal: WorkLeadRefusal?
    }
}

public extension DaemonAPI.Method {
    static let workLead = "work/lead"
    static let workStartLead = "work/start-lead"
}
