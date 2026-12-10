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
