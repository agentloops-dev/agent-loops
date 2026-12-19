import Foundation

/// The shared work of a session search on every host, for the window and the Remote (#5572).
/// Every host is asked at once, and each answer is written as it comes: a slow or far
/// machine does not hold back the others' matches.
@MainActor
public enum SessionSearch {
    /// Ask every host for its page of matches (`page`), the sessions on the issue the words
    /// name, and the sessions whose prompts or replies hold the words, all at once.
    /// - Parameters:
    ///   - has: whether a host has a capability, so a host too old to say is not asked.
    ///   - client: the host's client, or nil when it cannot be reached.
    ///   - page: asks one host for its page of matches and keeps it.
    ///   - project: the project a window searches (#9212): each host reads that project's
    ///     sessions only. Nil searches every project.
    public static func askEveryHost(
        _ hosts: [MachineRef],
        words: String,
        project: String? = nil,
        into work: AgentsModel,
        has: @escaping @MainActor @Sendable (MachineRef, String) -> Bool,
        client: @escaping @MainActor @Sendable (MachineRef) -> DaemonClient?,
        page: @escaping @MainActor @Sendable (MachineRef) async -> Void
    ) async {
        let issue = SessionQuery.issue(in: words)
        await withTaskGroup(of: Void.self) { group in
            for host in hosts {
                // Older hosts interpret label syntax as a filter in agents/list.
                if allowsHostList(words) { group.addTask { await page(host) } }
                if let issue {
                    group.addTask { await askIssue(issue, words: words, on: host, into: work, has: has, client: client) }
                }
                group.addTask { await askSaid(words, project: project, on: host, into: work, has: has, client: client) }
            }
        }
    }

    /// Older hosts filter by labels. Search for those words as text on the client and in agents/said.
    public static func allowsHostList(_ words: String) -> Bool {
        words.range(of: #"(?i)(?:^|\s)label:"#, options: .regularExpression) == nil
    }

    /// The next page from each host that has more, every host at once.
    public static func askMore(
        _ next: [MachineRef: DaemonAPI.ListRequest],
        page: @escaping @MainActor @Sendable (DaemonAPI.ListRequest, MachineRef) async -> Void
    ) async {
        await withTaskGroup(of: Void.self) { group in
            for (host, request) in next {
                group.addTask { await page(request, host) }
            }
        }
    }

    /// The sessions on the issue, its sub-issues and their PRs (#3899). Older hosts can still match by issue ref or title.
    static func askIssue(
        _ issue: Int, words: String, on host: MachineRef, into work: AgentsModel,
        has: @MainActor (MachineRef, String) -> Bool, client: @MainActor (MachineRef) -> DaemonClient?
    ) async {
        guard has(host, Capability.lineageSessions1), let target = client(host),
              let on = try? await target.call(DaemonAPI.Method.lineageSessions,
                                              DaemonAPI.LineageSessionsRequest(number: issue),
                                              returning: DaemonAPI.LineageSessions.self),
              !Task.isCancelled else { return }
        work.noteIssueSessions(on, for: words)
    }

    /// What was said (#1585): the sessions whose prompts or replies hold the words. Not asked of
    /// a host too old to say (#1748).
    static func askSaid(
        _ words: String, project: String? = nil, on host: MachineRef, into work: AgentsModel,
        has: @MainActor (MachineRef, String) -> Bool, client: @MainActor (MachineRef) -> DaemonClient?
    ) async {
        guard has(host, Capability.agentsSaid1), let target = client(host),
              let said = try? await target.call(DaemonAPI.Method.agentsSaid, DaemonAPI.SaidSearchRequest(text: words, project: project),
                                                returning: DaemonAPI.SaidSearchResult.self),
              !Task.isCancelled else { return }
        work.noteSaid(said.matches, for: words)
    }

    /// The sessions a host's page sent for plain words, which it matched by title, report or
    /// what was said (#9212): they list as matches, also past the lines `agents/said` sent. A
    /// search for an issue is the client's to match, so it notes none.
    public static func noteFound(_ agents: [Agent], words: String?, into work: AgentsModel) {
        guard let words, !words.isEmpty else { return }
        let query = SessionQuery(words)
        guard query.issue == nil, !query.text.isEmpty else { return }
        work.noteFound(agents.map(\.id), for: words)
    }
}

/// What the hosts found for one search's words (#9213): the sessions whose prompts or replies
/// hold the words and the line (`agents/said`, #1585), and for `#<n>` the sessions on that
/// issue, its sub-issues and their PRs, with the issue each is on (`lineage/sessions`, #3899).
public struct SessionSearchFinds: Equatable, Sendable {
    /// The line each session said that holds the words.
    public var saidLines: [UUID: String] = [:]
    /// The issue each session the hosts found for `#<n>` is on.
    public var issueSessions: [UUID: DaemonAPI.LineageNode] = [:]
    /// The issue, then its sub-issues in the epic's order, from each host that said them, each
    /// once (#3900). More than one is an epic, whose sessions the sidebar groups under them
    /// (`SidebarIssueGroups`).
    public var issueHeadings: [DaemonAPI.LineageSessionIssue] = []
    /// For plain words: the sessions a host's `agents/list{query}` sent, which it matched by
    /// what was said too (#9212). A page past `agents/said`'s lines still lists them.
    public var found: Set<UUID> = []

    public init(saidLines: [UUID: String] = [:], issueSessions: [UUID: DaemonAPI.LineageNode] = [:],
                issueHeadings: [DaemonAPI.LineageSessionIssue] = []) {
        self.saidLines = saidLines
        self.issueSessions = issueSessions
        self.issueHeadings = issueHeadings
    }

    /// Takes in a host's answer to `lineage/sessions` (#3899, #3900).
    mutating func noteIssueSessions(_ answer: DaemonAPI.LineageSessions) {
        for match in answer.matches { issueSessions[match.agentID] = match.on }
        for issue in answer.issues ?? [] {
            if let at = issueHeadings.firstIndex(where: { $0.node == issue.node }) {
                if issueHeadings[at].title == nil { issueHeadings[at].title = issue.title }
            } else {
                issueHeadings.append(issue)
            }
        }
    }
}

/// The session search of each window on its own (#9213): its words, the archived sessions its
/// pages brought in, and the next page from each host that has more. A search in one window
/// leaves another window's matches and its More matches… as they were.
public struct SessionSearchWindows: Sendable {
    struct Search: Sendable {
        var words: String
        /// Archived sessions its pages brought in that nothing held before: let go when it ends.
        var brought: Set<UUID> = []
        /// Every session its pages listed: another search ending does not let go of one.
        var listed: Set<UUID> = []
        /// The next page of matches, for each host whose last page was full (#176).
        var next: [MachineRef: DaemonAPI.ListRequest] = [:]
    }

    var searches: [UUID: Search] = [:]

    public init() {}

    /// The words a window searches for, or nil when it searches for nothing.
    public func words(of window: UUID) -> String? { searches[window]?.words }

    /// Whether a host has more matches for the window's search than it has sent.
    public func hasMore(_ window: UUID) -> Bool { !(searches[window]?.next.isEmpty ?? true) }

    /// Starts the window's search for `words`, or ends it when they are empty: the finds of its
    /// earlier words go unless another window searches for them too, and the new words' finds
    /// open. Answers the archived sessions its earlier pages brought in that no other window's
    /// search lists, for the caller to let go of.
    @MainActor
    public mutating func begin(_ window: UUID, words: String, in work: AgentsModel) -> Set<UUID> {
        let earlier = end(window, in: work)
        guard !words.isEmpty else { return earlier }
        searches[window] = Search(words: words)
        if work.searchFinds[words] == nil { work.searchFinds[words] = SessionSearchFinds() }
        return earlier
    }

    /// Ends the window's search, as `begin` with no words does (the window closed).
    @MainActor
    public mutating func end(_ window: UUID, in work: AgentsModel) -> Set<UUID> {
        guard let ended = searches.removeValue(forKey: window) else { return [] }
        if !searches.values.contains(where: { $0.words == ended.words }) {
            work.searchFinds[ended.words] = nil
        }
        let elsewhere = searches.values.reduce(into: Set<UUID>()) { $0.formUnion($1.listed) }
        return ended.brought.subtracting(elsewhere)
    }

    /// Takes in a host's page for the window's search: the sessions it listed, those of them
    /// nothing held before (`fresh`), and the request for its next page. A page for words the
    /// window no longer searches for is dropped; answers whether it was taken.
    @discardableResult
    public mutating func took(_ listed: [UUID], fresh: Set<UUID>, next: DaemonAPI.ListRequest?,
                              on host: MachineRef, for window: UUID, words: String?) -> Bool {
        guard var search = searches[window], search.words == words else { return false }
        search.listed.formUnion(listed)
        search.brought.formUnion(fresh)
        search.next[host] = next
        searches[window] = search
        return true
    }

    /// The next page from each host that has more for the window's search, handed out once.
    public mutating func takeNext(_ window: UUID) -> [MachineRef: DaemonAPI.ListRequest] {
        guard let next = searches[window]?.next else { return [:] }
        searches[window]?.next = [:]
        return next
    }
}
