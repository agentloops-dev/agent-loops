import Foundation

/// The Commit trailers group of Settings ▸ Agents ▸ Agent Settings (#6373, #10659): one switch for
/// each trailer of an agent's commits, in two groups. The machine reads each one from
/// `commitTrailers.<key>`, the folder's before yours (`agentsettings.Trailers`); this draws it.
public enum CommitTrailerWords {
    public static let title = "Commit trailers"
    public static let intro = "Lines at the end of each commit that an agent makes."
    public static let previewTitle = "Preview"
    public static let previewScope = "the squash commit of a pull request, in a folder with no value of its own"
    public static let tryAgain = "Retry"

    /// The two groups of trailers.
    public enum Kind: String, CaseIterable, Sendable {
        /// A record of agent work.
        case record
        /// What the work cost.
        case spend

        public var title: String {
            switch self {
            case .record: "Record"
            case .spend: "Spend"
            }
        }

        public var line: String {
            switch self {
            case .record: "who and what made the commit"
            case .spend: "what the work cost"
            }
        }
    }

    public struct Trailer: Hashable, Sendable, Identifiable {
        public var key: String
        public var kind: Kind
        /// What applies when nothing sets it: every trailer on but Cost.
        public var isOnByDefault: Bool
        /// An example value, in the mono font under the name, and in the Preview: as the daemon
        /// writes it (`spendTrailers`: `$1.84`, `in=412.0k out=38.0k`, `47m`).
        public var example: String
        public var id: String { key }
    }

    /// Every trailer, in the order of a commit's block (the daemon's `trailerBlockOrder`). There
    /// is no Co-authored-by: it is the runtime's own line, which the app never adds, changes or
    /// removes (#7174), so it has no switch.
    public static let trailers: [Trailer] = [
        Trailer(key: "Managed-by", kind: .record, isOnByDefault: true, example: "Agent Loops <noreply@agentloops.dev>"),
        Trailer(key: "Runtime", kind: .record, isOnByDefault: true, example: "claude-code"),
        Trailer(key: "Model", kind: .record, isOnByDefault: true, example: "opus-5-5"),
        Trailer(key: "Session", kind: .record, isOnByDefault: true, example: "4f2c9a1e-…"),
        Trailer(key: "Fixes", kind: .record, isOnByDefault: true, example: "#6334"),
        Trailer(key: "Epic", kind: .record, isOnByDefault: true, example: "#5627"),
        Trailer(key: "Requested-by", kind: .record, isOnByDefault: true, example: "alexec"),
        Trailer(key: "Approved-by", kind: .record, isOnByDefault: true, example: "alexec"),
        Trailer(key: "Cost", kind: .spend, isOnByDefault: false, example: "$1.84"),
        Trailer(key: "Tokens", kind: .spend, isOnByDefault: true, example: "in=412.0k out=38.0k"),
        Trailer(key: "Duration", kind: .spend, isOnByDefault: true, example: "47m"),
    ]

    public static func trailers(_ kind: Kind) -> [Trailer] { trailers.filter { $0.kind == kind } }

    /// The trailer's value in force: the folder's, else yours, else its default.
    public static func isOn(_ trailer: Trailer, yours: DaemonAPI.AgentSettings?, folder: DaemonAPI.AgentSettings? = nil) -> Bool {
        let value = folder?.commitTrailers?[trailer.key] ?? yours?.commitTrailers?[trailer.key]
        return value.map { $0 == .on } ?? trailer.isOnByDefault
    }

    /// Your value for the trailer; nil when you do not set it.
    public static func yours(_ trailer: Trailer, in settings: DaemonAPI.AgentSettings) -> Bool? {
        settings.commitTrailers?[trailer.key].map { $0 == .on }
    }

    /// `settings` with a value for the trailer. A key this build does not know is kept.
    public static func setting(_ settings: DaemonAPI.AgentSettings, _ trailer: Trailer, on: Bool) -> DaemonAPI.AgentSettings {
        var s = settings
        var map = s.commitTrailers ?? [:]
        map[trailer.key] = on ? .on : .off
        s.commitTrailers = map
        return s
    }

    /// The block a pull request's squash commit gets (`commit_trailers` with `pr`), with each trailer
    /// that is on, and its example value in the daemon's format (#6532). A commit on a
    /// branch gets `Refs` in place of `Fixes`, and no `Approved-by`: only the squash has those.
    public static func preview(_ isOn: (Trailer) -> Bool) -> [String] {
        trailers.filter(isOn).map { "\($0.key): \($0.example)" }
    }

    /// A failed save's line: the switch is back where it was.
    public static func failed(_ trailer: Trailer, wasOn: Bool, reason: String) -> String {
        "Not saved: \(reason) \(trailer.key) is \(wasOn ? "On" : "Off") again."
    }
}
