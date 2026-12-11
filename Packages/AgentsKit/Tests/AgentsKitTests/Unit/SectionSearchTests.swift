import Foundation
import Testing
@testable import AgentsKitCore

@Suite("The rail's search: the section on show, and matches elsewhere (#8739)")
struct SectionSearchTests {
    @Test("A match is in any case and with any accents; no words match everything")
    func matches() {
        #expect(SectionSearch.matches("Price cache for 5 minutes", "CACHE"))
        #expect(SectionSearch.matches("Café menu", "cafe"))
        #expect(!SectionSearch.matches("Redis on staging", "cache"))
        #expect(SectionSearch.matches("Anything", "  "))
        #expect(SectionSearch.matches(["build-01", "offline"], "offline"))
    }

    @Test("Where the words are, for the match's look")
    func range() throws {
        let title = "Invalidate cache on price change"
        let found = try #require(SectionSearch.range(of: " Cache ", in: title))
        #expect(title[found] == "cache")
        #expect(SectionSearch.range(of: "", in: title) == nil)
    }

    @Test("An issue or a pull request matches by its title or its number")
    func workItem() {
        let ref = "github:alexec/shop#219"
        #expect(SectionSearch.matchesWorkItem(title: "Price cache for 5 minutes", ref: ref, "cache"))
        #expect(SectionSearch.matchesWorkItem(title: "Price cache", ref: ref, "#219"))
        #expect(SectionSearch.matchesWorkItem(title: "Price cache", ref: ref, "219"))
        #expect(!SectionSearch.matchesWorkItem(title: "Price cache", ref: ref, "21"))
        #expect(!SectionSearch.matchesWorkItem(title: "Price cache", ref: ref, "redis"))
    }

    @Test("A machine's state is words the search matches")
    func machineState() {
        #expect(SectionSearch.state(.offline) == "offline")
        #expect(SectionSearch.state(.online) == "online")
        #expect(SectionSearch.state(.stopped) == "stopped")
    }

    @Test("Counts say \"2 of 15\"; the other sections say what they count")
    func lines() {
        #expect(SectionSearch.count(2, of: 15) == "2 of 15")
        #expect(SectionSearch.Matches(.work, count: 3, noun: .issue).line == "Work · 3 issues")
        #expect(SectionSearch.Matches(.machines, count: 1, noun: .machine).line == "Machines · 1 machine")
        #expect(SectionSearch.prompt(.work) == "Search Work")
    }

    @Test("Work counts issues, pull requests or releases by name when the matches are one kind")
    func workNoun() {
        #expect(SectionSearch.workNoun([.issue: 3, .pr: 0]) == .issue)
        #expect(SectionSearch.workNoun([.pr: 1]) == .pullRequest)
        #expect(SectionSearch.workNoun([.issue: 1, .pr: 2]) == .item)
        #expect(SectionSearch.workNoun([:]) == .item)
    }

    @Test("Elsewhere is the other sections with a match, in the rail's order")
    func elsewhere() {
        let all: [SectionSearch.Matches] = [
            .init(.status, count: 1, noun: .page),
            .init(.sessions, count: 0, noun: .session),
            .init(.work, count: 3, noun: .issue),
            .init(.machines, count: 2, noun: .machine),
        ]
        #expect(SectionSearch.elsewhere(all, shown: .machines).map(\.section) == [.work, .status])
        #expect(SectionSearch.elsewhere([], shown: .work).isEmpty)
    }

    @Test("The empty state names the words, and the offline machines not searched")
    func emptyState() {
        #expect(SectionSearch.noMatchTitle(.work) == "No Matches in Work")
        #expect(SectionSearch.noMatchDetail(" cache ", elsewhere: []) == "Nothing in this project matches “cache”. ⌘K searches everything.")
        #expect(SectionSearch.noMatchDetail("cache", elsewhere: [.init(.work, count: 1, noun: .issue)]) == "Other sections have “cache”:")
        #expect(SectionSearch.offline([]) == nil)
        #expect(SectionSearch.offline(["build-01"]) == "build-01 is offline and was not searched.")
        #expect(SectionSearch.offline(["build-01", "devbox", "gpu"]) == "build-01, devbox and gpu are offline and were not searched.")
    }
}

@Suite("The Remote's search: the project in view, three scopes, archived last (#9243)")
struct PhoneSearchTests {
    private func agent(_ title: String, state: AgentState = .finished, created: TimeInterval, archived: TimeInterval? = nil) -> Agent {
        var agent = Agent(runtimeID: "claude", cwd: URL(fileURLWithPath: "/tmp/harbor"), title: title, state: state,
                          createdAt: Date(timeIntervalSince1970: created))
        agent.archivedAt = archived.map { Date(timeIntervalSince1970: $0) }
        return agent
    }

    @Test("The scope bar is Sessions, Work and Workflows, in that order")
    func scopes() {
        #expect(SectionSearch.phoneScopes == [.sessions, .work, .workflows])
    }

    @Test("Live finds come first, pinned then newest started; archived after, newest archived first")
    func order() {
        let old = agent("Tide chart widget", created: 100)
        let new = agent("Cache the tide tables", created: 300)
        let pinned = agent("Tide API: paginate stations", created: 50)
        let archivedEarly = agent("Spike: tide prediction", state: .archived, created: 10, archived: 20)
        let archivedLate = agent("Parse the NOAA tide feed", state: .archived, created: 5, archived: 400)
        let finds = SectionSearch.sessionFinds(pinned: [pinned], live: [old, new, pinned],
                                               archived: [archivedEarly, archivedLate])
        #expect(finds.live.map(\.title) == [pinned.title, new.title, old.title])
        #expect(finds.archived.map(\.title) == [archivedLate.title, archivedEarly.title])
        #expect(finds.count == 5)
        #expect(finds.heading == "5 sessions · 2 archived")
    }

    @Test("A session listed live and archived at once is listed once, with the archived")
    func once() {
        let moved = agent("Tide times", state: .archived, created: 1, archived: 2)
        let finds = SectionSearch.sessionFinds(pinned: [], live: [moved], archived: [moved])
        #expect(finds.live.isEmpty)
        #expect(finds.archived.map(\.id) == [moved.id])
        #expect(finds.heading == "1 session · 1 archived")
    }

    @Test("No finds: the heading has no archived count, and the finds are empty")
    func empty() {
        let finds = SectionSearch.sessionFinds(pinned: [], live: [], archived: [])
        #expect(finds.isEmpty)
        #expect(SectionSearch.sessionFinds(pinned: [], live: [agent("A", created: 1)], archived: []).heading == "1 session")
    }

    @Test("No match says what it looked in, in the project, for each scope")
    func noMatch() {
        #expect(SectionSearch.phoneNoMatchTitle(.sessions, " sextant ") == "No sessions match “sextant”")
        #expect(SectionSearch.phoneNoMatchTitle(.work, "sextant") == "No work matches “sextant”")
        #expect(SectionSearch.phoneNoMatchTitle(.workflows, "sextant") == "No workflows match “sextant”")
        #expect(SectionSearch.phoneLookedIn(.sessions, project: "Harbor").contains("archived sessions in Harbor"))
        #expect(SectionSearch.phoneLookedIn(.work, project: "Harbor").hasSuffix("for Harbor."))
        #expect(SectionSearch.phonePrompt(.workflows, project: "Harbor") == "Find a workflow in Harbor by its name.")
    }
}
