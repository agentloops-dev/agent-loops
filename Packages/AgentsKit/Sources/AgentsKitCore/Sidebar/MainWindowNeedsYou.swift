import Foundation

/// The Needs you page in the new main window (#10430): one flat list of every ask, oldest first,
/// with no sub-menu. With nothing picked, the detail column shows how many of each kind wait.
public enum MainWindowNeedsYou {
    public static let title = "Needs you"
    public static let emptyTitle = "Nothing needs you"
    public static let emptyLine = "Approvals, sign-ins and agent questions show here. The sidebar row hides itself until one comes."
    public static let pickOne = "Pick one to answer it."
    public static let reading = "Reading…"
    public static let answeredElsewhere = "Answered on another client"
    /// How long the settled line of an ask answered elsewhere stays (#10430).
    public static let settledSeconds: TimeInterval = 4

    /// What an ask is, in the words of the big numbers.
    public enum Kind: String, CaseIterable, Sendable {
        case machines, signIns, secrets, connectors, approvals, agentQuestions

        public var title: String {
            switch self {
            case .machines: "Machines"
            case .signIns: "Sign-ins"
            case .secrets: "Secrets"
            case .connectors: "Connectors"
            case .approvals: "Approvals"
            case .agentQuestions: "Agent questions"
            }
        }
    }

    /// One ask, as a row of the list: the model gathers them and the page draws them.
    public struct Row: Identifiable, Hashable, Sendable {
        public let id: String
        public let kind: Kind
        public let title: String
        /// Project and machine, or what kind of ask it is.
        public let line2: String
        public let preview: String
        public let since: Date?
        /// When it can no longer be answered (a code that lasts ten minutes), or nil.
        public let ends: Date?
        /// A forge item's (#10727): the last sweep that saw it open, or nil for an ask that no
        /// sweep reads again.
        public let seenAt: Date?

        public init(id: String, kind: Kind, title: String, line2: String, preview: String, since: Date?, ends: Date? = nil,
                    seenAt: Date? = nil) {
            self.ends = ends
            self.seenAt = seenAt
            self.id = id
            self.kind = kind
            self.title = title
            self.line2 = line2
            self.preview = preview
            self.since = since
        }
    }

    /// An ask older than this is old data, not a wait (#10478). The daemon keeps a request 90 days
    /// (#6718); the list shows only the last 30.
    public static let staleAfter: TimeInterval = 30 * 24 * 3600

    /// A forge item the sweep has not seen for this long is old data (#10727). agentsd sweeps every
    /// 5 minutes, so an item still open is seen again long before.
    public static let forgeStaleAfter: TimeInterval = 3600

    /// Whether the person can still answer it (#10478): its code has not run out, and it is not
    /// old data that no one cleared. A forge item is old data when the sweep has not seen it for
    /// an hour, at any age (#10727); another ask when it was asked more than 30 days ago.
    public static func answerable(_ row: Row, now: Date = Date()) -> Bool {
        if let ends = row.ends, ends <= now { return false }
        if let seenAt = row.seenAt { return now.timeIntervalSince(seenAt) <= forgeStaleAfter }
        if let since = row.since, now.timeIntervalSince(since) > staleAfter { return false }
        return true
    }

    /// Whether the session that asked can still take an answer: one that was stopped or archived
    /// cannot, so its ask is not shown (#10478). One that ended its turn to wait for the answer
    /// can (#10624): the daemon keeps its request, and the answer starts it again.
    public static func canAnswer(askerState: AgentState?) -> Bool {
        switch askerState {
        case .starting, .running, .waitingOnUser, .finished: true
        default: false
        }
    }

    /// Whether a request the daemon holds (a secret's use, a question) is on the list: one of no
    /// session (a forge item, a terminal's `agents-secret`) is; one from a session is while that
    /// session can take the answer (#10624). A session this client does not hold is archived or
    /// gone, as the live ones are all held, so its request is not listed (#10621).
    @MainActor
    public static func lists(_ request: NeedRequest, in work: AgentsModel) -> Bool {
        guard let asker = request.askedBy else { return true }
        guard let agent = work.agent(asker) else { return false }
        return canAnswer(askerState: agent.state)
    }

    /// Oldest first, so the one that has waited longest is on top; an ask with no time goes last.
    public static func ordered(_ rows: [Row]) -> [Row] {
        var seen = Set<String>()
        return rows.filter { seen.insert($0.id).inserted }.enumerated().sorted { left, right in
            switch (left.element.since, right.element.since) {
            case let (a?, b?) where a != b: return a < b
            case (_?, nil): return true
            case (nil, _?): return false
            default: return left.offset < right.offset
            }
        }.map(\.element)
    }

    /// How many of each kind wait, in the kinds' order, with the ones that have none too.
    public static func counts(_ rows: [Row]) -> [(kind: Kind, count: Int)] {
        Kind.allCases.map { kind in (kind: kind, count: rows.count { $0.kind == kind }) }
    }

    /// The count the sidebar row shows, nil while nothing waits (the row is hidden then).
    public static func badge(_ rows: [Row]) -> Int? { rows.isEmpty ? nil : rows.count }

    /// The list's head: "6 asks".
    public static func countLine(_ count: Int) -> String {
        count == 0 ? "Nothing waits" : count == 1 ? "1 ask" : "\(count) asks"
    }

    /// The detail's title with nothing picked: "6 need you".
    public static func headline(_ count: Int) -> String { count == 1 ? "1 needs you" : "\(count) need you" }

    /// The row's time: the age, or "Answered" once it was answered elsewhere.
    public static func trailing(_ row: Row, now: Date = Date()) -> String {
        row.since.map { LastUpdate.age(since: $0, now: now) } ?? ""
    }
}
