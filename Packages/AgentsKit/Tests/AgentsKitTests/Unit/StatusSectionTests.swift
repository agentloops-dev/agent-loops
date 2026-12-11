import Foundation
import Testing
@testable import AgentsKitCore

/// Status (#8774): the daily limit for all projects is the first card of Runtimes and
/// allowances, its warning is the Status dot with its reason in words, and a project's
/// window shows only its folders' events.
struct StatusSectionTests {
    private func cost(spent: Decimal, limit: Decimal?) -> DaemonAPI.CostState {
        DaemonAPI.CostState(limits: CostLimits(daily: limit.map { Cost(amount: $0, currency: "USD") }),
                            today: ["USD": spent], day: "2026-12-10")
    }

    @Test func theDailyLimitCardSaysTheTotalThenEachProject() throws {
        let byProject = [DaemonAPI.SpendTotal(key: "p-ops", cost: ["USD": 20]),
                         DaemonAPI.SpendTotal(key: "p-shop", cost: ["USD": 14]),
                         DaemonAPI.SpendTotal(key: "", cost: ["USD": 3]),
                         DaemonAPI.SpendTotal(key: "p-eu", cost: ["EUR": 9])]
        let names = ["p-ops": "ops", "p-shop": "shop"]
        let daily = try #require(DailyLimitWords(cost(spent: 34, limit: 40), byProject: byProject) { names[$0] })
        #expect(daily.value == "$34 of $40")
        // Most first; work in no project and another currency are left out.
        #expect(daily.detail == "ops $20 · shop $14")
        #expect(daily.line == "$34 of $40 · ops $20 · shop $14")
        #expect(daily.meter.title == DailyLimitWords.title)
        #expect(daily.meter.left == "$6 left of $40")
        #expect(daily.level == .nearlyOut)
        #expect(daily.reason == "Daily limit: $34 of $40")
    }

    @Test func noDailyLimitIsNoCard() {
        #expect(DailyLimitWords(nil) == nil)
        #expect(DailyLimitWords(cost(spent: 34, limit: nil)) == nil)
        #expect(DailyLimitWords(cost(spent: 34, limit: 0)) == nil)
    }

    @Test func aReachedLimitSaysSo() throws {
        let daily = try #require(DailyLimitWords(cost(spent: 41, limit: 40)))
        #expect(daily.level == .out)
        #expect(daily.detail == nil)
        #expect(daily.meter.left == "Reached: no new turn starts until tomorrow")
        #expect(daily.reason == "Daily limit reached: $41 of $40")
    }

    @Test func theStatusDotTakesTheDailyLimit() throws {
        let fine = RuntimeTally(working: 2, total: 2)
        #expect(SectionRail.statusDot(fine, daily: DailyLimitWords(cost(spent: 10, limit: 40))) == nil)
        // Not read yet is not a warning, but the daily limit alone can warn.
        let near = try #require(DailyLimitWords(cost(spent: 34, limit: 40)))
        #expect(SectionRail.statusDot(nil, daily: near) == .init(tone: .warning, words: "Daily limit: $34 of $40"))
        let reached = try #require(DailyLimitWords(cost(spent: 40, limit: 40)))
        #expect(SectionRail.statusDot(fine, daily: reached)?.tone == .failure)
        // Every reason is in the words, the most severe first.
        let low = RuntimeTally(working: 1, total: 2, low: [.init(runtimeID: "claude", left: 0.08)])
        let both = SectionRail.statusDot(low, daily: reached)
        #expect(both?.tone == .failure)
        #expect(both?.words == "Daily limit reached: $40 of $40; \(low.lowWords ?? "")")
    }

    @Test func aProjectsAutopilotAndConnectorsInWords() {
        #expect(StatusSection.autopilotWords(nil) == nil)
        #expect(StatusSection.autopilotWords(.on) == "On")
        #expect(StatusSection.autopilotWords(.high) == "Only high priority")
        #expect(StatusSection.connectorWords(nil) == "No connectors yet")
        #expect(StatusSection.projectPages == ["Autopilot", "Connectors", "Events"])
    }

    @Test func aProjectsEventsAreItsFoldersOnly() {
        let shop = URL(fileURLWithPath: "/tmp/shop")
        let ops = URL(fileURLWithPath: "/tmp/ops")
        let at = Date(timeIntervalSince1970: 0)
        let inShop = Event(position: 1, name: "agent.ended", at: at, scope: .folder(folder: shop), sentence: "")
        let inOps = Event(position: 2, name: "agent.ended", at: at, scope: .folder(folder: ops), sentence: "")
        let onMac = Event(position: 3, name: "mac.wake", at: at, scope: .mac, sentence: "")
        let filter = EventFilter(folders: [URL(fileURLWithPath: "/tmp/shop/")])
        #expect(filter.matches(inShop))
        #expect(!filter.matches(inOps))
        #expect(!filter.matches(onMac))
        #expect(EventFilter().matches(onMac))
    }
}
