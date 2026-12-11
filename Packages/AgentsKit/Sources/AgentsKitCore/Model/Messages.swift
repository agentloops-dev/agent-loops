import Foundation

/// `messages/conversations` and `messages/read` (#4343): the conversations of a machine's messaging
/// connectors, the ones that follow the messaging contract (docs/reference/messaging-contract.md),
/// and one conversation's messages. The data behind the Messages page (#4344); `messages/reply`
/// is the person's own reply from it (#4345).
public extension DaemonAPI {
    /// Who sent a channel message (#1762): the channel's kind (slack, email) and the sender on it.
    struct ChannelSender: Codable, Sendable, Hashable {
        public struct DKIM: Codable, Sendable, Hashable {
            public var result: String
            public var domain: String?

            public init(result: String, domain: String? = nil) {
                self.result = result
                self.domain = domain
            }
        }

        public var channel: String
        public var identity: String
        public var name: String?
        public var email: String?
        public var dkim: DKIM?

        public init(channel: String, identity: String, name: String? = nil, email: String? = nil, dkim: DKIM? = nil) {
            self.channel = channel
            self.identity = identity
            self.name = name
            self.email = email
            self.dkim = dkim
        }
    }

    /// One conversation as a connector's `list_conversations` gave it: a channel, a space, a direct
    /// chat or a mail thread.
    struct MessagingConversation: Codable, Sendable, Hashable {
        public enum Kind: String, Codable, Sendable, Hashable { case channel, direct, thread }

        /// The service: slack, email, googlechat, whatsapp, or the server's own word.
        public var source: String
        /// The server's id, which `messages/read` takes. Opaque.
        public var id: String
        public var title: String
        public var kind: Kind
        /// The service's own count of unread messages; nil when it does not say.
        public var unread: Int?
        /// The newest message's time, RFC 3339 as the connector wrote it (not a `WireDate`).
        public var lastActivity: String?
        /// Who sent the newest message; nil when the service's list does not say (a Slack channel).
        public var sender: ChannelSender?
        public var link: String?

        public var lastActivityDate: Date? { lastActivity.flatMap(MessagesList.date) }

        public init(source: String, id: String, title: String, kind: Kind, unread: Int? = nil,
                    lastActivity: String? = nil, sender: ChannelSender? = nil, link: String? = nil) {
            self.source = source
            self.id = id
            self.title = title
            self.kind = kind
            self.unread = unread
            self.lastActivity = lastActivity
            self.sender = sender
            self.link = link
        }
    }

    /// One message of a conversation. `text` is outside content: drawn as Markdown that loads nothing (no HTML, no image from the network).
    struct MessagingMessage: Codable, Sendable, Hashable, Identifiable {
        public var id: String
        public var conversation: String
        public var sender: ChannelSender
        /// RFC 3339, as the connector wrote it (not a `WireDate`).
        public var time: String
        public var text: String
        public var thread: String?
        public var link: String?

        public var date: Date? { MessagesList.date(time) }

        public init(id: String, conversation: String, sender: ChannelSender, time: String, text: String,
                    thread: String? = nil, link: String? = nil) {
            self.id = id
            self.conversation = conversation
            self.sender = sender
            self.time = time
            self.text = text
            self.thread = thread
            self.link = link
        }
    }

    struct MessagesConversationsRequest: Codable, Sendable, Hashable {
        public var folder: String?
        public var cursor: String?
        public var limit: Int?
        public var unread: Bool?

        public init(folder: String? = nil, cursor: String? = nil, limit: Int? = nil, unread: Bool? = nil) {
            self.folder = folder
            self.cursor = cursor
            self.limit = limit
            self.unread = unread
        }
    }

    /// One conversation of the list: the connector it is on (its name in mcp.json, and a folder that
    /// reaches it), and the conversation. `replyAs` is who a reply goes as (the Slack bot, the
    /// WhatsApp number); nil when the connector cannot send, so the page has no reply field (#4345).
    struct MessagesConversation: Codable, Sendable, Hashable {
        public var server: String
        public var folder: String
        public var conversation: MessagingConversation
        public var replyAs: String?

        public init(server: String, folder: String, conversation: MessagingConversation, replyAs: String? = nil) {
            self.server = server
            self.folder = folder
            self.conversation = conversation
            self.replyAs = replyAs
        }
    }

    /// A connector the list could not read, and why.
    struct MessagesError: Codable, Sendable, Hashable {
        public var server: String
        public var folder: String
        public var message: String

        public init(server: String, folder: String, message: String) {
            self.server = server
            self.folder = folder
            self.message = message
        }
    }

    /// A page of the conversations, the newest first. `cursor` is the next page; nil at the end.
    struct MessagesConversations: Codable, Sendable, Hashable {
        public var conversations: [MessagesConversation]
        public var cursor: String?
        public var errors: [MessagesError]?

        public init(conversations: [MessagesConversation] = [], cursor: String? = nil, errors: [MessagesError]? = nil) {
            self.conversations = conversations
            self.cursor = cursor
            self.errors = errors
        }
    }

    struct MessagesConversationsAllRequest: Codable, Sendable, Hashable {
        /// The window's project (#8952, #8766): the control plane asks only its machines, and each only its folders.
        public var project: String?
        public var unread: Bool?
        public var limit: Int?
        public var cursor: String?

        public init(project: String? = nil, unread: Bool? = nil, limit: Int? = nil, cursor: String? = nil) {
            self.project = project
            self.unread = unread
            self.limit = limit
            self.cursor = cursor
        }
    }

    struct MachineConversation: Codable, Sendable, Hashable {
        public var machine: MachineRef
        public var machineName: String
        public var conversation: MessagesConversation

        public init(machine: MachineRef, machineName: String, conversation: MessagesConversation) {
            self.machine = machine
            self.machineName = machineName
            self.conversation = conversation
        }
    }

    struct MachineMessagesError: Codable, Sendable, Hashable {
        public var machine: MachineRef
        public var machineName: String
        public var error: MessagesError

        public init(machine: MachineRef, machineName: String, error: MessagesError) {
            self.machine = machine
            self.machineName = machineName
            self.error = error
        }
    }

    /// messages/conversationsAll (#5571): a page of the caller's machines' conversations, the newest first.
    struct MessagesConversationsAll: Codable, Sendable, Hashable {
        public var conversations: [MachineConversation]
        public var errors: [MachineMessagesError]
        public var unreached: [UnreachedMachine]
        public var notAsked: Int
        public var cursor: String?

        public init(conversations: [MachineConversation] = [], errors: [MachineMessagesError] = [],
                    unreached: [UnreachedMachine] = [], notAsked: Int = 0, cursor: String? = nil) {
            self.conversations = conversations
            self.errors = errors
            self.unreached = unreached
            self.notAsked = notAsked
            self.cursor = cursor
        }
    }

    struct MessagesReadRequest: Codable, Sendable, Hashable {
        public var server: String
        public var folder: String
        public var conversation: String
        public var cursor: String?
        public var thread: String?
        public var limit: Int?

        public init(server: String, folder: String, conversation: String, cursor: String? = nil,
                    thread: String? = nil, limit: Int? = nil) {
            self.server = server
            self.folder = folder
            self.conversation = conversation
            self.cursor = cursor
            self.thread = thread
            self.limit = limit
        }
    }

    /// A page of a conversation's messages, the newest first. `cursor` is the older page. `markedRead` (#5137): the
    /// connector marked the conversation read on its service.
    struct MessagesRead: Codable, Sendable, Hashable {
        public var server: String
        public var folder: String
        public var conversation: String
        public var messages: [MessagingMessage]
        public var cursor: String?
        public var untrusted: Bool
        public var markedRead: Bool?

        public init(server: String, folder: String, conversation: String, messages: [MessagingMessage] = [],
                    cursor: String? = nil, untrusted: Bool = true, markedRead: Bool? = nil) {
            self.server = server
            self.folder = folder
            self.conversation = conversation
            self.messages = messages
            self.cursor = cursor
            self.untrusted = untrusted
            self.markedRead = markedRead
        }
    }
}

public extension DaemonAPI {
    /// The person's reply to a conversation (#4345); `thread`: the thread to answer in.
    struct MessagesReplyRequest: Codable, Sendable, Hashable {
        public var server: String
        public var folder: String
        public var conversation: String
        public var thread: String?
        public var text: String

        public init(server: String, folder: String, conversation: String, thread: String? = nil, text: String) {
            self.server = server
            self.folder = folder
            self.conversation = conversation
            self.thread = thread
            self.text = text
        }
    }

    /// The message the connector sent.
    struct MessagesReplied: Codable, Sendable, Hashable {
        public var server: String
        public var folder: String
        public var conversation: String
        public var message: MessagingMessage

        public init(server: String, folder: String, conversation: String, message: MessagingMessage) {
            self.server = server
            self.folder = folder
            self.conversation = conversation
            self.message = message
        }
    }
}

public extension DaemonAPI {
    /// Mark every conversation of a folder's messaging connectors read, of a project's folders', or of every
    /// folder's with `all` (#5137). With none, the host refuses it (#9434).
    struct MessagesMarkAllReadRequest: Codable, Sendable, Hashable {
        /// The window's project (#8952, #8766): only its folders' connectors.
        public var project: String?
        public var folder: String?
        /// Every folder's connectors (#9434): asked for by name, never by a missing scope.
        public var all: Bool?

        public init(project: String? = nil, folder: String? = nil, all: Bool? = nil) {
            self.project = project
            self.folder = folder
            self.all = all
        }
    }

    /// A connector that marked its conversations read, and how many messages.
    struct MessagesMarked: Codable, Sendable, Hashable {
        public var server: String
        public var folder: String
        public var marked: Int

        public init(server: String, folder: String, marked: Int) {
            self.server = server
            self.folder = folder
            self.marked = marked
        }
    }

    /// The connectors that marked read, and those that could not, with why.
    struct MessagesMarkedAllRead: Codable, Sendable, Hashable {
        public var marked: [MessagesMarked]
        public var errors: [MessagesError]?

        public init(marked: [MessagesMarked] = [], errors: [MessagesError]? = nil) {
            self.marked = marked
            self.errors = errors
        }
    }
}

public extension DaemonAPI.Method {
    /// `MessagesConversationsRequest` → `MessagesConversations`, `MessagesReadRequest` → `MessagesRead` (#4343),
    /// `MessagesReplyRequest` → `MessagesReplied` (#4345).
    static let messagesConversations = "messages/conversations"
    /// `MessagesConversationsAllRequest` → `MessagesConversationsAll`: the control plane asks every machine once (#5571).
    static let messagesConversationsAll = "messages/conversationsAll"
    static let messagesRead = "messages/read"
    static let messagesReply = "messages/reply"
    /// `MessagesMarkAllReadRequest` → `MessagesMarkedAllRead` (#5137).
    static let messagesMarkAllRead = "messages/markAllRead"
}

/// The Messages page (#4344): every machine's conversations in one list, the newest first, and its
/// words, the same on the Mac; the web page's are `Web/src/model/messages.ts`.
public enum MessagesList {
    /// One machine's answer, or why it gave none.
    public struct HostConversations: Sendable, Hashable {
        public var host: MachineRef
        public var name: String
        public var conversations: [DaemonAPI.MessagesConversation]
        public var cursor: String?
        public var errors: [DaemonAPI.MessagesError]
        /// The machine did not answer: why.
        public var problem: String?

        public init(host: MachineRef, name: String, conversations: [DaemonAPI.MessagesConversation] = [],
                    cursor: String? = nil, errors: [DaemonAPI.MessagesError] = [], problem: String? = nil) {
            self.host = host
            self.name = name
            self.conversations = conversations
            self.cursor = cursor
            self.errors = errors
            self.problem = problem
        }
    }

    /// What a machine that did not answer messages/conversationsAll says (#5571).
    public static let didNotAnswer = "It did not answer."

    /// A project window's conversations (#8766): those of its folders' connectors only, on the machines it has a
    /// folder on. A line of the control plane's own (no machine) stays.
    public static func inProject(_ lists: [HostConversations], _ project: WorkList.Project) -> [HostConversations] {
        let hosts = project.hosts
        return lists.compactMap { list in
            guard !list.host.rawValue.isEmpty else { return list }
            guard hosts.contains(list.host) else { return nil }
            var mine = list
            mine.conversations = list.conversations.filter { project.has(folder: $0.folder, on: list.host) }
            mine.errors = list.errors.filter { project.has(folder: $0.folder, on: list.host) }
            return mine
        }
    }

    /// messages/conversationsAll's page (#5571) as one HostConversations for each machine it names, added to `into` (the
    /// pages before), as the web page's `hostConversationsOf`. The page's cursor is the read's, not a machine's, so each
    /// list's own is nil. `thisMac` is named "This Mac" and comes first, so its copy of a conversation is the one kept;
    /// then the others by name.
    public static func hostConversations(_ got: DaemonAPI.MessagesConversationsAll, into: [HostConversations] = [],
                                         thisMac: MachineRef? = nil) -> [HostConversations] {
        var by = Dictionary(into.map { ($0.host, $0) }, uniquingKeysWith: { a, _ in a })
        func add(_ host: MachineRef, _ name: String, _ change: (inout HostConversations) -> Void) {
            var list = by[host] ?? HostConversations(host: host, name: host == thisMac ? "This Mac" : name)
            change(&list)
            by[host] = list
        }
        for c in got.conversations { add(c.machine, c.machineName) { $0.conversations.append(c.conversation) } }
        for e in got.errors { add(e.machine, e.machineName) { $0.errors.append(e.error) } }
        for u in got.unreached { add(u.machine, u.machineName) { $0.problem = didNotAnswer } }
        return by.values.sorted {
            ($0.host == thisMac ? 0 : 1, $0.name, $0.host.rawValue) < ($1.host == thisMac ? 0 : 1, $1.name, $1.host.rawValue)
        }
    }

    /// The pages of conversations that a list keeps (#9470): a page after the last that it keeps drops the oldest page,
    /// so a long read holds a bounded number of conversations (data principles, bounded stores).
    public struct Pages: Sendable, Hashable {
        /// The most pages a list keeps: 10 pages of 50 conversations.
        public static let mostKept = 10
        public let most: Int
        /// The number of conversations of each machine on each page that the list keeps, the oldest page first.
        public private(set) var sizes: [[MachineRef: Int]] = []

        public init(most: Int = Pages.mostKept) {
            self.most = max(1, most)
        }

        /// The first page: the pages before it go.
        public mutating func first(_ lists: [HostConversations]) {
            sizes = [Self.counts(lists)]
        }

        /// `lists` is `before` with one more page added (as `hostConversations(_:into:)` adds it). Gives `lists` with the
        /// oldest pages removed, so that it has at most `most` pages.
        public mutating func added(_ lists: [HostConversations], to before: [HostConversations]) -> [HostConversations] {
            let had = Self.counts(before)
            sizes.append(Self.counts(lists).reduce(into: [:]) { page, count in
                page[count.key] = max(0, count.value - (had[count.key] ?? 0))
            })
            var lists = lists
            while sizes.count > most {
                let oldest = sizes.removeFirst()
                lists = lists.map { list in
                    var list = list
                    list.conversations.removeFirst(min(oldest[list.host] ?? 0, list.conversations.count))
                    return list
                }
            }
            return lists
        }

        static func counts(_ lists: [HostConversations]) -> [MachineRef: Int] {
            lists.reduce(into: [:]) { counts, list in counts[list.host, default: 0] += list.conversations.count }
        }
    }

    /// One row: a conversation and the machine to read it on.
    public struct Row: Sendable, Hashable, Identifiable {
        public var host: MachineRef
        public var item: DaemonAPI.MessagesConversation

        public init(host: MachineRef, item: DaemonAPI.MessagesConversation) {
            self.host = host
            self.item = item
        }

        public var conversation: DaemonAPI.MessagingConversation { item.conversation }
        /// The same conversation from two machines (a connector in the person's mcp.json) is one row.
        public var id: String { MessagesList.key(item.conversation) }
        public var isUnread: Bool { (item.conversation.unread ?? 0) > 0 }
    }

    public static func key(_ c: DaemonAPI.MessagingConversation) -> String { c.source + ":" + c.id }

    /// An RFC 3339 time, with or without fractions of a second.
    public static func date(_ text: String) -> Date? {
        if let d = try? Date(text, strategy: .iso8601) { return d }
        return try? Date(text, strategy: Date.ISO8601FormatStyle(includingFractionalSeconds: true))
    }

    /// The machines' conversations in one list, each conversation once (the first machine's: this
    /// Mac comes first), the newest first; one with no time goes last. `source` keeps one service's.
    public static func merged(_ lists: [HostConversations], source: String = "") -> [Row] {
        var seen = Set<String>()
        var rows: [Row] = []
        for list in lists {
            for item in list.conversations where source.isEmpty || item.conversation.source == source {
                let row = Row(host: list.host, item: item)
                if seen.insert(row.id).inserted { rows.append(row) }
            }
        }
        return rows.enumerated().sorted { a, b in
            switch (a.element.conversation.lastActivityDate, b.element.conversation.lastActivityDate) {
            case let (x?, y?) where x != y: x > y
            case (.some, nil): true
            case (nil, .some): false
            default: a.offset < b.offset
            }
        }.map(\.element)
    }

    /// The row after `key` in `rows` (the list as it is filtered and sorted now), for Next (#5137); nil at the end, or
    /// when `key` is not in it.
    public static func next(after key: String, in rows: [Row]) -> Row? {
        guard let at = rows.firstIndex(where: { $0.id == key }), at + 1 < rows.count else { return nil }
        return rows[at + 1]
    }

    /// The lists with the conversation `key` read (#5137), on every machine that has it: what a read that marked it
    /// read, or Mark All as Read, leaves.
    public static func markedRead(_ lists: [HostConversations], key: String? = nil) -> [HostConversations] {
        lists.map { list in
            var list = list
            for i in list.conversations.indices where key == nil || Self.key(list.conversations[i].conversation) == key {
                if list.conversations[i].conversation.unread != nil { list.conversations[i].conversation.unread = 0 }
            }
            return list
        }
    }

    /// Whether Mark All as Read has something to do: a loaded row is unread, or a page is still to come.
    public static func hasUnread(_ lists: [HostConversations]) -> Bool {
        merged(lists).contains(where: \.isUnread) || lists.contains { $0.cursor != nil }
    }

    /// What Mark All as Read could not do: a machine, or a connector on one.
    public static func markProblems(_ answers: [(name: String, marked: DaemonAPI.MessagesMarkedAllRead?, problem: String?)]) -> [String] {
        answers.flatMap { a -> [String] in
            if let problem = a.problem { return ["\(a.name): \(problem)"] }
            return (a.marked?.errors ?? []).map { "\(a.name) ▸ \($0.server): \($0.message)" }
        }
    }

    /// The services the lists have, for the Source filter, by name.
    public static func sources(_ lists: [HostConversations]) -> [String] {
        Set(lists.flatMap { $0.conversations.map(\.conversation.source) })
            .sorted { ChannelLinkWords.channel($0) < ChannelLinkWords.channel($1) }
    }

    /// The lines that say what could not be read: a machine, or a connector on one.
    public static func problems(_ lists: [HostConversations]) -> [String] {
        lists.flatMap { list -> [String] in
            if let problem = list.problem { return ["\(list.name): \(problem)"] }
            return list.errors.map { "\(list.name) ▸ \($0.server): \($0.message)" }
        }
    }

    /// No machine has a messaging connector that follows the contract: no conversation and no error.
    public static func noConnector(_ lists: [HostConversations]) -> Bool {
        lists.allSatisfy { $0.conversations.isEmpty && $0.errors.isEmpty && $0.problem == nil }
    }

    public static let title = "Messages"
    public static let sidebarHelp = "Your messaging connectors' conversations"
    public static let noMachine = "No machine reads messages yet. Update Agents on a machine to read its messaging connectors."
    public static let noConnector = "No messaging connector yet. Add Slack, Email, Google Chat or WhatsApp in a folder's Connectors ▸ Messaging."
    public static let setUp = "Open Connectors"
    public static let noConversations = "No conversations."
    public static let noUnread = "No unread conversations."
    /// A conversation in a window of its own (#5482) that the machines' lists do not have.
    public static let notInList = "This conversation is not in the list any more."
    /// How many pages of messages/conversationsAll a lookup of one conversation reads.
    public static let mostPagesToFind = 5
    public static let noMessages = "No messages."
    public static let outside = "Outside content: these messages come from other people, through the connector."

    public static let reply = "Reply"
    public static let send = "Send"
    public static let sending = "Sending…"
    public static let replyPlaceholder = "Write a reply"
    public static let replyInThread = "Reply in thread"
    public static let inThread = "In a thread"
    public static let leaveThread = "Not in the thread"

    // Next and Mark All as Read (#5137).
    public static let nextConversation = "Next Conversation"
    public static let nextHelp = "The next conversation in the list (⌥⌘↓)"
    public static let markAllRead = "Mark All as Read"
    public static let markingAllRead = "Marking…"
    public static let markAllHelp = "Mark every conversation read, on each machine and service that keeps a read state"

    /// Who the reply goes as, under the field: "Sent as the Slack bot @agents, not as an agent."
    public static func sentAs(_ replyAs: String) -> String { "Sent as \(replyAs), not as an agent." }

    /// The text of a reply to send: trimmed, or nil when there is none.
    public static func replyText(_ draft: String) -> String? {
        let text = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        return text.isEmpty ? nil : text
    }

    /// "3 unread", or nil.
    public static func unread(_ c: DaemonAPI.MessagingConversation) -> String? {
        guard let n = c.unread, n > 0 else { return nil }
        return "\(n) unread"
    }

    /// The sender as people say it: a name, else the handle or address.
    public static func sender(_ s: DaemonAPI.ChannelSender) -> String {
        if let name = s.name, !name.isEmpty { return name }
        return s.identity
    }

    // MARK: The sidebar row's grey line (#4934)

    /// The event a messaging connector raises for a message (Slack, Google Chat, WhatsApp).
    public static let receivedEvent = "message.received"

    /// The newest `message.received` and what came of it, for the row's line.
    public struct LastConsequence: Sendable, Hashable {
        public var at: Date
        /// "woke Fix login bug", "started triage", or "nothing woke".
        public var words: String

        public init(at: Date, words: String) {
            self.at = at
            self.words = words
        }
    }

    /// The newest `message.received` in `events` (every machine's, in any order) and what it did: the session it
    /// woke, else the workflow it started, else "nothing woke", which is the case a person looks into. Nil when
    /// there is none.
    public static func lastConsequence(_ events: [Event]) -> LastConsequence? {
        guard let newest = events.filter({ $0.name == receivedEvent }).max(by: { $0.latest < $1.latest }) else { return nil }
        var words = "nothing woke"
        for consequence in newest.consequences {
            if case .woke(_, let title) = consequence { words = "woke \(title)"; break }
            if case .fired(let workflow, _, _) = consequence, words == "nothing woke" { words = "started \(workflow)" }
        }
        return LastConsequence(at: newest.latest, words: words)
    }

    /// The unread messages of every machine's conversations, each conversation once; nil when no conversation
    /// gives a count, so the line leaves it out.
    public static func unreadTotal(_ lists: [HostConversations]) -> Int? {
        let counts = merged(lists).compactMap(\.conversation.unread)
        return counts.isEmpty ? nil : counts.reduce(0, +)
    }

    /// The Messages row's grey line: "12 unread · woke Fix login bug 4 min ago". A count of 0 or none is left out;
    /// nil when there is nothing to say, so the row has no line.
    public static func statusLine(unread: Int?, last: LastConsequence?, now: Date = Date()) -> String? {
        var parts: [String] = []
        if let unread, unread > 0 { parts.append("\(unread) unread") }
        if let last { parts.append("\(last.words) \(StatusSecretsWords.ago(last.at, now: now))") }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }

    /// An SF Symbol for a service.
    public static func symbol(_ source: String) -> String {
        switch source {
        case "slack": "number"
        case "email": "envelope"
        case "googlechat": "bubble.left.and.text.bubble.right"
        case "whatsapp": "phone.bubble"
        case "discord", "teams": "bubble.left.and.bubble.right"
        default: "bubble.left"
        }
    }
}
