import Foundation

/// The control plane's one person (#994, #10657) and the machines that ask to join as theirs.
///
/// One person owns the control plane and every client and machine that joins it: the local
/// owner, or the hosted account's person. People, roles and invites are removed (#10657).
public extension DaemonAPI {
    /// Who a client belongs to, in `control/status`.
    struct ControlPerson: Codable, Sendable, Hashable {
        public var id: String
        public var name: String
        public var localOwner: Bool?
        /// How this person signs in (#995); nil from an older control plane.
        public var signIns: [SignIn]?
    }

    /// One way a person signs in: `local` for the local owner, or an outside provider.
    struct SignIn: Codable, Sendable, Hashable {
        public var provider: String
        public var account: String?
        public var email: String?
        public var login: String?
        public var added: Date?

        public init(provider: String, account: String? = nil, email: String? = nil, login: String? = nil,
                    added: Date? = nil) {
            self.provider = provider
            self.account = account
            self.email = email
            self.login = login
            self.added = added
        }
    }

    /// A started machine in `machines/deletePreview` (#3979). `unknown` says why it could not be asked.
    struct StartedMachinePreview: Codable, Sendable, Hashable {
        public var host: MachineRef
        public var name: String
        public var state: String
        public var unpushed: [UnpushedWork]
        public var unknown: String?

        public init(host: MachineRef, name: String, state: String, unpushed: [UnpushedWork] = [], unknown: String? = nil) {
            self.host = host
            self.name = name
            self.state = state
            self.unpushed = unpushed
            self.unknown = unknown
        }
    }

    /// A worktree with work that is not pushed: commits ahead of its upstream, commits on a
    /// branch with no upstream (`unmerged`), or changes not committed.
    struct UnpushedWork: Codable, Sendable, Hashable {
        public var folder: URL
        public var worktree: URL
        public var branch: String?
        public var ahead: Int?
        public var unmerged: Int?
        public var uncommitted: Int?

        public init(folder: URL, worktree: URL, branch: String? = nil, ahead: Int? = nil, unmerged: Int? = nil,
                    uncommitted: Int? = nil) {
            self.folder = folder
            self.worktree = worktree
            self.branch = branch
            self.ahead = ahead
            self.unmerged = unmerged
            self.uncommitted = uncommitted
        }
    }

    /// A machine waiting for approval, with the code it shows: `machines/joinRequests` and
    /// `control/joinRequested`. `for` names whose it is to be; empty when it names no one.
    struct JoinRequest: Codable, Sendable, Hashable, Identifiable {
        public var request: String
        public var name: String
        public var platform: String
        public var code: String
        public var expires: Date
        public var forUser: String
        public var forName: String?

        private enum CodingKeys: String, CodingKey {
            case request, name, platform, code, expires
            case forUser = "for"
            case forName
        }

        public init(request: String, name: String, platform: String, code: String, expires: Date,
                    forUser: String, forName: String? = nil) {
            self.request = request
            self.name = name
            self.platform = platform
            self.code = code
            self.expires = expires
            self.forUser = forUser
            self.forName = forName
        }

        public var id: String { request }
    }

    /// `GET /v1/join/<request>`, as a machine with no code reads it while it waits: still
    /// waiting, or how it ended. Once approved, its host, and the control plane's key and
    /// name, which the machine keeps as a code's would give it.
    struct MachineJoinDecision: Codable, Sendable, Hashable {
        public enum Result: String, Codable, Sendable, Hashable {
            case waiting, approved, denied, expired
        }

        public var result: Result
        public var host: MachineRef?
        public var controlKey: Data?
        public var name: String?

        public init(result: Result, host: MachineRef? = nil, controlKey: Data? = nil, name: String? = nil) {
            self.result = result
            self.host = host
            self.controlKey = controlKey
            self.name = name
        }
    }

    /// `machines/approveJoin`, `machines/denyJoin`.
    struct JoinRequestDecide: Codable, Sendable, Hashable {
        public var request: String

        public init(request: String) { self.request = request }
    }

    /// `machines/approveJoin`'s answer: the machine's new host.
    struct JoinApproved: Codable, Sendable, Hashable {
        public var host: MachineRef
    }

    /// `control/joinDecided`: a request ended, approved or not, so every card for it goes.
    struct JoinDecided: Codable, Sendable, Hashable {
        public var request: String
        public var result: String
    }
}

public extension DaemonAPI.Method {
    /// `Empty` → `[JoinRequest]`: the machines waiting for this person's approval, with those
    /// that name no person (#994).
    static let hostsJoinRequests = "machines/joinRequests"
    /// `JoinRequestDecide` → `JoinApproved` (#994).
    static let hostsApproveJoin = "machines/approveJoin"
    /// `JoinRequestDecide` → `{}` (#994).
    static let hostsDenyJoin = "machines/denyJoin"
}

public extension DaemonAPI.Notification {
    /// `JoinRequest`: a machine asks to join (#994).
    static let controlJoinRequested = "control/joinRequested"
    /// `JoinDecided`: a request ended (#994).
    static let controlJoinDecided = "control/joinDecided"
}

/// The machines waiting for approval, as a client keeps them: one card each, newest
/// last, and none past its end (#994).
public struct JoinRequestQueue: Sendable, Hashable {
    public private(set) var requests: [DaemonAPI.JoinRequest] = []

    public init(_ requests: [DaemonAPI.JoinRequest] = []) {
        replace(with: requests)
    }

    /// What `machines/joinRequests` said, in place of what was kept.
    public mutating func replace(with listed: [DaemonAPI.JoinRequest]) {
        requests = []
        for request in listed { add(request) }
    }

    /// `control/joinRequested`: a new card, or the same one again in place.
    public mutating func add(_ request: DaemonAPI.JoinRequest) {
        if let index = requests.firstIndex(where: { $0.request == request.request }) {
            requests[index] = request
        } else {
            requests.append(request)
        }
    }

    /// `control/joinDecided`, or an answer from here: the card goes.
    public mutating func remove(_ request: String) {
        requests.removeAll { $0.request == request }
    }

    /// The cards to show at `now`: a request past its end is not.
    public func open(at now: Date = Date()) -> [DaemonAPI.JoinRequest] {
        requests.filter { $0.expires > now }
    }
}

/// The words the approval card and the control plane's refusals are shown in, the same on
/// the Mac and the Remote.
public enum PeopleWords {
    /// "agents/fix (2 commits not pushed, changes not committed)": a worktree by its branch,
    /// or its folder's name when it has none.
    public static func unpushedWords(_ work: DaemonAPI.UnpushedWork) -> String {
        let name = work.branch ?? work.worktree.lastPathComponent
        var what: [String] = []
        if let ahead = work.ahead, ahead > 0 {
            what.append("\(ahead) \(ahead == 1 ? "commit" : "commits") not pushed")
        } else if work.ahead == nil, let unmerged = work.unmerged, unmerged > 0 {
            what.append("\(unmerged) \(unmerged == 1 ? "commit" : "commits") never pushed")
        }
        if let uncommitted = work.uncommitted, uncommitted > 0 {
            what.append("changes not committed")
        }
        return what.isEmpty ? name : "\(name) (\(what.joined(separator: ", ")))"
    }

    /// The card's first line: "studio wants to join as you", "… as Sam", or "… It names
    /// no person."
    public static func joinTitle(_ request: DaemonAPI.JoinRequest, you: String?) -> String {
        "\(request.name) \(joinWants(request, you: you))"
    }

    /// The card's first line after the machine's name, which the card draws in bold.
    public static func joinWants(_ request: DaemonAPI.JoinRequest, you: String?) -> String {
        if request.forUser.isEmpty { return "wants to join. It names no person." }
        if let you, request.forUser == you { return "wants to join as you" }
        let name = request.forName.flatMap { $0.isEmpty ? nil : $0 } ?? request.forUser
        return "wants to join as \(name)"
    }

    /// "Check that the machine shows 4F7-2KQ."
    public static func joinCode(_ request: DaemonAPI.JoinRequest) -> String {
        "Check that the machine shows \(request.code)."
    }

    /// "Linux machine", from the platform it said.
    public static func platform(_ platform: String) -> String {
        switch platform.lowercased() {
        case "darwin", "macos", "mac": "Mac"
        case "linux": "Linux machine"
        case "windows": "Windows machine"
        case "": "Machine"
        default: platform
        }
    }

    /// A refusal from the control plane, in its own words; an older control plane that
    /// does not know the method says so.
    public static func refusal(_ error: any Error) -> String {
        if let error = error as? JSONRPCError {
            return error.code == JSONRPCError.methodNotFound
                ? "This control plane does not know this yet. Update it."
                : error.message
        }
        return "The control plane can’t be reached."
    }

    /// Rotate Control Key… (#997, spec 736 FR-043), with a confirmation.
    public static let rotateTitle = "Rotate the control key?"
    public static let rotateMessage = "Every client and machine connects again and takes the new key, with no new pairing. One that does not connect in the next 30 days has to pair again."
    public static let rotateFoot = "Rotate the control plane’s key if you think someone copied it."
    public static let rotated = "The control key was rotated. Each client and machine takes the new key when it connects again."
}
