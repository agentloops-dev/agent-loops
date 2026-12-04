import Foundation

/// The Dashboard (#5511, PoC #5534): one place to see what is being worked on, on this Mac. A row
/// per work item (an issue, else a pull request, else the session itself), with its sessions
/// under it, its pull request and checks, and its epic; epic cards with their progress on top.
/// No releases and no cost (Alex, 2026-11-14). Made from what the window already has: the
/// sessions, and the forge's open issues, pull requests and epics.
public enum Dashboard {
    /// A session's or a row's mark. A row shows its worst session's: needs you, then failed, then
    /// working, then waiting, queued and paused, then done (#5512). Waiting, queued and paused are
    /// the session list's own marks (#5763), so a state looks the same in both places.
    public enum Mark: Int, Comparable, Sendable, Hashable, CaseIterable {
        case done, paused, queued, waiting, working, failed, needsYou

        public static func < (a: Mark, b: Mark) -> Bool { a.rawValue < b.rawValue }

        /// The mark as the mocks draw it, for a screen reader and the tests.
        public var words: String {
            switch self {
            case .needsYou: "Needs you"
            case .failed: "Failed"
            case .working: "Working"
            case .waiting: "Waiting"
            case .queued: "Queued"
            case .paused: "Paused"
            case .done: "Done"
            }
        }

        /// A session's mark from its group: what the sidebar's mark says of it (`SessionMark` in
        /// `AgentRow.swift`): a queued helper waits for a free place, not on anything it asked for
        /// (#630), and a stopped session is paused. A session that ended badly has failed.
        public static func of(_ agent: Agent, group: AgentGroup) -> Mark {
            switch group {
            case .needsAttention, .blocked: return .needsYou
            case .running: return .working
            case .waiting: return agent.state == .queued ? .queued : .waiting
            case .stopped, .finished:
                if let reason = agent.endedReason, !reason.isFinish, reason != .cancelled { return .failed }
                return group == .stopped ? .paused : .done
            case .archived: return .done
            }
        }
    }

    /// The section a row is listed under. Finished work is not on the board (Alex, #5695). Working
    /// and Waiting are apart (Alex, #5698): a row is Working while one of its sessions runs a turn or
    /// a tool, and Waiting when none does and none asks the person (idle, paused on an event, failed,
    /// or done with a pull request that still needs something).
    public enum Section: String, CaseIterable, Sendable, Hashable, Identifiable {
        case needsYou, working, waiting
        /// Finished and not read yet (#5850): the sessions that were done while the person did not look.
        /// Reading one takes its row off the board again.
        case done

        public var id: Self { self }

        public var title: String {
            switch self {
            case .needsYou: "Needs you"
            case .working: "Working"
            case .waiting: "Waiting"
            case .done: "Done"
            }
        }
    }

    /// One session under a row.
    public struct Session: Sendable, Hashable, Identifiable {
        public var agent: Agent
        public var mark: Mark
        public var id: UUID { agent.id }

        public init(agent: Agent, mark: Mark) {
            self.agent = agent
            self.mark = mark
        }
    }

    /// A pull request on a row: its number, state (open, merged or closed), checks (passing,
    /// failing, running or none), review (approved, changes_requested or review_required) and
    /// labels, as the forge says them.
    public struct PullRequest: Sendable, Hashable {
        public var node: DaemonAPI.LineageNode?
        public var number: Int
        public var state: String?
        public var checks: String?
        public var draft: Bool
        public var review: String?
        public var labels: [String]
        /// Its address on the forge, for the row's ⋯ menu (#5535).
        public var url: String?

        public init(node: DaemonAPI.LineageNode?, number: Int, state: String? = nil, checks: String? = nil, draft: Bool = false,
                    review: String? = nil, labels: [String] = [], url: String? = nil) {
            self.node = node
            self.number = number
            self.state = state
            self.checks = checks
            self.draft = draft
            self.review = review
            self.labels = labels
            self.url = url
        }

        /// It waits for the person to approve it (#5534): open, ready for review, with a review
        /// required by the forge, as a review requested from the person asks (#5803); no label
        /// says so. Only a pull request the forge listed can, so a row with labels alone never asks.
        public var waitsForApproval: Bool {
            node != nil && state == "open" && !draft && review == "review_required"
        }

        /// Its checks fail on an open pull request the forge listed.
        public var failsChecks: Bool { node != nil && state == "open" && checks == "failing" }
    }

    /// What a row is about.
    public enum Subject: Sendable, Hashable {
        case issue(number: Int)
        case pullRequest(number: Int)
        /// A session with no issue or pull request: the row is the session's own.
        case session
    }

    /// A row: a work item and the sessions on it that have not finished.
    public struct Item: Sendable, Hashable, Identifiable {
        public var id: String
        public var subject: Subject
        /// The issue's or the pull request's lineage node, where the forge listed it: what its Work page opens.
        public var node: DaemonAPI.LineageNode?
        public var title: String
        public var epic: DaemonAPI.LineageNode?
        public var pullRequest: PullRequest?
        public var sessions: [Session]
        public var mark: Mark
        public var lastActivity: Date
        /// When its first session started: the board's order, which does not move while its sessions
        /// work (#5695).
        public var startedAt: Date
        /// The folder of its first session, for a row with no issue.
        public var folder: URL
        /// The issue's address on the forge, where the forge listed it (#5535).
        public var url: String?

        /// The session that Message writes to (#5535): the one that did something last.
        public var messageSession: Session? {
            sessions.max { ($0.agent.lastActivityAt, $0.id.uuidString) < ($1.agent.lastActivityAt, $1.id.uuidString) }
        }

        /// The session that Retry continues (#5535): the failed one that did something last. A session
        /// failed when it is finished or stopped and its end was not a normal finish or a cancel, also
        /// when the host groups it as needing the person (a crash shows under Needs you, #8207).
        public var failedSession: Session? {
            sessions.filter { $0.mark == .failed || Self.endedBadly($0.agent) }
                .max { ($0.agent.lastActivityAt, $0.id.uuidString) < ($1.agent.lastActivityAt, $1.id.uuidString) }
        }

        static func endedBadly(_ agent: Agent) -> Bool {
            guard agent.state == .finished || agent.state == .stopped, let reason = agent.endedReason else { return false }
            return !reason.isFinish && reason != .cancelled
        }

        /// Where the ⋯ menu's Open on the forge goes: the pull request's address, else the issue's.
        public var forgeURL: URL? {
            (pullRequest?.url ?? url).flatMap { URL(string: $0) }
        }

        /// "#5534" or "PR #5560"; nil for a session's own row.
        public var refText: String? {
            switch subject {
            case .issue(let n): "#\(n)"
            case .pullRequest(let n): "PR #\(n)"
            case .session: nil
            }
        }
    }

    /// An epic card: its title and progress, and the rows on the board that are its children.
    public struct Epic: Sendable, Hashable, Identifiable {
        public var node: DaemonAPI.LineageNode
        public var title: String
        public var progress: DaemonAPI.ForgeProgress?
        public var items: Int
        public var mark: Mark
        public var id: String { node.ref }

        public var number: Int { WorkList.number(node.ref) }
    }

    public struct Board: Sendable, Hashable {
        public var epics: [Epic]
        public var sections: [(section: Section, items: [Item])] {
            Section.allCases.compactMap { s in
                let items = rows[s] ?? []
                return items.isEmpty ? nil : (s, items)
            }
        }
        public var rows: [Section: [Item]]

        public func count(_ section: Section) -> Int { rows[section]?.count ?? 0 }
        public var isEmpty: Bool { rows.values.allSatisfy(\.isEmpty) }
    }

    /// The board. `agents` are this Mac's sessions; `issues`, `pulls` and `epics` the forge's
    /// open ones as read (empty when not read yet: rows then show their labels alone). A
    /// session's first `#n` label names its issue, its first `P#n` its pull request; one with
    /// neither is a row of its own.
    ///
    /// Finished work is not on the board (Alex, #5695): a session that is done, paused or archived
    /// is left out (one the person archived never makes a row, #7964), unless it failed, has a card for the person, or is done and not read yet (#5850:
    /// it is listed under Done until the person opens it). A row whose sessions are all
    /// left out stays only while its pull request needs something: an approval, or failing checks.
    /// Rows and the sessions on them keep their order while they work: the oldest first, by when
    /// they started, never by their state or last activity.
    ///
    /// `asks` says a session has a card for the person that its state does not show, such as a
    /// change to the folder's own files it made (#531): it needs the person all the same.
    public static func board(agents: [Agent], group: (Agent) -> AgentGroup, asks: (Agent) -> Bool = { _ in false },
                             issues: [DaemonAPI.ForgeItem] = [], pulls: [DaemonAPI.ForgeItem] = [],
                             epics: [DaemonAPI.ForgeItem] = [],
                             now: Date = Date(), calendar: Calendar = .current) -> Board {
        let folders = repos(of: issues + pulls + epics)
        let issueBy = index(issues)
        let pullBy = index(pulls)
        var items: [String: Item] = [:]
        var order: [String] = []

        for agent in agents {
            let g = group(agent)
            // A session the person archived is gone from the board (#7964). One an agent archived can
            // still name a pull request that needs the person, but only for the day.
            if g == .archived {
                guard agent.archivedReason != .byUser else { continue }
                guard let at = agent.archivedAt, calendar.isDate(at, inSameDayAs: now) else { continue }
            }
            let session = Session(agent: agent, mark: g != .archived && asks(agent) ? .needsYou : Mark.of(agent, group: g))
            let unreadDone = g == .finished && agent.showsUnread && session.mark == .done
            let shows = isLive(g) || session.mark == .needsYou || session.mark == .failed || unreadDone
            let repo = folders[path(agent.folderPath)]
            let issueN = agent.labels.lazy.filter { $0.kind == .issue }.compactMap { number($0.value) }.first
            let pullN = agent.labels.lazy.filter { $0.kind == .pullRequest }.compactMap { number($0.value) }.first
            let id: String
            var item: Item
            if let n = issueN {
                id = "\(repo ?? path(agent.folderPath))#\(n)"
                let forge = repo.flatMap { issueBy["\($0)#\(n)"] }
                item = items[id] ?? Item(id: id, subject: .issue(number: n), node: forge?.node,
                                         title: forge?.title ?? "Issue #\(n)", epic: forge?.parent, pullRequest: nil,
                                         sessions: [], mark: .done, lastActivity: .distantPast, startedAt: .distantFuture,
                            folder: agent.folderPath)
                item.url = forge?.url
            } else if let n = pullN {
                id = "\(repo ?? path(agent.folderPath))!\(n)"
                let forge = repo.flatMap { pullBy["\($0)#\(n)"] }
                item = items[id] ?? Item(id: id, subject: .pullRequest(number: n), node: forge?.node,
                                         title: forge?.title ?? "Pull request #\(n)", epic: nil, pullRequest: nil,
                                         sessions: [], mark: .done, lastActivity: .distantPast, startedAt: .distantFuture,
                                         folder: agent.folderPath)
            } else {
                id = "session:\(agent.id.uuidString)"
                item = Item(id: id, subject: .session, node: nil, title: sessionTitle(agent), epic: nil, pullRequest: nil,
                            sessions: [], mark: .done, lastActivity: .distantPast, startedAt: .distantFuture,
                                         folder: agent.folderPath)
            }
            if item.pullRequest == nil, let n = pullN {
                let forge = repo.flatMap { pullBy["\($0)#\(n)"] }
                item.pullRequest = PullRequest(node: forge?.node, number: n, state: forge?.state, checks: forge?.checks,
                                               draft: forge?.draft ?? false, review: forge?.review,
                                               labels: forge?.labels.map(\.name) ?? [], url: forge?.url)
            }
            if shows { item.sessions.append(session) }
            item.lastActivity = max(item.lastActivity, agent.lastActivityAt)
            item.startedAt = min(item.startedAt, agent.createdAt)
            if items[id] == nil { order.append(id) }
            items[id] = item
        }

        var rows: [Section: [Item]] = [:]
        for id in order {
            guard var item = items[id] else { continue }
            item.sessions.sort { ($0.agent.createdAt, $0.id.uuidString) < ($1.agent.createdAt, $1.id.uuidString) }
            if let mark = item.sessions.map(\.mark).max() {
                item.mark = mark
            } else if item.pullRequest?.failsChecks == true {
                // Its sessions are done, but its pull request's checks fail: someone must look.
                item.mark = .failed
            } else if item.pullRequest?.waitsForApproval != true {
                continue
            }
            // A pull request that waits for the person's approval needs them, whatever its sessions do.
            if item.pullRequest?.waitsForApproval == true { item.mark = .needsYou }
            let section: Section = item.mark == .needsYou ? .needsYou
                : item.sessions.contains { $0.mark == .working } ? .working
                : item.mark == .done ? .done : .waiting
            rows[section, default: []].append(item)
        }
        for key in rows.keys {
            rows[key]?.sort(by: startsFirst)
        }

        return Board(epics: cards(rows: rows, epics: epics), rows: rows)
    }

    /// An epic card for each epic that a row on the board is a child of, in the order of their
    /// oldest row, so a card keeps its place as a row's state moves.
    static func cards(rows: [Section: [Item]], epics: [DaemonAPI.ForgeItem]) -> [Epic] {
        let epicBy = Dictionary(epics.map { ($0.node.ref, $0) }, uniquingKeysWith: { a, _ in a })
        var cards: [String: Epic] = [:]
        var cardOrder: [String] = []
        for item in rows.values.joined().sorted(by: startsFirst) {
            guard let node = item.epic else { continue }
            let forge = epicBy[node.ref]
            var card = cards[node.ref] ?? Epic(node: node, title: forge?.title ?? "Epic \(WorkList.shortRef(node.ref))",
                                               progress: forge?.progress, items: 0, mark: .done)
            card.items += 1
            card.mark = max(card.mark, item.mark)
            if cards[node.ref] == nil { cardOrder.append(node.ref) }
            cards[node.ref] = card
        }
        return cardOrder.compactMap { cards[$0] }
    }

    /// The same board, with each row in the section it is shown in (#5770). Its mark is always
    /// true, but it changes section only after its new section has held for `Hold.delay`.
    public static func board(agents: [Agent], group: (Agent) -> AgentGroup, asks: (Agent) -> Bool = { _ in false },
                             issues: [DaemonAPI.ForgeItem] = [], pulls: [DaemonAPI.ForgeItem] = [],
                             epics: [DaemonAPI.ForgeItem] = [], hold: inout Hold,
                             now: Date = Date(), calendar: Calendar = .current) -> Board {
        let truth = board(agents: agents, group: group, asks: asks, issues: issues, pulls: pulls, epics: epics,
                          now: now, calendar: calendar)
        return hold.settle(truth, epics: epics, now: now)
    }

    /// What each row is shown under (#5770, Alex 2026-11-15): a row keeps its section until its new
    /// section, or its leaving the board, has been the same for `delay`; each change restarts the
    /// delay, and a change back cancels the move. A new row shows at once.
    public struct Hold: Sendable {
        public static let delay: TimeInterval = 2

        enum Place: Sendable, Equatable { case section(Section), gone }

        struct Entry: Sendable {
            var item: Item
            var shown: Section
            var truth: Place
            var since: Date
        }

        var entries: [String: Entry] = [:]

        public init() {}

        /// When the next move is due, so a timer can build the board again; nil when none waits.
        public var nextDue: Date? {
            entries.values.compactMap { $0.truth == .section($0.shown) ? nil : $0.since.addingTimeInterval(Hold.delay) }.min()
        }

        public mutating func settle(_ board: Board, epics: [DaemonAPI.ForgeItem] = [], now: Date) -> Board {
            var seen = Set<String>()
            for (section, items) in board.rows {
                for item in items {
                    seen.insert(item.id)
                    if var e = entries[item.id] {
                        e.item = item
                        if e.truth != .section(section) { e.truth = .section(section); e.since = now }
                        entries[item.id] = e
                    } else {
                        entries[item.id] = Entry(item: item, shown: section, truth: .section(section), since: now)
                    }
                }
            }
            for id in Array(entries.keys) where !seen.contains(id) {
                if entries[id]?.truth != .gone { entries[id]?.truth = .gone; entries[id]?.since = now }
            }
            var rows: [Section: [Item]] = [:]
            for (id, var e) in entries {
                if now.timeIntervalSince(e.since) >= Hold.delay {
                    switch e.truth {
                    case .gone: entries[id] = nil; continue
                    case .section(let s): e.shown = s; entries[id] = e
                    }
                }
                rows[e.shown, default: []].append(e.item)
            }
            for key in rows.keys { rows[key]?.sort(by: Dashboard.startsFirst) }
            return Board(epics: Dashboard.cards(rows: rows, epics: epics), rows: rows)
        }
    }

    /// A session that has not finished: it works, waits on something, or needs the person.
    static func isLive(_ group: AgentGroup) -> Bool {
        switch group {
        case .needsAttention, .blocked, .waiting, .running: true
        case .finished, .stopped, .archived: false
        }
    }

    /// The board's order: the row that started first, then by id, so it never moves with an update.
    static func startsFirst(_ a: Item, _ b: Item) -> Bool { (a.startedAt, a.id) < (b.startedAt, b.id) }

    /// A session's own title, or what started it.
    static func sessionTitle(_ agent: Agent) -> String {
        let title = agent.title?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return title.isEmpty ? "Untitled session" : title
    }

    /// "#12" or "P#12" → 12.
    static func number(_ label: String) -> Int? {
        guard let hash = label.lastIndex(of: "#") else { return nil }
        return Int(label[label.index(after: hash)...].trimmingCharacters(in: .whitespaces))
    }

    static func path(_ url: URL) -> String { Folder.standardize(url).path }

    /// Each folder's repo, from the items the forge listed with a folder.
    static func repos(of items: [DaemonAPI.ForgeItem]) -> [String: String] {
        var out: [String: String] = [:]
        for item in items {
            guard let folder = item.folder, !folder.isEmpty else { continue }
            let key = path(URL(fileURLWithPath: folder))
            if out[key] == nil { out[key] = WorkList.repo(of: item.node.ref) }
        }
        return out
    }

    /// Items by "repo#number", whichever mark the forge puts before the number.
    static func index(_ items: [DaemonAPI.ForgeItem]) -> [String: DaemonAPI.ForgeItem] {
        var out: [String: DaemonAPI.ForgeItem] = [:]
        for item in items {
            let key = "\(WorkList.repo(of: item.node.ref))#\(WorkList.number(item.node.ref))"
            if out[key] == nil { out[key] = item }
        }
        return out
    }
}
