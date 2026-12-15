import Foundation

/// The search field of the section rail's list (#8739, epic #8559): it filters only the section
/// on show, in place. When nothing matches there, the empty state lists the other sections that
/// match, with a count ("Work · 3 issues"), and names the machines that were offline and not
/// searched. ⌘K searches everything (`docs/reference/design-system.md`, Search).
public enum SectionSearch {
    public typealias Section = SectionRail.Section

    /// The words of a search, trimmed; empty when there is no search.
    public static func words(_ query: String) -> String { query.trimmingCharacters(in: .whitespacesAndNewlines) }

    /// The field's prompt in a section other than Sessions: "Search Work".
    public static func prompt(_ section: Section) -> String { "Search \(section.rawValue)" }

    /// Whether `text` holds the search's words, in any case and with any accents.
    public static func matches(_ text: String, _ words: String) -> Bool {
        let words = self.words(words)
        return words.isEmpty || text.range(of: words, options: [.caseInsensitive, .diacriticInsensitive]) != nil
    }

    /// Whether any of `texts` holds the words.
    public static func matches(_ texts: [String], _ words: String) -> Bool { texts.contains { matches($0, words) } }

    /// Where the words are in `text`, for a match's look; nil when they are not.
    public static func range(of words: String, in text: String) -> Range<String.Index>? {
        let words = self.words(words)
        guard !words.isEmpty else { return nil }
        return text.range(of: words, options: [.caseInsensitive, .diacriticInsensitive])
    }

    /// Whether an issue or a pull request matches: by its title, or by its number ("#219",
    /// "219", "!45", "ENG-4").
    public static func matchesWorkItem(title: String, ref: String, _ words: String) -> Bool {
        let words = self.words(words)
        guard !words.isEmpty else { return true }
        if matches(title, words) { return true }
        let short = WorkList.shortRef(ref)
        let number = short.drop { $0 == "#" || $0 == "!" }
        return short.caseInsensitiveCompare(words) == .orderedSame || String(number) == words
    }

    /// A machine's state in words, which its search matches too.
    public static func state(_ dot: MachineDot) -> String {
        switch dot {
        case .online: "online"
        case .busy: "starting or stopping"
        case .stopped: "stopped"
        case .offline: "offline"
        case .attention: "needs an update"
        }
    }

    /// A group's count under a search: "2 of 15".
    public static func count(_ shown: Int, of total: Int) -> String { "\(shown) of \(total)" }

    /// What one section has that matches.
    public struct Matches: Hashable, Sendable {
        public var section: Section
        public var count: Int
        /// What is counted, one and many: ("issue", "issues").
        public var noun: Noun

        public init(_ section: Section, count: Int, noun: Noun) {
            self.section = section
            self.count = count
            self.noun = noun
        }

        /// "Work · 3 issues".
        public var line: String { "\(section.rawValue) · \(count) \(count == 1 ? noun.one : noun.many)" }
    }

    /// What a section counts.
    public struct Noun: Hashable, Sendable {
        public var one: String
        public var many: String

        public init(_ one: String, _ many: String) {
            self.one = one
            self.many = many
        }

        public static let session = Noun("session", "sessions")
        public static let issue = Noun("issue", "issues")
        public static let pullRequest = Noun("pull request", "pull requests")
        public static let release = Noun("release", "releases")
        public static let item = Noun("item", "items")
        public static let machine = Noun("machine", "machines")
        public static let workflow = Noun("workflow", "workflows")
        public static let page = Noun("page", "pages")
    }

    /// Work's noun: the kind when every match is one kind ("3 issues"), else "items".
    public static func workNoun(_ counts: [WorkList.Kind: Int]) -> Noun {
        let kinds = counts.filter { $0.value > 0 }.map(\.key)
        guard kinds.count == 1, let kind = kinds.first else { return .item }
        switch kind {
        case .issue: return .issue
        case .pr: return .pullRequest
        case .release: return .release
        default: return .item
        }
    }

    /// The sections other than `shown` with something that matches, in the rail's order.
    public static func elsewhere(_ all: [Matches], shown: Section) -> [Matches] {
        let order = Section.allCases
        return all.filter { $0.section != shown && $0.count > 0 }
            .sorted { (order.firstIndex(of: $0.section) ?? 0) < (order.firstIndex(of: $1.section) ?? 0) }
    }

    /// The empty state's title: "No Matches in Work".
    public static func noMatchTitle(_ section: Section) -> String { "No Matches in \(section.rawValue)" }

    /// The empty state's words under the title.
    public static func noMatchDetail(_ words: String, elsewhere: [Matches]) -> String {
        let quoted = "“\(self.words(words))”"
        return elsewhere.isEmpty
            ? "Nothing in this project matches \(quoted). ⌘K searches everything."
            : "Other sections have \(quoted):"
    }

    /// The machines that were not searched because they are offline, or nil when none:
    /// "build-01 is offline and was not searched", "build-01 and devbox are offline…".
    public static func offline(_ names: [String]) -> String? {
        guard let last = names.last else { return nil }
        let list = names.count == 1 ? last : names.dropLast().joined(separator: ", ") + " and " + last
        return names.count == 1 ? "\(list) is offline and was not searched." : "\(list) are offline and were not searched."
    }

    /// The help of an "other section" row: what a click does.
    public static func goHelp(_ section: Section) -> String { "Show \(section.rawValue), with the same search" }
}

// MARK: The Remote's search (#9243)

/// The Remote's search (#9243, gate #9124): the iPhone's search tab searches only the project in
/// view, in one of three scopes picked by a scope bar. Archived sessions come after the live ones,
/// with an Archived mark (#9132): there is no Archived page.
extension SectionSearch {
    /// The scope bar's scopes, in its order.
    public static let phoneScopes: [Section] = [.sessions, .work, .workflows]

    /// What a session search found, each session once: the live ones pinned first, then newest
    /// started; then the archived ones, newest archived first.
    public struct SessionFinds: Equatable, Sendable {
        public var live: [Agent]
        public var archived: [Agent]

        public init(live: [Agent] = [], archived: [Agent] = []) {
            self.live = live
            self.archived = archived
        }

        public var isEmpty: Bool { live.isEmpty && archived.isEmpty }
        public var count: Int { live.count + archived.count }

        /// The list's heading over the finds: "5 sessions · 3 archived", as the gate draws it.
        public var heading: String {
            let all = count == 1 ? "1 session" : "\(count) sessions"
            return archived.isEmpty ? all : "\(all) · \(archived.count) archived"
        }
    }

    /// The sessions `pinned`, `live` and `archived` hold, each once, in the finds' order. An
    /// archived session listed as live (its fold had not caught up) goes with the archived.
    public static func sessionFinds(pinned: [Agent], live: [Agent], archived: [Agent]) -> SessionFinds {
        var seen = Set<UUID>()
        let all = (pinned + live + archived).filter { seen.insert($0.id).inserted }
        let pins = Set(pinned.map(\.id))
        let shown = all.filter { $0.state != .archived }.sorted { a, b in
            let (pa, pb) = (pins.contains(a.id), pins.contains(b.id))
            if pa != pb { return pa }
            return a.createdAt != b.createdAt ? a.createdAt > b.createdAt : a.id.uuidString < b.id.uuidString
        }
        let put = all.filter { $0.state == .archived }.sorted { a, b in
            a.archivedOrder != b.archivedOrder ? a.archivedOrder > b.archivedOrder : a.id.uuidString < b.id.uuidString
        }
        return SessionFinds(live: shown, archived: put)
    }

    /// What every fold of the project found: its pinned, live and archived matches, and an epic's.
    public static func sessionFinds(_ folds: [SidebarFolderFold]) -> SessionFinds {
        let issues = folds.flatMap { $0.issueGroups.flatMap(\.sessions) }
        return sessionFinds(pinned: folds.flatMap(\.pinned), live: folds.flatMap(\.sessions) + issues,
                            archived: folds.flatMap(\.archived))
    }

    /// The search tab's prompt before anything is typed, in its scope.
    public static func phonePrompt(_ scope: Section, project: String) -> String {
        switch scope {
        case .sessions: "Find a session in \(project) by its title, its labels or what it said. Archived sessions too."
        case .work: "Find an issue, a pull request or a release in \(project) by its title or number."
        case .workflows: "Find a workflow in \(project) by its name."
        default: "Search \(project)."
        }
    }

    /// The no-match title in a scope: "No sessions match “sextant”".
    public static func phoneNoMatchTitle(_ scope: Section, _ words: String) -> String {
        let quoted = "“\(self.words(words))”"
        switch scope {
        case .sessions: return "No sessions match \(quoted)"
        case .work: return "No work matches \(quoted)"
        case .workflows: return "No workflows match \(quoted)"
        default: return "Nothing matches \(quoted)"
        }
    }

    /// Under the no-match title: what the search looked in, so the person knows where else to look.
    public static func phoneLookedIn(_ scope: Section, project: String) -> String {
        switch scope {
        case .sessions: "The search looked at the titles, labels and last lines of the live and archived sessions in \(project)."
        case .work: "The search looked at the issues, pull requests and releases read for \(project)."
        case .workflows: "The search looked at the names of the live workflows in \(project)."
        default: "The search looked in \(project)."
        }
    }

    /// Work's first load in the search: its lists have not been read yet.
    public static let workNotRead = "Reading this project's issues and pull requests…"
}
