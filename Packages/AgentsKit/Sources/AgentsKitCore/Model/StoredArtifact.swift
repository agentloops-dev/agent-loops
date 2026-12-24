import Foundation

public extension DaemonAPI {
    struct ArtifactPublishedNotification: Codable, Equatable, Sendable {
        public let agentID: UUID
        public let project: String
        public let versionRef: String
    }

    struct ArtifactBranchHeads: Codable, Sendable {
        public let head: String
        public let heads: [String]?
    }

    struct StoredArtifact: Codable, Identifiable, Sendable {
        public let id: String
        public let ref: String
        public let name: String
        public let kind: String
        public let labels: [String: String]?
        public var head: String
        public let heads: [String]?
        public let branches: [String: ArtifactBranchHeads]?
        public let latestBranch: String?
        public let updated: String
        public let size: Int64?
    }

    struct ArtifactListRequest: Codable, Hashable, Sendable {
        public let topic: String
        public let name: String?
        public let kind: String?
        public let label: String?
        public var cursor: String?
        public let project: String?

        public init(topic: String, name: String? = nil, kind: String? = nil, label: String? = nil,
                    cursor: String? = nil, project: String? = nil) {
            self.topic = topic
            self.project = project
            self.name = name
            self.kind = kind
            self.label = label
            self.cursor = cursor
        }
    }

    /// artifacts/search (#5961): a project's artifacts whose name or head text matches, best first.
    struct ArtifactSearchRequest: Codable, Hashable, Sendable {
        public let topic: String
        public let text: String
        public let kind: String?
        /// A label key: chosen before the best are cut to a page (#8381).
        public let label: String?

        public init(topic: String, text: String, kind: String? = nil, label: String? = nil) {
            self.topic = topic
            self.text = text
            self.kind = kind
            self.label = label
        }
    }

    /// artifacts/owned (#7995): the owned documents that a prompt in this folder can attach.
    struct OwnedDocumentsAsk: Codable, Hashable, Sendable {
        public let folder: URL

        public init(folder: URL) { self.folder = folder }
    }

    /// An owned document, attached by its ref. The host checks it out before the prompt goes.
    struct OwnedDocument: Codable, Hashable, Sendable {
        public let ref: String
        public let path: String
        public let title: String

        public init(ref: String, path: String, title: String) {
            self.ref = ref
            self.path = path
            self.title = title
        }
    }

    struct OwnedDocumentList: Codable, Sendable {
        public let documents: [OwnedDocument]
    }

    struct ArtifactListPage: Codable, Sendable {
        public let artifacts: [StoredArtifact]
        public let next: String?
    }

    struct StoredArtifactVersion: Codable, Identifiable, Sendable {
        public let number: Int
        public let digest: String
        public let ref: String
        public let created: String
        public let author: String
        public let capture: String?
        public let branch: String?
        public let revision: String?
        public let layers: [StoredArtifactLayer]?
        public let tombstone: Bool?
        public let retainUntil: String?
        public let hold: Bool?
        public let enforcement: String?
        public let lockMode: String?

        public var id: String { ref }
    }

    struct StoredArtifactLayer: Codable, Sendable {
        public let mediaType: String
        public let digest: String
        public let title: String?
        public let size: Int64
        public var data: Data?
    }

    struct ArtifactReadRequest: Encodable, Sendable {
        public let ref: String
        public let content: Bool
        public let projectScoped = true
        public let project: String?

        public init(ref: String, content: Bool, project: String? = nil) {
            self.ref = ref
            self.content = content
            self.project = project
        }
    }

    struct ArtifactRead: Decodable, Sendable {
        public let artifact: StoredArtifact
        public let version: StoredArtifactVersion
    }

    struct ArtifactHistoryRequest: Encodable, Sendable {
        public let ref: String
        public let before: Int?
        public let branch: String?
        public let projectScoped = true

        public init(ref: String, before: Int? = nil, branch: String? = nil) {
            self.ref = ref
            self.before = before
            self.branch = branch
        }
    }

    struct ArtifactHistoryPage: Decodable, Sendable {
        public let versions: [StoredArtifactVersion]
        public let next: Int?
    }

    struct ArtifactRestoreRequest: Encodable, Sendable {
        public let ref: String
        public let version: String
        public let expectedHead: String
        public let branch: String?

        public init(ref: String, version: String, expectedHead: String, branch: String? = nil) {
            self.ref = ref
            self.version = version
            self.expectedHead = expectedHead
            self.branch = branch
        }
    }
}

public extension Sequence where Element == DaemonAPI.StoredArtifact {
    /// Newest `updated` first; ties by name as a person counts, then by ref (#10444).
    func newestFirst() -> [DaemonAPI.StoredArtifact] {
        func time(_ artifact: DaemonAPI.StoredArtifact) -> Date {
            (try? Date.ISO8601FormatStyle(includingFractionalSeconds: true).parse(artifact.updated))
                ?? (try? Date.ISO8601FormatStyle().parse(artifact.updated)) ?? .distantPast
        }
        return sorted { a, b in
            let (x, y) = (time(a), time(b))
            if x != y { return x > y }
            let order = a.name.localizedStandardCompare(b.name)
            if order != .orderedSame { return order == .orderedAscending }
            return a.ref < b.ref
        }
    }
}
