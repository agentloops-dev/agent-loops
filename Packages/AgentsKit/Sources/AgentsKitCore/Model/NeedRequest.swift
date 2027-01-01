import Foundation

/// Something an agent asked the person for (#3862, spec 3862 §1): a question, a secret or a
/// step, kept by the daemon in a file of its own. Needs You lists each open one as a row
/// (#3864): what is asked, who asked it, how long it has waited and how many sessions it
/// blocks. Its asker's session row is not listed there too; the request's row stands for it.
/// The wire's `Request`.
public struct NeedRequest: Codable, Sendable, Hashable, Identifiable {
    public enum Kind: String, Codable, Sendable { case decide, approve, account, step, secret }
    public enum State: String, Codable, Sendable { case open, answered, dropped }

    public struct Waiter: Codable, Sendable, Hashable {
        public var agent: UUID
        public var since: Date

        public init(agent: UUID, since: Date) {
            self.agent = agent
            self.since = since
        }
    }

    /// For an app request, the same id as its `ElicitationRequest`.
    public var id: UUID
    public var kind: Kind
    /// question, secret, handOff, permission, guardedChange or forge. A string, so a source
    /// a later daemon adds still reads.
    public var source: String
    public var state: State
    /// One line, for the row.
    public var title: String
    /// The part that depends on the source, kept as it came.
    public var detail: JSONValue
    public var folder: URL
    /// The session that asked.
    public var askedBy: UUID?
    /// Every session that waits on it; the asker first.
    public var waiters: [Waiter]
    public var askedAt: Date
    public var answeredAt: Date?
    public var answeredBy: JSONValue?
    /// A summary for the row; never a secret's value.
    public var answer: String?
    public var droppedWhy: String?
    /// A forge item's (#3865, #10725): an issue labelled needs-human or needs-account, or a pull
    /// request with a review requested from the person. The wire's `RequestForge`.
    public var forge: Forge?

    /// The wire's `RequestForge`: the forge item a request is (spec 3862 §4).
    public struct Forge: Codable, Sendable, Hashable {
        public struct ChecklistLine: Codable, Sendable, Hashable {
            public var text: String
            public var done: Bool

            public init(text: String, done: Bool) {
                self.text = text
                self.done = done
            }
        }

        /// github, gitlab, forgejo, …
        public var provider: String
        public var repo: String
        /// issue or pr.
        public var item: String
        public var number: Int
        public var url: URL
        /// needs-human or needs-account on an issue; review-requested on a pull request.
        public var label: String
        /// An issue's lines under its first "## What <name> does" heading.
        public var checklist: [ChecklistLine]
        /// A pull request's image links under its "## Screenshots" heading.
        public var screenshots: [URL]?
        public var author: String?
        /// agentsd's sweep sets it each time it sees the item open with its label (#10727).
        public var seenAt: Date

        public init(provider: String, repo: String, item: String, number: Int, url: URL, label: String,
                    checklist: [ChecklistLine] = [], screenshots: [URL]? = nil, author: String? = nil,
                    seenAt: Date) {
            self.seenAt = seenAt
            self.provider = provider
            self.repo = repo
            self.item = item
            self.number = number
            self.url = url
            self.label = label
            self.checklist = checklist
            self.screenshots = screenshots
            self.author = author
        }

        public var isPullRequest: Bool { item == "pr" }
        /// agentsd answers only a GitHub item; another forge's opens on that forge.
        public var isAnswerable: Bool { provider == "github" }
        /// The row's grey line: owner/repo#number.
        public var place: String { "\(repo)#\(number)" }
        /// Where the item opens, as its button says it.
        public var openWord: String { provider == "github" ? "Open on GitHub" : "Open" }
        /// How far its checklist is, for an issue with one: "1 of 3 steps done".
        public var progress: String? {
            guard !isPullRequest, !checklist.isEmpty else { return nil }
            let n = checklist.count
            return "\(checklist.filter(\.done).count) of \(n) \(n == 1 ? "step" : "steps") done"
        }
    }

    public var keepsOnArchive: Bool {
        detail["elicitation"]?["keepOnArchive"] == .bool(true)
    }

    public init(id: UUID, kind: Kind, source: String, state: State = .open, title: String,
                detail: JSONValue = .object([:]), folder: URL, askedBy: UUID?, waiters: [Waiter] = [],
                askedAt: Date) {
        self.id = id
        self.kind = kind
        self.source = source
        self.state = state
        self.title = title
        self.detail = detail
        self.folder = folder
        self.askedBy = askedBy
        self.waiters = waiters
        self.askedAt = askedAt
    }

    /// How many sessions wait on it: at least its asker.
    public var blocks: Int { max(waiters.count, askedBy == nil ? 0 : 1) }

    /// What the person must do, as the row's grey line starts.
    public var kindWord: String {
        switch kind {
        case .decide: "Question"
        case .approve: "Approval"
        case .account: "Account"
        case .step: "Step for you"
        case .secret: "Secret"
        }
    }

    /// The row's symbol for its kind (#4026): each kind its own, so it says what is asked. A
    /// step's hand taps, because a raised hand is a session that needs the person.
    public var symbol: String {
        switch kind {
        case .decide: "questionmark.bubble"
        case .approve: "checkmark.shield"
        case .account: "person.badge.plus"
        case .step: "hand.tap"
        case .secret: "key"
        }
    }

    /// The grey line after the kind: the asker, and how many it blocks when more than one. A
    /// secret's use (#4017) says the asker and where the value goes: its title says what is asked.
    /// A forge item's (#10725) says its kind and how far its checklist is; its place is the row's
    /// other grey line.
    public func line(asker: String?) -> String {
        let parts: [String?] = secretUse.map { [asker, $0.where] }
            ?? forge.map { [kindWord, $0.progress ?? ($0.isPullRequest ? "review requested" : nil)] } ?? [kindWord, asker]
        return (parts + [blocks > 1 ? "blocks \(blocks) sessions" : nil])
            .compactMap { $0 }.joined(separator: " · ")
    }

    /// The row's title: what is asked. A secret's use (#4017) names the secret first, as its
    /// banner does, so a narrow sidebar cuts the place and not the name.
    public func title(asker: String?) -> String {
        secretUse.map(\.title) ?? title
    }

    /// A terminal's `agents-secret NAME` (#4179): a secret's use with no session.
    public var isTerminal: Bool { askedBy == nil && (secretUse?.isTerminal == true || secretUse?.isPairing == true) }

    /// A use of a secret with Ask before use (#4015): its detail, when it is one.
    public var secretUse: SecretUse? {
        guard source == "secretUse", let use = try? detail["secretUse"]?.decode(SecretUse.self) else { return nil }
        return use
    }

    /// The wire's `RequestSecretUse`: the secret's name, never its value, and where agentsd
    /// puts the value.
    public struct SecretUse: Codable, Sendable, Hashable {
        /// fill (fill_secret), mcp (an HTTP MCP server's header, #4120),
        /// terminal (`agents-secret NAME` with no session's grant, #4179), account (a
        /// manage_accounts read of an account with Ask before use, #4163), or browser and screen
        /// (an agent's lease of the browser or the screen on a machine that asks, #4264), or
        /// workflow and connector (an agent asks to turn on its folder's workflow or approve its
        /// folder's connector, #4538: `place` is then the folder's name).
        public var use: String
        public var name: String
        /// The page's domain for a fill, owner/repo for CI, the server's name for MCP, the
        /// command that ran agents-secret for a terminal, as it says it.
        public var place: String
        /// The session's own secret (#3548): Always Approve is the same as Approve for This Session.
        public var sessionOnly: Bool?
        /// A Linux machine (#4058): an answer that allows the use goes signed with this
        /// device's lock key (`LockChannel.secretUseApproval`), or the machine refuses it.
        public var needsSignature: Bool?
        /// For account (#4163): the manage_accounts call that waits, such as get. `name` is then
        /// the account's service and address, and `place` its id.
        public var call: String?
        /// For screen (#4264): the app drive_screen names. `name` is then "the screen", and
        /// `place` the machine.
        public var app: String?
        /// For connector (#4538): the server's entry digest when the agent asked. Approve
        /// approves only that entry.
        public var digest: String?
        /// For pairing (#6875): the client id the terminal pairs with, which Approve names in
        /// the lock's addClient.
        public var client: String?
        /// For pairing (#6875): the terminal's machine lock key (P-256, X9.63).
        public var key: Data?

        /// The row's title (#4017): the secret first, as its banner says it. A workflow or a
        /// connector (#4538) names the change the agent asks the person to make.
        public var title: String {
            switch use {
            case "workflow": "Wants to turn on \(name)"
            case "connector": "Wants to approve \(name)"
            case "account": "Wants to read \(name)"
            case "pairing": "Wants to pair \(name)"
            default: "Wants to use \(name)"
            }
        }

        /// Whether `action` goes signed: it allows the use, on a machine that asks for a signature.
        public func signs(_ action: Action) -> Bool {
            needsSignature == true && action != .deny
        }

        /// A terminal's (#4179): agentsd cannot tell its caller from an agent outside its session.
        public var isTerminal: Bool { use == "terminal" }

        /// loops with no pairing (#6875): only Agent Loops on that Mac approves it, as it makes
        /// the code there.
        public var isPairing: Bool { use == "pairing" }

        /// The answers a device away from that Mac can give (the Remote, #6875): a pairing only
        /// Deny, as only that Mac makes its code.
        public var awayActions: [Action] { isPairing ? [.deny] : actions }

        /// What a device away from the Mac says for a pairing's Approve.
        public static let pairOnTheMac = "Approve it in Agent Loops on the Mac it asks from: that Mac makes its pairing code."

        /// Where the value goes, as the row's grey line says it. A terminal's says the known gap.
        public var `where`: String {
            switch use {
            case "mcp": "MCP server \(place)"
            case "terminal": "Terminal: \(place) · \(Self.terminalCaveat)"
            case "account": "Account: manage_accounts \(call ?? "get")"
            case "browser": "Browser on \(place)"
            case "screen": app.map { "Screen: \($0) on \(place)" } ?? "Screen on \(place)"
            case "workflow": "Workflow in \(place)"
            case "connector": "Connector in \(place)"
            case "pairing": "Terminal: \(place) · \(Self.terminalCaveat)"
            default: "Fill on \(place)"
            }
        }

        /// The known gap (#4179), as agentsd's banner says it.
        public static let terminalCaveat = "Agents cannot tell a terminal from an agent outside its session."

        /// The answers a person can give, in the order the row and the banner show them. A
        /// terminal's are once, for 1 hour and deny (#4179).
        public var actions: [Action] {
            if isTerminal { return [.once, .hour, .deny] }
            if isPairing { return [.once, .deny] }
            // A workflow's or a connector's (#4538): the change is made once, by Approve.
            if use == "workflow" || use == "connector" { return [.once, .deny] }
            return sessionOnly == true ? [.once, .session, .deny] : [.once, .session, .always, .deny]
        }
    }

    /// The wire's `RequestSecretUseAnswer.action`.
    public enum Action: String, Codable, Sendable, CaseIterable {
        case once, session, always, hour, deny

        /// The words on the row's menu, its swipes and the banner's buttons.
        public var word: String {
            switch self {
            case .once: "Approve"
            case .session: "Approve for This Session"
            case .always: "Always Approve"
            case .hour: "Approve for 1 Hour"
            case .deny: "Deny"
            }
        }
    }
}

public extension DaemonAPI.Method {
    /// The open requests to a person (#3863), every folder's.
    static let requestsList = "requests/list"
    /// A person's answer to a request (#3863): a secret's use (#4017), or a forge item's checklist
    /// or review (#10725).
    static let requestsAnswer = "requests/answer"
}

public extension DaemonAPI.Notification {
    /// A request opened, ended, or its waiters changed (#3863).
    static let requestsChanged = "requests/changed"
}

public extension DaemonAPI {
    struct RequestsListRequest: Codable, Sendable, Hashable {
        /// open (the default), ended or all.
        public var state: String?
        public var folder: String?

        public init(state: String? = nil, folder: String? = nil) {
            self.state = state
            self.folder = folder
        }
    }

    struct RequestsListResult: Codable, Sendable, Hashable {
        public var requests: [NeedRequest]
    }

    /// `requests/answer`'s params: the answer to a secret's use (#4017).
    struct RequestsAnswer: Codable, Sendable, Hashable {
        public struct Answer: Codable, Sendable, Hashable {
            public struct SecretUse: Codable, Sendable, Hashable {
                public var action: NeedRequest.Action
                /// The answer signed with this device's lock key, for a request that says
                /// needsSignature (#4058).
                public var approval: LockDelivery?
                /// For pairing (#6875): the client code this Mac made for the terminal.
                public var pairingCode: String?
            }

            /// An issue's checklist (#3865, #10725): the lines now ticked, by index.
            public struct Checklist: Codable, Sendable, Hashable {
                public var done: [Int]
            }

            /// A pull request's review (#5803, #10725): approve, or changes with the note.
            public struct Approval: Codable, Sendable, Hashable {
                public enum Action: String, Codable, Sendable { case approve, changes }
                public var action: Action
                public var note: String?
            }

            public var secretUse: SecretUse?
            public var checklist: Checklist?
            public var approval: Approval?
        }

        public var id: UUID
        public var answer: Answer

        public init(id: UUID, secretUse action: NeedRequest.Action, approval: LockDelivery? = nil, pairingCode: String? = nil) {
            self.id = id
            answer = Answer(secretUse: .init(action: action, approval: approval, pairingCode: pairingCode))
        }

        /// An issue's checklist answer (#10725): every line now ticked.
        public init(id: UUID, checklistDone done: [Int]) {
            self.id = id
            answer = Answer(checklist: .init(done: done.sorted()))
        }

        /// A pull request's review (#10725). An empty note goes as none.
        public init(id: UUID, review action: Answer.Approval.Action, note: String?) {
            self.id = id
            let note = note?.trimmingCharacters(in: .whitespacesAndNewlines)
            answer = Answer(approval: .init(action: action, note: note?.isEmpty == false ? note : nil))
        }
    }

    /// `requests/changed`'s params, and what `requests/answer` and `requests/drop` answer.
    struct RequestUpdate: Codable, Sendable, Hashable {
        public var request: NeedRequest
    }
}
